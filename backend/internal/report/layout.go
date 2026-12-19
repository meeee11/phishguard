// Package report lays out typed document blocks and renders them as PDF, SVG, HTML, or DOCX.
package report

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

type Align uint8

const (
	_ Align = iota
	AlignRight
	AlignCenter
)

type Col struct {
	Title string
	Width float64
	Align Align
}
type MetricItem struct {
	Label, Value, Unit, Hint, Delta string
	Tone                            Tone
}
type Bar struct {
	Label, Display, Hint string
	Value, Total         float64
	Tone                 Tone
	Mark                 bool
}
type Series struct {
	Name   string
	Color  Color
	Values []float64
	Dashed bool
}
type TimelinePoint struct {
	At           time.Time
	Label, Value string
	Tone         Tone
}
type Finding struct {
	Title, Body string
	Tone        Tone
}

type BlockKind uint8

const (
	KindHeading BlockKind = iota
	KindPara
	KindNote
	KindMetrics
	KindBars
	KindTable
	KindChart
	KindTimeline
	KindCallout
	KindFindings
	KindKeyValues
	KindPageBreak
)

type Block struct {
	Kind               BlockKind
	Chapter, Text, Sub string
	Tone               Tone
	Items              []MetricItem
	Bars               []Bar
	Cols               []Col
	Rows               [][]string
	Series             []Series
	XLabels, Notes     []string
	Points             []TimelinePoint
	Findings           []Finding
	Pairs              [][2]string
	MaxRows            int
	startIndex         int
}

func Heading(eyebrow, title string) Block     { return Block{Kind: KindHeading, Text: title, Sub: eyebrow} }
func Para(text string) Block                  { return Block{Kind: KindPara, Text: text} }
func Note(lines ...string) Block              { return Block{Kind: KindNote, Notes: lines} }
func Metrics(items ...MetricItem) Block       { return Block{Kind: KindMetrics, Items: items} }
func Bars(items ...Bar) Block                 { return Block{Kind: KindBars, Bars: items} }
func Table(cols []Col, rows [][]string) Block { return Block{Kind: KindTable, Cols: cols, Rows: rows} }
func Chart(s []Series, xl []string, n ...string) Block {
	return Block{Kind: KindChart, Series: s, XLabels: xl, Notes: n}
}
func Timeline(pts []TimelinePoint, n ...string) Block {
	return Block{Kind: KindTimeline, Points: pts, Notes: n}
}
func Callout(tone Tone, title, body string) Block {
	return Block{Kind: KindCallout, Tone: tone, Text: title, Sub: body}
}
func Findings(items ...Finding) Block    { return Block{Kind: KindFindings, Findings: items} }
func KeyValues(pairs ...[2]string) Block { return Block{Kind: KindKeyValues, Pairs: pairs} }
func PageBreak() Block                   { return Block{Kind: KindPageBreak} }

type Chrome struct {
	Title, Right, FooterL, FooterR, CoverTag string
	SkipHead                                 bool
}
type PageSink interface {
	NewPage(w, h float64) Canvas
	Finish(info PDFInfo) []byte
}
type CoverSpec struct {
	Brand, Title, Subtitle, Org, Window, Headline, Verdict string
	Tone                                                   Tone
	KPIs                                                   []MetricItem
	FunnelTitle                                            string
	Funnel                                                 []Bar
	Facts, Meta                                            [][2]string
	ReportNoLabel, ReportNo                                string
}

type Builder struct {
	sink              PageSink
	fonts             *Fonts
	pal               Palette
	chrome            Chrome
	painter, measurer *Painter
	canvas            Canvas
	cursorY           float64
	page              int
	Trace             func(msg string)
}

func NewBuilder(sink PageSink, fonts *Fonts, pal Palette, chrome Chrome) (*Builder, error) {
	if fonts == nil || fonts.Regular == nil {
		return nil, fmt.Errorf("report: no font available")
	}
	if fAware, ok := sink.(interface{ attachFonts(*Fonts) }); ok {
		fAware.attachFonts(fonts)
	}
	b := &Builder{sink: sink, fonts: fonts, pal: pal, chrome: chrome, measurer: NewPainter(nullCanvas{}, fonts)}
	b.startPage()
	return b, nil
}

func (b *Builder) startPage() {
	b.page++
	b.canvas = b.sink.NewPage(pageWidth, pageHeight)
	if b.painter == nil {
		b.painter = NewPainter(b.canvas, b.fonts)
	} else {
		b.painter.SetCanvas(b.canvas)
	}
	if b.page > 1 {
		b.drawChrome()
	}
	b.cursorY = pageHeight - marginTop
}

func (b *Builder) drawChrome() {
	p, pal := b.painter, b.pal
	fillRect(b.canvas, box(0, pageHeight-2.5, pageWidth*0.32, pageHeight), pal.Accent)
	fillRect(b.canvas, box(pageWidth*0.32, pageHeight-2.5, pageWidth, pageHeight), pal.heroBg())
	y, fy := pageHeight-marginTop+18, marginBottom-10.0
	if b.chrome.Title != "" {
		fillRect(b.canvas, box(marginX, y-1, marginX+2.5, y+sizeCaption*0.85), pal.Accent)
		p.Text(b.chrome.Title, marginX+7, y, sizeCaption, true, pal.InkSoft)
	}
	p.TextRight(b.chrome.Right, pageWidth-marginX, y, sizeCaption, false, pal.InkMuted)
	hLine(b.canvas, marginX, pageWidth-marginX, pageHeight-marginTop+9, pal.BorderSoft, hairline)
	hLine(b.canvas, marginX, pageWidth-marginX, fy+13, pal.BorderSoft, hairline)
	p.Text(b.chrome.FooterL, marginX, fy, sizeCaption, false, pal.InkMuted)
	if format := b.chrome.FooterR; format != "" {
		if !strings.Contains(format, "%") {
			format += " %d"
		}
		p.TextRight(fmt.Sprintf(format, b.page), pageWidth-marginX, fy, sizeCaption, true, pal.InkSoft)
	}
}

func (b *Builder) bottom() float64 { return marginBottom + footerHeight*0.4 }
func (b *Builder) atTop() bool     { return b.cursorY >= pageHeight-marginTop-space1 }

func (b *Builder) Add(blocks ...Block) {
	for _, blk := range blocks {
		if blk.Kind == KindPageBreak {
			if !b.atTop() {
				b.startPage()
			}
			continue
		}
		for {
			avail := b.cursorY - b.bottom()
			if avail < 4 {
				b.startPage()
				continue
			}
			const vTop = 1e6
			endY, _ := renderBlock(b.measurer, b.pal, blk, marginX, contentWidth, vTop, math.Inf(1))
			if vTop-endY <= avail || (!splittable(blk) && b.atTop()) {
				b.cursorY, _ = renderBlock(b.painter, b.pal, blk, marginX, contentWidth, b.cursorY, math.Inf(1))
				break
			}
			if !splittable(blk) {
				b.startPage()
				continue
			}
			endY, rest := renderBlock(b.painter, b.pal, blk, marginX, contentWidth, b.cursorY, avail)
			if rest == nil {
				b.cursorY = endY
				break
			}
			if endY == b.cursorY {
				if !b.atTop() {
					b.startPage()
					continue
				}
				b.cursorY, _ = renderBlock(b.painter, b.pal, blk, marginX, contentWidth, b.cursorY, math.Inf(1))
				break
			}
			b.cursorY = endY
			b.startPage()
			blk = *rest
		}
	}
}

func (b *Builder) Finish(info PDFInfo) []byte { return b.sink.Finish(info) }
func (b *Builder) MissingGlyphs() string      { return b.painter.MissingRunes() }
func (b *Builder) PageCount() int             { return b.page }
func (b *Builder) Cover(spec CoverSpec)       { b.drawCover(spec); b.startPage() }

func Percent(part, total float64) string {
	if total <= 0 {
		return "—"
	}
	v := part / total * 100
	return fmt.Sprintf(pick(math.Abs(v-math.Round(v)) < 0.05, "%.0f%%", "%.1f%%"), v)
}

func Thousands(v int) string {
	s, pfx := strconv.Itoa(v), ""
	if strings.HasPrefix(s, "-") {
		pfx, s = "-", s[1:]
	}
	if len(s) <= 3 {
		return pfx + s
	}
	rem := (len(s)-1)%3 + 1
	var out strings.Builder
	out.WriteString(pfx + s[:rem])
	for i := rem; i < len(s); i += 3 {
		out.WriteByte(',')
		out.WriteString(s[i : i+3])
	}
	return out.String()
}
