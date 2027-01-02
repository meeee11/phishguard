package report

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"phishguard/internal/util"
)

func pick[T any](cond bool, a, b T) T { return util.Pick(cond, a, b) }

type Color struct{ R, G, B uint8 }

var White = Color{0xff, 0xff, 0xff}

func Hex(s string) Color {
	s = strings.TrimPrefix(s, "#")
	v, err := strconv.ParseUint(s, 16, 32)
	if len(s) != 6 || err != nil {
		panic("report: bad colour: " + s)
	}
	return Color{uint8(v >> 16), uint8(v >> 8), uint8(v)}
}

func (c Color) Mix(o Color, t float64) Color {
	t = math.Max(0, math.Min(1, t))
	l := func(a, b uint8) uint8 { return uint8(math.Round(float64(a) + (float64(b)-float64(a))*t)) }
	return Color{l(c.R, o.R), l(c.G, o.G), l(c.B, o.B)}
}

func (c Color) Tint(t float64) Color { return c.Mix(White, t) }

type Palette struct {
	HeroBg, HeroAlt, HeroAccent, Ink, InkSoft, InkMuted Color
	Accent, AccentDeep, AccentSoft                      Color
	Danger, Success, Warning, Risk                      Color
	Surface, SurfaceAlt, Border, BorderSoft             Color
	Series                                              []Color
}

var Light = Palette{
	HeroBg: Hex("#0f172a"), HeroAlt: Hex("#1e293b"), HeroAccent: Hex("#38bdf8"),
	Ink: Hex("#0f172a"), InkSoft: Hex("#334155"), InkMuted: Hex("#64748b"),
	Accent: Hex("#2563eb"), AccentDeep: Hex("#1d4ed8"), AccentSoft: Hex("#eff6ff"),
	Danger: Hex("#dc2626"), Success: Hex("#059669"), Warning: Hex("#d97706"), Risk: Hex("#7c3aed"),
	Surface: Hex("#f8fafc"), SurfaceAlt: Hex("#f1f5f9"), Border: Hex("#cbd5e1"), BorderSoft: Hex("#e2e8f0"),
	Series: []Color{Hex("#2563eb"), Hex("#0ea5e9"), Hex("#d97706"), Hex("#dc2626"), Hex("#0d9488"), Hex("#0284c7"), Hex("#7c3aed"), Hex("#db2777")},
}

type Tone uint8

const (
	ToneNeutral Tone = iota
	ToneAccent
	ToneSuccess
	ToneWarning
	ToneDanger
	ToneRisk
)

func (pal Palette) heroBg() Color  { return pick(pal.HeroBg == (Color{}), Light.HeroBg, pal.HeroBg) }
func (pal Palette) heroAlt() Color { return pick(pal.HeroAlt == (Color{}), Light.HeroAlt, pal.HeroAlt) }
func (pal Palette) heroAccent() Color {
	return pick(pal.HeroAccent == (Color{}), Light.HeroAccent, pal.HeroAccent)
}

func (pal Palette) tone(t Tone) Color {
	cols := [6]Color{pal.Ink, pal.Accent, pal.Success, pal.Warning, pal.Danger, pal.Risk}
	if int(t) < len(cols) {
		return cols[t]
	}
	return pal.Ink
}

func (pal Palette) Tint(t Tone, white float64) Color { return pal.findingColor(t).Tint(white) }
func (pal Palette) barColor(t Tone) Color            { return pick(t == ToneNeutral, pal.heroAlt(), pal.tone(t)) }
func (pal Palette) timelineColor(t Tone) Color {
	return pick(t == ToneNeutral, pal.InkMuted, pal.tone(t))
}
func (pal Palette) findingColor(t Tone) Color { return pick(t == ToneNeutral, pal.Accent, pal.tone(t)) }
func (pal Palette) metricColors(t Tone) (Color, Color) {
	return pal.barColor(t), pick(t >= ToneSuccess, pal.tone(t), pal.Ink)
}

const (
	sizeCoverTitle, sizeCoverSub, sizeTitle, sizeSubhead = 24.0, 11.5, 15.0, 10.0
	sizeBody, sizeSmall, sizeCaption                     = 9.5, 8.5, 7.5
	sizeMetricXL, sizeMetricM                            = 26.0, 13.5
	leadingBody, leadingSmall, leadingCaption            = 15.0, 13.2, 11.2
	space1, space2, space3, space4                       = 3.5, 7.0, 11.0, 16.0
	pageWidth, pageHeight                                = 595.276, 841.890
	marginX, marginTop, marginBottom, footerHeight       = 48.0, 58.0, 50.0, 30.0
	contentWidth                                         = pageWidth - 2*marginX
	radiusCard, radiusChip, hairline                     = 6.0, 3.5, 0.65
)

func orDefault(s, fallback string) string { return pick(strings.TrimSpace(s) == "", fallback, s) }

func nonEmptyJoin(sep string, parts ...string) string {
	var out []string
	for _, s := range parts {
		if s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, sep)
}

func metricCols(n int) int {
	for _, c := range [3]int{5, 4, 3} {
		if n%c == 0 {
			return c
		}
	}
	return pick(n > 0 && n < 4, n, 4)
}

func capSlice[T any](s []T, maxRows int) ([]T, bool) {
	if maxRows > 0 && len(s) > maxRows {
		return s[:maxRows], true
	}
	return s, false
}

func barMaxTotal(rows []Bar) float64 {
	m := 1.0
	for _, r := range rows {
		m = math.Max(m, pick(r.Total > 0, r.Total, r.Value))
	}
	return m
}

func barFrac(row Bar, maxTotal float64) float64 {
	total := pick(row.Total > 0, row.Total, maxTotal)
	if total <= 0 || row.Value <= 0 {
		return 0
	}
	return math.Min(1, row.Value/total)
}

func colFractions(cols []Col) (fracs []float64, fixedSum float64) {
	auto := 0
	for _, c := range cols {
		if c.Width <= 0 {
			auto++
		} else {
			fixedSum += c.Width
		}
	}
	share := 0.0
	if auto > 0 && fixedSum < 1 {
		share = (1 - fixedSum) / float64(auto)
	}
	fracs = make([]float64, len(cols))
	for i, c := range cols {
		fracs[i] = pick(c.Width > 0, c.Width, share)
	}
	return
}

func niceStep(v float64) float64 {
	if v <= 0 {
		return 1
	}
	exp := math.Pow(10, math.Floor(math.Log10(v)))
	for _, m := range [5]float64{1, 2, 2.5, 5, 10} {
		if v <= m*exp {
			return m * exp
		}
	}
	return 10 * exp
}

func trimFloat(v float64) string { return fmt.Sprintf(pick(v == math.Trunc(v), "%.0f", "%.1f"), v) }

type chartPeak struct {
	x, y float64
	text string
	col  Color
}
type chartGeom struct {
	step, maxV        float64
	gridLines, stride int
	xAt               func(int) float64
	pts               [][]Point
	peaks             []chartPeak
}

func buildChartGeom(blk Block, left, baseY, plotW, plotH float64, yUp bool, maxPeakPts int, peakOff, peakFlip, colDX, colDY, xMinGap float64) chartGeom {
	maxV := 1.0
	for _, s := range blk.Series {
		for _, v := range s.Values {
			maxV = math.Max(maxV, v)
		}
	}
	step := niceStep(maxV / 4)
	gridLines := min(max(int(math.Ceil(maxV/step)), 2), 8)
	maxV = step * float64(gridLines)
	n, xStep := len(blk.XLabels), pick(len(blk.XLabels) > 1, plotW/float64(max(len(blk.XLabels)-1, 1)), 1.0)
	xAt := func(i int) float64 { return pick(n <= 1, left+plotW/2, left+float64(i)*xStep) }
	yDir := pick(yUp, 1.0, -1.0)
	g := chartGeom{step: step, maxV: maxV, gridLines: gridLines, stride: 1, xAt: xAt, pts: make([][]Point, len(blk.Series))}
	for i := 1; i < n && xStep*float64(i) <= xMinGap; i++ {
		g.stride = i + 1
	}
	for si, s := range blk.Series {
		pts := make([]Point, len(s.Values))
		peakIdx, peakVal := -1, 0.0
		for i, v := range s.Values {
			pts[i] = Point{xAt(i), baseY + yDir*plotH*(v/maxV)}
			if v > peakVal {
				peakVal, peakIdx = v, i
			}
		}
		g.pts[si] = pts
		if len(pts) <= maxPeakPts && peakIdx >= 0 && peakVal > 0 {
			pt, ly := pts[peakIdx], pts[peakIdx].Y+peakOff
			if (yUp && ly > baseY+plotH-4) || (!yUp && ly < baseY-plotH+6) {
				ly = pt.Y + peakFlip
			}
			if !slices.ContainsFunc(g.peaks, func(p chartPeak) bool { return math.Abs(p.x-pt.X) < colDX && math.Abs(p.y-ly) < colDY }) {
				g.peaks = append(g.peaks, chartPeak{pt.X, ly, trimFloat(peakVal), s.Color})
			}
		}
	}
	return g
}

func sortedTimeline(pts []TimelinePoint) []TimelinePoint {
	out := append([]TimelinePoint(nil), pts...)
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

func reportNoTag(spec CoverSpec) string {
	return pick(spec.ReportNo == "", "", pick(spec.ReportNoLabel != "", spec.ReportNoLabel+" "+spec.ReportNo, spec.ReportNo))
}

func coverMetaWithNo(spec CoverSpec) [][2]string {
	meta := append([][2]string(nil), spec.Meta...)
	if spec.ReportNo != "" && spec.ReportNoLabel != "" {
		meta = append(meta, [2]string{spec.ReportNoLabel, spec.ReportNo})
	}
	return meta
}

var (
	htmlEscTab = [128]string{'&': "&amp;", '<': "&lt;", '>': "&gt;", '"': "&#34;", '\'': "&#39;"}
	xmlEscTab  = [128]string{'&': "&amp;", '<': "&lt;", '>': "&gt;", '"': "&#34;", '\'': "&#39;", '\t': "&#x9;", '\n': "&#xA;", '\r': "&#xD;"}
)

func writeEscaped(b *bytes.Buffer, s string, tab *[128]string, xmlFilter bool) {
	last := 0
	for i := 0; i < len(s); {
		if c := s[i]; c < 0x80 {
			if esc := tab[c]; esc != "" || (xmlFilter && c < 0x20) {
				b.WriteString(s[last:i])
				b.WriteString(esc)
				last = i + 1
			}
			i++
			continue
		}
		if !xmlFilter {
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if (r >= 0x20 && r <= 0xD7FF) || (r >= 0xE000 && r <= 0xFFFD) || (r >= 0x10000 && r <= 0x10FFFF) {
			i += sz
			continue
		}
		b.WriteString(s[last:i])
		if r == utf8.RuneError && sz == 1 {
			b.WriteString("\uFFFD")
		}
		i += sz
		last = i
	}
	b.WriteString(s[last:])
}
