package report

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func testFonts(t *testing.T) *Fonts {
	t.Helper()
	fonts, err := DiscoverFonts("")
	if err != nil {
		t.Skipf("no usable font on this platform: %v", err)
	}
	return fonts
}

func sampleSpecAndBlocks() (CoverSpec, []Block, Chrome) {
	chrome := Chrome{Title: "2026 Q1 钓鱼邮件演练", Right: "总部", FooterL: "PHISHGUARD · 2026-09-21", FooterR: "第", CoverTag: "演练报告"}
	spec := CoverSpec{
		Brand: "PHISHGUARD", Title: "2026 年第一季度钓鱼邮件演练", Subtitle: "凭据窃取模拟", Org: "总部",
		Window: "2026-03-02 — 2026-03-06", Verdict: "风险等级：中", Tone: ToneWarning,
		Headline:    "本次演练 320 名员工中有 86 人点击了钓鱼链接，23 人提交了凭据。",
		KPIs:        []MetricItem{{Label: "投递", Value: "318", Unit: "人"}, {Label: "点击", Value: "86", Unit: "人", Tone: ToneWarning}},
		FunnelTitle: "转化漏斗",
		Funnel: []Bar{
			{Label: "投递", Value: 320, Total: 320, Display: "320 / 320 100%"},
			{Label: "点击", Value: 86, Total: 320, Display: "86 / 320 27.5%", Tone: ToneWarning},
			{Label: "提交", Value: 23, Total: 320, Display: "23 / 320 7.2%", Tone: ToneDanger},
		},
		Facts:         [][2]string{{"邮件主题", "【财务部】报销确认"}, {"目标范围", "5 个部门 · 320 人"}},
		Meta:          [][2]string{{"生成时间", "2026-03-09 10:12"}, {"生成者", "admin"}},
		ReportNoLabel: "报告编号", ReportNo: "PG-2026Q1-003",
	}
	blocks := []Block{
		Heading("执行摘要", "本次演练的关键结论"),
		Para("演练以「财务报销单据确认」为主题，向 320 名员工投递了追踪链接邮件，未收集真实凭据。"),
		Metrics(
			MetricItem{Label: "投递成功", Value: "318", Unit: "人", Hint: "失败 2 人"},
			MetricItem{Label: "打开邮件", Value: "204", Unit: "人", Delta: "+12%", Tone: ToneAccent},
			MetricItem{Label: "点击链接", Value: "86", Unit: "人", Tone: ToneWarning},
			MetricItem{Label: "提交凭据", Value: "23", Unit: "人", Tone: ToneDanger},
		),
		Findings(
			Finding{Title: "点击率高于历史均值", Body: "本次点击率 27.5%，高于过去均值 18.2%。", Tone: ToneWarning},
			Finding{Title: "财务部风险最集中", Body: "财务部 32 人中 14 人点击（43.8%）。", Tone: ToneDanger},
		),
		Heading("攻击链路", "从投递到凭据提交"),
		Chart([]Series{
			{Name: "打开", Color: Light.Series[1], Values: []float64{30, 96, 44, 22, 12}},
			{Name: "点击", Color: Light.Series[0], Values: []float64{6, 41, 21, 11, 7}},
			{Name: "提交", Color: Light.Series[3], Values: []float64{0, 9, 7, 4, 3}, Dashed: true},
		}, []string{"3-02", "3-03", "3-04", "3-05", "3-06"}, "统计口径：按首次触达时间计入。"),
		Timeline([]TimelinePoint{
			{At: time.Date(2026, 3, 2, 9, 4, 0, 0, time.Local), Label: "首个点击", Value: "4 分钟", Tone: ToneWarning},
			{At: time.Date(2026, 3, 2, 9, 37, 0, 0, time.Local), Label: "首个提交", Value: "37 分钟", Tone: ToneDanger},
		}),
		Heading("部门分布", "按组织维度的风险分布"),
		Bars(
			Bar{Label: "财务部", Value: 14, Total: 32, Display: "43.8%", Tone: ToneDanger, Mark: true, Hint: "高于均值 1.6 倍"},
			Bar{Label: "法务部", Value: 0, Total: 9, Display: "0%", Tone: ToneSuccess},
		),
		Table([]Col{{Title: "部门", Width: 0.4}, {Title: "点击", Width: 0.3, Align: AlignRight}, {Title: "状态", Width: 0.3, Align: AlignCenter}},
			[][]string{{"财务部", "14", "高风险"}, {"法务部", "0", "低风险"}}),
		Callout(ToneDanger, "23 名员工提交了凭据", "建议在 24 小时内完成强制改密。"),
		KeyValues([2]string{"提交人数", "23 人"}, [2]string{"平均交互时长", "18.4 秒"}),
		Note("附录只列出前 200 行。", "日期分桶按 UTC+08:00 计算。"),
	}
	return spec, blocks, chrome
}

func renderSample(t *testing.T, sink PageSink) (*Builder, []byte) {
	t.Helper()
	spec, blocks, chrome := sampleSpecAndBlocks()
	b, err := NewBuilder(sink, testFonts(t), Light, chrome)
	if err != nil {
		t.Fatalf("new builder: %v", err)
	}
	b.Cover(spec)
	b.Add(blocks...)
	return b, b.Finish(PDFInfo{Title: spec.Title, Author: "PHISHGUARD", Subject: spec.Subtitle})
}

func TestRenderAllFormatsAndPDFStructure(t *testing.T) {
	pdfB, pdf := renderSample(t, NewPDFSink())
	if len(pdf) < 4096 || pdfB.PageCount() < 2 || pdfB.PageCount() > 12 {
		t.Fatalf("unexpected pdf size=%d pages=%d", len(pdf), pdfB.PageCount())
	}
	if m := pdfB.MissingGlyphs(); m != "" {
		t.Fatalf("missing glyphs: %s", m)
	}
	svgB, svg := renderSample(t, NewSVGSink(Light.SurfaceAlt, Light.Border))
	if len(svg) < 4096 || pdfB.PageCount() != svgB.PageCount() {
		t.Fatalf("svg mismatch: len=%d pdfPages=%d svgPages=%d", len(svg), pdfB.PageCount(), svgB.PageCount())
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.7\n")) || !bytes.HasSuffix(pdf, []byte("%%EOF\n")) {
		t.Fatal("invalid PDF header/EOF")
	}
	for _, bad := range []string{"/FontFile", "/FontFile2", "/FontFile3", "/Type /Font"} {
		if bytes.Contains(pdf, []byte(bad)) {
			t.Fatalf("pdf should not embed font program %s", bad)
		}
	}
	if !bytes.Contains(pdf, []byte("/Subtype /Form")) || !bytes.Contains(pdf, []byte("/Type /Catalog /Pages 2 0 R")) {
		t.Fatal("missing Form XObject or Catalog")
	}
	idx := bytes.LastIndex(pdf, []byte("startxref\n"))
	var xrefOff, count int
	if idx < 0 || func() bool { _, err := fmt.Sscanf(string(pdf[idx+10:]), "%d", &xrefOff); return err != nil }() ||
		xrefOff <= 0 || xrefOff >= len(pdf) || !bytes.HasPrefix(pdf[xrefOff:], []byte("xref\n")) {
		t.Fatalf("bad startxref offset %d", xrefOff)
	}
	lines := strings.Split(string(pdf[xrefOff:]), "\n")
	if _, err := fmt.Sscanf(lines[1], "0 %d", &count); err != nil || count < 4 {
		t.Fatalf("bad xref count: %q", lines[1])
	}
	entryRe := regexp.MustCompile(`^(\d{10}) (\d{5}) ([nf]) $`)
	for i := 1; i < count; i++ {
		m := entryRe.FindStringSubmatch(lines[i+2])
		if m == nil {
			t.Fatalf("bad xref entry %d: %q", i, lines[i+2])
		}
		if m[3] == "n" {
			off, _ := strconv.Atoi(m[1])
			if !bytes.HasPrefix(pdf[off:], []byte(fmt.Sprintf("%d 0 obj", i))) {
				t.Fatalf("obj %d offset %d mismatch", i, off)
			}
		}
	}
	spec, blocks, chrome := sampleSpecAndBlocks()
	spec.Subtitle = `<script>alert(1)</script>`
	html, err := RenderHTML(spec, blocks, chrome, PDFInfo{}, Light, HTMLOptions{Lang: "en-US"})
	if err != nil || !bytes.Contains(html, []byte("<!DOCTYPE html>")) || !bytes.Contains(html, []byte("chart-svg")) || bytes.Contains(html, []byte("<script>")) {
		t.Fatalf("HTML render/escaping failed: err=%v", err)
	}
	docx, err := RenderDOCX(spec, blocks, chrome, PDFInfo{}, Light, testFonts(t))
	if err != nil {
		t.Fatalf("DOCX render failed: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(docx), int64(len(docx)))
	if err != nil {
		t.Fatalf("invalid DOCX zip: %v", err)
	}
	hasChart := false
	for _, f := range zr.File {
		if f.Name == "word/media/chart1.png" {
			hasChart = true
		}
		if strings.HasSuffix(f.Name, ".xml") {
			rc, _ := f.Open()
			err = xml.NewDecoder(rc).Decode(new(any))
			_ = rc.Close()
			if err != nil {
				t.Fatalf("malformed XML %s: %v", f.Name, err)
			}
		}
	}
	if !hasChart {
		t.Fatal("DOCX missing embedded chart PNG")
	}
}

func TestGlyphOutlinesShareAcrossSizes(t *testing.T) {
	b, err := NewBuilder(NewPDFSink(), testFonts(t), Light, Chrome{})
	if err != nil {
		t.Fatalf("new builder: %v", err)
	}
	b.Add(
		Para("同一个字在不同字号下应当共用同一份轮廓。"),
		Heading("测试", "字号与颜色"),
		Metrics(MetricItem{Label: "大号数字", Value: "12345", Tone: ToneAccent}),
	)
	b.Finish(PDFInfo{})
	if n := b.sink.(*pdfSink).GlyphCount(); n < 10 || n > 40 {
		t.Fatalf("expected shared glyph count in [10,40], got %d", n)
	}
}

func TestWrapAndBreakRules(t *testing.T) {
	p := NewPainter(nullCanvas{}, testFonts(t))
	text := "本次演练共投递 320 封邮件，其中 86 人点击了链接，23 人提交了凭据。"
	strip := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, " ", ""), "\u00a0", "") }
	for w := 40.0; w <= 200; w += 40 {
		lines := p.Wrap(text, sizeSmall, false, w)
		if len(lines) < 2 || strip(strings.Join(lines, "")) != strip(text) {
			t.Fatalf("width %v wrap altered text: %q", w, lines)
		}
		for _, line := range lines {
			for _, r := range line {
				if noBreakBefore(r) {
					t.Fatalf("width %v line starts with punctuation %q", w, line)
				}
				break
			}
		}
	}
	if !strings.Contains(strings.Join(p.Wrap("请联系 security-team@example.com 处理安全问题", sizeSmall, false, 120), " "), "security-team@example.com") {
		t.Fatal("Latin email broken across lines")
	}
	long := strings.Repeat("a-very-long-token@example.com", 3)
	if pieces := p.Wrap(long, sizeSmall, false, 100); len(pieces) < 2 || strings.Join(pieces, "") != long {
		t.Fatalf("long token break failed: %q", pieces)
	}
}

func TestPaginationSplitsAndOrphanGuards(t *testing.T) {
	fonts := testFonts(t)
	p := NewPainter(nullCanvas{}, fonts)
	blk := Para(strings.Repeat("请联系 security-team@example.com 核实该账号的安全问题，", 30))
	slices := 0
	for {
		endY, rest := drawTextPartial(p, Light, blk, marginX, contentWidth, 700, 100)
		slices++
		if rest == nil {
			break
		}
		if endY >= 700 || strings.Contains(rest.Text, "securityteam") {
			t.Fatalf("bad paragraph split endY=%v rest=%q", endY, rest.Text[:min(60, len(rest.Text))])
		}
		blk = *rest
	}
	if slices < 2 {
		t.Fatalf("expected paragraph split, got %d slice(s)", slices)
	}

	for _, tc := range []struct {
		notes []string
		avail float64
	}{{nil, 30}, {[]string{"这是一行很长的对比口径说明文字，用于占用足够的预留高度，从而覆盖注释预留被忽略的情形。"}, 62}} {
		canvas := NewSVGSink(Light.SurfaceAlt, Light.Border).NewPage(pageWidth, pageHeight).(*svgCanvas)
		barBlk := Bars(Bar{Label: "部门", Value: 3, Total: 10, Hint: "提示行"})
		barBlk.Text, barBlk.Notes = "对比", tc.notes
		if endY, rest := drawBarsPartial(NewPainter(canvas, fonts), Light, barBlk, marginX, contentWidth, 700, tc.avail); endY != 700 || rest == nil || strings.Contains(canvas.buf.String(), "<use") {
			t.Fatalf("bars heading orphaned: endY=%v rest=%v", endY, rest)
		}
	}

	fBlk := Findings(
		Finding{Title: "第一条", Body: strings.Repeat("这是一段跨越多页的结论正文。", 120)},
		Finding{Title: "第二条存活", Body: "短正文"},
	)
	endY, rest := drawFindingsPartial(p, Light, fBlk, marginX, contentWidth, pageHeight-marginTop, 160)
	if rest == nil || endY >= pageHeight-marginTop || rest.Findings[0].Title != "" || len(rest.Findings) != 2 || rest.Findings[1].Title != "第二条存活" {
		t.Fatalf("bad finding split: endY=%v rest=%+v", endY, rest)
	}

	b, _ := NewBuilder(NewPDFSink(), fonts, Light, Chrome{})
	rows := make([][]string, 200)
	for i := range rows {
		rows[i] = []string{fmt.Sprintf("row-%d", i), strconv.Itoa(i)}
	}
	b.Add(Table([]Col{{Title: "k", Width: 0.5}, {Title: "v", Width: 0.5, Align: AlignRight}}, rows))
	data := b.Finish(PDFInfo{})
	if b.PageCount() < 2 || bytes.Count(data, []byte("/Type /Page ")) != b.PageCount() {
		t.Fatalf("200-row table pagination mismatch: pages=%d", b.PageCount())
	}
}

func TestHelpersAndSyntheticBold(t *testing.T) {
	for in, want := range map[float64]float64{0: 1, 1: 1, 7: 10, 12: 20, 23: 25, 37: 50, 96: 100, 204: 250} {
		if got := niceStep(in); got != want {
			t.Errorf("niceStep(%v)=%v want %v", in, got, want)
		}
	}
	if Percent(1, 0) != "—" || Percent(1, 4) != "25%" || Thousands(-1234567) != "-1,234,567" {
		t.Fatal("Percent/Thousands formatting failed")
	}
	if !splittable(Table(nil, [][]string{{"a"}, {"b"}})) || !splittable(Para(strings.Repeat("很", 500))) || splittable(Para("短")) || splittable(Bars(Bar{Label: "a"})) {
		t.Fatal("splittable contract failed")
	}
	if _, err := os.Stat(`C:\Windows\Fonts\msyh.ttc`); err == nil {
		if f, err := loadFonts(`C:\Windows\Fonts\msyh.ttc`); err != nil || !f.Synthetic || f.weight(true) != WeightSyntheticBold {
			t.Fatalf("expected synthetic bold fallback: err=%v synth=%v", err, f != nil && f.Synthetic)
		}
	}
}

func TestConcurrentDOCXRenderNoRace(t *testing.T) {
	fonts := testFonts(t)
	spec, blocks, chrome := sampleSpecAndBlocks()
	// Include a second chart block so RenderDOCX triggers concurrent chart goroutines too.
	blocks = append(blocks, Chart([]Series{{Name: "趋势", Color: Light.Series[0], Values: []float64{5, 12, 9}}}, []string{"D1", "D2", "D3"}, ""))
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			data, err := RenderDOCX(spec, blocks, chrome, PDFInfo{Title: spec.Title}, Light, fonts)
			if err != nil {
				errs <- err
				return
			}
			if len(data) < 4096 {
				errs <- fmt.Errorf("unexpected small docx: %d", len(data))
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestWrapLongURLGreedyBreak(t *testing.T) {
	fonts := testFonts(t)
	p := NewPainter(nullCanvas{}, fonts)
	url := "https://portal.example.com/r/abcdef1234567890/verify?token=xyz987654321"
	lines := p.Wrap("访问链接 "+url, 9.5, false, 180)
	if len(lines) < 2 {
		t.Fatalf("expected long URL to wrap into >=2 lines, got %q", lines)
	}
	for _, ln := range lines {
		if ln == "/" || ln == ":" {
			t.Fatalf("breakAtom produced degenerate single-punctuation line %q in %q", ln, lines)
		}
		if w := p.TextWidth(ln, 9.5, false); w > 180.5 {
			t.Fatalf("wrapped line %q exceeded maxWidth=180 (got %.2f)", ln, w)
		}
	}
}

func TestPDFSyntheticBoldSetsStrokeColor(t *testing.T) {
	doc := newPDFDoc()
	page := doc.newPage(200, 100)
	var outline Path
	outline.MoveTo(0, 0)
	outline.LineTo(1, 0)
	outline.LineTo(1, 1)
	outline.Close()

	// Emit a dark red stroke first, then draw a white synthetic-bold glyph.
	page.Stroke(outline, Color{R: 255, G: 0, B: 0}, 1)
	page.DrawGlyph(GlyphKey{GID: 42, Weight: WeightSyntheticBold}, outline, 10, 20, 12, Color{R: 255, G: 255, B: 255})

	stream := string(page.buf)
	if !strings.Contains(stream, "q 1.0000 1.0000 1.0000 RG ") {
		t.Fatalf("expected synthetic bold DrawGlyph to emit matching white stroke color RG inside q...Q, got stream:\n%s", stream)
	}
}
