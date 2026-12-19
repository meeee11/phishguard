package report

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

const htmlPrintScript = `document.getElementById("pg-print-btn")?.addEventListener("click",function(){window.print()});`

// HTMLPrintScriptCSP returns the CSP sha256 source expression for the static print-button script.
func HTMLPrintScriptCSP() string {
	sum := sha256.Sum256([]byte(htmlPrintScript))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

var htmlStylesCache sync.Map // [17]Color -> string

type HTMLOptions struct{ Lang, PrintLabel string }

type htmlBuf struct{ bytes.Buffer }

func (h *htmlBuf) s(s string)                   { h.WriteString(s) }
func (h *htmlBuf) f(format string, args ...any) { fmt.Fprintf(&h.Buffer, format, args...) }
func (h *htmlBuf) esc(s string)                 { writeEscaped(&h.Buffer, s, &htmlEscTab, false) }
func (h *htmlBuf) el(open, text, close string) {
	h.WriteString(open)
	h.esc(text)
	h.WriteString(close)
}
func (h *htmlBuf) elIf(open, text, close string) {
	if text != "" {
		h.el(open, text, close)
	}
}

func RenderHTML(spec CoverSpec, blocks []Block, chrome Chrome, info PDFInfo, pal Palette, opts HTMLOptions) ([]byte, error) {
	lang := orDefault(opts.Lang, "zh-CN")
	printLabel := orDefault(opts.PrintLabel, pick(strings.HasPrefix(strings.ToLower(lang), "en"), "Print / Save PDF", "打印 / 另存 PDF"))
	type tocEntry struct{ id, ch, lbl string }
	var toc []tocEntry
	headingIDs, estSize := make(map[int]string), 32*1024
	for i, blk := range blocks {
		if blk.Kind == KindHeading {
			id := "section-" + strconv.Itoa(len(toc)+1)
			headingIDs[i] = id
			toc = append(toc, tocEntry{id, blk.Chapter, orDefault(blk.Sub, blk.Text)})
		} else if blk.Kind == KindTable {
			rows, _ := capSlice(blk.Rows, blk.MaxRows)
			estSize += len(rows) * (len(blk.Cols)*48 + 16)
		}
	}

	var h htmlBuf
	h.Grow(estSize)
	pageTitle, brand := orDefault(info.Title, spec.Title), orDefault(spec.Brand, "PHISHGUARD")
	if sub := orDefault(spec.Subtitle, info.Subject); sub != "" {
		pageTitle += " — " + sub
	}
	h.el("<!DOCTYPE html>\n<html lang=\"", lang, "\">\n<head>\n<meta charset=\"utf-8\" />\n<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\" />\n")
	h.el("<title>", pageTitle, "</title>\n<style>\n")
	h.s(cachedHTMLStyles(pal))
	h.s("</style>\n</head>\n<body>\n<header class=\"topbar no-print\"><div class=\"topbar-inner\"><div class=\"topbar-brand\"><svg class=\"brand-mark\" width=\"20\" height=\"20\" viewBox=\"0 0 64 64\" aria-hidden=\"true\"><rect width=\"64\" height=\"64\" rx=\"12\" fill=\"#FFFFFF\"/><path fill=\"#DC3E2B\" d=\"M6 18 19.5 32 6 46 12 32Z\"/><path fill=\"#2563A6\" d=\"M18 32 34 16h7L25 32l16 16h-7Z\"/><path fill=\"#143252\" fill-rule=\"evenodd\" d=\"M31.5 32 44.75 18.75 58 32 44.75 45.25Zm14-3.5a3.5 3.5 0 1 0 0 7 3.5 3.5 0 1 0 0-7Z\"/></svg>")
	h.el(`<span class="brand-name">`, brand, `</span>`)
	h.elIf(`<span class="topbar-no">`, spec.ReportNo, `</span>`)
	h.s(`</div>`)
	if len(toc) > 0 {
		h.s(`<nav class="topbar-nav" aria-label="Sections">`)
		for _, item := range toc {
			h.s(`<a class="nav-pill" href="#` + item.id + `">`)
			h.elIf(`<span class="nav-ch">`, item.ch, `</span>`)
			h.el("", item.lbl, `</a>`)
		}
		h.s(`</nav>`)
	}
	h.el(`<button type="button" id="pg-print-btn" class="print-btn"><svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 6 2 18 2 18 9"/><path d="M6 18H4a2 2 0 0 1-2-2v-5a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v5a2 2 0 0 1-2 2h-2"/><rect x="6" y="14" width="12" height="8"/></svg><span>`, printLabel, "</span></button></div></header>\n<main class=\"sheet\">")

	writeHTMLCover(&h, spec, pal)
	h.s(`<div class="content">`)
	chartIdx := 0
	for i, blk := range blocks {
		switch blk.Kind {
		case KindPageBreak:
			h.s(`<div class="page-break"></div>`)
		case KindHeading:
			h.el(`<div class="section-head" id="`, headingIDs[i], `">`)
			if blk.Chapter != "" || blk.Sub != "" {
				h.s(`<div class="section-eyebrow">`)
				if blk.Chapter != "" {
					h.el(`<span class="ch-badge">`, blk.Chapter, `</span>`)
				} else {
					h.s(`<span class="eyebrow-sq"></span>`)
				}
				h.elIf(`<span class="eyebrow-text">`, blk.Sub, `</span>`)
				h.s(`</div>`)
			}
			h.el(`<h2 class="section-title">`, blk.Text, `</h2><div class="section-rule"></div></div>`)
		case KindPara:
			h.el(`<p class="prose">`, blk.Text, `</p>`)
		case KindNote:
			writeHTMLNotes(&h, blk.Notes)
		case KindMetrics:
			writeHTMLMetrics(&h, blk.Items, pal, false)
		case KindBars:
			if len(blk.Bars) > 0 {
				h.s(`<div class="bars-card">`)
				h.elIf(`<div class="bars-heading">`, blk.Text, `</div>`)
				writeHTMLBarRows(&h, blk.Bars, pal, blk.MaxRows)
				h.s(`</div>`)
				writeHTMLNotes(&h, blk.Notes)
			}
		case KindTable:
			writeHTMLTable(&h, blk)
		case KindChart:
			chartIdx++
			writeHTMLChart(&h, blk, pal, chartIdx)
		case KindTimeline:
			writeHTMLTimeline(&h, blk, pal)
		case KindCallout:
			colHex := hexColor(pal.tone(blk.Tone))
			h.f(`<div class="callout" style="background:%s;border-color:%s;border-left-color:%s"><div class="callout-title" style="color:%s"><span class="callout-dot" style="background:%s"></span><span>`,
				hexColor(pal.Tint(blk.Tone, 0.93)), hexColor(pal.Tint(blk.Tone, 0.72)), colHex, colHex, colHex)
			h.el("", blk.Text, `</span></div>`)
			h.elIf(`<p class="callout-body">`, blk.Sub, `</p>`)
			h.s(`</div>`)
		case KindFindings:
			if len(blk.Findings) > 0 {
				h.s(`<div class="findings-list">`)
				for fi, f := range blk.Findings {
					col := pal.findingColor(f.Tone)
					h.f(`<div class="finding-card" style="border-left-color:%s"><div class="finding-num" style="background:%s;color:%s">%02d</div><div>`,
						hexColor(col), hexColor(col.Tint(0.87)), hexColor(col), fi+1)
					h.elIf(`<h3 class="finding-title">`, f.Title, `</h3>`)
					h.elIf(`<p class="finding-body">`, f.Body, `</p>`)
					h.s(`</div></div>`)
				}
				h.s(`</div>`)
			}
		case KindKeyValues:
			if len(blk.Pairs) > 0 {
				h.s(`<table class="kv-table"><tbody>`)
				for _, pair := range blk.Pairs {
					h.el(`<tr><th>`, pair[0], `</th><td>`)
					h.el("", pair[1], `</td></tr>`)
				}
				h.s(`</tbody></table>`)
			}
		}
	}
	h.el(`</div><footer class="doc-footer"><div>`, brand, "")
	h.elIf(` · `, chrome.FooterL, "")
	h.el(`</div><div>`, orDefault(spec.ReportNo, chrome.Right), "</div></footer></main>\n<script defer>"+htmlPrintScript+"</script>\n</body>\n</html>\n")
	return h.Bytes(), nil
}

func cachedHTMLStyles(pal Palette) string {
	key := [17]Color{
		pal.heroBg(), pal.heroAlt(), pal.heroAccent(), pal.Ink, pal.InkSoft, pal.InkMuted,
		pal.Accent, pal.AccentDeep, pal.AccentSoft, pal.Danger, pal.Success, pal.Warning, pal.Risk,
		pal.Surface, pal.SurfaceAlt, pal.Border, pal.BorderSoft,
	}
	if v, ok := htmlStylesCache.Load(key); ok {
		return v.(string)
	}
	args := make([]any, 17)
	for i, c := range key {
		args[i] = hexColor(c)
	}
	css := fmt.Sprintf(htmlStyleTemplate, args...)
	htmlStylesCache.Store(key, css)
	return css
}

const htmlStyleTemplate = `:root{color-scheme:light;--hero-bg:%s;--hero-alt:%s;--hero-accent:%s;--ink:%s;--ink-soft:%s;--ink-muted:%s;--accent:%s;--accent-deep:%s;--accent-soft:%s;--danger:%s;--success:%s;--warning:%s;--risk:%s;--surface:%s;--surface-alt:%s;--border:%s;--border-soft:%s;--desk:#edf1f7}
*{box-sizing:border-box}html{scroll-behavior:smooth}body{margin:0;background:var(--desk);color:var(--ink);font-family:-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Hiragino Sans GB","Microsoft YaHei","Helvetica Neue",Arial,sans-serif;font-size:14px;line-height:1.65;-webkit-font-smoothing:antialiased}.tnum{font-variant-numeric:tabular-nums}.topbar{position:sticky;top:0;z-index:40;background:rgba(15,23,42,.94);backdrop-filter:blur(10px);border-bottom:1px solid rgba(148,163,184,.22);color:#f8fafc}.topbar-inner{max-width:1020px;margin:0 auto;padding:10px 20px;display:flex;align-items:center;gap:14px;justify-content:space-between}.topbar-brand{display:flex;align-items:center;gap:8px;flex-shrink:0}.brand-mark{width:20px;height:20px;border-radius:5px;flex-shrink:0;display:block;box-shadow:0 1px 2px rgba(0,0,0,.25)}.brand-name{font-size:12px;font-weight:700;letter-spacing:.12em;color:#e2e8f0}.topbar-no{font-size:11px;font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;color:#94a3b8;background:rgba(30,41,59,.9);border:1px solid rgba(148,163,184,.25);padding:2px 8px;border-radius:999px}.topbar-nav{display:flex;align-items:center;gap:6px;overflow-x:auto;scrollbar-width:none;padding:2px 0}.topbar-nav::-webkit-scrollbar{display:none}.nav-pill{display:inline-flex;align-items:center;gap:5px;font-size:12px;color:#cbd5e1;text-decoration:none;white-space:nowrap;padding:4px 10px;border-radius:999px;background:rgba(30,41,59,.72);border:1px solid rgba(148,163,184,.16);transition:all .15s ease}.nav-pill:hover{background:var(--accent);color:#fff;border-color:var(--accent)}.nav-ch{font-size:10px;font-weight:700;opacity:.78;font-family:ui-monospace,monospace}.print-btn{display:inline-flex;align-items:center;gap:6px;flex-shrink:0;background:var(--accent);color:#fff;border:none;border-radius:8px;padding:7px 14px;font-size:12.5px;font-weight:600;cursor:pointer;box-shadow:0 1px 2px rgba(0,0,0,.2);transition:background .15s ease}.print-btn:hover{background:var(--accent-deep)}
.sheet{max-width:980px;margin:24px auto 48px;background:#fff;border-radius:14px;border:1px solid #dbe2ec;box-shadow:0 14px 36px -14px rgba(15,23,42,.14),0 4px 12px -4px rgba(15,23,42,.06);overflow:hidden}.cover{border-bottom:1px solid var(--border-soft)}.hero{position:relative;background:var(--hero-bg);color:#fff;padding:36px 44px 32px;overflow:hidden;border-bottom:4px solid var(--accent)}.hero::after{content:"";position:absolute;right:0;bottom:-4px;width:34%%;height:4px;background:var(--hero-accent)}.hero-geo{position:absolute;inset:0;pointer-events:none;opacity:.55}.hero-inner{position:relative;z-index:1}.hero-top{display:flex;align-items:center;justify-content:space-between;gap:12px;margin-bottom:22px;flex-wrap:wrap}.hero-brand{display:inline-flex;align-items:center;gap:9px;font-size:12px;font-weight:700;letter-spacing:.16em;color:var(--hero-accent)}.hero-brand-mark{width:9px;height:9px;border-radius:2px;background:var(--hero-accent)}.hero-report-no{font-size:11.5px;font-weight:600;color:#e0f2fe;font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;background:rgba(30,41,59,.88);border:1px solid rgba(56,189,248,.35);padding:4px 12px;border-radius:999px}.hero-title-wrap{border-left:4px solid var(--accent);padding-left:16px}.hero h1{margin:0;font-size:29px;line-height:1.25;font-weight:800;letter-spacing:-.01em;color:#fff}.hero-sub{margin:8px 0 0;font-size:14.5px;color:#cbd5e1;font-weight:400}.hero-meta{margin-top:20px;padding-top:14px;border-top:1px solid rgba(148,163,184,.18);display:flex;flex-wrap:wrap;gap:8px 20px;font-size:12.5px;color:#94a3b8}.hero-meta span{display:inline-flex;align-items:center;gap:6px}
.cover-body{padding:28px 44px 36px;display:flex;flex-direction:column;gap:20px}.verdict-card{border-radius:10px;padding:18px 20px;border:1px solid var(--border);border-left-width:4px}.verdict-chip{display:inline-block;font-size:12px;font-weight:700;color:#fff;padding:3px 12px;border-radius:999px;margin-bottom:10px;letter-spacing:.02em}.verdict-headline{margin:0;font-size:15.5px;line-height:1.65;color:var(--ink);font-weight:500}.cover-card{background:#fff;border:1px solid var(--border);border-radius:10px;padding:18px 22px}.cover-card-title{display:flex;align-items:center;gap:8px;font-size:11.5px;font-weight:700;letter-spacing:.06em;text-transform:uppercase;color:var(--ink-muted);margin:0 0 14px}.cover-card-title::before{content:"";width:3px;height:12px;border-radius:2px;background:var(--accent)}.meta-panel{background:var(--surface);border:1px solid var(--border);border-radius:10px;padding:16px 22px}.meta-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px 28px}.meta-divider{height:1px;background:var(--border-soft);margin:12px 0}.meta-item{display:flex;align-items:baseline;gap:12px;font-size:13px}.meta-k{color:var(--ink-muted);min-width:82px;flex-shrink:0;font-size:12px}.meta-v{color:var(--ink);font-weight:600;word-break:break-word}
.content{padding:32px 44px 40px}.section-head{margin:34px 0 16px;scroll-margin-top:66px}.section-head:first-child{margin-top:4px}.section-eyebrow{display:flex;align-items:center;gap:9px;margin-bottom:6px}.ch-badge{display:inline-flex;align-items:center;justify-content:center;min-width:26px;height:20px;padding:0 7px;border-radius:5px;background:var(--hero-bg);color:#fff;font-size:11px;font-weight:700;font-family:ui-monospace,monospace}.eyebrow-sq{width:8px;height:8px;border-radius:2px;background:var(--accent);display:inline-block}.eyebrow-text{font-size:12px;font-weight:700;letter-spacing:.06em;text-transform:uppercase;color:var(--accent)}.section-title{margin:0;font-size:20px;font-weight:700;color:var(--ink);letter-spacing:-.01em}.section-rule{position:relative;height:1px;background:var(--border-soft);margin-top:10px}.section-rule::before{content:"";position:absolute;left:0;top:-1px;width:44px;height:3px;border-radius:2px;background:var(--accent)}.prose{margin:0 0 16px;color:var(--ink-soft);font-size:14px;line-height:1.75}.note-box{margin:12px 0 16px;padding:8px 14px;border-left:3px solid rgba(37,99,235,.45);background:var(--surface);border-radius:0 6px 6px 0;font-size:12.5px;color:var(--ink-muted);line-height:1.6}.note-box p{margin:3px 0}
.metrics-grid{display:grid;gap:12px;margin:14px 0 18px}.metrics-grid.cols-3{grid-template-columns:repeat(3,minmax(0,1fr))}.metrics-grid.cols-4{grid-template-columns:repeat(4,minmax(0,1fr))}.metrics-grid.cols-5{grid-template-columns:repeat(5,minmax(0,1fr))}.metric-tile{background:#fff;border:1px solid var(--border);border-radius:10px;padding:14px 16px;border-top-width:3.5px;display:flex;flex-direction:column}.metric-tile.compact{padding:12px 14px}.metric-lbl{font-size:11.5px;font-weight:600;color:var(--ink-muted)}.metric-val-row{display:flex;align-items:baseline;gap:5px;margin-top:6px}.metric-val{font-size:27px;font-weight:800;line-height:1.1;letter-spacing:-.02em}.metric-tile.compact .metric-val{font-size:22px}.metric-unit{font-size:12.5px;color:var(--ink-muted);font-weight:500}.metric-delta{align-self:flex-start;margin-top:7px;font-size:11px;font-weight:700;padding:2px 8px;border-radius:999px}.metric-hint{margin-top:6px;font-size:11.5px;color:var(--ink-muted)}
.bars-card{background:#fff;border:1px solid var(--border);border-radius:10px;padding:16px 20px;margin:14px 0 18px}.bars-heading{margin:0 0 12px;font-size:13.5px;font-weight:700;color:var(--ink)}.bar-item{margin:10px 0}.bar-item:first-child{margin-top:0}.bar-item:last-child{margin-bottom:0}.bar-main{display:grid;grid-template-columns:minmax(110px,180px) 1fr minmax(95px,132px);align-items:center;gap:14px}.bar-lbl{display:flex;align-items:center;gap:7px;font-size:13px;color:var(--ink-soft);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.bar-lbl.marked{font-weight:700;color:var(--ink)}.bar-dot{width:7px;height:7px;border-radius:50%%;flex-shrink:0}.bar-track{height:11px;background:var(--surface-alt);border-radius:999px;overflow:hidden;position:relative}.bar-track.zero{display:flex;align-items:center;padding:0 6px}.bar-zero-line{width:100%%;border-top:1.5px dashed var(--border)}.bar-fill{height:100%%;border-radius:999px;min-width:8px}.bar-disp{text-align:right;font-size:12.5px;font-weight:600;color:var(--ink);white-space:nowrap}.bar-hint{margin:3px 0 0 194px;font-size:11.5px;color:var(--ink-muted)}
.table-wrap{margin:14px 0 18px;border:1px solid var(--border);border-radius:10px;overflow:hidden;background:#fff}table.data-table{width:100%%;border-collapse:collapse;font-size:13px}.data-table thead th{background:var(--hero-alt);color:#fff;font-size:12px;font-weight:600;padding:11px 14px;text-align:left;letter-spacing:.02em}.data-table tbody td{padding:10px 14px;border-bottom:1px solid var(--border-soft);color:var(--ink-soft);vertical-align:middle}.data-table tbody tr:nth-child(even){background:var(--surface)}.data-table tbody tr:last-child td{border-bottom:none}.data-table tbody td:first-child{font-weight:600;color:var(--ink)}.data-table .al-right{text-align:right}.data-table .al-center{text-align:center}.table-cap{padding:9px 14px;background:var(--surface-alt);border-top:1px solid var(--border-soft);font-size:12px;color:var(--ink-muted)}
.chart-card{background:#fff;border:1px solid var(--border);border-radius:10px;padding:16px 20px 14px;margin:14px 0 12px}.chart-legend{display:flex;flex-wrap:wrap;gap:8px;margin-bottom:10px}.legend-pill{display:inline-flex;align-items:center;gap:6px;padding:3px 10px;border-radius:999px;font-size:12px;font-weight:600;color:var(--ink-soft)}.legend-dot{width:8px;height:8px;border-radius:50%%}.chart-svg{width:100%%;height:auto;display:block}.timeline-card{background:#fff;border:1px solid var(--border);border-radius:10px;padding:16px 22px;margin:14px 0 18px}.tl-list{list-style:none;margin:0;padding:0}.tl-row{display:grid;grid-template-columns:104px 28px 1fr auto;align-items:center;gap:10px;padding:10px 0;position:relative}.tl-row+.tl-row{border-top:1px solid var(--border-soft)}.tl-time{text-align:right;font-size:12px;color:var(--ink-muted);font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace}.tl-axis{display:flex;align-items:center;justify-content:center;position:relative;align-self:stretch}.tl-axis::before{content:"";position:absolute;top:-11px;bottom:-11px;width:2px;background:var(--border)}.tl-row:first-child .tl-axis::before{top:50%%}.tl-row:last-child .tl-axis::before{bottom:50%%}.tl-dot{position:relative;z-index:1;width:12px;height:12px;border-radius:50%%;border:2.5px solid #fff;box-shadow:0 0 0 2px currentColor}.tl-label{font-size:13.5px;font-weight:600;color:var(--ink)}.tl-val{font-size:11.5px;font-weight:700;padding:3px 10px;border-radius:999px;white-space:nowrap}
.callout{border-radius:10px;padding:16px 20px;margin:14px 0 18px;border:1px solid var(--border);border-left-width:4px}.callout-title{display:flex;align-items:center;gap:8px;font-size:14.5px;font-weight:700;margin:0 0 6px}.callout-dot{width:8px;height:8px;border-radius:50%%;flex-shrink:0}.callout-body{margin:0;font-size:13.5px;color:var(--ink-soft);line-height:1.65}.findings-list{display:flex;flex-direction:column;gap:10px;margin:14px 0 18px}.finding-card{display:flex;align-items:flex-start;gap:13px;background:#fff;border:1px solid var(--border-soft);border-left-width:3.5px;border-radius:10px;padding:13px 16px}.finding-num{flex-shrink:0;width:26px;height:26px;border-radius:7px;display:inline-flex;align-items:center;justify-content:center;font-size:11.5px;font-weight:800;font-family:ui-monospace,monospace}.finding-title{margin:0 0 4px;font-size:14px;font-weight:700;color:var(--ink)}.finding-body{margin:0;font-size:13px;color:var(--ink-soft);line-height:1.65}.kv-table{width:100%%;border-collapse:collapse;margin:14px 0 18px;border:1px solid var(--border);border-radius:10px;overflow:hidden}.kv-table tr{border-bottom:1px solid var(--border-soft)}.kv-table tr:last-child{border-bottom:none}.kv-table tr:nth-child(odd){background:var(--surface)}.kv-table th{text-align:left;padding:10px 16px;width:32%%;font-size:13px;font-weight:500;color:var(--ink-muted)}.kv-table td{padding:10px 16px;font-size:13px;font-weight:600;color:var(--ink)}.doc-footer{display:flex;justify-content:space-between;align-items:center;gap:12px;flex-wrap:wrap;padding:16px 44px;background:var(--surface);border-top:1px solid var(--border-soft);font-size:12px;color:var(--ink-muted)}
@media (max-width:780px){.hero,.cover-body,.content,.doc-footer{padding-left:20px;padding-right:20px}.metrics-grid.cols-4,.metrics-grid.cols-5{grid-template-columns:repeat(2,minmax(0,1fr))}.meta-grid{grid-template-columns:1fr}.bar-main{grid-template-columns:110px 1fr 90px;gap:10px}.bar-hint{margin-left:120px}.tl-row{grid-template-columns:82px 22px 1fr}.tl-val{grid-column:3;justify-self:start;margin-top:4px}.topbar-nav{display:none}}
@page{size:A4;margin:13mm 13mm 15mm}@media print{body{background:#fff;-webkit-print-color-adjust:exact;print-color-adjust:exact}.no-print{display:none!important}.sheet{max-width:none;margin:0;border:none;border-radius:0;box-shadow:none}.cover{page-break-after:always;break-after:page;border-bottom:none}.page-break{page-break-before:always;break-before:page}.section-head{break-after:avoid;page-break-after:avoid}.metric-tile,.bars-card,.chart-card,.timeline-card,.callout,.finding-card,.verdict-card,.meta-panel{break-inside:avoid;page-break-inside:avoid}.data-table thead{display:table-header-group}.data-table tr{break-inside:avoid;page-break-inside:avoid}}
`

func writeHTMLCover(h *htmlBuf, spec CoverSpec, pal Palette) {
	h.s(`<section class="cover"><div class="hero"><svg class="hero-geo" viewBox="0 0 980 260" preserveAspectRatio="none" aria-hidden="true"><rect x="700" y="0" width="280" height="260" fill="#1e293b" opacity="0.55"/><rect x="830" y="0" width="150" height="260" fill="#1e293b" opacity="0.85"/><circle cx="885" cy="48" r="115" fill="none" stroke="#38bdf8" stroke-opacity="0.16" stroke-width="1"/><circle cx="885" cy="48" r="72" fill="none" stroke="#38bdf8" stroke-opacity="0.22" stroke-width="1"/></svg><div class="hero-inner"><div class="hero-top">`)
	h.el(`<div class="hero-brand"><span class="hero-brand-mark"></span><span>`, orDefault(spec.Brand, "PHISHGUARD"), `</span></div>`)
	h.elIf(`<span class="hero-report-no">`, reportNoTag(spec), `</span>`)
	h.el(`</div><div class="hero-title-wrap"><h1>`, spec.Title, `</h1>`)
	h.elIf(`<p class="hero-sub">`, spec.Subtitle, `</p>`)
	h.s(`</div>`)
	if spec.Org != "" || spec.Window != "" {
		h.s(`<div class="hero-meta">`)
		h.elIf(`<span>`, spec.Org, `</span>`)
		h.elIf(`<span>`, spec.Window, `</span>`)
		h.s(`</div>`)
	}
	toneHex := hexColor(pal.tone(spec.Tone))
	h.f(`</div></div><div class="cover-body"><div class="verdict-card" style="background:%s;border-color:%s;border-left-color:%s">`,
		hexColor(pal.Tint(spec.Tone, 0.94)), hexColor(pal.Tint(spec.Tone, 0.72)), toneHex)
	if spec.Verdict != "" {
		h.el(`<div class="verdict-chip" style="background:`+toneHex+`">`, spec.Verdict, `</div>`)
	}
	h.el(`<p class="verdict-headline">`, spec.Headline, `</p></div>`)
	writeHTMLMetrics(h, spec.KPIs, pal, true)
	if len(spec.Funnel) > 0 {
		h.s(`<div class="cover-card">`)
		h.elIf(`<h2 class="cover-card-title">`, spec.FunnelTitle, `</h2>`)
		writeHTMLBarRows(h, spec.Funnel, pal, 0)
		h.s(`</div>`)
	}
	if meta := coverMetaWithNo(spec); len(spec.Facts) > 0 || len(meta) > 0 {
		h.s(`<div class="meta-panel">`)
		for gi, grp := range [2]struct {
			pairs [][2]string
			cls   string
		}{{spec.Facts, "meta-v"}, {meta, "meta-v tnum"}} {
			if len(grp.pairs) == 0 {
				continue
			}
			if gi == 1 && len(spec.Facts) > 0 {
				h.s(`<div class="meta-divider"></div>`)
			}
			h.s(`<div class="meta-grid">`)
			for _, pair := range grp.pairs {
				h.el(`<div class="meta-item"><span class="meta-k">`, pair[0], `</span><span class="`+grp.cls+`">`)
				h.el("", pair[1], `</span></div>`)
			}
			h.s(`</div>`)
		}
		h.s(`</div>`)
	}
	h.s(`</div></section>`)
}

func writeHTMLNotes(h *htmlBuf, notes []string) {
	if len(notes) == 0 {
		return
	}
	h.s(`<div class="note-box">`)
	for _, n := range notes {
		h.el(`<p>`, n, `</p>`)
	}
	h.s(`</div>`)
}

func writeHTMLMetrics(h *htmlBuf, items []MetricItem, pal Palette, compact bool) {
	if len(items) == 0 {
		return
	}
	cols := pick(len(items) == 5, "cols-5", pick(len(items) == 3, "cols-3", "cols-4"))
	cls := pick(compact, "metric-tile compact", "metric-tile")
	h.s(`<div class="metrics-grid ` + cols + `">`)
	for _, it := range items {
		topCol, valCol := pal.metricColors(it.Tone)
		h.f(`<div class="%s" style="border-top-color:%s">`, cls, hexColor(topCol))
		h.el(`<div class="metric-lbl">`, it.Label, `</div><div class="metric-val-row"><span class="metric-val tnum" style="color:`+hexColor(valCol)+`">`)
		h.el("", it.Value, `</span>`)
		h.elIf(`<span class="metric-unit">`, it.Unit, `</span>`)
		h.s(`</div>`)
		if it.Delta != "" {
			h.el(`<div class="metric-delta" style="background:`+hexColor(pal.Tint(it.Tone, 0.88))+`;color:`+hexColor(pal.tone(it.Tone))+`">`, it.Delta, `</div>`)
		}
		h.elIf(`<div class="metric-hint">`, it.Hint, `</div>`)
		h.s(`</div>`)
	}
	h.s(`</div>`)
}

func writeHTMLBarRows(h *htmlBuf, rows []Bar, pal Palette, maxRows int) {
	shown, _ := capSlice(rows, maxRows)
	maxTotal := barMaxTotal(shown)
	for _, row := range shown {
		colHex := hexColor(pal.barColor(row.Tone))
		h.s(`<div class="bar-item"><div class="bar-main"><div class="bar-lbl` + pick(row.Mark, ` marked`, ""))
		h.el(`" title="`, row.Label, `">`)
		if row.Mark {
			h.s(`<span class="bar-dot" style="background:` + colHex + `"></span>`)
		}
		h.el("", row.Label, `</div>`)
		if row.Value <= 0 {
			h.s(`<div class="bar-track zero"><span class="bar-zero-line"></span></div>`)
		} else {
			h.f(`<div class="bar-track"><div class="bar-fill" style="width:%.2f%%;background:%s"></div></div>`, barFrac(row, maxTotal)*100, colHex)
		}
		h.s(`<div class="bar-disp tnum"`)
		if row.Mark {
			h.s(` style="color:` + colHex + `"`)
		}
		h.el(`>`, row.Display, `</div></div>`)
		h.elIf(`<div class="bar-hint">`, row.Hint, `</div>`)
		h.s(`</div>`)
	}
}

func writeHTMLTable(h *htmlBuf, blk Block) {
	if len(blk.Cols) == 0 {
		return
	}
	alignCls := [3]string{"", "al-right", "al-center"}
	h.s(`<div class="table-wrap"><table class="data-table"><thead><tr>`)
	cellOpen := make([]string, len(blk.Cols))
	for i, col := range blk.Cols {
		cls := alignCls[col.Align]
		h.s(`<th class="` + cls + `"`)
		if col.Width > 0 {
			var wb [16]byte
			h.s(` style="width:`)
			h.Write(strconv.AppendFloat(wb[:0], col.Width*100, 'f', 1, 64))
			h.s(`%"`)
		}
		h.el(`>`, col.Title, `</th>`)
		cellOpen[i] = `<td class="` + cls + pick(col.Align == AlignRight, " tnum", "") + `">`
	}
	h.s(`</tr></thead><tbody>`)
	rows, capped := capSlice(blk.Rows, blk.MaxRows)
	for _, row := range rows {
		h.s(`<tr>`)
		for i := range blk.Cols {
			h.s(cellOpen[i])
			if i < len(row) {
				h.esc(row[i])
			}
			h.s(`</td>`)
		}
		h.s(`</tr>`)
	}
	h.s(`</tbody></table>`)
	if capped {
		h.elIf(`<div class="table-cap">`, blk.Text, `</div>`)
	}
	h.s(`</div>`)
}

func writeHTMLChart(h *htmlBuf, blk Block, pal Palette, idx int) {
	if len(blk.Series) == 0 {
		return
	}
	h.s(`<div class="chart-card"><div class="chart-legend">`)
	for _, s := range blk.Series {
		if s.Name != "" {
			h.el(`<span class="legend-pill" style="background:`+hexColor(s.Color.Tint(0.90))+`"><span class="legend-dot" style="background:`+hexColor(s.Color)+`"></span>`, s.Name, `</span>`)
		}
	}
	const vw, vh, padL, padR, padT, padB = 840.0, 250.0, 46.0, 22.0, 22.0, 34.0
	const plotW, plotH, baseY = vw - padL - padR, vh - padT - padB, padT + (vh - padT - padB)
	g := buildChartGeom(blk, padL, baseY, plotW, plotH, false, 16, -9, 16, 22, 13, 56)

	h.f(`</div><svg class="chart-svg" viewBox="0 0 %.0f %.0f" role="img"><defs>`, vw, vh)
	for si, s := range blk.Series {
		c := hexColor(s.Color)
		h.f(`<linearGradient id="cg-%d-%d" x1="0" y1="0" x2="0" y2="1"><stop offset="0%%" stop-color="%s" stop-opacity="0.24"/><stop offset="100%%" stop-color="%s" stop-opacity="0.01"/></linearGradient>`, idx, si, c, c)
	}
	h.s(`</defs>`)
	for i := 0; i <= g.gridLines; i++ {
		gy := baseY - plotH*float64(i)/float64(g.gridLines)
		h.f(`<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="%s"%s/>`,
			padL, gy, padL+plotW, gy, hexColor(pick(i == 0, pal.Border, pal.BorderSoft)), pick(i == 0, "1.2", "1"), pick(i == 0, "", ` stroke-dasharray="4 4"`))
		h.f(`<text x="%.1f" y="%.1f" text-anchor="end" font-size="11" fill="%s">%s</text>`, padL-10, gy+4, hexColor(pal.InkMuted), trimFloat(g.step*float64(i)))
	}
	var pathBuf []byte
	for si, s := range blk.Series {
		if len(g.pts[si]) > 1 && !s.Dashed {
			pathBuf = appendSVGPath(pathBuf[:0], monotonePath(g.pts[si], true, baseY))
			h.s(`<path d="`)
			h.Write(pathBuf)
			h.f(`" fill="url(#cg-%d-%d)"/>`, idx, si)
		}
	}
	for si, s := range blk.Series {
		pts := g.pts[si]
		if len(pts) == 0 {
			continue
		}
		c := hexColor(s.Color)
		pathBuf = appendSVGPath(pathBuf[:0], monotonePath(pts, false, 0))
		h.s(`<path d="`)
		h.Write(pathBuf)
		h.f(`" fill="none" stroke="%s" stroke-width="%s" stroke-linecap="round" stroke-linejoin="round"%s/>`, c, pick(s.Dashed, "1.8", "2.4"), pick(s.Dashed, ` stroke-dasharray="5 4"`, ""))
		if len(pts) <= 24 {
			for i, pt := range pts {
				lbl := ""
				if i < len(blk.XLabels) {
					lbl = blk.XLabels[i]
				}
				h.f(`<circle cx="%.1f" cy="%.1f" r="4" fill="#ffffff" stroke="%s" stroke-width="2.2"><title>`, pt.X, pt.Y, c)
				h.el("", s.Name, ` · `)
				h.esc(lbl)
				h.f(`: %s</title></circle>`, trimFloat(s.Values[i]))
			}
		}
	}
	for _, pk := range g.peaks {
		h.f(`<text x="%.1f" y="%.1f" text-anchor="middle" font-size="11" font-weight="700" fill="%s">%s</text>`, pk.x, pk.y, hexColor(pk.col), pk.text)
	}
	for i, lbl := range blk.XLabels {
		if i%g.stride == 0 || i == len(blk.XLabels)-1 {
			h.f(`<text x="%.1f" y="%.1f" text-anchor="middle" font-size="11" fill="%s">`, g.xAt(i), baseY+20, hexColor(pal.InkMuted))
			h.el("", lbl, `</text>`)
		}
	}
	h.s(`</svg></div>`)
	writeHTMLNotes(h, blk.Notes)
}

func writeHTMLTimeline(h *htmlBuf, blk Block, pal Palette) {
	if len(blk.Points) == 0 {
		return
	}
	h.s(`<div class="timeline-card"><ul class="tl-list">`)
	for _, pt := range sortedTimeline(blk.Points) {
		col := pal.timelineColor(pt.Tone)
		h.el(`<li class="tl-row"><div class="tl-time tnum">`, pt.At.Local().Format("01-02 15:04"), `</div>`)
		h.f(`<div class="tl-axis"><span class="tl-dot" style="background:%s;color:%s"></span></div>`, hexColor(col), hexColor(col.Tint(0.60)))
		h.el(`<div class="tl-label">`, pt.Label, `</div>`)
		if pt.Value != "" {
			h.el(`<div class="tl-val" style="background:`+hexColor(pal.Tint(pt.Tone, 0.90))+`;color:`+hexColor(col)+`">`, pt.Value, `</div>`)
		} else {
			h.s(`<div></div>`)
		}
		h.s(`</li>`)
	}
	h.s(`</ul></div>`)
	writeHTMLNotes(h, blk.Notes)
}
