package report

import (
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
)

const syntheticBoldEm = 0.028

var pdfZlibPool = sync.Pool{New: func() any { zw, _ := zlib.NewWriterLevel(io.Discard, zlib.BestSpeed); return zw }}

func deflatePDFStream(data []byte) []byte {
	var buf bytes.Buffer
	buf.Grow(len(data)/2 + 32)
	zw := pdfZlibPool.Get().(*zlib.Writer)
	zw.Reset(&buf)
	_, _ = zw.Write(data)
	_ = zw.Close()
	zw.Reset(io.Discard)
	pdfZlibPool.Put(zw)
	return buf.Bytes()
}

type pdfObject struct {
	dict   string
	stream []byte
}
type pdfWriter struct{ objects []pdfObject }

func (w *pdfWriter) add(dict string) int { return w.addPrepackedStream(dict, nil) }
func (w *pdfWriter) addPrepackedStream(dict string, packed []byte) int {
	w.objects = append(w.objects, pdfObject{dict, packed})
	return len(w.objects)
}
func (w *pdfWriter) addStream(dict string, data []byte) int {
	packed := deflatePDFStream(data)
	return w.addPrepackedStream(strings.TrimSuffix(strings.TrimSpace(dict), ">>")+" /Length "+strconv.Itoa(len(packed))+" /Filter /FlateDecode >>", packed)
}

func (w *pdfWriter) render(root, info int) []byte {
	est := 64*1024 + len(w.objects)*64
	for _, obj := range w.objects {
		est += len(obj.dict) + len(obj.stream) + 40
	}
	out := append(make([]byte, 0, est), "%PDF-1.7\n%\xe2\xe3\xcf\xd3\n"...)
	offsets := make([]int, len(w.objects)+1)
	for i, obj := range w.objects {
		offsets[i+1] = len(out)
		out = append(append(append(strconv.AppendInt(out, int64(i+1), 10), " 0 obj\n"...), strings.TrimSpace(obj.dict)...), '\n')
		if obj.stream != nil {
			out = append(append(append(out, "stream\n"...), obj.stream...), "\nendstream\n"...)
		}
		out = append(out, "endobj\n"...)
	}
	xref := len(out)
	out = append(strconv.AppendInt(append(out, "xref\n0 "...), int64(len(w.objects)+1), 10), "\n0000000000 65535 f \n"...)
	var entry [20]byte
	copy(entry[10:], " 00000 n \n")
	for i := 1; i <= len(w.objects); i++ {
		for d, off := 9, offsets[i]; d >= 0; d, off = d-1, off/10 {
			entry[d] = byte('0' + off%10)
		}
		out = append(out, entry[:]...)
	}
	out = strconv.AppendInt(append(out, "trailer\n<< /Size "...), int64(len(w.objects)+1), 10)
	out = strconv.AppendInt(append(out, " /Root "...), int64(root), 10)
	out = strconv.AppendInt(append(out, " 0 R /Info "...), int64(info), 10)
	return append(strconv.AppendInt(append(out, " 0 R >>\nstartxref\n"...), int64(xref), 10), "\n%%EOF\n"...)
}

type PDFInfo struct{ Title, Author, Subject, Creator, Producer string }

func (i PDFInfo) dict(date string) string {
	var b strings.Builder
	b.WriteString("<<")
	for _, kv := range [5][2]string{
		{"Title", i.Title}, {"Author", i.Author}, {"Subject", i.Subject},
		{"Creator", orDefault(i.Creator, "PHISHGUARD")}, {"Producer", orDefault(i.Producer, "PHISHGUARD")},
	} {
		if kv[1] != "" {
			b.WriteString(" /" + kv[0] + " " + pdfText(kv[1]))
		}
	}
	return b.String() + " /CreationDate " + pdfDate(date) + " >>"
}

func pdfText(s string) string {
	for _, r := range s {
		if r < 0x20 || r > 0x7e {
			units := utf16.Encode([]rune(s))
			raw := make([]byte, 2, 2+len(units)*2)
			raw[0], raw[1] = 0xfe, 0xff
			for _, u := range units {
				raw = append(raw, byte(u>>8), byte(u))
			}
			return "<" + strings.ToUpper(hex.EncodeToString(raw)) + ">"
		}
	}
	var b strings.Builder
	b.WriteByte('(')
	for i := 0; i < len(s); i++ {
		if c := s[i]; c == '(' || c == ')' || c == '\\' {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	b.WriteByte(')')
	return b.String()
}

func pdfDate(rfc3339 string) string {
	t, err := time.Parse(time.RFC3339Nano, rfc3339)
	if err != nil {
		return "(D:19700101000000Z)"
	}
	_, off := t.Zone()
	sign := pick(off < 0, "-", "+")
	if off < 0 {
		off = -off
	}
	return fmt.Sprintf("(D:%s%s%02d'%02d')", t.Format("20060102150405"), sign, off/3600, (off%3600)/60)
}

type glyphRes struct {
	name string
	obj  int
}
type pdfDoc struct {
	w                    *pdfWriter
	fonts                *Fonts
	catalog, pages, info int
	pageObjs             []int
	glyphs               map[GlyphKey]glyphRes
}

func newPDFDoc() *pdfDoc {
	return &pdfDoc{w: &pdfWriter{make([]pdfObject, 3, 256)}, catalog: 1, pages: 2, info: 3, glyphs: make(map[GlyphKey]glyphRes, 256)}
}

func (d *pdfDoc) glyphResource(key GlyphKey, outline Path) (string, int) {
	if res, ok := d.glyphs[key]; ok {
		return res.name, res.obj
	}
	if d.fonts != nil {
		if ent, ok := cacheGet(&d.fonts.mu, &d.fonts.pdfGlyphs, key); ok {
			obj := d.w.addPrepackedStream(ent.dict, ent.stream)
			d.glyphs[key] = glyphRes{ent.name, obj}
			return ent.name, obj
		}
	}
	raw := appendPath(make([]byte, 0, len(outline)*24+32), outline)
	if key.Weight == WeightSyntheticBold {
		raw = append(appendFloat(raw, syntheticBoldEm), " w 1 J 1 j B\n"...)
	} else {
		raw = append(raw, "f\n"...)
	}
	packed := deflatePDFStream(raw)
	minX, minY, maxX, maxY := outline.Bounds()
	const pad = 0.08
	db := appendXY(append(make([]byte, 0, 140), "<< /Type /XObject /Subtype /Form /FormType 1 /BBox ["...), minX-pad, minY-pad)
	db = strconv.AppendInt(append(appendXY(append(db, ' '), maxX+pad, maxY+pad), "] /Matrix [1 0 0 1 0 0] /Length "...), int64(len(packed)), 10)
	dict, name := string(append(db, " /Filter /FlateDecode >>"...)), glyphName(key)
	if d.fonts != nil {
		cachePut(&d.fonts.mu, &d.fonts.pdfGlyphs, key, pdfGlyphEntry{name, dict, packed}, 512)
	}
	obj := d.w.addPrepackedStream(dict, packed)
	d.glyphs[key] = glyphRes{name, obj}
	return name, obj
}

func glyphName(key GlyphKey) string {
	var buf [24]byte
	return string(strconv.AppendUint(append(strconv.AppendUint(append(buf[:0], 'g'), uint64(key.GID), 10), 'w'), uint64(key.Weight), 10))
}

func (d *pdfDoc) finish(info PDFInfo, created string) []byte {
	kids := make([]string, len(d.pageObjs))
	for i, num := range d.pageObjs {
		kids[i] = strconv.Itoa(num) + " 0 R"
	}
	d.w.objects[d.pages-1] = pdfObject{dict: "<< /Type /Pages /Kids [" + strings.Join(kids, " ") + "] /Count " + strconv.Itoa(len(kids)) + " >>"}
	d.w.objects[d.catalog-1] = pdfObject{dict: "<< /Type /Catalog /Pages " + strconv.Itoa(d.pages) + " 0 R >>"}
	d.w.objects[d.info-1] = pdfObject{dict: info.dict(created)}
	return d.w.render(d.catalog, d.info)
}

type pdfLinkAnnot struct {
	rect Rect
	uri  string
}

type pdfCanvas struct {
	doc           *pdfDoc
	buf           []byte
	fill          Color
	haveFill      bool
	used          map[string]int
	annots        []pdfLinkAnnot
	width, height float64
}

func (c *pdfCanvas) AddLink(r Rect, uri string) {
	if uri = strings.TrimSpace(uri); uri != "" && r.Width() > 0 && r.Height() > 0 {
		c.annots = append(c.annots, pdfLinkAnnot{rect: r, uri: uri})
	}
}

func (d *pdfDoc) newPage(w, h float64) *pdfCanvas {
	return &pdfCanvas{doc: d, buf: append(make([]byte, 0, 32*1024), "1 J 1 j\n"...), used: make(map[string]int, 128), width: w, height: h}
}

func (c *pdfCanvas) fillOp(col Color) {
	if !c.haveFill || c.fill != col {
		c.buf = append(appendRGB(c.buf, col), " rg\n"...)
		c.fill, c.haveFill = col, true
	}
}

func (c *pdfCanvas) Fill(p Path, col Color) {
	if !p.Empty() {
		c.fillOp(col)
		c.buf = append(appendPath(c.buf, p), "f\n"...)
	}
}

func (c *pdfCanvas) Stroke(p Path, col Color, width float64) {
	if !p.Empty() {
		c.buf = append(appendPath(append(appendFloat(append(appendRGB(c.buf, col), " RG\n"...), pick(width > 0, width, 0.5)), " w\n"...), p), "S\n"...)
	}
}

func (c *pdfCanvas) DrawGlyph(key GlyphKey, outline Path, x, y, size float64, col Color) {
	if outline.Empty() {
		return
	}
	c.fillOp(col)
	name, obj := c.doc.glyphResource(key, outline)
	c.used[name] = obj
	c.buf = append(append(append(appendXY(append(appendFloat(append(appendFloat(append(c.buf, "q "...), size), " 0 0 "...), size), ' '), x, y), " cm /"...), name...), " Do Q\n"...)
}

func (c *pdfCanvas) close() {
	var page strings.Builder
	page.Grow(128 + len(c.used)*18)
	ws := func(ss ...string) {
		for _, s := range ss {
			page.WriteString(s)
		}
	}
	ws("<< /Type /Page /Parent ", strconv.Itoa(c.doc.pages), " 0 R /MediaBox [0 0 ", f(c.width), " ", f(c.height), "]")
	if len(c.used) > 0 {
		names := make([]string, 0, len(c.used))
		for name := range c.used {
			names = append(names, name)
		}
		sort.Strings(names)
		ws(" /Resources << /XObject <<")
		for _, name := range names {
			ws(" /", name, " ", strconv.Itoa(c.used[name]), " 0 R")
		}
		ws(" >> >>")
	}
	if len(c.annots) > 0 {
		ws(" /Annots [")
		for _, a := range c.annots {
			annotObj := c.doc.w.add(fmt.Sprintf(
				"<< /Type /Annot /Subtype /Link /Rect [%s %s %s %s] /Border [0 0 0] /A << /Type /Action /S /URI /URI %s >> >>",
				f(a.rect.Min.X), f(a.rect.Min.Y), f(a.rect.Max.X), f(a.rect.Max.Y), pdfASCIIString(a.uri),
			))
			ws(" ", strconv.Itoa(annotObj), " 0 R")
		}
		ws(" ]")
	}
	ws(" /Contents ", strconv.Itoa(c.doc.w.addStream("<<", c.buf)), " 0 R >>")
	c.doc.pageObjs = append(c.doc.pageObjs, c.doc.w.add(page.String()))
}

func pdfASCIIString(s string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s) + 4)
	b.WriteByte('(')
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '(' || c == ')' || c == '\\' {
			b.WriteByte('\\')
			b.WriteByte(c)
		} else if c >= 0x20 && c <= 0x7e {
			b.WriteByte(c)
		} else if c >= 0x80 {
			// Percent-encode non-ASCII UTF-8 bytes so PDF /URI links remain valid.
			b.WriteByte('%')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0f])
		}
	}
	b.WriteByte(')')
	return b.String()
}

func appendPath(dst []byte, p Path) []byte {
	for _, op := range p {
		switch op.op {
		case 'm':
			dst = append(appendXY(dst, op.p0.X, op.p0.Y), " m\n"...)
		case 'l':
			dst = append(appendXY(dst, op.p0.X, op.p0.Y), " l\n"...)
		case 'c':
			dst = append(appendXY(append(appendXY(append(appendXY(dst, op.p0.X, op.p0.Y), ' '), op.p1.X, op.p1.Y), ' '), op.p2.X, op.p2.Y), " c\n"...)
		case 'h':
			dst = append(dst, "h\n"...)
		}
	}
	return dst
}

type pdfSink struct {
	doc     *pdfDoc
	current *pdfCanvas
}

func NewPDFSink() PageSink { return &pdfSink{doc: newPDFDoc()} }
func (s *pdfSink) attachFonts(fonts *Fonts) {
	if s != nil && s.doc != nil {
		s.doc.fonts = fonts
	}
}
func (s *pdfSink) NewPage(w, h float64) Canvas {
	if s.current != nil {
		s.current.close()
	}
	s.current = s.doc.newPage(w, h)
	return s.current
}
func (s *pdfSink) Finish(info PDFInfo) []byte {
	if s.current != nil {
		s.current.close()
		s.current = nil
	}
	return s.doc.finish(info, time.Now().Format(time.RFC3339))
}

// GlyphCount returns the number of distinct glyph outlines embedded in the PDF.
func (s *pdfSink) GlyphCount() int { return len(s.doc.glyphs) }
