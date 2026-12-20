package report

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/image/font/sfnt"
)

type Painter struct {
	canvas   Canvas
	isNull   bool
	fonts    *Fonts
	buf      sfnt.Buffer
	missing  map[rune]int
	runes    [2]map[rune]glyphMetric
	kerns    [2]map[uint64]float64
	outlines map[GlyphKey]Path
}

func NewPainter(c Canvas, f *Fonts) *Painter {
	_, isNull := c.(nullCanvas)
	return &Painter{
		canvas: c, isNull: isNull, fonts: f, missing: map[rune]int{},
		runes:    [2]map[rune]glyphMetric{make(map[rune]glyphMetric, 256), make(map[rune]glyphMetric, 128)},
		kerns:    [2]map[uint64]float64{make(map[uint64]float64, 256), make(map[uint64]float64, 128)},
		outlines: make(map[GlyphKey]Path, 256),
	}
}

func (p *Painter) SetCanvas(c Canvas) { p.canvas = c; _, p.isNull = c.(nullCanvas) }

func (p *Painter) faceFor(bold bool) (Weight, *Face, int) {
	w := p.fonts.weight(bold)
	return w, p.fonts.face(w), pick(w == WeightBold, 1, 0)
}

func (p *Painter) outlineFor(gid sfnt.GlyphIndex, w Weight) (GlyphKey, Path) {
	key := GlyphKey{uint32(gid), w}
	if path, ok := p.outlines[key]; ok {
		return key, path
	}
	key, path := p.fonts.outline(&p.buf, gid, w)
	p.outlines[key] = path
	return key, path
}

func (p *Painter) runeMetric(face *Face, bi int, r rune) glyphMetric {
	if uint32(r) < 128 {
		return glyphMetric{face.asciiGID[r], face.asciiAdv[r], face.asciiValid[r]}
	}
	if m, ok := p.runes[bi][r]; ok {
		return m
	}
	m := face.metric(&p.buf, r)
	p.runes[bi][r] = m
	return m
}

func (p *Painter) kernEm(face *Face, bi int, a, b sfnt.GlyphIndex) float64 {
	pair := uint64(a)<<32 | uint64(b)
	if kv, ok := p.kerns[bi][pair]; ok {
		return kv
	}
	kv := face.kernEm(&p.buf, a, b)
	p.kerns[bi][pair] = kv
	return kv
}

func (p *Painter) Text(s string, x, y, size float64, bold bool, col Color) {
	if !p.isNull && s != "" {
		p.run(s, x, y, size, bold, col)
	}
}
func (p *Painter) TextRight(s string, xRight, y, size float64, bold bool, col Color) {
	if !p.isNull && s != "" {
		p.run(s, xRight-p.TextWidth(s, size, bold), y, size, bold, col)
	}
}
func (p *Painter) TextCenter(s string, x0, x1, y, size float64, bold bool, col Color) {
	if !p.isNull && s != "" {
		p.run(s, (x0+x1-p.TextWidth(s, size, bold))/2, y, size, bold, col)
	}
}

func (p *Painter) run(s string, x, y, size float64, bold bool, col Color) {
	weight, face, bi := p.faceFor(bold)
	var prev sfnt.GlyphIndex
	first := true
	miss := func(r rune) {
		p.missing[r]++
		p.canvas.Stroke(rectPath(NewRect(x+size*0.08, y+size*0.72, size*0.84, size*0.62)), col, size*0.04)
	}
	for _, r := range s {
		m := p.runeMetric(face, bi, r)
		if unicode.IsSpace(r) {
			x, prev, first = x+pick(m.valid, m.advEm*size, size), m.gid, !m.valid
			continue
		}
		if !m.valid {
			miss(r)
			x, first = x+size, true
			continue
		}
		if !first {
			x += p.kernEm(face, bi, prev, m.gid) * size
		}
		if key, outline := p.outlineFor(m.gid, weight); outline.Empty() {
			miss(r)
			x, first = x+m.advEm*size, true
		} else {
			p.canvas.DrawGlyph(key, outline, x, y, size, col)
			x, prev, first = x+m.advEm*size, m.gid, false
		}
	}
}

func (p *Painter) runeWidth(r rune, size float64, bold bool) float64 {
	_, face, bi := p.faceFor(bold)
	m := p.runeMetric(face, bi, r)
	return pick(m.valid, m.advEm*size, size)
}

func (p *Painter) TextWidth(s string, size float64, bold bool) float64 {
	_, face, bi := p.faceFor(bold)
	w, any, prev := 0.0, false, sfnt.GlyphIndex(0)
	for _, r := range s {
		if m := p.runeMetric(face, bi, r); !m.valid {
			w, any = w+size, false
		} else {
			if any {
				w += p.kernEm(face, bi, prev, m.gid) * size
			}
			w, prev, any = w+m.advEm*size, m.gid, true
		}
	}
	return w
}

func (p *Painter) MissingRunes() string {
	if len(p.missing) == 0 {
		return ""
	}
	type entry struct {
		r rune
		n int
	}
	list := make([]entry, 0, len(p.missing))
	for r, n := range p.missing {
		list = append(list, entry{r, n})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].n > list[j].n || (list[i].n == list[j].n && list[i].r < list[j].r) })
	list, _ = capSlice(list, 12)
	var b strings.Builder
	for i, e := range list {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(e.r)
	}
	return b.String()
}

func isCJK(r rune) bool {
	return (r >= 0x1100 && r <= 0x11ff) || (r >= 0x2e80 && r <= 0x33ff) || (r >= 0x3400 && r <= 0x4dbf) ||
		(r >= 0x4e00 && r <= 0x9fff) || (r >= 0xa960 && r <= 0xa97f) || (r >= 0xac00 && r <= 0xd7af) ||
		(r >= 0xf900 && r <= 0xfaff) || (r >= 0xfe10 && r <= 0xfe4f) || (r >= 0xff00 && r <= 0xffef) ||
		(r >= 0x1f300 && r <= 0x1f9ff) || (r >= 0x20000 && r <= 0x3ffff)
}

func noBreakBefore(r rune) bool {
	return strings.ContainsRune("。，、；：！？…·～）】》」』〉〕｝］％°)]},.;:!?%\"'”’", r)
}
func noBreakAfter(r rune) bool {
	return strings.ContainsRune("（【《「『〈〔｛［([{\"'“‘", r)
}

type atom struct {
	text               string
	width, spaceBefore float64
}

func (p *Painter) tokenize(s string, size float64, bold bool) []atom {
	trimmed := strings.TrimLeft(s, " \t\n\u00a0")
	if trimmed == "" {
		return nil
	}
	atoms := make([]atom, 0, min(len(trimmed), 64))
	spaceW, pending, wordStart := p.runeWidth(' ', size, bold), 0.0, -1
	flush := func(end int) {
		if wordStart >= 0 {
			t := trimmed[wordStart:end]
			atoms, wordStart, pending = append(atoms, atom{t, p.TextWidth(t, size, bold), pending}), -1, 0
		}
	}
	for i := 0; i < len(trimmed); {
		r, rlen := utf8.DecodeRuneInString(trimmed[i:])
		if r == ' ' || r == '\t' || r == '\n' || r == '\u00a0' {
			flush(i)
			if len(atoms) > 0 {
				pending = spaceW
			}
		} else if isCJK(r) {
			flush(i)
			atoms, pending = append(atoms, atom{trimmed[i : i+rlen], p.runeWidth(r, size, bold), pending}), 0
		} else if wordStart < 0 {
			wordStart = i
		}
		i += rlen
	}
	flush(len(trimmed))
	if len(atoms) > 0 {
		atoms[0].spaceBefore = 0
	}
	return atoms
}

func (p *Painter) Wrap(s string, size float64, bold bool, maxWidth float64) []string {
	lines := p.wrapAtoms(s, size, bold, maxWidth)
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = joinAtoms(line)
	}
	return out
}

func joinAtoms(line []atom) string {
	var b strings.Builder
	for i, a := range line {
		if i > 0 && a.spaceBefore > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(a.text)
	}
	return b.String()
}

func (p *Painter) wrapAtoms(s string, size float64, bold bool, maxWidth float64) [][]atom {
	atoms := p.tokenize(strings.TrimSpace(s), size, bold)
	if len(atoms) == 0 {
		return nil
	}
	var lines [][]atom
	var cur []atom
	curW := 0.0
	flush := func() {
		if len(cur) > 0 {
			lines, cur, curW = append(lines, cur), nil, 0
		}
	}
	for _, a := range atoms {
		w := a.width + pick(len(cur) > 0, a.spaceBefore, 0)
		if len(cur) == 0 || curW+w <= maxWidth {
			if len(cur) == 0 && a.width > maxWidth {
				for _, piece := range p.breakAtom(a, size, bold, maxWidth) {
					lines = append(lines, []atom{piece})
				}
				continue
			}
			cur, curW = append(cur, a), curW+w
			continue
		}
		firstR, _ := utf8.DecodeRuneInString(a.text)
		lastR, _ := utf8.DecodeLastRuneInString(cur[len(cur)-1].text)
		if len(cur) > 1 && (noBreakBefore(firstR) || noBreakAfter(lastR)) {
			pulled := cur[len(cur)-1]
			cur = cur[:len(cur)-1]
			flush()
			cur, curW = []atom{pulled}, pulled.width
			if curW+a.spaceBefore+a.width <= maxWidth {
				cur, curW = append(cur, a), curW+a.spaceBefore+a.width
				continue
			}
			flush()
		}
		flush()
		if a.width > maxWidth {
			for _, piece := range p.breakAtom(a, size, bold, maxWidth) {
				lines = append(lines, []atom{piece})
			}
			continue
		}
		cur, curW = []atom{a}, a.width
	}
	flush()
	return lines
}

func (p *Painter) breakAtom(a atom, size float64, bold bool, maxWidth float64) []atom {
	s, start, w, lastBreak := a.text, 0, 0.0, -1
	var out []atom
	emit := func(end int) {
		if end > start {
			t := s[start:end]
			out, start, lastBreak = append(out, atom{text: t, width: p.TextWidth(t, size, bold)}), end, -1
			w = 0
		}
	}
	for i := 0; i < len(s); {
		r, rlen := utf8.DecodeRuneInString(s[i:])
		rw := p.runeWidth(r, size, bold)
		if w+rw > maxWidth && i > start {
			if lastBreak > start {
				emit(lastBreak)
				// Recompute width from new start up to i.
				w = p.TextWidth(s[start:i], size, bold)
				if w+rw > maxWidth && i > start {
					emit(i)
				}
			} else {
				emit(i)
			}
		}
		w, i = w+rw, i+rlen
		if strings.ContainsRune("@.-_/:,;", r) {
			lastBreak = i
		}
	}
	emit(len(s))
	if len(out) == 0 {
		return []atom{a}
	}
	return out
}

func (p *Painter) Truncate(s string, size float64, bold bool, maxWidth float64) string {
	if p.isNull || s == "" {
		return s
	}
	_, face, bi := p.faceFor(bold)
	budget, w, prev, any, cutIdx := maxWidth-p.runeWidth('…', size, bold), 0.0, sfnt.GlyphIndex(0), false, 0
	for i, r := range s {
		if m := p.runeMetric(face, bi, r); !m.valid {
			w, any = w+size, false
		} else {
			if any {
				w += p.kernEm(face, bi, prev, m.gid) * size
			}
			w, prev, any = w+m.advEm*size, m.gid, true
		}
		if w <= budget {
			cutIdx = i + utf8.RuneLen(r)
		}
		if w > maxWidth {
			return pick(cutIdx == 0, "…", s[:cutIdx]+"…")
		}
	}
	return s
}
