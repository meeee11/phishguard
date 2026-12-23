package report

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"fishtool/internal/doctime"
	"fishtool/internal/redact"
	"fishtool/internal/report"
	"fishtool/internal/store"
	"fishtool/internal/util"
	"fishtool/pkg/i18n"
)

type Format int

const (
	FormatPDF Format = iota
	FormatSVG
	FormatHTML
	FormatDOCX
)

type Submission struct {
	Email, DisplayName, Company, Department, SubmittedAt string
	Fields                                               map[string]string
}

type Comparison struct {
	Label                           string
	OpenRate, ClickRate, SubmitRate float64
}

type Data struct {
	Campaign                                                  store.Campaign
	Funnel                                                    store.CampaignFunnel
	OrgUnits                                                  []store.OrgUnitStat
	LinkStats                                                 []store.PageLinkStat
	Stats                                                     []store.TargetStats
	Labels                                                    map[string]map[string]int
	Extents                                                   map[string]store.EventExtent
	Daily                                                     []store.StageDayCount
	Submissions                                               []Submission
	Drops                                                     map[string]int
	Previous                                                  *Comparison
	TemplateName, SiteName, GeneratedBy, DataCutoff, ReportNo string
	GeneratedAt                                               time.Time
	MaxAppendixRows                                           int
	DirectLinkClicks                                          int
	HasDirectLinkClicks                                       bool
}

type Result struct {
	Bytes               []byte
	Pages               int
	Filename, GlyphGaps string
}

func Build(ctx context.Context, d Data, format Format) (Result, error) {
	tr := func(key string) string { return i18n.T(ctx, key) }
	doc := &document{data: d, tr: tr}
	doc.compose()
	info := report.PDFInfo{Title: d.Campaign.Name, Author: d.GeneratedBy, Subject: tr("report.doc_subject"), Creator: "PHISHGUARD", Producer: "PHISHGUARD"}
	chrome := report.Chrome{Title: d.Campaign.Name, Right: d.Campaign.OrgName, FooterL: tr("report.footer_source") + " " + d.DataCutoff, FooterR: tr("report.footer_page")}
	filename, fontOverride := SafeFilename(d.Campaign.Name), os.Getenv("PHISHGUARD_REPORT_FONT")

	if format == FormatHTML {
		lang := "zh-CN"
		if i18n.Lang(ctx) == i18n.EN {
			lang = "en-US"
		}
		out, err := report.RenderHTML(doc.spec, doc.blocks, chrome, info, report.Light, report.HTMLOptions{Lang: lang, PrintLabel: tr("report.html_print_btn")})
		return Result{Bytes: out, Pages: 1, Filename: filename}, err
	}
	if format == FormatDOCX {
		fonts, _ := report.DiscoverFonts(fontOverride)
		out, err := report.RenderDOCX(doc.spec, doc.blocks, chrome, info, report.Light, fonts)
		return Result{Bytes: out, Pages: 1, Filename: filename}, err
	}
	fonts, err := report.DiscoverFonts(fontOverride)
	if err != nil {
		return Result{}, err
	}
	var sink report.PageSink = report.NewPDFSink()
	if format == FormatSVG {
		sink = report.NewSVGSink(report.Light.SurfaceAlt, report.Light.Border)
	}
	builder, err := report.NewBuilder(sink, fonts, report.Light, chrome)
	if err != nil {
		return Result{}, err
	}
	builder.Cover(doc.spec)
	builder.Add(doc.blocks...)
	return Result{Bytes: builder.Finish(info), Pages: builder.PageCount(), Filename: filename, GlyphGaps: builder.MissingGlyphs()}, nil
}

type document struct {
	data                    Data
	tr                      func(string) string
	blocks                  []report.Block
	spec                    report.CoverSpec
	sortedUnitsCached       bool
	sortedUnits             []store.OrgUnitStat
	windowCached            bool
	windowFirst, windowLast doctime.Instant
}

func (doc *document) compose() {
	d, tr, f := doc.data, doc.tr, doc.data.Funnel
	window := ""
	if first, last := doc.sendWindow(); first.Valid() {
		window = fmt.Sprintf("%s %s — %s", tr("report.window_label"), formatInstant(first), formatInstant(last))
	}
	scope := fmt.Sprintf(tr("report.scope_people"), f.TargetTotal)
	if len(d.OrgUnits) > 0 {
		scope += " · " + fmt.Sprintf(tr("report.scope_units"), len(d.OrgUnits))
	}
	delivery := tr("report.delivery_immediate")
	if d.Campaign.SendBatchSize > 0 && d.Campaign.SendIntervalSeconds > 0 {
		delivery = fmt.Sprintf(tr("report.delivery_plan"), d.Campaign.SendBatchSize, humanDuration(time.Duration(d.Campaign.SendIntervalSeconds)*time.Second, tr))
	}
	base := doc.rateBase()
	vTone := thresholdTone(doc.rate(f.Submitted, base), 0.20, 0.05)
	vLevel := map[report.Tone]string{report.ToneDanger: tr("report.verdict_high"), report.ToneWarning: tr("report.verdict_medium")}[vTone]
	if vLevel == "" {
		vLevel = tr("report.verdict_low")
	}

	bar := func(k string, n int, tone report.Tone) report.Bar {
		return report.Bar{Label: tr(k), Value: float64(n), Total: float64(f.TargetTotal), Display: fraction(n, f.TargetTotal), Tone: tone}
	}
	funnel := []report.Bar{
		bar("report.stage_delivered", f.Sent, report.ToneNeutral),
		bar("report.stage_opened", f.Opened, report.ToneAccent),
		bar("report.stage_clicked", f.Clicked, report.ToneWarning),
	}
	if f.Downloaded > 0 {
		funnel = append(funnel, bar("report.stage_downloaded", f.Downloaded, report.ToneRisk))
	}
	funnel = append(funnel, bar("report.stage_submitted", f.Submitted, report.ToneDanger))

	doc.spec = report.CoverSpec{
		Brand: "PHISHGUARD", Title: d.Campaign.Name, Subtitle: tr("report.cover_subtitle"),
		Org: d.Campaign.OrgName, Window: window, Verdict: fmt.Sprintf(tr("report.verdict_chip"), vLevel), Tone: vTone,
		Headline: fmt.Sprintf(tr("report.headline"), f.TargetTotal, f.Clicked, f.Submitted),
		KPIs:     doc.coreMetrics(true), FunnelTitle: tr("report.funnel_title"), Funnel: funnel,
		Facts: [][2]string{
			{tr("report.fact_scope"), scope}, {tr("report.fact_delivery"), delivery},
			{tr("report.fact_template"), orDash(d.TemplateName)}, {tr("report.fact_site"), orDash(d.SiteName)},
		},
		Meta: [][2]string{
			{tr("report.meta_generated_at"), d.GeneratedAt.In(util.Location()).Format("2006-01-02 15:04")},
			{tr("report.meta_generated_by"), orDash(d.GeneratedBy)}, {tr("report.meta_cutoff"), orDash(d.DataCutoff)},
		},
		ReportNoLabel: tr("report.meta_report_no"), ReportNo: d.ReportNo,
	}

	chapter := 0
	addCh := func(eyebrowKey, titleKey string, extra ...report.Block) {
		chapter++
		blk := report.Heading(tr(eyebrowKey), tr(titleKey))
		blk.Chapter = fmt.Sprintf("%02d", chapter)
		doc.blocks = append(doc.blocks, append([]report.Block{blk}, extra...)...)
	}
	addOpt := func(b *report.Block) {
		if b != nil {
			doc.blocks = append(doc.blocks, *b)
		}
	}

	addCh("report.summary_eyebrow", "report.summary_title",
		report.Para(fmt.Sprintf(tr("report.summary_para"), f.TargetTotal, f.Sent, f.Opened, f.Clicked, f.Submitted, doc.ratePercent(f.Submitted, base))),
		doc.summaryMetrics(),
	)
	if fs := doc.findings(); len(fs) > 0 {
		doc.blocks = append(doc.blocks, report.Findings(fs...))
	}
	addOpt(doc.comparisonBlock())

	doc.blocks = append(doc.blocks, report.PageBreak())
	addCh("report.chain_eyebrow", "report.chain_title")
	addOpt(doc.spreadChart())
	addOpt(doc.milestones())

	if len(d.OrgUnits) > 0 {
		addCh("report.dept_eyebrow", "report.dept_title", doc.departmentBlocks()...)
	}
	if ch := doc.channelSection(); len(ch) > 0 {
		addCh("report.channel_eyebrow", "report.channel_title", ch...)
	}
	addCh("report.cred_eyebrow", "report.cred_title", doc.credentialBlocks()...)
	addCh("report.action_eyebrow", "report.action_title", report.Findings(doc.recommendations()...))
	addCh("report.appendix_eyebrow", "report.appendix_title", doc.appendixBlocks()...)
}

func (doc *document) coreMetrics(useDelta bool) []report.MetricItem {
	f, tr, unit := doc.data.Funnel, doc.tr, doc.tr("report.unit_people")
	mk := func(k string, n int, r float64, tone report.Tone) report.MetricItem {
		item := report.MetricItem{Label: tr(k), Value: report.Thousands(n), Unit: unit, Tone: tone}
		if useDelta {
			item.Delta = percent(r)
		} else {
			item.Hint = fmt.Sprintf(tr("report.metric_rate"), percent(r))
		}
		return item
	}
	base := doc.rateBase()
	return []report.MetricItem{
		{Label: tr("report.metric_delivered"), Value: report.Thousands(f.Sent), Unit: unit, Hint: fmt.Sprintf(tr("report.metric_failed"), f.Failed), Tone: report.ToneNeutral},
		mk("report.metric_opened", f.Opened, doc.rate(f.Opened, base), report.ToneAccent),
		mk("report.metric_clicked", f.Clicked, doc.rate(f.Clicked, base), report.ToneWarning),
		mk("report.metric_submitted", f.Submitted, doc.rate(f.Submitted, base), report.ToneDanger),
	}
}

func (doc *document) summaryMetrics() report.Block {
	f, tr, unit := doc.data.Funnel, doc.tr, doc.tr("report.unit_people")
	items := doc.coreMetrics(false)
	if f.Downloaded > 0 {
		items = append(items, report.MetricItem{Label: tr("report.metric_downloaded"), Value: report.Thousands(f.Downloaded), Unit: unit, Hint: fmt.Sprintf(tr("report.metric_rate"), doc.ratePercent(f.Downloaded, doc.rateBase())), Tone: report.ToneDanger})
	}
	if f.QRScanned > 0 {
		items = append(items, report.MetricItem{Label: tr("report.metric_qr"), Value: report.Thousands(f.QRScanned), Unit: unit, Hint: fmt.Sprintf(tr("report.metric_of_clicked"), doc.ratePercent(f.QRScanned, f.Clicked)), Tone: report.ToneRisk})
	}
	return report.Metrics(items...)
}

func (doc *document) comparisonBlock() *report.Block {
	c, f := doc.data.Previous, doc.data.Funnel
	if c == nil {
		return nil
	}
	base := doc.rateBase()
	mk := func(k string, now, prev float64, tone report.Tone) report.Bar {
		return report.Bar{Label: doc.tr(k), Value: now, Total: 1, Tone: tone, Display: delta(now, prev), Hint: fmt.Sprintf(doc.tr("report.compare_was"), percent(prev))}
	}
	b := report.Bars(
		mk("report.stage_opened", doc.rate(f.Opened, base), c.OpenRate, report.ToneAccent),
		mk("report.stage_clicked", doc.rate(f.Clicked, base), c.ClickRate, report.ToneWarning),
		mk("report.stage_submitted", doc.rate(f.Submitted, base), c.SubmitRate, report.ToneDanger),
	)
	b.Text, b.Notes = fmt.Sprintf(doc.tr("report.compare_against"), c.Label), []string{doc.tr("report.compare_note")}
	return &b
}

func (doc *document) findings() []report.Finding {
	d, tr, f := doc.data, doc.tr, doc.data.Funnel
	var out []report.Finding
	add := func(k, body string, tone report.Tone) {
		out = append(out, report.Finding{Title: tr(k), Body: body, Tone: tone})
	}
	base := doc.rateBase()
	clickRate, submitRate := doc.rate(f.Clicked, base), doc.rate(f.Submitted, base)

	if c := d.Previous; c != nil {
		tone := report.ToneAccent
		if clickRate > c.ClickRate+0.03 {
			tone = report.ToneWarning
		} else if clickRate < c.ClickRate-0.03 {
			tone = report.ToneSuccess
		}
		add("report.finding_trend_title", fmt.Sprintf(tr("report.finding_trend_body"), percent(clickRate), percent(c.ClickRate), c.Label, delta(clickRate, c.ClickRate)), tone)
	} else if submitRate > 0 {
		add("report.finding_rate_title", fmt.Sprintf(tr("report.finding_rate_body"), percent(clickRate), percent(submitRate), doc.ratePercent(f.Submitted, f.Clicked)), report.ToneWarning)
	}
	if units := doc.orgUnitsSorted(); len(units) > 1 {
		denom := doc.deptDenom(units[0])
		if wr := doc.rate(units[0].Clicked, denom); wr > clickRate && clickRate > 0 {
			add("report.finding_dept_title", fmt.Sprintf(tr("report.finding_dept_body"), doc.orgLabel(units[0]), units[0].Clicked, denom, percent(wr), wr/clickRate), report.ToneDanger)
		}
	}
	if f.QRScanned > 0 {
		add("report.finding_qr_title", fmt.Sprintf(tr("report.finding_qr_body"), f.QRScanned, doc.ratePercent(f.QRScanned, f.TargetTotal)), report.ToneRisk)
	}
	if f.Downloaded > 0 {
		add("report.finding_download_title", fmt.Sprintf(tr("report.finding_download_body"), f.Downloaded, doc.ratePercent(f.Downloaded, base)), report.ToneDanger)
	}
	if sent, sub := d.Extents["email_sent"], d.Extents["form_submitted"]; sent.First.Valid() && sub.First.Valid() {
		if v := humanDuration(sub.First.Time.Sub(sent.First.Time), tr); v != "" {
			add("report.finding_speed_title", fmt.Sprintf(tr("report.finding_speed_body"), v), report.ToneWarning)
		}
	}
	if n := d.Drops[store.DropScanner]; n > 0 {
		add("report.finding_noise_title", fmt.Sprintf(tr("report.finding_noise_body"), n), report.ToneAccent)
	}
	return out
}

func (doc *document) spreadChart() *report.Block {
	firstI, lastI := doc.sendWindow()
	if !firstI.Valid() {
		return nil
	}
	loc := util.Location()
	start, end := firstI.In(loc), lastI.In(loc)
	start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location())
	end = time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, end.Location())
	var days []string
	for d := start; !d.After(end) && len(days) < 366; d = d.AddDate(0, 0, 1) {
		days = append(days, d.Format("2006-01-02"))
	}
	if len(days) < 2 {
		return nil
	}
	index, labels := make(map[string]int, len(days)), make([]string, len(days))
	for i, day := range days {
		index[day], labels[i] = i, day[5:]
	}
	series := []report.Series{
		{Name: doc.tr("report.stage_opened"), Color: report.Light.Series[1], Values: make([]float64, len(days))},
		{Name: doc.tr("report.stage_clicked"), Color: report.Light.Series[0], Values: make([]float64, len(days))},
		{Name: doc.tr("report.stage_submitted"), Color: report.Light.Series[3], Values: make([]float64, len(days))},
	}
	stageOf := map[string]int{"email_opened": 0, "link_clicked": 1, "qr_scanned": 1, "form_submitted": 2}
	for _, row := range doc.data.Daily {
		if i, ok := index[row.Day]; ok {
			if s, ok := stageOf[row.Stage]; ok {
				series[s].Values[i] += float64(row.Count)
			}
		}
	}
	b := report.Chart(series, labels, doc.tr("report.chart_note"))
	return &b
}

func (doc *document) milestones() *report.Block {
	sent := doc.data.Extents["email_sent"]
	if !sent.First.Valid() {
		return nil
	}
	var points []report.TimelinePoint
	add := func(key, labelKey string, tone report.Tone) {
		if e, ok := doc.data.Extents[key]; ok && e.First.Valid() {
			val := ""
			if d := e.First.Time.Sub(sent.First.Time); d >= 0 {
				val = fmt.Sprintf(doc.tr("report.milestone_after"), humanDuration(d, doc.tr))
			}
			points = append(points, report.TimelinePoint{At: e.First.Time, Label: doc.tr(labelKey), Value: val, Tone: tone})
		}
	}
	if c, s := doc.data.Extents["link_clicked"], doc.data.Extents["qr_scanned"]; c.First.Valid() && (!s.First.Valid() || !c.First.After(s.First)) {
		add("link_clicked", "report.milestone_first_click", report.ToneWarning)
	} else {
		add("qr_scanned", "report.milestone_first_click", report.ToneWarning)
	}
	add("file_downloaded", "report.milestone_first_download", report.ToneDanger)
	add("form_submitted", "report.milestone_first_submit", report.ToneDanger)
	if sent.Last.Valid() {
		points = append(points, report.TimelinePoint{At: sent.Last.Time, Label: doc.tr("report.milestone_delivered"), Tone: report.ToneNeutral})
	}
	if len(points) < 2 {
		return nil
	}
	sort.Slice(points, func(i, j int) bool { return points[i].At.Before(points[j].At) })
	b := report.Timeline(points)
	return &b
}

func (doc *document) departmentBlocks() []report.Block {
	units, tr := doc.orgUnitsSorted(), doc.tr
	bars, rows := make([]report.Bar, len(units)), make([][]string, len(units))
	worst := 0.0
	if len(units) > 0 {
		worst = doc.rate(units[0].Clicked, doc.deptDenom(units[0]))
	}
	for i, u := range units {
		d := doc.deptDenom(u)
		r, lbl := doc.rate(u.Clicked, d), doc.orgLabel(u)
		bar := report.Bar{Label: lbl, Value: float64(u.Clicked), Total: float64(d), Display: fraction(u.Clicked, d), Tone: thresholdTone(r, 0.30, 0.15), Mark: r > 0 && r == worst}
		if u.Submitted > 0 {
			bar.Hint = fmt.Sprintf(tr("report.dept_hint_submitted"), u.Submitted)
		}
		bars[i] = bar
		rows[i] = []string{lbl, strconv.Itoa(u.Targets), strconv.Itoa(u.Opened), strconv.Itoa(u.Clicked), strconv.Itoa(u.Submitted), doc.ratePercent(u.Clicked, d), doc.ratePercent(u.Submitted, d)}
	}
	b := report.Bars(bars...)
	if len(units) > 12 {
		b.MaxRows = 12
		b.Notes = append(b.Notes, fmt.Sprintf(tr("report.dept_capped"), 12))
	}
	return []report.Block{b, report.Table([]report.Col{
		{Title: tr("report.col_department"), Width: 0.30},
		{Title: tr("report.col_people"), Width: 0.10, Align: report.AlignRight},
		{Title: tr("report.stage_opened"), Width: 0.11, Align: report.AlignRight},
		{Title: tr("report.stage_clicked"), Width: 0.11, Align: report.AlignRight},
		{Title: tr("report.stage_submitted"), Width: 0.12, Align: report.AlignRight},
		{Title: tr("report.col_click_rate"), Width: 0.13, Align: report.AlignRight},
		{Title: tr("report.col_submit_rate"), Width: 0.13, Align: report.AlignRight},
	}, rows)}
}

func (doc *document) channelSection() []report.Block {
	d, tr, f := doc.data, doc.tr, doc.data.Funnel
	var out []report.Block
	if f.Clicked > 0 {
		direct := max(0, f.Clicked-f.QRScanned)
		if d.HasDirectLinkClicks {
			direct = d.DirectLinkClicks
		} else if len(d.Stats) > 0 {
			direct = 0
			for _, st := range d.Stats {
				if st.LinkClicked > st.QRScanned {
					direct++
				}
			}
		}
		rows := []report.Bar{{Label: tr("report.channel_link"), Value: float64(direct), Total: float64(f.TargetTotal), Display: fraction(direct, f.TargetTotal), Tone: report.ToneWarning}}
		if f.QRScanned > 0 {
			rows = append(rows, report.Bar{Label: tr("report.channel_qr"), Value: float64(f.QRScanned), Total: float64(f.TargetTotal), Display: fraction(f.QRScanned, f.TargetTotal), Tone: report.ToneRisk, Hint: tr("report.channel_qr_hint")})
		}
		out = append(out, report.Bars(rows...))
	}
	labelTotals := map[string]int{}
	for _, perTarget := range d.Labels {
		for label, n := range perTarget {
			if strings.TrimSpace(label) != "" {
				labelTotals[label] += n
			}
		}
	}
	if labels := topCounted(labelTotals, 8); len(labels) > 0 {
		total, rows := 0, make([]report.Bar, len(labels))
		for _, l := range labels {
			total += l.n
		}
		for i, l := range labels {
			rows[i] = report.Bar{Label: l.name, Value: float64(l.n), Total: float64(total), Display: strconv.Itoa(l.n), Tone: report.ToneWarning}
		}
		b := report.Bars(rows...)
		b.Text = tr("report.link_clicked_heading")
		out = append(out, b)
	}
	if len(d.LinkStats) > 0 {
		limit := min(len(d.LinkStats), 10)
		rows := make([][]string, limit)
		kindMap := map[string]string{"download": "report.link_kind_download", "external": "report.link_kind_external", "internal": "report.link_kind_internal"}
		for i, ls := range d.LinkStats[:limit] {
			txt := ls.Label
			if txt == "" {
				txt = ls.Href
			} else if ls.Href != "" && ls.Href != txt {
				txt += " (" + ls.Href + ")"
			}
			if ls.Goal {
				txt = "★ " + txt
			}
			kindKey := kindMap[ls.LinkKind]
			if ls.EventType == "file_downloaded" {
				kindKey = "report.link_kind_download"
			} else if kindKey == "" {
				kindKey = "report.link_kind_other"
			}
			rows[i] = []string{txt, tr(kindKey), strconv.Itoa(ls.UniqueTargets), strconv.Itoa(ls.ClickCount)}
		}
		tbl := report.Table([]report.Col{
			{Title: tr("report.col_link_target"), Width: 0.54}, {Title: tr("report.col_link_kind"), Width: 0.16},
			{Title: tr("report.col_people"), Width: 0.15, Align: report.AlignRight}, {Title: tr("report.col_link_clicks"), Width: 0.15, Align: report.AlignRight},
		}, rows)
		if heading := strings.TrimSpace(tr("report.page_links_heading")); heading != "" {
			out = append(out, report.Para(heading))
		}
		out = append(out, tbl)
	}
	var tech [][]string
	for _, sp := range []struct {
		n                  int
		id, nameKey, evKey string
	}{
		{f.Sent, "T1566.002", "report.tt_spearphish", "report.tt_spearphish_ev"},
		{f.Clicked, "T1204.001", "report.tt_link", "report.tt_link_ev"},
		{f.Downloaded, "T1204.002", "report.tt_file", "report.tt_file_ev"},
		{f.Submitted, "T1056.003", "report.tt_webportal", "report.tt_webportal_ev"},
		{f.QRScanned, "T1583.006", "report.tt_qr", "report.tt_qr_ev"},
	} {
		if sp.n > 0 {
			tech = append(tech, []string{sp.id, tr(sp.nameKey), fmt.Sprintf(tr(sp.evKey), sp.n)})
		}
	}
	if len(tech) > 0 {
		out = append(out, report.Table([]report.Col{{Title: "ATT&CK", Width: 0.17}, {Title: tr("report.col_technique"), Width: 0.31}, {Title: tr("report.col_evidence"), Width: 0.52}}, tech))
	}
	return out
}

func (doc *document) credentialBlocks() []report.Block {
	d, tr := doc.data, doc.tr
	title, tone := tr("report.cred_none_title"), report.ToneSuccess
	if n := len(d.Submissions); n > 0 {
		title, tone = fmt.Sprintf(tr("report.cred_callout_title"), n), report.ToneDanger
	}
	withPassword, fieldCounts := 0, map[string]int{}
	for _, s := range d.Submissions {
		has := false
		for name, val := range s.Fields {
			fieldCounts[strings.ToLower(strings.TrimSpace(name))]++
			has = has || isSecretField(name, val)
		}
		if has {
			withPassword++
		}
	}
	pairs := [][2]string{
		{tr("report.cred_submitters"), fmt.Sprintf(tr("report.cred_submitters_value"), len(d.Submissions), doc.ratePercent(len(d.Submissions), d.Funnel.Clicked))},
		{tr("report.cred_secret_fields"), fmt.Sprintf(tr("report.cred_secret_value"), withPassword, doc.ratePercent(withPassword, len(d.Submissions)))},
	}
	if len(fieldCounts) > 0 {
		list := topCounted(fieldCounts, 6)
		parts := make([]string, len(list))
		for i, e := range list {
			parts[i] = fmt.Sprintf("%s×%d", e.name, e.n)
		}
		pairs = append(pairs, [2]string{tr("report.cred_field_names"), strings.Join(parts, "、")})
	}
	if len(d.Submissions) > 0 {
		e := d.Extents["form_submitted"]
		pairs = append(pairs, [2]string{tr("report.cred_window"), fmt.Sprintf("%s — %s", formatStamp(formatInstant(e.First)), formatStamp(formatInstant(e.Last)))})
	}
	return []report.Block{report.Callout(tone, title, tr("report.cred_callout")), report.KeyValues(pairs...), report.Note(tr("report.cred_note"))}
}

func (doc *document) recommendations() []report.Finding {
	d, tr, f := doc.data, doc.tr, doc.data.Funnel
	var out []report.Finding
	add := func(k, body string, tone report.Tone) {
		out = append(out, report.Finding{Title: tr(k), Body: body, Tone: tone})
	}
	if n := len(d.Submissions); n > 0 {
		add("report.rec_reset_title", fmt.Sprintf(tr("report.rec_reset_body"), n), report.ToneDanger)
	}
	if units := doc.orgUnitsSorted(); len(units) > 0 {
		if r := doc.rate(units[0].Clicked, doc.deptDenom(units[0])); r > doc.rate(f.Clicked, doc.rateBase()) {
			add("report.rec_training_title", fmt.Sprintf(tr("report.rec_training_body"), doc.orgLabel(units[0]), percent(r)), report.ToneWarning)
		}
	}
	if f.Downloaded > 0 {
		add("report.rec_download_title", fmt.Sprintf(tr("report.rec_download_body"), f.Downloaded), report.ToneDanger)
	}
	if f.QRScanned > 0 {
		add("report.rec_qr_title", fmt.Sprintf(tr("report.rec_qr_body"), f.QRScanned), report.ToneRisk)
	}
	add("report.rec_report_title", tr("report.rec_report_body"), report.ToneAccent)
	return out
}

func (doc *document) appendixBlocks() []report.Block {
	d, tr := doc.data, doc.tr
	if len(d.Submissions) == 0 {
		return []report.Block{report.Note(tr("report.appendix_none"))}
	}
	sorted := append([]Submission(nil), d.Submissions...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].SubmittedAt < sorted[j].SubmittedAt })
	rows := make([][]string, len(sorted))
	for i, s := range sorted {
		secretLabel, dept := tr("report.appendix_no_secret"), s.Department
		for name, val := range s.Fields {
			if isSecretField(name, val) {
				secretLabel = tr("report.appendix_has_secret")
				break
			}
		}
		if strings.TrimSpace(dept) == "" {
			dept = tr("report.unassigned")
		}
		rows[i] = []string{s.Email, dept, formatStamp(s.SubmittedAt), secretLabel}
	}
	table := report.Table([]report.Col{
		{Title: tr("report.col_email"), Width: 0.34}, {Title: tr("report.col_department"), Width: 0.20},
		{Title: tr("report.col_submitted_at"), Width: 0.28}, {Title: tr("report.appendix_secret_col"), Width: 0.18, Align: report.AlignRight},
	}, rows)
	if d.MaxAppendixRows > 0 {
		table.MaxRows = d.MaxAppendixRows
		if len(sorted) > d.MaxAppendixRows {
			table.Text = fmt.Sprintf(tr("report.appendix_more"), d.MaxAppendixRows)
		}
	}
	return []report.Block{table, report.Note(tr("report.appendix_note"))}
}

func (doc *document) sendWindow() (doctime.Instant, doctime.Instant) {
	if !doc.windowCached {
		for _, e := range doc.data.Extents {
			if e.First.Valid() && (!doc.windowFirst.Valid() || e.First.Before(doc.windowFirst)) {
				doc.windowFirst = e.First
			}
			if e.First.Valid() && e.Last.After(doc.windowLast) {
				doc.windowLast = e.Last
			}
		}
		doc.windowCached = true
	}
	return doc.windowFirst, doc.windowLast
}

func (doc *document) orgUnitsSorted() []store.OrgUnitStat {
	if !doc.sortedUnitsCached {
		out := append([]store.OrgUnitStat(nil), doc.data.OrgUnits...)
		sort.SliceStable(out, func(i, j int) bool {
			if ri, rj := doc.rate(out[i].Clicked, doc.deptDenom(out[i])), doc.rate(out[j].Clicked, doc.deptDenom(out[j])); ri != rj {
				return ri > rj
			}
			return out[i].Targets > out[j].Targets
		})
		doc.sortedUnits, doc.sortedUnitsCached = out, true
	}
	return doc.sortedUnits
}

func (doc *document) deptDenom(u store.OrgUnitStat) int {
	if u.Sent > 0 {
		return u.Sent
	}
	return u.Targets
}

func (doc *document) orgLabel(u store.OrgUnitStat) string {
	for _, c := range []string{u.Path, u.Department, u.Company} {
		if strings.TrimSpace(c) != "" {
			return c
		}
	}
	return doc.tr("report.unassigned")
}

func (doc *document) rateBase() int {
	if doc.data.Funnel.Sent > 0 {
		return doc.data.Funnel.Sent
	}
	return doc.data.Funnel.TargetTotal
}

func (doc *document) rate(part, total int) float64 {
	if total <= 0 {
		return 0
	}
	return float64(part) / float64(total)
}
func (doc *document) ratePercent(part, total int) string { return percent(doc.rate(part, total)) }
func percent(v float64) string                           { return report.Percent(v*100, 100) }

func thresholdTone(rate, danger, warn float64) report.Tone {
	switch {
	case rate >= danger:
		return report.ToneDanger
	case rate >= warn:
		return report.ToneWarning
	case rate > 0:
		return report.ToneAccent
	default:
		return report.ToneSuccess
	}
}

type countKV struct {
	name string
	n    int
}

func topCounted(counts map[string]int, limit int) []countKV {
	if len(counts) == 0 {
		return nil
	}
	out := make([]countKV, 0, len(counts))
	for name, n := range counts {
		out = append(out, countKV{name, n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].n != out[j].n {
			return out[i].n > out[j].n
		}
		return out[i].name < out[j].name
	})
	return out[:min(len(out), limit)]
}

func isSecretField(name, val string) bool {
	if redact.IsRedactedPlaceholder(val) || redact.IsSensitiveField(name) {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(name), "code")
}

func humanDuration(d time.Duration, tr func(string) string) string {
	switch {
	case d < 0:
		return ""
	case d < time.Minute:
		return fmt.Sprintf(tr("report.duration_seconds"), int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf(tr("report.duration_minutes"), int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf(tr("report.duration_hours"), int(d.Hours()))
	default:
		return fmt.Sprintf(tr("report.duration_days"), int(d.Hours()/24))
	}
}

func fraction(part, total int) string {
	if total <= 0 {
		return strconv.Itoa(part)
	}
	return fmt.Sprintf("%d / %d  %s", part, total, percent(float64(part)/float64(total)))
}

func delta(now, before float64) string {
	switch diff := (now - before) * 100; {
	case diff > 0.05:
		return fmt.Sprintf("+%.1fpp", diff)
	case diff < -0.05:
		return fmt.Sprintf("%.1fpp", diff)
	default:
		return "±0"
	}
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func formatInstant(v doctime.Instant) string {
	if !v.Valid() {
		return ""
	}
	return v.In(util.Location()).Format("2006-01-02 15:04")
}

func formatStamp(s string) string {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("2006-01-02 15:04")
		}
	}
	return s
}

func SafeFilename(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r > 0x2e80:
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if runes := []rune(out); len(runes) > 24 {
		out = strings.TrimRight(string(runes[:24]), "-_")
	}
	if out == "" {
		return "drill"
	}
	return out
}
