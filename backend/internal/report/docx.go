package report

import (
	"archive/zip"
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"phishguard/internal/util"
)

const (
	docxPageW, docxPageH, docxMarginX, docxMarginY = 11906, 16838, 1020, 1020
	docxContentW                                   = docxPageW - 2*docxMarginX
	xmlDecl                                        = "<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n"
	wFonts                                         = `<w:rFonts w:ascii="Segoe UI" w:hAnsi="Segoe UI" w:eastAsia="Microsoft YaHei" w:cs="Segoe UI"/>`
	trSplit                                        = `<w:tr><w:trPr><w:cantSplit/></w:trPr>`
	tinyPara                                       = `<w:p><w:pPr><w:spacing w:before="0" w:after="0"/><w:rPr><w:sz w:val="2"/></w:rPr></w:pPr></w:p>`
	relNS                                          = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	pkgRelNS                                       = "http://schemas.openxmlformats.org/package/2006/relationships"
	wMainNS                                        = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	dmlNS                                          = "http://schemas.openxmlformats.org/drawingml/2006/main"
	picNS                                          = "http://schemas.openxmlformats.org/drawingml/2006/picture"
)

type docxBdr struct {
	sz  int
	col string
}
type dRun struct {
	text     string
	sz       int
	bold     bool
	col, shd string
}
type preRenderedChart struct {
	png  []byte
	w, h int
	err  error
}
type docxImage struct {
	relID, target string
	png           []byte
}
type docxWriter struct {
	pal         Palette
	fonts       *Fonts
	body        bytes.Buffer
	images      []docxImage
	preRendered map[int]preRenderedChart
}

func boxBdr(outer, inH string) [6]docxBdr {
	o := docxBdr{4, outer}
	return [6]docxBdr{o, o, o, o, {4, inH}, {}}
}
func accentBdr(leftSz int, leftCol, edgeCol string) [6]docxBdr {
	e := docxBdr{4, edgeCol}
	return [6]docxBdr{e, {leftSz, leftCol}, e, e, {}, {}}
}
func padStr(s, pfx, sfx string) string {
	if s == "" {
		return ""
	}
	return pfx + s + sfx
}

func RenderDOCX(spec CoverSpec, blocks []Block, chrome Chrome, info PDFInfo, pal Palette, fonts *Fonts) ([]byte, error) {
	dw := &docxWriter{pal: pal, fonts: fonts}
	dw.body.Grow(48 * 1024)
	if fonts != nil && fonts.Regular != nil {
		var idx []int
		for i, blk := range blocks {
			if blk.Kind == KindChart && len(blk.Series) > 0 {
				idx = append(idx, i)
			}
		}
		if len(idx) > 1 {
			res := make([]preRenderedChart, len(idx))
			var wg sync.WaitGroup
			wg.Add(len(idx))
			for j, bi := range idx {
				go func(slot int, blk Block) {
					defer wg.Done()
					res[slot].png, res[slot].w, res[slot].h, res[slot].err = renderChartPNG(fonts, pal, blk)
				}(j, blocks[bi])
			}
			wg.Wait()
			dw.preRendered = make(map[int]preRenderedChart, len(idx))
			for j, bi := range idx {
				dw.preRendered[bi] = res[j]
			}
		}
	}
	dw.buildCover(spec)
	dw.buildBlocks(blocks)
	pngTotal := 0
	for _, img := range dw.images {
		pngTotal += len(img.png)
	}
	var buf bytes.Buffer
	buf.Grow(64*1024 + pngTotal)
	zw := zip.NewWriter(&buf)
	add := func(name string, data []byte, store bool) error {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: pick(store, zip.Store, zip.Deflate)})
		if err == nil {
			_, err = w.Write(data)
		}
		return err
	}
	for _, p := range [8][2]string{
		{"[Content_Types].xml", docxContentTypes(len(dw.images) > 0)},
		{"_rels/.rels", docxRootRels},
		{"docProps/core.xml", docxCoreProps(info, spec)},
		{"docProps/app.xml", docxAppProps},
		{"word/_rels/document.xml.rels", dw.docRels()},
		{"word/styles.xml", docxStyles(pal)},
		{"word/header1.xml", docxHeader(chrome, pal)},
		{"word/footer1.xml", docxFooter(chrome, pal)},
	} {
		if err := add(p[0], []byte(p[1]), false); err != nil {
			return nil, err
		}
	}
	if err := add("word/document.xml", dw.documentXML(), false); err != nil {
		return nil, err
	}
	for _, img := range dw.images {
		if err := add("word/"+img.target, img.png, true); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (w *docxWriter) ss(parts ...string) {
	for _, s := range parts {
		w.body.WriteString(s)
	}
}
func (w *docxWriter) i(n int)            { var b [20]byte; w.body.Write(strconv.AppendInt(b[:0], int64(n), 10)) }
func (w *docxWriter) si(s string, n int) { w.body.WriteString(s); w.i(n) }

func (w *docxWriter) openTbl(totalW int, bdrs [6]docxBdr, mar [4]int, cols ...int) {
	w.si(`<w:tbl><w:tblPr><w:tblW w:w="`, totalW)
	w.ss(`" w:type="dxa"/><w:tblBorders>`)
	for idx, side := range [6]string{"top", "left", "bottom", "right", "insideH", "insideV"} {
		if bdrs[idx].sz <= 0 {
			w.ss(`<w:`, side, ` w:val="none"/>`)
		} else {
			w.ss(`<w:`, side)
			w.si(` w:val="single" w:sz="`, bdrs[idx].sz)
			w.ss(`" w:space="0" w:color="`, bdrs[idx].col, `"/>`)
		}
	}
	w.ss(`</w:tblBorders><w:tblLayout w:type="fixed"/><w:tblCellMar>`)
	for idx, side := range [4]string{"top", "left", "bottom", "right"} {
		w.ss(`<w:`, side)
		w.si(` w:w="`, mar[idx])
		w.ss(`" w:type="dxa"/>`)
	}
	w.ss(`</w:tblCellMar></w:tblPr><w:tblGrid>`)
	for _, cw := range cols {
		w.si(`<w:gridCol w:w="`, cw)
		w.ss(`"/>`)
	}
	w.ss(`</w:tblGrid>`)
}

func (w *docxWriter) openCell(width int, fill, vAlign, extraPr string) {
	w.si(`<w:tc><w:tcPr><w:tcW w:w="`, width)
	w.ss(`" w:type="dxa"/>`, extraPr)
	if fill != "" {
		w.ss(`<w:shd w:val="clear" w:color="auto" w:fill="`, fill, `"/>`)
	}
	if vAlign != "" {
		w.ss(`<w:vAlign w:val="`, vAlign, `"/>`)
	}
	w.ss(`</w:tcPr>`)
}

func (w *docxWriter) p(before, after, line int, extraPr string, runs ...dRun) {
	w.ss(`<w:p><w:pPr>`, extraPr)
	w.si(`<w:spacing w:before="`, before)
	w.si(`" w:after="`, after)
	w.ss(`"`)
	if line > 0 {
		w.si(` w:line="`, line)
		w.ss(`" w:lineRule="auto"`)
	}
	w.ss(`/></w:pPr>`)
	for _, r := range runs {
		w.writeRun(r.text, r.sz, r.bold, r.col, r.shd)
	}
	w.ss(`</w:p>`)
}

func (w *docxWriter) textCell(width int, fill, alignXML, text string, sz int, bold bool, col string) {
	w.openCell(width, fill, "center", "")
	w.p(0, 0, 0, alignXML, dRun{text, sz, bold, col, ""})
	w.ss(`</w:tc>`)
}

func (w *docxWriter) writeSpacer(after int) {
	w.si(`<w:p><w:pPr><w:spacing w:before="0" w:after="`, after)
	w.ss(`"/><w:rPr><w:sz w:val="4"/></w:rPr></w:pPr></w:p>`)
}

func (w *docxWriter) writeRun(text string, szHalfPt int, bold bool, colorHex, shdHex string) {
	if text == "" {
		return
	}
	w.ss(`<w:r><w:rPr>`, wFonts)
	if bold {
		w.ss(`<w:b/><w:bCs/>`)
	}
	if colorHex != "" {
		w.ss(`<w:color w:val="`, colorHex, `"/>`)
	}
	w.si(`<w:sz w:val="`, szHalfPt)
	w.si(`"/><w:szCs w:val="`, szHalfPt)
	w.ss(`"/>`)
	if shdHex != "" {
		w.ss(`<w:shd w:val="clear" w:color="auto" w:fill="`, shdHex, `"/>`)
	}
	w.ss(`</w:rPr><w:t xml:space="preserve">`)
	writeEscaped(&w.body, text, &xmlEscTab, true)
	w.ss(`</w:t></w:r>`)
}

func (w *docxWriter) accentCard(tone Tone, mar [4]int, bodyFn func(toneHex string)) {
	toneHex := hex6(w.pal.tone(tone))
	w.openTbl(docxContentW, accentBdr(30, toneHex, hex6(w.pal.Tint(tone, 0.72))), mar, docxContentW)
	w.ss(trSplit)
	w.openCell(docxContentW, hex6(w.pal.Tint(tone, 0.93)), "", "")
	bodyFn(toneHex)
	w.ss(`</w:tc></w:tr></w:tbl>`)
}

func (w *docxWriter) trailingNotes(notes []string) {
	if len(notes) > 0 {
		w.writeSpacer(60)
		w.writeNotes(notes)
	}
}

func (w *docxWriter) docRels() string {
	var b strings.Builder
	b.WriteString(xmlDecl + `<Relationships xmlns="` + pkgRelNS + `"><Relationship Id="rIdStyles" Type="` + relNS + `/styles" Target="styles.xml"/><Relationship Id="rIdHeader1" Type="` + relNS + `/header" Target="header1.xml"/><Relationship Id="rIdFooter1" Type="` + relNS + `/footer" Target="footer1.xml"/>`)
	for _, img := range w.images {
		fmt.Fprintf(&b, `<Relationship Id="%s" Type="`+relNS+`/image" Target="%s"/>`, img.relID, img.target)
	}
	return b.String() + `</Relationships>`
}

func (w *docxWriter) documentXML() []byte {
	var out bytes.Buffer
	out.Grow(w.body.Len() + 1024)
	out.WriteString(xmlDecl + `<w:document xmlns:w="` + wMainNS + `" xmlns:r="` + relNS + `" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="` + dmlNS + `" xmlns:pic="` + picNS + `"><w:body>`)
	out.Write(w.body.Bytes())
	fmt.Fprintf(&out, `<w:sectPr><w:headerReference w:type="default" r:id="rIdHeader1"/><w:footerReference w:type="default" r:id="rIdFooter1"/><w:pgSz w:w="%d" w:h="%d"/><w:pgMar w:top="%d" w:right="%d" w:bottom="%d" w:left="%d" w:header="560" w:footer="560" w:gutter="0"/><w:titlePg/></w:sectPr></w:body></w:document>`,
		docxPageW, docxPageH, docxMarginY, docxMarginX, docxMarginY, docxMarginX)
	return out.Bytes()
}

func (w *docxWriter) buildCover(spec CoverSpec) {
	pal, heroAccent := w.pal, hex6(w.pal.heroAccent())
	w.openTbl(docxContentW, [6]docxBdr{2: {24, hex6(pal.Accent)}}, [4]int{260, 300, 240, 300}, docxContentW)
	w.ss(trSplit)
	w.openCell(docxContentW, hex6(pal.heroBg()), "", "")
	tag := reportNoTag(spec)
	w.p(0, 160, 0, "",
		dRun{"■  " + orDefault(spec.Brand, "PHISHGUARD"), 17, true, heroAccent, ""},
		dRun{pick(tag != "", "    ", ""), 17, false, heroAccent, ""},
		dRun{padStr(tag, " ", " "), 16, true, "E0F2FE", hex6(pal.heroAlt())},
	)
	w.p(0, 100, 340, "", dRun{spec.Title, 44, true, "FFFFFF", ""})
	if spec.Subtitle != "" {
		w.p(0, 140, 0, "", dRun{spec.Subtitle, 22, false, "CBD5E1", ""})
	}
	if metaLine := nonEmptyJoin("  |  ", spec.Org, spec.Window); metaLine != "" {
		w.p(40, 0, 0, "", dRun{metaLine, 17, false, "94A3B8", ""})
	}
	w.ss(`</w:tc></w:tr></w:tbl>`)
	w.writeSpacer(160)

	w.accentCard(spec.Tone, [4]int{150, 220, 150, 200}, func(toneHex string) {
		if spec.Verdict != "" {
			w.p(0, 100, 0, "", dRun{padStr(spec.Verdict, "  ", "  "), 17, true, "FFFFFF", toneHex})
		}
		w.p(0, 0, 300, "", dRun{spec.Headline, 21, false, hex6(pal.Ink), ""})
	})
	w.writeSpacer(140)
	if len(spec.KPIs) > 0 {
		w.writeMetrics(spec.KPIs, true)
		w.writeSpacer(120)
	}
	if len(spec.Funnel) > 0 {
		w.writeBarsBlock(Block{Text: spec.FunnelTitle, Bars: spec.Funnel})
		w.writeSpacer(120)
	}
	if meta := coverMetaWithNo(spec); len(spec.Facts) > 0 || len(meta) > 0 {
		bg, muted, ink := hex6(pal.Surface), hex6(pal.InkMuted), hex6(pal.Ink)
		const c1, c2 = 1650, 3283
		w.openTbl(docxContentW, boxBdr(hex6(pal.Border), hex6(pal.BorderSoft)), [4]int{90, 130, 90, 130}, c1, c2, c1, c2)
		for _, group := range [2][][2]string{spec.Facts, meta} {
			for i := 0; i < len(group); i += 2 {
				var right [2]string
				if i+1 < len(group) {
					right = group[i+1]
				}
				w.ss(trSplit)
				for _, pair := range [2][2]string{group[i], right} {
					w.textCell(c1, bg, "", pair[0], 17, false, muted)
					w.textCell(c2, bg, "", pair[1], 17, true, ink)
				}
				w.ss(`</w:tr>`)
			}
		}
		w.ss(`</w:tbl>`)
	}
	w.ss(`<w:p><w:r><w:br w:type="page"/></w:r></w:p>`)
}

func (w *docxWriter) buildBlocks(blocks []Block) {
	for i, blk := range blocks {
		spacer := 120
		switch blk.Kind {
		case KindPageBreak:
			w.ss(`<w:p><w:r><w:br w:type="page"/></w:r></w:p>`)
			spacer = 0
		case KindHeading:
			pal, acc := w.pal, hex6(w.pal.Accent)
			if blk.Chapter != "" || blk.Sub != "" {
				hasCh := blk.Chapter != ""
				w.p(220, 50, 0, `<w:keepNext/>`,
					dRun{pick(hasCh, padStr(blk.Chapter, " ", " "), "■ "), 16, true, pick(hasCh, "FFFFFF", acc), pick(hasCh, hex6(pal.heroBg()), "")},
					dRun{pick(hasCh, "  ", ""), 16, false, acc, ""},
					dRun{blk.Sub, 17, true, acc, ""},
				)
			}
			w.p(0, 140, 0, `<w:pStyle w:val="Heading1"/><w:keepNext/><w:pBdr><w:bottom w:val="single" w:sz="12" w:space="5" w:color="`+acc+`"/></w:pBdr>`, dRun{blk.Text, 28, true, hex6(pal.Ink), ""})
			spacer = 0
		case KindPara:
			w.p(0, 130, 310, "", dRun{blk.Text, 19, false, hex6(w.pal.InkSoft), ""})
			spacer = 0
		case KindNote:
			w.writeNotes(blk.Notes)
			spacer = 0
		case KindMetrics:
			w.writeMetrics(blk.Items, false)
		case KindBars:
			w.writeBarsBlock(blk)
		case KindTable:
			w.writeTable(blk)
		case KindChart:
			w.writeChart(i, blk)
		case KindTimeline:
			w.writeTimeline(blk)
		case KindCallout:
			w.accentCard(blk.Tone, [4]int{130, 200, 130, 180}, func(toneHex string) {
				w.p(0, 60, 0, "", dRun{"●  " + blk.Text, 20, true, toneHex, ""})
				if blk.Sub != "" {
					w.p(0, 0, 280, "", dRun{blk.Sub, 18, false, hex6(w.pal.InkSoft), ""})
				}
			})
		case KindFindings:
			w.writeFindings(blk)
			spacer = 100
		case KindKeyValues:
			w.writeKeyValues(blk)
		}
		if spacer > 0 {
			w.writeSpacer(spacer)
		}
	}
}

func (w *docxWriter) writeNotes(notes []string) {
	if len(notes) == 0 {
		return
	}
	extra := `<w:pBdr><w:left w:val="single" w:sz="18" w:space="8" w:color="` + hex6(w.pal.Accent.Mix(White, 0.40)) + `"/></w:pBdr><w:shd w:val="clear" w:color="auto" w:fill="` + hex6(w.pal.Surface) + `"/><w:ind w:left="140" w:right="80"/>`
	muted := hex6(w.pal.InkMuted)
	for _, note := range notes {
		w.p(40, 80, 260, extra, dRun{note, 16, false, muted, ""})
	}
}

func (w *docxWriter) writeMetrics(items []MetricItem, compact bool) {
	if len(items) == 0 {
		return
	}
	pal, perRow := w.pal, metricCols(len(items))
	cellW, muted, valSz := docxContentW/perRow, hex6(pal.InkMuted), pick(compact, 32, 38)
	bd := docxBdr{4, hex6(pal.Border)}
	bdrs := [6]docxBdr{bd, bd, bd, bd, {}, {6, hex6(pal.BorderSoft)}}
	for start := 0; start < len(items); start += perRow {
		row := items[start:min(start+perRow, len(items))]
		var cols [5]int
		for i := range row {
			cols[i] = cellW
		}
		w.openTbl(docxContentW, bdrs, [4]int{130, 140, 120, 130}, cols[:len(row)]...)
		w.ss(trSplit)
		for _, it := range row {
			topCol, valCol := pal.metricColors(it.Tone)
			w.openCell(cellW, "FFFFFF", "", `<w:tcBorders><w:top w:val="single" w:sz="24" w:space="0" w:color="`+hex6(topCol)+`"/></w:tcBorders>`)
			w.p(0, 50, 0, "", dRun{it.Label, 16, true, muted, ""})
			w.p(0, 40, 0, "", dRun{it.Value, valSz, true, hex6(valCol), ""}, dRun{padStr(it.Unit, " ", ""), 17, false, muted, ""})
			if it.Delta != "" {
				w.p(20, 30, 0, "", dRun{padStr(it.Delta, " ", " "), 15, true, hex6(pal.tone(it.Tone)), hex6(pal.Tint(it.Tone, 0.88))})
			}
			if it.Hint != "" {
				w.p(0, 0, 0, "", dRun{it.Hint, 15, false, muted, ""})
			}
			w.ss(`</w:tc>`)
		}
		w.ss(`</w:tr></w:tbl>`)
	}
}

func (w *docxWriter) writeBarsBlock(blk Block) {
	if len(blk.Bars) == 0 {
		return
	}
	pal := w.pal
	shown, _ := capSlice(blk.Bars, blk.MaxRows)
	maxTotal := barMaxTotal(shown)
	if blk.Text != "" {
		w.p(40, 80, 0, `<w:keepNext/>`, dRun{"▌ ", 17, true, hex6(pal.Accent), ""}, dRun{blk.Text, 18, true, hex6(pal.Ink), ""})
	}
	const lblW, barW, valW = 2400, 5466, 2000
	trackHex, ink, inkSoft := hex6(pal.SurfaceAlt), hex6(pal.Ink), hex6(pal.InkSoft)
	w.openTbl(docxContentW, boxBdr(hex6(pal.Border), hex6(pal.BorderSoft)), [4]int{90, 130, 90, 130}, lblW, barW, valW)
	for _, row := range shown {
		barHex := hex6(pal.barColor(row.Tone))
		w.ss(trSplit)
		w.openCell(lblW, "", "center", "")
		w.p(0, 0, 0, "", dRun{pick(row.Mark, "● ", ""), 15, true, barHex, ""}, dRun{row.Label, 17, row.Mark, pick(row.Mark, ink, inkSoft), ""})
		w.ss(`</w:tc>`)
		w.openCell(barW, "", "center", "")
		innerW := barW - 260
		fillW := min(int(math.Round(float64(innerW)*barFrac(row, maxTotal))), innerW)
		if row.Value > 0 && fillW < 140 {
			fillW = 140
		}
		var segW [2]int
		var segFill [2]string
		nSeg := 0
		if fillW > 0 {
			segW[nSeg], segFill[nSeg], nSeg = fillW, barHex, nSeg+1
		}
		if innerW-fillW > 0 {
			segW[nSeg], segFill[nSeg], nSeg = innerW-fillW, trackHex, nSeg+1
		}
		w.openTbl(innerW, [6]docxBdr{}, [4]int{}, segW[:nSeg]...)
		w.ss(`<w:tr><w:trPr><w:trHeight w:val="140" w:hRule="exact"/></w:trPr>`)
		for i := 0; i < nSeg; i++ {
			w.openCell(segW[i], segFill[i], "", "")
			w.ss(`<w:p><w:pPr><w:spacing w:before="0" w:after="0"/></w:pPr></w:p></w:tc>`)
		}
		w.ss(`</w:tr></w:tbl>`)
		if row.Hint != "" {
			w.p(40, 0, 0, "", dRun{row.Hint, 14, false, hex6(pal.InkMuted), ""})
		} else {
			w.ss(tinyPara)
		}
		w.ss(`</w:tc>`)
		w.textCell(valW, "", `<w:jc w:val="right"/>`, row.Display, 17, true, pick(row.Mark, barHex, ink))
		w.ss(`</w:tr>`)
	}
	w.ss(`</w:tbl>`)
	w.trailingNotes(blk.Notes)
}

func (w *docxWriter) writeTable(blk Block) {
	if len(blk.Cols) == 0 {
		return
	}
	pal, widths := w.pal, docxColWidths(blk.Cols, docxContentW)
	alignXML := [3]string{`<w:jc w:val="left"/>`, `<w:jc w:val="right"/>`, `<w:jc w:val="center"/>`}
	bd, softBd, headBg, zebraBg := hex6(pal.Border), hex6(pal.BorderSoft), hex6(pal.heroAlt()), hex6(pal.Surface)
	w.openTbl(docxContentW, [6]docxBdr{{4, headBg}, {4, bd}, {6, bd}, {4, bd}, {4, softBd}, {}}, [4]int{95, 130, 95, 130}, widths...)
	w.ss(`<w:tr><w:trPr><w:cantSplit/><w:tblHeader/></w:trPr>`)
	for i, c := range blk.Cols {
		w.textCell(widths[i], headBg, alignXML[c.Align], c.Title, 17, true, "FFFFFF")
	}
	w.ss(`</w:tr>`)
	rows, capped := capSlice(blk.Rows, blk.MaxRows)
	ink, inkSoft := hex6(pal.Ink), hex6(pal.InkSoft)
	for rIdx, row := range rows {
		fill := pick(rIdx%2 == 1, zebraBg, "FFFFFF")
		w.ss(trSplit)
		for i, c := range blk.Cols {
			val := ""
			if i < len(row) {
				val = row[i]
			}
			w.textCell(widths[i], fill, alignXML[c.Align], val, 17, i == 0, pick(i == 0, ink, inkSoft))
		}
		w.ss(`</w:tr>`)
	}
	if (capped || blk.MaxRows == 0) && blk.Text != "" {
		w.ss(trSplit)
		w.openCell(docxContentW, hex6(pal.SurfaceAlt), "", `<w:gridSpan w:val="`+strconv.Itoa(len(blk.Cols))+`"/>`)
		w.p(0, 0, 0, "", dRun{blk.Text, 15, false, hex6(pal.InkMuted), ""})
		w.ss(`</w:tc></w:tr>`)
	}
	w.ss(`</w:tbl>`)
}

func (w *docxWriter) writeChart(blockIdx int, blk Block) {
	if len(blk.Series) == 0 {
		return
	}
	pre, ok := w.preRendered[blockIdx]
	if !ok {
		pre.png, pre.w, pre.h, pre.err = renderChartPNG(w.fonts, w.pal, blk)
	}
	if pre.err == nil && len(pre.png) > 0 && pre.w > 0 && pre.h > 0 {
		id := len(w.images) + 1
		relID := fmt.Sprintf("rIdImg%d", id)
		w.images = append(w.images, docxImage{relID, fmt.Sprintf("media/chart%d.png", id), pre.png})
		const cx = int64(6264000)
		cy := int64(math.Round(float64(cx) * float64(pre.h) / float64(pre.w)))
		fmt.Fprintf(&w.body,
			`<w:p><w:pPr><w:keepNext/><w:jc w:val="center"/><w:spacing w:before="40" w:after="60"/></w:pPr><w:r><w:drawing><wp:inline distT="0" distB="0" distL="0" distR="0"><wp:extent cx="%d" cy="%d"/><wp:effectExtent l="0" t="0" r="0" b="0"/><wp:docPr id="%d" name="Chart %d"/><wp:cNvGraphicFramePr><a:graphicFrameLocks xmlns:a="`+dmlNS+`" noChangeAspect="1"/></wp:cNvGraphicFramePr><a:graphic xmlns:a="`+dmlNS+`"><a:graphicData uri="`+picNS+`"><pic:pic xmlns:pic="`+picNS+`"><pic:nvPicPr><pic:cNvPr id="%d" name="chart%d.png"/><pic:cNvPicPr/></pic:nvPicPr><pic:blipFill><a:blip r:embed="%s"/><a:stretch><a:fillRect/></a:stretch></pic:blipFill><pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="%d" cy="%d"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`,
			cx, cy, id, id, id, id, relID, cx, cy)
		w.writeNotes(blk.Notes)
		return
	}
	cols := []Col{{Width: 0.22}}
	for _, s := range blk.Series {
		cols = append(cols, Col{Title: s.Name, Width: 0.78 / float64(len(blk.Series)), Align: AlignRight})
	}
	rows := make([][]string, len(blk.XLabels))
	for i, lbl := range blk.XLabels {
		r := make([]string, len(blk.Series)+1)
		r[0] = lbl
		for j, s := range blk.Series {
			r[j+1] = "0"
			if i < len(s.Values) {
				r[j+1] = trimFloat(s.Values[i])
			}
		}
		rows[i] = r
	}
	w.writeTable(Table(cols, rows))
	w.trailingNotes(blk.Notes)
}

func (w *docxWriter) writeTimeline(blk Block) {
	if len(blk.Points) == 0 {
		return
	}
	pal := w.pal
	const timeW, labelW, valW = 2100, 5266, 2500
	muted, surf, ink := hex6(pal.InkMuted), hex6(pal.Surface), hex6(pal.Ink)
	w.openTbl(docxContentW, boxBdr(hex6(pal.Border), hex6(pal.BorderSoft)), [4]int{95, 140, 95, 140}, timeW, labelW, valW)
	for idx, pt := range sortedTimeline(blk.Points) {
		fill, toneHex := pick(idx%2 == 1, surf, "FFFFFF"), hex6(pal.timelineColor(pt.Tone))
		w.ss(trSplit)
		w.textCell(timeW, fill, "", pt.At.In(util.Location()).Format("01-02 15:04"), 16, false, muted)
		w.openCell(labelW, fill, "center", "")
		w.p(0, 0, 0, "", dRun{"●  ", 17, true, toneHex, ""}, dRun{pt.Label, 18, true, ink, ""})
		w.ss(`</w:tc>`)
		w.openCell(valW, fill, "center", "")
		w.p(0, 0, 0, `<w:jc w:val="right"/>`, dRun{padStr(pt.Value, " ", " "), 15, true, toneHex, hex6(pal.Tint(pt.Tone, 0.90))})
		w.ss(`</w:tc></w:tr>`)
	}
	w.ss(`</w:tbl>`)
	w.trailingNotes(blk.Notes)
}

func (w *docxWriter) writeFindings(blk Block) {
	pal, softBd := w.pal, hex6(w.pal.BorderSoft)
	const numW = 680
	bodyW, ink, inkSoft := docxContentW-numW, hex6(pal.Ink), hex6(pal.InkSoft)
	for i, f := range blk.Findings {
		toneCol := pal.findingColor(f.Tone)
		toneHex := hex6(toneCol)
		w.openTbl(docxContentW, accentBdr(24, toneHex, softBd), [4]int{110, 130, 110, 140}, numW, bodyW)
		w.ss(trSplit)
		w.openCell(numW, "FFFFFF", "top", "")
		w.p(10, 0, 0, `<w:jc w:val="center"/>`, dRun{fmt.Sprintf(" %02d ", i+1), 16, true, toneHex, hex6(toneCol.Tint(0.87))})
		w.ss(`</w:tc>`)
		w.openCell(bodyW, "FFFFFF", "", "")
		if f.Title != "" {
			w.p(0, 50, 0, "", dRun{f.Title, 19, true, ink, ""})
		}
		if f.Body != "" {
			w.p(0, 0, 275, "", dRun{f.Body, 17, false, inkSoft, ""})
		}
		w.ss(`</w:tc></w:tr></w:tbl>`)
		if i < len(blk.Findings)-1 {
			w.writeSpacer(80)
		}
	}
}

func (w *docxWriter) writeKeyValues(blk Block) {
	if len(blk.Pairs) == 0 {
		return
	}
	pal := w.pal
	const keyW = 3100
	valW, surf, muted, ink := docxContentW-keyW, hex6(pal.Surface), hex6(pal.InkMuted), hex6(pal.Ink)
	w.openTbl(docxContentW, boxBdr(hex6(pal.Border), hex6(pal.BorderSoft)), [4]int{95, 140, 95, 140}, keyW, valW)
	for i, kv := range blk.Pairs {
		fill := pick(i%2 == 0, surf, "FFFFFF")
		w.ss(trSplit)
		w.textCell(keyW, fill, "", kv[0], 17, false, muted)
		w.textCell(valW, fill, "", kv[1], 17, true, ink)
		w.ss(`</w:tr>`)
	}
	w.ss(`</w:tbl>`)
}

func docxColWidths(cols []Col, total int) []int {
	fracs, fixedSum := colFractions(cols)
	out, sum := make([]int, len(cols)), 0
	for i, frac := range fracs {
		if fixedSum > 1 {
			frac /= fixedSum
		}
		out[i] = max(int(math.Round(float64(total)*frac)), 500)
		sum += out[i]
	}
	if len(out) > 0 && sum != total {
		out[len(out)-1] += total - sum
	}
	return out
}

func xmlEsc(s string) string {
	var b bytes.Buffer
	b.Grow(len(s))
	writeEscaped(&b, s, &xmlEscTab, true)
	return b.String()
}

func docxContentTypes(hasPNG bool) string {
	const wml = "application/vnd.openxmlformats-officedocument.wordprocessingml."
	return xmlDecl + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/>` +
		pick(hasPNG, `<Default Extension="png" ContentType="image/png"/>`, "") +
		`<Override PartName="/word/document.xml" ContentType="` + wml + `document.main+xml"/><Override PartName="/word/styles.xml" ContentType="` + wml + `styles+xml"/><Override PartName="/word/header1.xml" ContentType="` + wml + `header+xml"/><Override PartName="/word/footer1.xml" ContentType="` + wml + `footer+xml"/><Override PartName="/docProps/core.xml" ContentType="application/vnd.openxmlformats-package.core-properties+xml"/><Override PartName="/docProps/app.xml" ContentType="application/vnd.openxmlformats-officedocument.extended-properties+xml"/></Types>`
}

const (
	docxRootRels = xmlDecl + `<Relationships xmlns="` + pkgRelNS + `"><Relationship Id="rId1" Type="` + relNS + `/officeDocument" Target="word/document.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties" Target="docProps/core.xml"/><Relationship Id="rId3" Type="` + relNS + `/extended-properties" Target="docProps/app.xml"/></Relationships>`
	docxAppProps = xmlDecl + `<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"><Application>PHISHGUARD</Application></Properties>`
)

func docxCoreProps(info PDFInfo, spec CoverSpec) string {
	now := time.Now().UTC().Format(time.RFC3339)
	return fmt.Sprintf(xmlDecl+`<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"><dc:title>%s</dc:title><dc:subject>%s</dc:subject><dc:creator>%s</dc:creator><dcterms:created xsi:type="dcterms:W3CDTF">%s</dcterms:created><dcterms:modified xsi:type="dcterms:W3CDTF">%s</dcterms:modified></cp:coreProperties>`,
		xmlEsc(orDefault(info.Title, spec.Title)), xmlEsc(orDefault(info.Subject, spec.Subtitle)), xmlEsc(orDefault(info.Author, "PHISHGUARD")), now, now)
}

func docxStyles(pal Palette) string {
	return fmt.Sprintf(xmlDecl+`<w:styles xmlns:w="`+wMainNS+`"><w:docDefaults><w:rPrDefault><w:rPr>`+wFonts+`<w:color w:val="%s"/><w:sz w:val="19"/><w:szCs w:val="19"/></w:rPr></w:rPrDefault><w:pPrDefault><w:pPr><w:spacing w:after="100" w:line="280" w:lineRule="auto"/></w:pPr></w:pPrDefault></w:docDefaults><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style><w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:basedOn w:val="Normal"/><w:pPr><w:keepNext/><w:outlineLvl w:val="0"/></w:pPr><w:rPr><w:b/><w:bCs/><w:color w:val="%s"/><w:sz w:val="28"/><w:szCs w:val="28"/></w:rPr></w:style></w:styles>`,
		hex6(pal.InkSoft), hex6(pal.Ink))
}

func docxHeader(chrome Chrome, pal Palette) string {
	var dw docxWriter
	const leftW = 6600
	dw.ss(xmlDecl, `<w:hdr xmlns:w="`, wMainNS, `">`)
	dw.openTbl(docxContentW, [6]docxBdr{2: {4, hex6(pal.BorderSoft)}}, [4]int{0, 0, 60, 0}, leftW, docxContentW-leftW)
	dw.ss(`<w:tr>`)
	dw.textCell(leftW, "", "", "▌ "+chrome.Title, 15, true, hex6(pal.InkSoft))
	dw.textCell(docxContentW-leftW, "", `<w:jc w:val="right"/>`, chrome.Right, 15, false, hex6(pal.InkMuted))
	dw.ss(`</w:tr></w:tbl>`, tinyPara, `</w:hdr>`)
	return dw.body.String()
}

func docxFooter(chrome Chrome, pal Palette) string {
	var dw docxWriter
	const leftW = 6800
	rightW, muted, inkSoft := docxContentW-leftW, hex6(pal.InkMuted), hex6(pal.InkSoft)
	prefix, suffix := "Page ", ""
	if chrome.FooterR != "" {
		if pre, suf, ok := strings.Cut(chrome.FooterR, "%d"); ok {
			prefix, suffix = pre, suf
		} else {
			prefix = chrome.FooterR + " "
		}
	}
	rPr := `<w:rPr>` + wFonts + `<w:b/><w:color w:val="` + inkSoft + `"/><w:sz w:val="15"/></w:rPr>`
	field := func(instr string) {
		dw.ss(`<w:r>`, rPr, `<w:fldChar w:fldCharType="begin"/></w:r><w:r>`, rPr, `<w:instrText xml:space="preserve"> `, instr, ` </w:instrText></w:r><w:r>`, rPr, `<w:fldChar w:fldCharType="separate"/></w:r><w:r>`, rPr, `<w:t>1</w:t></w:r><w:r>`, rPr, `<w:fldChar w:fldCharType="end"/></w:r>`)
	}
	dw.ss(xmlDecl, `<w:ftr xmlns:w="`, wMainNS, `">`)
	dw.openTbl(docxContentW, [6]docxBdr{0: {4, hex6(pal.BorderSoft)}}, [4]int{70, 0, 0, 0}, leftW, rightW)
	dw.ss(`<w:tr>`)
	dw.textCell(leftW, "", "", chrome.FooterL, 15, false, muted)
	dw.openCell(rightW, "", "", "")
	dw.ss(`<w:p><w:pPr><w:jc w:val="right"/><w:spacing w:before="0" w:after="0"/></w:pPr>`)
	dw.writeRun(prefix, 15, false, muted, "")
	field("PAGE")
	dw.writeRun(" / ", 15, false, muted, "")
	field("NUMPAGES")
	dw.writeRun(suffix, 15, false, muted, "")
	dw.ss(`</w:p></w:tc></w:tr></w:tbl>`, tinyPara, `</w:ftr>`)
	return dw.body.String()
}
