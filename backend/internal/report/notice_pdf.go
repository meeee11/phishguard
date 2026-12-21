package report

import (
	"fmt"
	"strings"
	"time"

	"fishtool/pkg/qrcode"
)

// NoticePDFInput describes a single- or multi-page corporate notice/guide PDF
// with a clickable CTA link annotation and an optional vector QR code.
type NoticePDFInput struct {
	Theme       string // official_notice | it_guide | finance_check | security_alert
	HeaderOrg   string
	DocNo       string
	Title       string
	Subtitle    string
	Greeting    string
	Body        string
	ButtonLabel string
	ButtonURL   string
	ShowURLText bool
	IncludeQR   bool
	QRURL       string
	QRCaption   string
	FooterNote  string
	DateText    string
}

func hasCJKRune(parts ...string) bool {
	for _, s := range parts {
		for _, r := range s {
			if (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) || (r >= 0x3000 && r <= 0x303F) {
				return true
			}
		}
	}
	return false
}

func noticePick(isZH bool, zh, en string) string {
	if isZH {
		return zh
	}
	return en
}
type noticePalette struct {
	accent, accentSoft, border, headerBg, headerFg, badgeLabel string
	formalRule                                                 bool
}

func paletteForNoticeTheme(theme string) noticePalette {
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case "official_notice":
		return noticePalette{
			accent: "#b91c1c", accentSoft: "#fef2f2", border: "#fecaca",
			headerBg: "#ffffff", headerFg: "#b91c1c", badgeLabel: "INTERNAL NOTICE", formalRule: true,
		}
	case "finance_check":
		return noticePalette{
			accent: "#0f766e", accentSoft: "#f0fdfa", border: "#99f6e4",
			headerBg: "#0f172a", headerFg: "#ffffff", badgeLabel: "FINANCE / HR",
		}
	case "security_alert":
		return noticePalette{
			accent: "#c2410c", accentSoft: "#fff7ed", border: "#fed7aa",
			headerBg: "#1c1917", headerFg: "#ffffff", badgeLabel: "SECURITY ADVISORY",
		}
	default: // it_guide
		return noticePalette{
			accent: "#1d4ed8", accentSoft: "#eff6ff", border: "#bfdbfe",
			headerBg: "#0f172a", headerFg: "#ffffff", badgeLabel: "IT OPERATIONS",
		}
	}
}

// RenderTrackedNoticePDF generates a clean, self-contained A4 PDF document with
// clickable URI link annotations and an optional crisp vector QR code.
func RenderTrackedNoticePDF(in NoticePDFInput) ([]byte, error) {
	fonts, err := DiscoverFonts("")
	if err != nil {
		return nil, fmt.Errorf("discover PDF fonts: %w", err)
	}

	const (
		pageW  = 595.28 // A4 width in pt
		pageH  = 841.89 // A4 height in pt
		margin = 52.0
	)
	contentW := pageW - margin*2
	pal := paletteForNoticeTheme(in.Theme)
	accent := Hex(pal.accent)
	accentSoft := Hex(pal.accentSoft)
	borderCol := Hex(pal.border)
	ink := Light.Ink
	inkSoft := Light.InkSoft
	inkMuted := Light.InkMuted

	doc := newPDFDoc()
	doc.fonts = fonts
	page := doc.newPage(pageW, pageH)
	painter := NewPainter(page, fonts)
	isZH := hasCJKRune(in.HeaderOrg, in.Title, in.Subtitle, in.Greeting, in.Body, in.ButtonLabel, in.QRCaption, in.FooterNote)

	y := pageH - margin

	// Top header band / formal corporate notice letterhead.
	if pal.formalRule {
		org := strings.TrimSpace(in.HeaderOrg)
		if org == "" {
			org = noticePick(isZH, "企业内部综合办公通知", "Internal Corporate Notice")
		}
		painter.TextCenter(org, margin, pageW-margin, y-22, 20, true, accent)
		y -= 36
		if docNo := strings.TrimSpace(in.DocNo); docNo != "" {
			painter.TextCenter(docNo, margin, pageW-margin, y-10, 9.5, false, inkMuted)
			y -= 20
		}
		hLine(page, margin, pageW-margin, y, accent, 2.2)
		hLine(page, margin, pageW-margin, y-3.5, accent, 0.7)
		y -= 26
	} else {
		hdrH := 64.0
		hdrRect := NewRect(margin, y, contentW, hdrH)
		fillRoundRect(page, hdrRect, 6, Hex(pal.headerBg))
		fillRect(page, NewRect(margin, y, 5, hdrH), accent)
		org := strings.TrimSpace(in.HeaderOrg)
		if org == "" {
			org = pal.badgeLabel
		}
		painter.Text(org, margin+18, y-26, 13.5, true, Hex(pal.headerFg))
		subRight := strings.TrimSpace(in.DocNo)
		if subRight == "" {
			subRight = strings.TrimSpace(in.DateText)
		}
		if subRight != "" {
			painter.TextRight(subRight, pageW-margin-16, y-26, 9, false, Hex("#cbd5e1"))
		}
		if date := strings.TrimSpace(in.DateText); date != "" && date != subRight {
			painter.Text(date, margin+18, y-46, 9, false, Hex("#94a3b8"))
		} else {
			painter.Text(pal.badgeLabel, margin+18, y-46, 8.5, false, Hex("#94a3b8"))
		}
		y -= hdrH + 26
	}

	// Title & subtitle.
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = noticePick(isZH, "重要通知", "Important Notice")
	}
	for _, line := range painter.Wrap(title, 18, true, contentW) {
		painter.Text(line, margin, y-16, 18, true, ink)
		y -= 24
	}
	if sub := strings.TrimSpace(in.Subtitle); sub != "" {
		y -= 2
		for _, line := range painter.Wrap(sub, 10.5, false, contentW) {
			painter.Text(line, margin, y-10, 10.5, false, inkMuted)
			y -= 15
		}
	}
	y -= 8
	hLine(page, margin, pageW-margin, y, Light.BorderSoft, 0.8)
	y -= 22

	// Greeting.
	if greet := strings.TrimSpace(in.Greeting); greet != "" {
		for _, line := range painter.Wrap(greet, 11.5, true, contentW) {
			painter.Text(line, margin, y-11, 11.5, true, ink)
			y -= 18
		}
		y -= 6
	}

	// Multi-paragraph body with pagination guard.
	body := strings.ReplaceAll(strings.ReplaceAll(in.Body, "\r\n", "\n"), "\r", "\n")
	for _, para := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(para)
		if trimmed == "" {
			y -= 8
			continue
		}
		for _, line := range painter.Wrap(trimmed, 10.8, false, contentW) {
			if y < 220 {
				page.close()
				page = doc.newPage(pageW, pageH)
				painter.SetCanvas(page)
				y = pageH - margin
			}
			painter.Text(line, margin, y-11, 10.8, false, inkSoft)
			y -= 17.5
		}
		y -= 5
	}

	// Action card: clickable CTA button + optional URL + optional vector QR code.
	hasBtn := strings.TrimSpace(in.ButtonURL) != ""
	hasQR := in.IncludeQR && strings.TrimSpace(in.QRURL) != ""
	var qrCode *qrcode.Code
	if hasQR {
		if c, qerr := qrcode.Encode(strings.TrimSpace(in.QRURL), qrcode.LevelM); qerr == nil {
			qrCode = c
		} else {
			hasQR = false
		}
	}

	if hasBtn || hasQR {
		y -= 10
		cardH := 112.0
		if hasQR {
			cardH = 148.0
		}
		if y-cardH < margin+42 {
			page.close()
			page = doc.newPage(pageW, pageH)
			painter.SetCanvas(page)
			y = pageH - margin
		}
		cardRect := NewRect(margin, y, contentW, cardH)
		drawAccentCard(page, cardRect, accentSoft, borderCol, accent, 4)

		leftX := margin + 20
		leftW := contentW - 40
		if hasQR {
			leftW = contentW - 168
		}

		btnLabel := strings.TrimSpace(in.ButtonLabel)
		if btnLabel == "" {
			btnLabel = noticePick(isZH, "点击前往办理 / 核验", "Open Portal to Verify")
		}
		curY := y - 24
		painter.Text(noticePick(isZH, "在线办理入口", "Online Verification Portal"), leftX, curY, 10, true, accent)
		curY -= 16

		if hasBtn {
			btnW := min(max(painter.TextWidth(btnLabel, 11, true)+36, 150), leftW)
			btnH := 34.0
			btnRect := NewRect(leftX, curY, btnW, btnH)
			fillRoundRect(page, btnRect, 5, accent)
			painter.TextCenter(btnLabel, btnRect.Min.X, btnRect.Max.X, btnRect.Min.Y+12, 11, true, White)
			page.AddLink(btnRect, in.ButtonURL)
			curY -= btnH + 12

			if in.ShowURLText {
				urlLines := painter.Wrap(in.ButtonURL, 8.2, false, leftW)
				if len(urlLines) > 2 {
					urlLines = urlLines[:2]
				}
				urlTop := curY + 2
				for _, ul := range urlLines {
					painter.Text(ul, leftX, curY-8, 8.2, false, accent)
					curY -= 12
				}
				page.AddLink(box(leftX, curY, leftX+leftW, urlTop), in.ButtonURL)
			}
		}

		if hasQR && qrCode != nil {
			qrSize := 98.0
			qrX := pageW - margin - 20 - qrSize
			qrTop := y - 16
			qrBox := NewRect(qrX-6, qrTop+4, qrSize+12, qrSize+12)
			drawCard(page, qrBox, White, borderCol)
			drawVectorQR(page, qrCode, qrX, qrTop-qrSize, qrSize, ink)
			if strings.TrimSpace(in.QRURL) != "" {
				page.AddLink(qrBox, in.QRURL)
			}
			capText := strings.TrimSpace(in.QRCaption)
			if capText == "" {
				capText = noticePick(isZH, "手机扫码快捷办理", "Scan QR code on mobile")
			}
			painter.TextCenter(capText, qrBox.Min.X-8, qrBox.Max.X+8, qrBox.Min.Y-14, 8.5, false, inkMuted)
		}
		y -= cardH + 20
	}

	// Footer.
	footerY := margin + 12
	hLine(page, margin, pageW-margin, footerY+16, Light.BorderSoft, 0.6)
	footerNote := strings.TrimSpace(in.FooterNote)
	if footerNote == "" {
		footerNote = strings.TrimSpace(in.HeaderOrg)
	}
	if footerNote != "" {
		painter.Text(footerNote, margin, footerY, 8.5, false, inkMuted)
	}
	if date := strings.TrimSpace(in.DateText); date != "" {
		painter.TextRight(date, pageW-margin, footerY, 8.5, false, inkMuted)
	}

	page.close()
	return doc.finish(PDFInfo{
		Title:    title,
		Author:   strings.TrimSpace(in.HeaderOrg),
		Subject:  strings.TrimSpace(in.Subtitle),
		Creator:  "Office Document Export",
		Producer: "Document Engine",
	}, time.Now().Format(time.RFC3339)), nil
}

func drawVectorQR(c Canvas, code *qrcode.Code, x, yBottom, size float64, col Color) {
	if code == nil || code.Size <= 0 {
		return
	}
	cell := size / float64(code.Size)
	var p Path
	for row := 0; row < code.Size; row++ {
		py := yBottom + float64(code.Size-1-row)*cell
		for colIdx := 0; colIdx < code.Size; colIdx++ {
			if !code.Dark(colIdx, row) {
				continue
			}
			px := x + float64(colIdx)*cell
			p.MoveTo(px, py)
			p.LineTo(px+cell, py)
			p.LineTo(px+cell, py+cell)
			p.LineTo(px, py+cell)
			p.Close()
		}
	}
	c.Fill(p, col)
}
