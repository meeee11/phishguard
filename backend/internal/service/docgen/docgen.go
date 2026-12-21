package docgen

import (
	"errors"
	"fmt"
	"strings"

	domainatt "fishtool/internal/domain/attachment"
)

// RenderVars holds per-target substitution values used when personalizing dynamic attachments.
type RenderVars struct {
	Email           string
	DisplayName     string
	OrgName         string
	CampaignName    string
	ClickURL        string
	ClickToken      string
	TrackingBaseURL string
	QRURL           string
	OrganizerName   string
	OrganizerEmail  string
	TargetKey       string // stable per-target identifier for deterministic ICS UID
}

func (v RenderVars) mapValues() map[string]string {
	return map[string]string{
		"Email":           v.Email,
		"DisplayName":     v.DisplayName,
		"OrgName":         v.OrgName,
		"CampaignName":    v.CampaignName,
		"ClickURL":        v.ClickURL,
		"ClickToken":      v.ClickToken,
		"TrackingBaseURL": v.TrackingBaseURL,
		"QRCodeURL":       v.QRURL,
	}
}

// RenderResult is a personalized attachment produced for a single target.
type RenderResult struct {
	Filename     string
	ContentType  string
	Data         []byte
	CalendarBody string // non-empty for ics_invite (embedded as text/calendar; method=REQUEST)
}

// AttachmentNeeds summarizes what tracking tokens a dynamic attachment requires.
type AttachmentNeeds struct {
	NeedsClick   bool
	NeedsQR      bool
	DetectedVars []string
}

// CompiledAttachment holds pre-parsed template state cached once per campaign send scope.
type CompiledAttachment struct {
	Attachment domainatt.Attachment
	Needs      AttachmentNeeds
	pdfSpec    domainatt.PDFDocSpec
	icsSpec    domainatt.ICSInviteSpec
	docx       *compiledDocx
}

// Compile parses and validates a dynamic attachment once so per-target rendering stays fast.
func Compile(att domainatt.Attachment, fileBytes []byte) (*CompiledAttachment, error) {
	kind := att.EffectiveKind()
	ca := &CompiledAttachment{Attachment: att}
	switch kind {
	case domainatt.KindPDFDoc:
		spec, err := domainatt.ParseSpec[domainatt.PDFDocSpec](att.SpecJSON)
		if err != nil {
			return nil, fmt.Errorf("invalid pdf_doc spec: %w", err)
		}
		if err := ValidatePDFSpec(spec); err != nil {
			return nil, err
		}
		ca.pdfSpec = spec
		ca.Needs = AttachmentNeeds{NeedsClick: true, NeedsQR: spec.IncludeQR}
		return ca, nil

	case domainatt.KindICSInvite:
		spec, err := domainatt.ParseSpec[domainatt.ICSInviteSpec](att.SpecJSON)
		if err != nil {
			return nil, fmt.Errorf("invalid ics_invite spec: %w", err)
		}
		if spec.ReminderMin == 0 && !strings.Contains(att.SpecJSON, `"reminder_min"`) {
			spec.ReminderMin = 15
		}
		if err := ValidateICSSpec(spec); err != nil {
			return nil, err
		}
		ca.icsSpec = spec
		ca.Needs = AttachmentNeeds{NeedsClick: true}
		return ca, nil

	case domainatt.KindDocxTemplate:
		if len(fileBytes) == 0 {
			return nil, errors.New("docx_template requires source file bytes")
		}
		cd, err := compileDocx(fileBytes)
		if err != nil {
			return nil, err
		}
		ca.docx = cd
		ca.Needs = AttachmentNeeds{
			NeedsClick:   cd.spec.HasClickLink,
			NeedsQR:      cd.spec.HasQRSlot,
			DetectedVars: cd.spec.DetectedVars,
		}
		return ca, nil

	default:
		return nil, fmt.Errorf("attachment %q is not dynamic (kind=%q)", att.Name, kind)
	}
}

// Render generates a personalized attachment artifact for one target.
func (ca *CompiledAttachment) Render(vars RenderVars) (RenderResult, error) {
	if ca == nil {
		return RenderResult{}, errors.New("nil compiled attachment")
	}
	switch ca.Attachment.EffectiveKind() {
	case domainatt.KindPDFDoc:
		return renderPDF(ca.Attachment.Name, ca.pdfSpec, vars)
	case domainatt.KindICSInvite:
		return renderICS(ca.Attachment.ID, ca.Attachment.Name, ca.icsSpec, vars)
	case domainatt.KindDocxTemplate:
		return renderDocx(ca.Attachment.Name, ca.docx, vars)
	default:
		return RenderResult{}, fmt.Errorf("unsupported dynamic attachment kind %q", ca.Attachment.Kind)
	}
}

// SampleVars returns realistic demo variables for preview/download verification.
// Pass optional lang ("en" or default "zh") to localize sample defaults.
func SampleVars(email, displayName, orgName, clickURL, qrURL string, lang ...string) RenderVars {
	isEN := len(lang) > 0 && strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang[0])), "en")
	if strings.TrimSpace(email) == "" {
		if isEN {
			email = "alex.chen@example.com"
		} else {
			email = "zhangsan@example.com"
		}
	}
	if strings.TrimSpace(displayName) == "" {
		if isEN {
			displayName = "Alex Chen"
		} else {
			displayName = "张明"
		}
	}
	if strings.TrimSpace(orgName) == "" {
		if isEN {
			orgName = "Acme Corp"
		} else {
			orgName = "示例科技集团"
		}
	}
	if strings.TrimSpace(clickURL) == "" {
		clickURL = "https://portal.example.com/r/sample-preview-token"
	}
	if strings.TrimSpace(qrURL) == "" {
		qrURL = "https://portal.example.com/qr/sample-preview-qr"
	}
	campName, organizerName := "安全意识预览样本", "综合行政与信息化中心"
	if isEN {
		campName, organizerName = "Security Awareness Preview", "IT Operations & Administration"
	}
	return RenderVars{
		Email:           strings.TrimSpace(email),
		DisplayName:     strings.TrimSpace(displayName),
		OrgName:         strings.TrimSpace(orgName),
		CampaignName:    campName,
		ClickURL:        strings.TrimSpace(clickURL),
		ClickToken:      "sample-preview-token",
		TrackingBaseURL: "https://portal.example.com",
		QRURL:           strings.TrimSpace(qrURL),
		OrganizerName:   organizerName,
		OrganizerEmail:  "notice@example.com",
		TargetKey:       "preview-sample",
	}
}

// NeedsFromMetadata inspects an Attachment record without reading disk bytes (for fast prechecks).
func NeedsFromMetadata(att domainatt.Attachment) AttachmentNeeds {
	switch att.EffectiveKind() {
	case domainatt.KindPDFDoc:
		spec, _ := domainatt.ParseSpec[domainatt.PDFDocSpec](att.SpecJSON)
		return AttachmentNeeds{NeedsClick: true, NeedsQR: spec.IncludeQR}
	case domainatt.KindICSInvite:
		return AttachmentNeeds{NeedsClick: true}
	case domainatt.KindDocxTemplate:
		spec, _ := domainatt.ParseSpec[domainatt.DocxTemplateSpec](att.SpecJSON)
		return AttachmentNeeds{NeedsClick: spec.HasClickLink, NeedsQR: spec.HasQRSlot, DetectedVars: spec.DetectedVars}
	default:
		return AttachmentNeeds{}
	}
}

func ensureFilenameExt(name, ext string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "document" + ext
	}
	if !strings.HasSuffix(strings.ToLower(name), strings.ToLower(ext)) {
		return name + ext
	}
	return name
}
