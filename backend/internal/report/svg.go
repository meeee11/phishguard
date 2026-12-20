package report

import "bytes"

type glyphDef struct{ id, markup string }

type svgSink struct {
	fonts              *Fonts
	pages              [][]byte
	defs               map[GlyphKey]glyphDef
	order              []GlyphKey
	current            *svgCanvas
	pageW, pageH, gap  float64
	backdrop, pageEdge Color
}

func NewSVGSink(backdrop, pageEdge Color) *svgSink {
	return &svgSink{defs: make(map[GlyphKey]glyphDef, 256), backdrop: backdrop, pageEdge: pageEdge, gap: 16}
}

func (s *svgSink) attachFonts(fonts *Fonts) {
	if s != nil {
		s.fonts = fonts
	}
}

func (s *svgSink) NewPage(w, h float64) Canvas {
	if s.current != nil {
		s.pages = append(s.pages, s.current.buf.Bytes())
	}
	s.pageW, s.pageH = w, h
	c := &svgCanvas{sink: s}
	c.buf.Grow(32 * 1024)
	s.current = c
	return c
}

func (s *svgSink) register(key GlyphKey, outline Path) string {
	if def, ok := s.defs[key]; ok {
		return def.id
	}
	if s.fonts != nil {
		if def, ok := cacheGet(&s.fonts.mu, &s.fonts.svgGlyphs, key); ok {
			s.defs[key], s.order = def, append(s.order, key)
			return def.id
		}
	}
	id := glyphName(key)
	b := appendSVGPath(append(append(append(make([]byte, 0, len(outline)*24+64), `  <path id="`...), id...), `" d="`...), outline)
	if key.Weight == WeightSyntheticBold {
		b = append(appendFloat(append(b, `" stroke-width="`...), syntheticBoldEm), `" stroke-linejoin="round"/>`...)
	} else {
		b = append(b, `"/>`...)
	}
	def := glyphDef{id, string(b)}
	if s.fonts != nil {
		cachePut(&s.fonts.mu, &s.fonts.svgGlyphs, key, def, 512)
	}
	s.defs[key], s.order = def, append(s.order, key)
	return id
}

func (s *svgSink) Finish(PDFInfo) []byte {
	if s.current != nil {
		s.pages, s.current = append(s.pages, s.current.buf.Bytes()), nil
	}
	total := float64(len(s.pages))*s.pageH + float64(len(s.pages)+1)*s.gap
	est := 512 + len(s.order)*256
	for _, p := range s.pages {
		est += len(p) + 192
	}
	out := appendXY(append(make([]byte, 0, est), "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 "...), s.pageW, total)
	out = append(appendFloat(append(appendFloat(append(out, `" width="`...), s.pageW), `" height="`...), total), "\">\n<defs>\n"...)
	for _, key := range s.order {
		out = append(append(out, s.defs[key].markup...), '\n')
	}
	out = append(appendHexColor(append(out, "</defs>\n<rect width=\"100%\" height=\"100%\" fill=\""...), s.backdrop), "\"/>\n"...)
	for i, page := range s.pages {
		out = appendFloat(append(out, `<g transform="translate(0 `...), s.gap+float64(i)*(s.pageH+s.gap))
		out = appendFloat(append(appendFloat(append(out, ")\">\n<rect width=\""...), s.pageW), `" height="`...), s.pageH)
		out = appendFloat(append(appendHexColor(append(out, `" fill="#ffffff" stroke="`...), s.pageEdge), "\" stroke-width=\"1\"/>\n<g transform=\"matrix(1 0 0 -1 0 "...), s.pageH)
		out = append(append(append(out, ")\">\n"...), page...), "</g>\n</g>\n"...)
	}
	return append(out, "</svg>\n"...)
}

type svgCanvas struct {
	sink    *svgSink
	buf     bytes.Buffer
	scratch []byte
}

func (c *svgCanvas) flush(b []byte) { c.buf.Write(b); c.scratch = b[:0] }

func (c *svgCanvas) Fill(p Path, col Color) {
	if !p.Empty() {
		c.flush(append(appendHexColor(append(appendSVGPath(append(c.scratch[:0], `<path d="`...), p), `" fill="`...), col), "\"/>\n"...))
	}
}

func (c *svgCanvas) Stroke(p Path, col Color, width float64) {
	if !p.Empty() {
		b := appendHexColor(append(appendSVGPath(append(c.scratch[:0], `<path d="`...), p), `" fill="none" stroke="`...), col)
		c.flush(append(appendFloat(append(b, `" stroke-width="`...), width), "\"/>\n"...))
	}
}

func (c *svgCanvas) DrawGlyph(key GlyphKey, outline Path, x, y, size float64, col Color) {
	if outline.Empty() {
		return
	}
	b := append(append(append(c.scratch[:0], `<use href="#`...), c.sink.register(key, outline)...), `" transform="translate(`...)
	b = appendHexColor(append(appendFloat(append(appendXY(b, x, y), `) scale(`...), size), `)" fill="`...), col)
	if key.Weight == WeightSyntheticBold {
		b = appendHexColor(append(b, `" stroke="`...), col)
	}
	c.flush(append(b, "\"/>\n"...))
}

func appendSVGPath(dst []byte, p Path) []byte {
	for _, op := range p {
		switch op.op {
		case 'm':
			dst = appendXY(append(dst, 'M'), op.p0.X, op.p0.Y)
		case 'l':
			dst = appendXY(append(dst, 'L'), op.p0.X, op.p0.Y)
		case 'c':
			dst = appendXY(append(appendXY(append(appendXY(append(dst, 'C'), op.p0.X, op.p0.Y), ' '), op.p1.X, op.p1.Y), ' '), op.p2.X, op.p2.Y)
		case 'h':
			dst = append(dst, 'Z')
		}
	}
	return dst
}
