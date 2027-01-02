package report

import (
	"math"
	"strconv"
)

type Point struct{ X, Y float64 }
type Rect struct{ Min, Max Point }

func NewRect(x, top, w, h float64) Rect { return Rect{Point{x, top - h}, Point{x + w, top}} }
func box(x0, y0, x1, y1 float64) Rect   { return Rect{Point{x0, y0}, Point{x1, y1}} }
func (r Rect) Width() float64           { return r.Max.X - r.Min.X }
func (r Rect) Height() float64          { return r.Max.Y - r.Min.Y }

type pathOp struct {
	op         byte
	p0, p1, p2 Point
}

type Path []pathOp

func (p *Path) MoveTo(x, y float64) { *p = append(*p, pathOp{op: 'm', p0: Point{x, y}}) }
func (p *Path) LineTo(x, y float64) { *p = append(*p, pathOp{op: 'l', p0: Point{x, y}}) }
func (p *Path) CurveTo(x1, y1, x2, y2, x, y float64) {
	*p = append(*p, pathOp{'c', Point{x1, y1}, Point{x2, y2}, Point{x, y}})
}
func (p *Path) Close()     { *p = append(*p, pathOp{op: 'h'}) }
func (p Path) Empty() bool { return len(p) == 0 }

func (p Path) Bounds() (minX, minY, maxX, maxY float64) {
	minX, minY, maxX, maxY = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	inc := func(pt Point) {
		minX, minY, maxX, maxY = math.Min(minX, pt.X), math.Min(minY, pt.Y), math.Max(maxX, pt.X), math.Max(maxY, pt.Y)
	}
	for _, op := range p {
		if op.op == 'h' {
			continue
		}
		inc(op.p0)
		if op.op == 'c' {
			inc(op.p1)
			inc(op.p2)
		}
	}
	if math.IsInf(minX, 1) {
		return 0, 0, 0, 0
	}
	return
}

type Canvas interface {
	Fill(p Path, c Color)
	Stroke(p Path, c Color, width float64)
	DrawGlyph(key GlyphKey, outline Path, x, y, size float64, c Color)
}

func fillRect(c Canvas, r Rect, col Color) { c.Fill(rectPath(r), col) }
func fillRoundRect(c Canvas, r Rect, rad float64, col Color) {
	c.Fill(roundedRectPath(r, rad, false), col)
}
func strokeRoundRect(c Canvas, r Rect, rad float64, col Color, w float64) {
	c.Stroke(roundedRectPath(r, rad, false), col, w)
}
func hLine(c Canvas, x0, x1, y float64, col Color, w float64) {
	if x1 > x0 {
		c.Stroke(Path{{op: 'm', p0: Point{x0, y}}, {op: 'l', p0: Point{x1, y}}}, col, w)
	}
}
func vLine(c Canvas, x, y0, y1 float64, col Color, w float64) {
	if y1 > y0 {
		c.Stroke(Path{{op: 'm', p0: Point{x, y0}}, {op: 'l', p0: Point{x, y1}}}, col, w)
	}
}
func fillDot(c Canvas, cx, cy, r float64, col Color) { c.Fill(dotPath(cx, cy, r), col) }
func drawCard(c Canvas, r Rect, fill, border Color) {
	fillRoundRect(c, r, radiusCard, fill)
	strokeRoundRect(c, r, radiusCard, border, hairline)
}
func drawAccentCard(c Canvas, r Rect, fill, border, stripe Color, stripeW float64) {
	drawCard(c, r, fill, border)
	fillRect(c, box(r.Min.X, r.Min.Y+radiusCard, r.Min.X+stripeW, r.Max.Y-radiusCard), stripe)
}

const bezierCircle = 0.5522847498307933

func rectPath(r Rect) Path {
	return Path{
		{op: 'm', p0: Point{r.Min.X, r.Min.Y}}, {op: 'l', p0: Point{r.Max.X, r.Min.Y}},
		{op: 'l', p0: Point{r.Max.X, r.Max.Y}}, {op: 'l', p0: Point{r.Min.X, r.Max.Y}}, {op: 'h'},
	}
}

func roundedRectPath(r Rect, rad float64, topOnly bool) Path {
	maxR := pick(topOnly, math.Min(r.Width()/2, r.Height()), math.Min(r.Width(), r.Height())/2)
	if rad = math.Min(rad, maxR); rad <= 0 {
		return rectPath(r)
	}
	c, x0, y0, x1, y1 := rad*bezierCircle, r.Min.X, r.Min.Y, r.Max.X, r.Max.Y
	var p Path
	if topOnly {
		p.MoveTo(x0, y0)
		p.LineTo(x1, y0)
	} else {
		p.MoveTo(x0+rad, y0)
		p.LineTo(x1-rad, y0)
		p.CurveTo(x1-rad+c, y0, x1, y0+rad-c, x1, y0+rad)
	}
	p.LineTo(x1, y1-rad)
	p.CurveTo(x1, y1-rad+c, x1-rad+c, y1, x1-rad, y1)
	p.LineTo(x0+rad, y1)
	p.CurveTo(x0+rad-c, y1, x0, y1-rad+c, x0, y1-rad)
	if topOnly {
		p.LineTo(x0, y0)
	} else {
		p.LineTo(x0, y0+rad)
		p.CurveTo(x0, y0+rad-c, x0+rad-c, y0, x0+rad, y0)
	}
	p.Close()
	return p
}

func dashedHLine(x0, x1, y, dash, gap float64) Path {
	var p Path
	for x := x0; x < x1; x += dash + gap {
		p.MoveTo(x, y)
		p.LineTo(math.Min(x+dash, x1), y)
	}
	return p
}

func monotonePath(pts []Point, closeArea bool, baseY float64) Path {
	n := len(pts)
	if n == 0 {
		return nil
	}
	var p Path
	if closeArea {
		p.MoveTo(pts[0].X, baseY)
		p.LineTo(pts[0].X, pts[0].Y)
	} else {
		p.MoveTo(pts[0].X, pts[0].Y)
	}
	if n <= 2 {
		for _, pt := range pts[1:] {
			p.LineTo(pt.X, pt.Y)
		}
	} else {
		d, m := make([]float64, n-1), make([]float64, n)
		for i := 0; i < n-1; i++ {
			if dx := pts[i+1].X - pts[i].X; dx != 0 {
				d[i] = (pts[i+1].Y - pts[i].Y) / dx
			}
		}
		m[0], m[n-1] = d[0], d[n-2]
		for i := 1; i < n-1; i++ {
			if d[i-1]*d[i] > 0 {
				m[i] = (d[i-1] + d[i]) / 2
			}
		}
		for i := 0; i < n-1; i++ {
			if d[i] == 0 {
				m[i], m[i+1] = 0, 0
			} else if a, b := m[i]/d[i], m[i+1]/d[i]; math.Hypot(a, b) > 3 {
				t := 3 / math.Hypot(a, b)
				m[i], m[i+1] = t*a*d[i], t*b*d[i]
			}
			dx := (pts[i+1].X - pts[i].X) / 3
			p.CurveTo(pts[i].X+dx, pts[i].Y+m[i]*dx, pts[i+1].X-dx, pts[i+1].Y-m[i+1]*dx, pts[i+1].X, pts[i+1].Y)
		}
	}
	if closeArea {
		p.LineTo(pts[n-1].X, baseY)
		p.Close()
	}
	return p
}

func dotPath(cx, cy, r float64) Path {
	c := r * bezierCircle
	return Path{
		{op: 'm', p0: Point{cx + r, cy}},
		{'c', Point{cx + r, cy + c}, Point{cx + c, cy + r}, Point{cx, cy + r}},
		{'c', Point{cx - c, cy + r}, Point{cx - r, cy + c}, Point{cx - r, cy}},
		{'c', Point{cx - r, cy - c}, Point{cx - c, cy - r}, Point{cx, cy - r}},
		{'c', Point{cx + c, cy - r}, Point{cx + r, cy - c}, Point{cx + r, cy}},
		{op: 'h'},
	}
}

func f(v float64) string { var buf [32]byte; return string(appendFloat(buf[:0], v)) }

func appendFloat(dst []byte, v float64) []byte {
	if math.IsNaN(v) || math.IsInf(v, 0) || v == 0 {
		return append(dst, '0')
	}
	if v > -1e12 && v < 1e12 {
		scaled := int64(math.Round(v * 1000))
		if scaled == 0 {
			return append(dst, '0')
		}
		if scaled < 0 {
			dst, scaled = append(dst, '-'), -scaled
		}
		dst = strconv.AppendInt(dst, scaled/1000, 10)
		if frac := scaled % 1000; frac != 0 {
			d0, d1, d2 := byte('0'+frac/100), byte('0'+(frac/10)%10), byte('0'+frac%10)
			if d2 != '0' {
				return append(dst, '.', d0, d1, d2)
			}
			if d1 != '0' {
				return append(dst, '.', d0, d1)
			}
			return append(dst, '.', d0)
		}
		return dst
	}
	start := len(dst)
	dst = strconv.AppendFloat(dst, v, 'f', 3, 64)
	end := len(dst)
	for end > start && dst[end-1] == '0' {
		end--
	}
	if end > start && dst[end-1] == '.' {
		end--
	}
	return dst[:end]
}

func appendXY(dst []byte, x, y float64) []byte {
	return appendFloat(append(appendFloat(dst, x), ' '), y)
}

var f3Table = func() [256]string {
	var t [256]string
	for i := range t {
		t[i] = strconv.FormatFloat(float64(i)/255, 'f', 4, 64)
	}
	return t
}()

func appendRGB(dst []byte, col Color) []byte {
	return append(append(append(append(append(dst, f3Table[col.R]...), ' '), f3Table[col.G]...), ' '), f3Table[col.B]...)
}

const (
	hexDigits      = "0123456789abcdef"
	upperHexDigits = "0123456789ABCDEF"
)

func appendHexColor(dst []byte, c Color) []byte {
	return append(dst, '#', hexDigits[c.R>>4], hexDigits[c.R&0x0f], hexDigits[c.G>>4], hexDigits[c.G&0x0f], hexDigits[c.B>>4], hexDigits[c.B&0x0f])
}

func hexColor(c Color) string { var b [7]byte; return string(appendHexColor(b[:0], c)) }
func hex6(c Color) string {
	b := [6]byte{upperHexDigits[c.R>>4], upperHexDigits[c.R&0x0f], upperHexDigits[c.G>>4], upperHexDigits[c.G&0x0f], upperHexDigits[c.B>>4], upperHexDigits[c.B&0x0f]}
	return string(b[:])
}
