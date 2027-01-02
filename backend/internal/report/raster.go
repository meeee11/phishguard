package report

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"

	"golang.org/x/image/vector"
)

type pngBufPool struct{ sync.Pool }

func (p *pngBufPool) Get() *png.EncoderBuffer {
	v, _ := p.Pool.Get().(*png.EncoderBuffer)
	return v
}
func (p *pngBufPool) Put(b *png.EncoderBuffer) {
	if b != nil {
		p.Pool.Put(b)
	}
}

var (
	sharedPNGBufPool pngBufPool
	rasterCanvasPool = sync.Pool{New: func() any { return &rasterCanvas{} }}
)

type rasterCanvas struct {
	img             *image.RGBA
	pixBuf          []byte
	wPt, hPt, scale float64
	ras             vector.Rasterizer
	glyphBuf        Path
}

func acquireRasterCanvas(wPt, hPt, scale float64) *rasterCanvas {
	pw, ph := max(int(math.Ceil(wPt*scale)), 1), max(int(math.Ceil(hPt*scale)), 1)
	rc := rasterCanvasPool.Get().(*rasterCanvas)
	need := pw * ph * 4
	if cap(rc.pixBuf) < need {
		rc.pixBuf = make([]byte, need)
	} else {
		rc.pixBuf = rc.pixBuf[:need]
	}
	for i := 0; i < min(64, need); i++ {
		rc.pixBuf[i] = 255
	}
	for filled := min(64, need); filled < need; filled *= 2 {
		copy(rc.pixBuf[filled:], rc.pixBuf[:filled])
	}
	if rc.img == nil {
		rc.img = &image.RGBA{}
	}
	rc.img.Pix, rc.img.Stride, rc.img.Rect = rc.pixBuf, pw*4, image.Rect(0, 0, pw, ph)
	rc.wPt, rc.hPt, rc.scale = wPt, hPt, scale
	return rc
}

func (rc *rasterCanvas) tx(x float64) float32 { return float32(x * rc.scale) }
func (rc *rasterCanvas) ty(y float64) float32 { return float32((rc.hPt - y) * rc.scale) }

type pixBounds struct{ minX, minY, maxX, maxY float32 }

func emptyPixBounds() pixBounds {
	return pixBounds{float32(math.Inf(1)), float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.Inf(-1))}
}
func (b *pixBounds) add(x, y float32) {
	b.minX, b.minY, b.maxX, b.maxY = min(b.minX, x), min(b.minY, y), max(b.maxX, x), max(b.maxY, y)
}

func (rc *rasterCanvas) beginClip(pb pixBounds, pad int) (image.Rectangle, float32, float32, bool) {
	b := rc.img.Bounds()
	x0, y0 := max(int(math.Floor(float64(pb.minX)))-pad, b.Min.X), max(int(math.Floor(float64(pb.minY)))-pad, b.Min.Y)
	x1, y1 := min(int(math.Ceil(float64(pb.maxX)))+pad, b.Max.X), min(int(math.Ceil(float64(pb.maxY)))+pad, b.Max.Y)
	if x0 >= x1 || y0 >= y1 {
		return image.Rectangle{}, 0, 0, false
	}
	rect := image.Rect(x0, y0, x1, y1)
	rc.ras.Reset(rect.Dx(), rect.Dy())
	return rect, float32(rect.Min.X), float32(rect.Min.Y), true
}

func (rc *rasterCanvas) drawUniform(rect image.Rectangle, col Color) {
	rc.ras.Draw(rc.img, rect, image.NewUniform(color.RGBA{col.R, col.G, col.B, 255}), image.Point{})
}

func (rc *rasterCanvas) Fill(p Path, col Color) {
	if p.Empty() {
		return
	}
	pb := emptyPixBounds()
	for _, op := range p {
		if op.op == 'm' || op.op == 'l' || op.op == 'c' {
			pb.add(rc.tx(op.p0.X), rc.ty(op.p0.Y))
		}
		if op.op == 'c' {
			pb.add(rc.tx(op.p1.X), rc.ty(op.p1.Y))
			pb.add(rc.tx(op.p2.X), rc.ty(op.p2.Y))
		}
	}
	rect, ox, oy, ok := rc.beginClip(pb, 2)
	if !ok {
		return
	}
	for _, op := range p {
		switch op.op {
		case 'm':
			rc.ras.MoveTo(rc.tx(op.p0.X)-ox, rc.ty(op.p0.Y)-oy)
		case 'l':
			rc.ras.LineTo(rc.tx(op.p0.X)-ox, rc.ty(op.p0.Y)-oy)
		case 'c':
			rc.ras.CubeTo(rc.tx(op.p0.X)-ox, rc.ty(op.p0.Y)-oy, rc.tx(op.p1.X)-ox, rc.ty(op.p1.Y)-oy, rc.tx(op.p2.X)-ox, rc.ty(op.p2.Y)-oy)
		case 'h':
			rc.ras.ClosePath()
		}
	}
	rc.drawUniform(rect, col)
}

func (rc *rasterCanvas) Stroke(p Path, col Color, width float64) {
	if p.Empty() || width <= 0 {
		return
	}
	subpaths := flattenPath(p)
	if len(subpaths) == 0 {
		return
	}
	half, pb := max(float32(width*rc.scale*0.5), 0.45), emptyPixBounds()
	for _, sp := range subpaths {
		for _, pt := range sp {
			pb.add(rc.tx(pt.X), rc.ty(pt.Y))
		}
	}
	rect, ox, oy, ok := rc.beginClip(pb, int(math.Ceil(float64(half)))+2)
	if !ok {
		return
	}
	for _, sp := range subpaths {
		for i := 0; i < len(sp)-1; i++ {
			x0, y0, x1, y1 := rc.tx(sp[i].X)-ox, rc.ty(sp[i].Y)-oy, rc.tx(sp[i+1].X)-ox, rc.ty(sp[i+1].Y)-oy
			dx, dy := x1-x0, y1-y0
			segLen := float32(math.Hypot(float64(dx), float64(dy)))
			if segLen < 1e-4 {
				continue
			}
			nx, ny := -dy/segLen*half, dx/segLen*half
			rc.ras.MoveTo(x0+nx, y0+ny)
			rc.ras.LineTo(x1+nx, y1+ny)
			rc.ras.LineTo(x1-nx, y1-ny)
			rc.ras.LineTo(x0-nx, y0-ny)
			rc.ras.ClosePath()
		}
	}
	rc.drawUniform(rect, col)
}

func (rc *rasterCanvas) DrawGlyph(key GlyphKey, outline Path, x, y, size float64, col Color) {
	if outline.Empty() || size <= 0 {
		return
	}
	if cap(rc.glyphBuf) < len(outline) {
		rc.glyphBuf = make(Path, len(outline))
	}
	tr := rc.glyphBuf[:len(outline)]
	for i, op := range outline {
		out := pathOp{op: op.op, p0: Point{x + op.p0.X*size, y + op.p0.Y*size}}
		if op.op == 'c' {
			out.p1, out.p2 = Point{x + op.p1.X*size, y + op.p1.Y*size}, Point{x + op.p2.X*size, y + op.p2.Y*size}
		}
		tr[i] = out
	}
	rc.Fill(tr, col)
	if key.Weight == WeightSyntheticBold {
		rc.Stroke(tr, col, size*syntheticBoldEm)
	}
}

func flattenPath(p Path) [][]Point {
	var out [][]Point
	var cur []Point
	var start, pos Point
	for _, op := range p {
		switch op.op {
		case 'm':
			if len(cur) > 1 {
				out = append(out, cur)
			}
			cur, start, pos = []Point{op.p0}, op.p0, op.p0
		case 'l':
			cur, pos = append(cur, op.p0), op.p0
		case 'c':
			for s := 1; s <= 16; s++ {
				t, u := float64(s)/16, 1-float64(s)/16
				cur = append(cur, Point{
					u*u*u*pos.X + 3*u*u*t*op.p0.X + 3*u*t*t*op.p1.X + t*t*t*op.p2.X,
					u*u*u*pos.Y + 3*u*u*t*op.p0.Y + 3*u*t*t*op.p1.Y + t*t*t*op.p2.Y,
				})
			}
			pos = op.p2
		case 'h':
			if len(cur) > 0 && pos != start {
				cur, pos = append(cur, start), start
			}
			if len(cur) > 1 {
				out = append(out, cur)
			}
			cur = nil
		}
	}
	if len(cur) > 1 {
		out = append(out, cur)
	}
	return out
}

func renderChartPNG(fonts *Fonts, pal Palette, b Block) ([]byte, int, int, error) {
	if fonts == nil || fonts.Regular == nil || len(b.Series) == 0 {
		return nil, 0, 0, nil
	}
	chartOnly := b
	chartOnly.Notes = nil
	const vTop, pad, scale = 10000.0, 2.0, 2.5
	painter := NewPainter(nullCanvas{}, fonts)
	endY := drawChart(painter, pal, chartOnly, 0, contentWidth, vTop)
	cardH := max((vTop-endY)-space2*2+6, 80.0)
	rc := acquireRasterCanvas(contentWidth+pad*2, cardH+pad*2, scale)
	defer func() {
		if cap(rc.pixBuf) <= 16*1024*1024 {
			rasterCanvasPool.Put(rc)
		}
	}()
	painter.SetCanvas(rc)
	drawChart(painter, pal, chartOnly, pad, contentWidth, cardH+pad+space1)
	var buf bytes.Buffer
	buf.Grow(64 * 1024)
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed, BufferPool: &sharedPNGBufPool}).Encode(&buf, rc.img); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), rc.img.Bounds().Dx(), rc.img.Bounds().Dy(), nil
}
