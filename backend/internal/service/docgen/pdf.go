package docgen

import (
	"errors"
	"strings"
	"time"

	domainatt "fishtool/internal/domain/attachment"
	"fishtool/internal/report"
	"fishtool/internal/service/mailer"
)

const ContentTypePDF = "application/pdf"

var validPDFThemes = map[string]bool{
	"":                true,
	"official_notice": true,
	"it_guide":        true,
	"finance_check":   true,
	"security_alert":  true,
}

func ValidatePDFSpec(spec domainatt.PDFDocSpec) error {
	if !validPDFThemes[strings.ToLower(strings.TrimSpace(spec.Theme))] {
		return errors.New("无效的 PDF 版式 theme（可选 official_notice | it_guide | finance_check | security_alert）")
	}
	if strings.TrimSpace(spec.Title) == "" {
		return errors.New("PDF 文档标题 title 不能为空")
	}
	if strings.TrimSpace(spec.Body) == "" {
		return errors.New("PDF 文档正文 body 不能为空")
	}
	return nil
}

func renderPDF(filename string, spec domainatt.PDFDocSpec, vars RenderVars) (RenderResult, error) {
	if err := ValidatePDFSpec(spec); err != nil {
		return RenderResult{}, err
	}
	vmap := vars.mapValues()
	sub := func(s string) string { return mailer.ReplaceVars(s, vmap) }

	headerOrg := strings.TrimSpace(sub(spec.HeaderOrg))
	if headerOrg == "" {
		headerOrg = strings.TrimSpace(vars.OrgName)
	}
	dateText := strings.TrimSpace(sub(spec.DateText))
	if dateText == "" {
		dateText = time.Now().Format("2006-01-02")
	}
	data, err := report.RenderTrackedNoticePDF(report.NoticePDFInput{
		Theme:       spec.Theme,
		HeaderOrg:   headerOrg,
		DocNo:       sub(spec.DocNo),
		Title:       sub(spec.Title),
		Subtitle:    sub(spec.Subtitle),
		Greeting:    sub(spec.Greeting),
		Body:        sub(spec.Body),
		ButtonLabel: sub(spec.ButtonLabel),
		ButtonURL:   strings.TrimSpace(vars.ClickURL),
		ShowURLText: spec.ShowURLText,
		IncludeQR:   spec.IncludeQR,
		QRURL:       strings.TrimSpace(vars.QRURL),
		QRCaption:   sub(spec.QRCaption),
		FooterNote:  sub(spec.FooterNote),
		DateText:    dateText,
	})
	if err != nil {
		return RenderResult{}, err
	}
	return RenderResult{
		Filename:    ensureFilenameExt(filename, ".pdf"),
		ContentType: ContentTypePDF,
		Data:        data,
	}, nil
}
