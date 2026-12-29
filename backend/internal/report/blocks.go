package report

import (
	"fmt"
	"math"

	"phishguard/internal/util"
)

type nullCanvas struct{}

func (nullCanvas) Fill(Path, Color)                                           {}
func (nullCanvas) Stroke(Path, Color, float64)                                {}
func (nullCanvas) DrawGlyph(GlyphKey, Path, float64, float64, float64, Color) {}

func splittable(b Block) bool {
	return (b.Kind == KindTable && len(b.Rows) > 1) ||
		(b.Kind == KindBars && len(b.Bars) > 1) ||
		(b.Kind == KindFindings && len(b.Findings) > 1) ||
		(b.Kind == KindKeyValues && len(b.Pairs) > 1) ||
		(b.Kind == KindNote && len(b.Notes) > 1) ||
		(b.Kind == KindPara && len([]rune(b.Text)) > 420)
}

func renderBlock(p *Painter, pal Palette, b Block, x, w, top, avail float64) (float64, *Block) {
	switch b.Kind {
	case KindHeading:
		return drawHeading(p, pal, b, x, w, top), nil
	case KindPara:
		if !math.IsInf(avail, 1) {
			return drawTextPartial(p, pal, b, x, w, top, avail)
		}
		return drawParagraph(p, pal, b.Text, x, w, top), nil
	case KindNote:
		if len(b.Notes) == 0 {
			return top, nil
		}
		if !math.IsInf(avail, 1) {
			return drawTextPartial(p, pal, b, x, w, top, avail)
		}
		return drawNotesBody(p, pal, b.Notes, x, w, top-space1), nil
	case KindMetrics:
		return drawMetricRowSet(p, pal, b.Items, x, w, top, false), nil
	case KindBars:
		return drawBarsPartial(p, pal, b, x, w, top, avail)
	case KindTable:
		return drawTable(p, pal, b, x, w, top, avail)
	case KindChart:
		return drawChart(p, pal, b, x, w, top), nil
	case KindTimeline:
		return drawTimeline(p, pal, b, x, w, top), nil
	case KindCallout:
		return drawCallout(p, pal, b, x, w, top), nil
	case KindFindings:
		return drawFindingsPartial(p, pal, b, x, w, top, avail)
	case KindKeyValues:
		return drawKeyValuesPartial(p, pal, b, x, w, top, avail)
	}
	return top, nil
}

func partialLimit(top, avail float64) float64 {
	return pick(math.IsInf(avail, 1), math.Inf(-1), top-avail)
}

func drawLines(p *Painter, lines []string, x, y, leading, size float64, col Color) float64 {
	for _, line := range lines {
		y -= leading
		p.Text(line, x, y+leading*0.26, size, false, col)
	}
	return y
}

func finishCardWithNotes(p *Painter, pal Palette, card Rect, notes []string, x, w float64) float64 {
	y := card.Min.Y - space2
	if len(notes) > 0 {
		y = drawNotesBody(p, pal, notes, x, w, y)
	}
	return y - space2
}

func drawHeading(p *Painter, pal Palette, b Block, x, w, y float64) float64 {
	y -= space3
	if b.Chapter != "" || b.Sub != "" {
		const rowH = 13.5
		cx := x
		if b.Chapter != "" {
			pillW := math.Max(18, p.TextWidth(b.Chapter, sizeCaption, true)+9)
			pill := NewRect(cx, y, pillW, rowH)
			fillRoundRect(p.canvas, pill, radiusChip, pal.heroBg())
			p.TextCenter(b.Chapter, pill.Min.X, pill.Max.X, pill.Min.Y+3.5, sizeCaption, true, White)
			cx += pillW + 7
		} else {
			fillRoundRect(p.canvas, NewRect(cx, y-3.2, 6, 6), 1.5, pal.Accent)
			cx += 10
		}
		p.Text(b.Sub, cx, y-rowH+3.5, sizeCaption, true, pal.Accent)
		y -= rowH + 4.5
	}
	titleY := y - sizeTitle*0.80
	p.Text(b.Text, x, titleY, sizeTitle, true, pal.Ink)
	ruleY := titleY - 6.5
	hLine(p.canvas, x, x+w, ruleY, pal.BorderSoft, hairline)
	fillRect(p.canvas, box(x, ruleY-0.8, x+34, ruleY+1.2), pal.Accent)
	return ruleY - space3
}

func drawParagraph(p *Painter, pal Palette, text string, x, w, y float64) float64 {
	return drawLines(p, p.Wrap(text, sizeBody, false, w), x, y, leadingBody, sizeBody, pal.InkSoft) - space3
}

func drawNotesBody(p *Painter, pal Palette, notes []string, x, w, y float64) float64 {
	top, indent := y, space3+1
	for _, note := range notes {
		y = drawLines(p, p.Wrap(note, sizeCaption, false, w-indent), x+indent, y, leadingCaption, sizeCaption, pal.InkMuted) - space1
	}
	vLine(p.canvas, x+1, y+space1, top-space1*0.6, pal.Accent.Mix(White, 0.45), 1.8)
	return y - space2
}

func drawTextPartial(p *Painter, pal Palette, b Block, x, w, top, avail float64) (float64, *Block) {
	if b.Kind == KindNote {
		y := top - space1
		for i, note := range b.Notes {
			if y-(float64(len(p.Wrap(note, sizeCaption, false, w-space3-1)))*leadingCaption+space1+space2) < top-avail {
				if i == 0 {
					return top, &b
				}
				rest := b
				rest.Notes = b.Notes[i:]
				return y, &rest
			}
			y = drawNotesBody(p, pal, []string{note}, x, w, y) + space2
		}
		return y - space2, nil
	}
	lines, fit := p.wrapAtoms(b.Text, sizeBody, false, w), int(math.Floor((avail-space3)/leadingBody))
	if fit < 1 {
		return top, &b
	}
	if fit >= len(lines) {
		return drawParagraph(p, pal, b.Text, x, w, top), nil
	}
	y := top
	for _, line := range lines[:fit] {
		y -= leadingBody
		p.Text(joinAtoms(line), x, y+leadingBody*0.26, sizeBody, false, pal.InkSoft)
	}
	rest := b
	rest.Text = joinAtoms(flattenAtoms(lines[fit:]))
	return y, &rest
}

func flattenAtoms(lines [][]atom) []atom {
	var out []atom
	for _, line := range lines {
		if len(line) > 0 {
			first := line[0]
			first.spaceBefore = 0
			out = append(append(out, first), line[1:]...)
		}
	}
	return out
}

func drawMetricRowSet(p *Painter, pal Palette, items []MetricItem, x, w, y float64, compact bool) float64 {
	if len(items) == 0 {
		return y
	}
	y -= space1
	const gap = 8.0
	perRow := metricCols(len(items))
	tileW := (w - gap*float64(perRow-1)) / float64(perRow)
	base, pad, initValSz := pick(compact, 46.0, 54.0), pick(compact, 8.5, space3), pick(compact, 21.0, sizeMetricXL)
	for start := 0; start < len(items); start += perRow {
		row, extra := items[start:min(start+perRow, len(items))], 0.0
		for _, it := range row {
			extra = math.Max(extra, pick(it.Delta != "", 14.5, 0)+pick(it.Hint != "", leadingCaption+1, 0))
		}
		h := base + extra
		for i, it := range row {
			r := NewRect(x+float64(i)*(tileW+gap), y, tileW, h)
			drawCard(p.canvas, r, White, pal.Border)
			topCol, valCol := pal.metricColors(it.Tone)
			p.canvas.Fill(roundedRectPath(box(r.Min.X, r.Max.Y-3, r.Max.X, r.Max.Y), radiusCard, true), topCol)
			inner := box(r.Min.X+pad, r.Min.Y+pad*0.7, r.Max.X-pad, r.Max.Y-pad-2)
			iy, valSz := inner.Max.Y, initValSz
			p.Text(p.Truncate(it.Label, sizeCaption, true, inner.Width()), inner.Min.X, iy-sizeCaption*0.78, sizeCaption, true, pal.InkMuted)
			iy -= sizeCaption*0.78 + 4
			valW, unitW := p.TextWidth(it.Value, valSz, true), 0.0
			if it.Unit != "" {
				unitW = p.TextWidth(it.Unit, sizeSmall, false) + 3.5
			}
			for valSz > sizeMetricM && valW+unitW > inner.Width() {
				valSz -= 1.5
				valW = p.TextWidth(it.Value, valSz, true)
			}
			baseY := iy - valSz*0.78
			p.Text(it.Value, inner.Min.X, baseY, valSz, true, valCol)
			p.Text(it.Unit, inner.Min.X+valW+3.5, baseY+0.5, sizeSmall, false, pal.InkMuted)
			iy = baseY - 4
			if it.Delta != "" {
				chipW := math.Min(inner.Width(), p.TextWidth(it.Delta, sizeCaption, true)+10)
				chip := NewRect(inner.Min.X, iy, chipW, 12.5)
				fillRoundRect(p.canvas, chip, radiusChip, pal.Tint(it.Tone, 0.88))
				p.Text(p.Truncate(it.Delta, sizeCaption, true, chipW-8), inner.Min.X+5, chip.Min.Y+3.5, sizeCaption, true, pal.tone(it.Tone))
				iy -= 15
			}
			if it.Hint != "" {
				p.Text(p.Truncate(it.Hint, sizeCaption, false, inner.Width()), inner.Min.X, iy-leadingCaption*0.74, sizeCaption, false, pal.InkMuted)
			}
		}
		y -= h + gap
	}
	return y - space2
}

const (
	barLabelW, barValueW, barHeight, barRowGap = 112.0, 92.0, 9.5, 6.5
	tableHeaderH, tableRowH, chartHeight       = 23.0, 20.5, 128.0
	findingPadV, findingPadX, findingBadge     = 9.0, 12.0, 15.0
	findingGap, kvRowH                         = 7.0, 21.5
)

func barRowHeight(b Bar) float64 {
	return barHeight + barRowGap + 3 + pick(b.Hint != "", leadingCaption, 0)
}

func drawBarsPartial(p *Painter, pal Palette, b Block, x, w, top, avail float64) (float64, *Block) {
	y, limitBase, noteH := top-space1, partialLimit(top, avail), 0.0
	for _, n := range b.Notes {
		noteH += float64(len(p.Wrap(n, sizeCaption, false, w-space3-1)))*leadingCaption + space1 + space2
	}
	headingH := pick(b.Text != "", sizeSmall*0.95+space2+2, 0)
	if len(b.Bars) > 0 && top-(space1+headingH+barRowHeight(b.Bars[0])+noteH) < limitBase {
		return top, &b
	}
	if b.Text != "" {
		y -= sizeSmall * 0.95
		p.Text(b.Text, x, y+sizeSmall*0.2, sizeSmall, true, pal.Ink)
		y -= space2 + 2
	}
	maxTotal := barMaxTotal(b.Bars)
	shown, _ := capSlice(b.Bars, b.MaxRows)
	for i, row := range shown {
		if y-barRowHeight(row) < limitBase+noteH {
			if i == 0 {
				return top, &b
			}
			rest := b
			rest.Bars = shown[i:]
			return y, &rest
		}
		y = drawBarRow(p, pal, row, x, w, y, maxTotal)
	}
	if len(b.Notes) > 0 {
		y = drawNotesBody(p, pal, b.Notes, x, w, y)
	}
	return y - space1, nil
}

func drawBarRow(p *Painter, pal Palette, row Bar, x, w, y, maxTotal float64) float64 {
	labelW, valueW := math.Min(barLabelW, w*0.30), math.Min(barValueW, w*0.24)
	track := box(x+labelW, y-barHeight, x+w-valueW, y)
	midY, labelY := y-barHeight*0.5, y-barHeight*0.5-sizeSmall*0.32
	labelX, availLabelW, labelCol := x, labelW-8, pal.InkSoft
	if row.Mark {
		fillDot(p.canvas, x+3, midY, 2.5, pal.tone(row.Tone))
		labelX, availLabelW, labelCol = x+9, availLabelW-9, pal.Ink
	}
	p.Text(p.Truncate(row.Label, sizeSmall, row.Mark, availLabelW), labelX, labelY, sizeSmall, row.Mark, labelCol)
	fillRoundRect(p.canvas, track, barHeight/2, pal.SurfaceAlt)
	if row.Value <= 0 {
		p.canvas.Stroke(dashedHLine(track.Min.X+3, track.Max.X-3, midY, 3, 3), pal.Border, hairline)
	} else {
		barW := math.Max(track.Width()*barFrac(row, maxTotal), barHeight)
		fillRoundRect(p.canvas, box(track.Min.X, track.Min.Y, track.Min.X+barW, track.Max.Y), barHeight/2, pal.barColor(row.Tone))
	}
	if row.Display != "" {
		p.TextRight(p.Truncate(row.Display, sizeSmall, true, valueW-6), x+w, labelY, sizeSmall, row.Mark, pick(row.Mark, pal.tone(row.Tone), pal.Ink))
	}
	y -= barHeight + 2.5
	if row.Hint != "" {
		y -= leadingCaption
		p.Text(p.Truncate(row.Hint, sizeCaption, false, w-labelW), x+labelW, y+leadingCaption*0.28, sizeCaption, false, pal.InkMuted)
	}
	return y - barRowGap
}

func drawTable(p *Painter, pal Palette, b Block, x, w, top, avail float64) (float64, *Block) {
	if len(b.Cols) == 0 {
		return top, nil
	}
	const cellPad = 7.0
	y, budget := top-space1, partialLimit(top, avail)
	if y-tableHeaderH-tableRowH < budget {
		return top, &b
	}
	shown, capped := capSlice(b.Rows, b.MaxRows)
	hasCapText := (capped || b.MaxRows == 0) && b.Text != ""
	if p.isNull && math.IsInf(avail, 1) {
		return y - tableHeaderH - float64(len(shown)+pick(hasCapText, 1, 0))*tableRowH - space3, nil
	}
	fracs, _ := colFractions(b.Cols)
	offsets := make([]float64, len(b.Cols)+1)
	offsets[0] = x
	for i, frac := range fracs {
		offsets[i+1] = offsets[i] + frac*w
	}
	drawCell := func(i int, text string, ty, sz float64, bold bool, col Color) {
		t, x0, x1 := p.Truncate(text, sz, bold, offsets[i+1]-offsets[i]-2*cellPad), offsets[i]+cellPad, offsets[i+1]-cellPad
		switch b.Cols[i].Align {
		case AlignRight:
			p.TextRight(t, x1, ty, sz, bold, col)
		case AlignCenter:
			p.TextCenter(t, x0, x1, ty, sz, bold, col)
		default:
			p.Text(t, x0, ty, sz, bold, col)
		}
	}
	tableTop := y
	p.canvas.Fill(roundedRectPath(box(x, y-tableHeaderH, x+w, y), radiusChip+1, true), pal.heroAlt())
	for i, c := range b.Cols {
		drawCell(i, c.Title, y-tableHeaderH*0.5-sizeCaption*0.30, sizeCaption, true, White)
	}
	y -= tableHeaderH
	drawn := 0
	for _, row := range shown {
		if y-tableRowH < budget {
			break
		}
		fillRect(p.canvas, box(x, y-tableRowH, x+w, y), pick(drawn%2 == 1, pal.Surface, White))
		ty := y - tableRowH*0.5 - sizeSmall*0.30
		for i := 0; i < len(b.Cols) && i < len(row); i++ {
			drawCell(i, row[i], ty, sizeSmall, i == 0, pick(i == 0, pal.Ink, pal.InkSoft))
		}
		y -= tableRowH
		hLine(p.canvas, x, x+w, y, pal.BorderSoft, hairline)
		drawn++
	}
	p.canvas.Stroke(rectPath(box(x, y, x+w, tableTop-tableHeaderH)), pal.Border, hairline)
	if drawn < len(shown) {
		next := b
		next.Rows, next.MaxRows = b.Rows[drawn:], max(b.MaxRows-drawn, 0)
		return y - space2, &next
	}
	if hasCapText {
		foot := box(x, y-tableRowH, x+w, y)
		fillRect(p.canvas, foot, pal.SurfaceAlt)
		p.canvas.Stroke(rectPath(foot), pal.Border, hairline)
		p.Text(b.Text, x+cellPad, y-tableRowH*0.5-sizeCaption*0.30, sizeCaption, false, pal.InkMuted)
		y -= tableRowH
	}
	return y - space3, nil
}

func drawChart(p *Painter, pal Palette, b Block, x, w, y float64) float64 {
	if len(b.Series) == 0 {
		return y
	}
	y -= space1
	const padX, padTop, padBottom, xLabelH, axisW = 14.0, 12.0, 12.0, 16.0, 30.0
	legendH := pick(len(b.Series) > 1 || b.Series[0].Name != "", 22.0, 0)
	card := NewRect(x, y, w, padTop+legendH+chartHeight+xLabelH+padBottom)
	drawCard(p.canvas, card, White, pal.Border)
	if p.isNull {
		return finishCardWithNotes(p, pal, card, b.Notes, x, w)
	}
	innerX, innerW, cy := x+padX, w-2*padX, y-padTop
	if legendH > 0 {
		lx := innerX
		for _, s := range b.Series {
			if s.Name == "" {
				continue
			}
			pill := NewRect(lx, cy, p.TextWidth(s.Name, sizeCaption, true)+18, 14)
			fillRoundRect(p.canvas, pill, 7, s.Color.Tint(0.90))
			fillDot(p.canvas, lx+7, pill.Min.Y+7, 2.7, s.Color)
			p.Text(s.Name, lx+13, pill.Min.Y+4.2, sizeCaption, true, pal.InkSoft)
			lx += pill.Width() + 8
		}
		cy -= legendH
	}
	plot := box(innerX+axisW, cy-chartHeight, innerX+innerW-4, cy)
	g := buildChartGeom(b, plot.Min.X, plot.Min.Y, plot.Width(), plot.Height(), true, 14, 5.5, -11.5, 16, 10, 46)
	for i := 0; i <= g.gridLines; i++ {
		gy := plot.Min.Y + plot.Height()*float64(i)/float64(g.gridLines)
		if i == 0 {
			hLine(p.canvas, plot.Min.X, plot.Max.X, gy, pal.Border, 0.8)
		} else {
			p.canvas.Stroke(dashedHLine(plot.Min.X, plot.Max.X, gy, 2.5, 2.5), pal.BorderSoft, hairline)
		}
		p.TextRight(trimFloat(g.step*float64(i)), plot.Min.X-6, gy-sizeCaption*0.30, sizeCaption, false, pal.InkMuted)
	}
	for si, s := range b.Series {
		if len(g.pts[si]) > 1 && !s.Dashed {
			p.canvas.Fill(monotonePath(g.pts[si], true, plot.Min.Y), s.Color.Tint(0.89))
		}
	}
	for si, s := range b.Series {
		pts := g.pts[si]
		if len(pts) == 0 {
			continue
		}
		p.canvas.Stroke(monotonePath(pts, false, 0), s.Color, pick(s.Dashed, 1.2, 1.8))
		if len(pts) <= 18 {
			for _, pt := range pts {
				fillDot(p.canvas, pt.X, pt.Y, 3, White)
				fillDot(p.canvas, pt.X, pt.Y, 2, s.Color)
			}
		}
	}
	for _, pk := range g.peaks {
		p.TextCenter(pk.text, pk.x-14, pk.x+14, pk.y, sizeCaption, true, pk.col)
	}
	for i, label := range b.XLabels {
		if i%g.stride == 0 || i == len(b.XLabels)-1 {
			p.TextCenter(label, g.xAt(i)-22, g.xAt(i)+22, plot.Min.Y-12, sizeCaption, false, pal.InkMuted)
		}
	}
	return finishCardWithNotes(p, pal, card, b.Notes, x, w)
}

func drawTimeline(p *Painter, pal Palette, b Block, x, w, y float64) float64 {
	if len(b.Points) == 0 {
		return y
	}
	y -= space1
	pts := sortedTimeline(b.Points)
	const rowH, padV, padX, timeW, railDX = 25.0, 11.0, 14.0, 84.0, 16.0
	card := NewRect(x, y, w, padV*2+float64(len(pts))*rowH)
	drawCard(p.canvas, card, White, pal.Border)
	if p.isNull {
		return finishCardWithNotes(p, pal, card, b.Notes, x, w)
	}
	railX := x + padX + timeW + railDX
	if len(pts) > 1 {
		vLine(p.canvas, railX, y-padV-(float64(len(pts))-0.5)*rowH, y-padV-rowH*0.5, pal.Border, 1.4)
	}
	for i, pt := range pts {
		cy, toneCol := y-padV-(float64(i)+0.5)*rowH, pal.timelineColor(pt.Tone)
		if i > 0 {
			hLine(p.canvas, railX+14, x+w-padX, cy+rowH*0.5, pal.BorderSoft, hairline)
		}
		p.TextRight(pt.At.In(util.Location()).Format("01-02 15:04"), x+padX+timeW, cy-sizeCaption*0.30, sizeCaption, false, pal.InkMuted)
		fillDot(p.canvas, railX, cy, 5.5, toneCol.Tint(0.84))
		fillDot(p.canvas, railX, cy, 3.8, White)
		fillDot(p.canvas, railX, cy, 2.7, toneCol)
		pillReserve := 0.0
		if pt.Value != "" {
			pillW := math.Min(138, p.TextWidth(pt.Value, sizeCaption, true)+14)
			pill := NewRect(x+w-padX-pillW, cy+7, pillW, 14)
			fillRoundRect(p.canvas, pill, 7, pal.Tint(pt.Tone, 0.90))
			p.TextCenter(p.Truncate(pt.Value, sizeCaption, true, pillW-8), pill.Min.X, pill.Max.X, pill.Min.Y+4, sizeCaption, true, toneCol)
			pillReserve = pillW + 10
		}
		p.Text(p.Truncate(pt.Label, sizeSmall, true, (x+w-padX-pillReserve)-(railX+14)), railX+14, cy-sizeSmall*0.30, sizeSmall, true, pal.Ink)
	}
	return finishCardWithNotes(p, pal, card, b.Notes, x, w)
}

func drawCallout(p *Painter, pal Palette, b Block, x, w, y float64) float64 {
	y -= space1
	const pad = 13.0
	textX := x + pad + 8
	bodyLines := p.Wrap(b.Sub, sizeBody, false, x+w-pad-textX)
	h := pad*2 + sizeSubhead*0.95 + space1 + pick(len(bodyLines) > 0, float64(len(bodyLines))*leadingBody+space1, 0)
	r, toneCol := NewRect(x, y, w, h), pal.tone(b.Tone)
	drawAccentCard(p.canvas, r, pal.Tint(b.Tone, 0.93), pal.Tint(b.Tone, 0.72), toneCol, 3.5)
	titleY := r.Max.Y - pad - sizeSubhead*0.78
	fillDot(p.canvas, textX+3, titleY+sizeSubhead*0.34, 3, toneCol)
	p.Text(b.Text, textX+11.5, titleY, sizeSubhead, true, toneCol)
	drawLines(p, bodyLines, textX, titleY-space1-1, leadingBody, sizeBody, pal.InkSoft)
	return r.Min.Y - space3
}

func findingDims(f Finding, w float64) (float64, float64) {
	return pick(f.Title != "", w-findingPadX*2-findingBadge-11, w-findingPadX*2-4), pick(f.Title != "", sizeBody*0.9+space1, 0)
}

func drawFindingsPartial(p *Painter, pal Palette, b Block, x, w, top, avail float64) (float64, *Block) {
	y, limit := top-space1, partialLimit(top, avail)
	for i, f := range b.Findings {
		wrapW, titleH := findingDims(f, w)
		lines := p.Wrap(f.Body, sizeSmall, false, wrapW)
		cardH := findingPadV*2 + titleH + float64(len(lines))*leadingSmall
		if y-(cardH+findingGap) < limit {
			if i == 0 {
				if endY, rest, ok := splitOversizedFinding(p, pal, b, f, x, w, y, limit); ok {
					return endY, rest
				}
				return top, &b
			}
			rest := b
			rest.Findings, rest.startIndex = b.Findings[i:], b.startIndex+i
			return y, &rest
		}
		y = drawFindingCard(p, pal, f, x, w, y, b.startIndex+i+1, cardH, lines)
	}
	return y, nil
}

func splitOversizedFinding(p *Painter, pal Palette, b Block, f Finding, x, w, y, limit float64) (float64, *Block, bool) {
	wrapW, titleH := findingDims(f, w)
	if f.Title != "" && y-findingPadV-titleH-leadingSmall < limit {
		return 0, nil, false
	}
	lines, fit := p.wrapAtoms(f.Body, sizeSmall, false, wrapW), int((y-findingPadV*2-titleH-limit)/leadingSmall)
	if fit < 1 || fit >= len(lines) {
		return 0, nil, false
	}
	drawn := make([]string, fit)
	for i, line := range lines[:fit] {
		drawn[i] = joinAtoms(line)
	}
	cardH := findingPadV*2 + titleH + float64(fit)*leadingSmall
	endY := drawFindingCard(p, pal, f, x, w, y, b.startIndex+1, cardH, drawn)
	rest := b
	rest.Findings = append([]Finding{{Body: joinAtoms(flattenAtoms(lines[fit:])), Tone: f.Tone}}, b.Findings[1:]...)
	return endY, &rest, true
}

func drawFindingCard(p *Painter, pal Palette, f Finding, x, w, y float64, index int, cardH float64, lines []string) float64 {
	card := NewRect(x, y, w, cardH)
	if p.isNull {
		return card.Min.Y - findingGap
	}
	tone := pal.findingColor(f.Tone)
	drawAccentCard(p.canvas, card, White, pal.BorderSoft, tone, 3.0)
	cy, tx := y-findingPadV, x+findingPadX+4
	if f.Title != "" {
		bx := x + findingPadX + 3
		badgeR := box(bx, cy-findingBadge, bx+findingBadge, cy)
		fillRoundRect(p.canvas, badgeR, 4, tone.Tint(0.87))
		p.TextCenter(fmt.Sprintf("%02d", index), badgeR.Min.X, badgeR.Max.X, badgeR.Min.Y+4.2, sizeCaption, true, tone)
		tx = bx + findingBadge + 8
		p.Text(p.Truncate(f.Title, sizeBody, true, x+w-findingPadX-tx), tx, cy-sizeBody*0.80, sizeBody, true, pal.Ink)
		cy -= sizeBody*0.9 + space1
	}
	drawLines(p, lines, tx, cy, leadingSmall, sizeSmall, pal.InkSoft)
	return card.Min.Y - findingGap
}

func drawKeyValuesPartial(p *Painter, pal Palette, b Block, x, w, top, avail float64) (float64, *Block) {
	y, limit, labelW, cardTop, drawn := top-space1, partialLimit(top, avail), math.Min(w*0.30, 140), top-space1, 0
	for i, kv := range b.Pairs {
		if y-kvRowH < limit {
			if i == 0 {
				return top, &b
			}
			p.canvas.Stroke(rectPath(box(x, y, x+w, cardTop)), pal.Border, hairline)
			rest := b
			rest.Pairs = b.Pairs[i:]
			return y, &rest
		}
		fillRect(p.canvas, box(x, y-kvRowH, x+w, y), pick(drawn%2 == 1, White, pal.Surface))
		ty := y - kvRowH*0.5 - sizeSmall*0.30
		p.Text(p.Truncate(kv[0], sizeSmall, false, labelW-14), x+10, ty, sizeSmall, false, pal.InkMuted)
		p.Text(p.Truncate(kv[1], sizeSmall, true, w-labelW-14), x+labelW, ty, sizeSmall, true, pal.Ink)
		y -= kvRowH
		hLine(p.canvas, x, x+w, y, pal.BorderSoft, hairline)
		drawn++
	}
	if drawn > 0 {
		p.canvas.Stroke(rectPath(box(x, y, x+w, cardTop)), pal.Border, hairline)
	}
	return y - space3, nil
}

func (b *Builder) drawCover(spec CoverSpec) {
	p, pal, c := b.painter, b.pal, b.canvas
	left, right, colW, heroBottom := marginX, pageWidth-marginX, contentWidth, pageHeight-184.0
	fillRect(c, box(0, heroBottom, pageWidth, pageHeight), pal.heroBg())
	fillRect(c, box(pageWidth*0.72, heroBottom, pageWidth, pageHeight), pal.heroBg().Mix(pal.heroAlt(), 0.55))
	fillRect(c, box(pageWidth*0.86, heroBottom, pageWidth, pageHeight), pal.heroAlt())
	fillRect(c, box(0, heroBottom-3.5, pageWidth*0.68, heroBottom), pal.Accent)
	fillRect(c, box(pageWidth*0.68, heroBottom-3.5, pageWidth, heroBottom), pal.heroAccent())

	topRowY := pageHeight - 40.0
	fillRect(c, box(left, topRowY-1.5, left+6.5, topRowY+5), pal.heroAccent())
	p.Text(orDefault(spec.Brand, "PHISHGUARD"), left+12, topRowY-1, sizeCaption, true, pal.heroAccent())
	if tag := reportNoTag(spec); tag != "" {
		pillW := math.Min(colW*0.48, p.TextWidth(tag, sizeCaption, true)+18)
		pill := NewRect(right-pillW, topRowY+8, pillW, 16)
		fillRoundRect(c, pill, 8, pal.heroAlt())
		strokeRoundRect(c, pill, 8, pal.heroAccent().Mix(pal.heroAlt(), 0.55), hairline)
		p.TextCenter(p.Truncate(tag, sizeCaption, true, pillW-12), pill.Min.X, pill.Max.X, pill.Min.Y+5, sizeCaption, true, White.Mix(pal.heroAccent(), 0.25))
	}

	titleTop := pageHeight - 66.0
	titleLines, _ := capSlice(p.Wrap(spec.Title, sizeCoverTitle, true, colW-14), 2)
	y := titleTop
	for _, line := range titleLines {
		p.Text(line, left+12, y-sizeCoverTitle*0.80, sizeCoverTitle, true, White)
		y -= sizeCoverTitle * 1.20
	}
	fillRect(c, box(left, y+4, left+3.5, titleTop-4), pal.Accent)
	p.Text(p.Truncate(spec.Subtitle, sizeCoverSub, false, colW-12), left+12, y-3-sizeCoverSub*0.80, sizeCoverSub, false, White.Mix(pal.heroBg(), 0.22))
	if metaLine := nonEmptyJoin("  |  ", spec.Org, spec.Window); metaLine != "" {
		p.Text(p.Truncate(metaLine, sizeSmall, false, colW-12), left+12, heroBottom+15, sizeSmall, false, White.Mix(pal.heroBg(), 0.36))
	}

	y, toneCol := heroBottom-space4-2, pal.tone(spec.Tone)
	const vPad = 13.0
	headlineLines := p.Wrap(spec.Headline, 10.5, false, colW-2*vPad-6)
	vCard := NewRect(left, y, colW, vPad*2+float64(len(headlineLines))*16+pick(spec.Verdict != "", 23.0, 0))
	drawAccentCard(c, vCard, pal.Tint(spec.Tone, 0.94), pal.Tint(spec.Tone, 0.72), toneCol, 4)
	vy, vx := vCard.Max.Y-vPad, vCard.Min.X+vPad+6
	if spec.Verdict != "" {
		chip := NewRect(vx, vy, p.TextWidth(spec.Verdict, sizeCaption, true)+18, 17)
		fillRoundRect(c, chip, 8.5, toneCol)
		p.TextCenter(spec.Verdict, chip.Min.X, chip.Max.X, chip.Min.Y+5.2, sizeCaption, true, White)
		vy -= 23
	}
	for _, line := range headlineLines {
		vy -= 16
		p.Text(line, vx, vy+4.5, 10.5, false, pal.Ink)
	}
	y = vCard.Min.Y - space3
	if len(spec.KPIs) > 0 {
		y = drawMetricRowSet(p, pal, spec.KPIs, left, colW, y, true) - space1
	}
	if len(spec.Funnel) > 0 {
		const fPadX, fPadV = 14.0, 12.0
		fTitleH, rowsH := pick(spec.FunnelTitle != "", 18.0, 0), 0.0
		for _, r := range spec.Funnel {
			rowsH += barRowHeight(r)
		}
		fCard := NewRect(left, y, colW, fPadV*2+fTitleH+rowsH+space1)
		drawCard(c, fCard, White, pal.Border)
		fy := fCard.Max.Y - fPadV
		if spec.FunnelTitle != "" {
			fillRect(c, box(left+fPadX, fy-7.5, left+fPadX+3, fy), pal.Accent)
			p.Text(spec.FunnelTitle, left+fPadX+7, fy-7.5, sizeCaption, true, pal.InkMuted)
			fy -= fTitleH
		}
		maxTotal := barMaxTotal(spec.Funnel)
		fy -= space1
		for _, row := range spec.Funnel {
			fy = drawBarRow(p, pal, row, left+fPadX, colW-2*fPadX, fy, maxTotal)
		}
		y = fCard.Min.Y - space3
	}

	kvMeta := coverMetaWithNo(spec)
	factsRows, metaRows := (len(spec.Facts)+1)/2, (len(kvMeta)+1)/2
	if factsRows == 0 && metaRows == 0 {
		return
	}
	const mRowH, mPad = 19.5, 12.0
	divH := pick(factsRows > 0 && metaRows > 0, 10.0, 0)
	boxH := mPad*2 + float64(factsRows+metaRows)*mRowH + divH
	card := NewRect(left, math.Min(b.bottom()+4+boxH, y), colW, boxH)
	drawCard(c, card, pal.Surface, pal.Border)
	halfW, my := (colW-2*mPad)/2, card.Max.Y-mPad
	drawGrid := func(pairs [][2]string) {
		labelW := 54.0
		for _, pair := range pairs {
			labelW = math.Max(labelW, p.TextWidth(pair[0], sizeCaption, false)+12)
		}
		labelW = math.Min(labelW, halfW*0.44)
		for i := 0; i < len(pairs); i += 2 {
			ty := my - mRowH*0.5 - sizeSmall*0.28
			for j := 0; j < 2 && i+j < len(pairs); j++ {
				fx := left + mPad + float64(j)*(halfW+6)
				p.Text(p.Truncate(pairs[i+j][0], sizeCaption, false, labelW-6), fx, ty, sizeCaption, false, pal.InkMuted)
				p.Text(p.Truncate(pairs[i+j][1], sizeSmall, true, halfW-labelW-8), fx+labelW, ty, sizeSmall, true, pal.Ink)
			}
			my -= mRowH
		}
	}
	drawGrid(spec.Facts)
	if divH > 0 {
		hLine(c, left+mPad, right-mPad, my-divH*0.5, pal.BorderSoft, hairline)
		my -= divH
	}
	drawGrid(kvMeta)
}
