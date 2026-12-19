package attachment

import (
	"encoding/json"
	"strings"

	"fishtool/internal/doctime"
)

const (
	KindStatic       = "static"
	KindDocxTemplate = "docx_template"
	KindPDFDoc       = "pdf_doc"
	KindICSInvite    = "ics_invite"
)

type Attachment struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Kind        string          `json:"kind"`
	SpecJSON    string          `json:"spec_json,omitempty"`
	ContentType string          `json:"content_type"`
	StorageName string          `json:"-"`
	SizeBytes   int64           `json:"size_bytes"`
	SHA256      string          `json:"sha256"`
	CreatedAt   doctime.Instant `json:"created_at"`
}

func (a Attachment) EffectiveKind() string {
	switch strings.TrimSpace(a.Kind) {
	case KindDocxTemplate, KindPDFDoc, KindICSInvite:
		return strings.TrimSpace(a.Kind)
	default:
		return KindStatic
	}
}

func (a Attachment) IsDynamic() bool { return a.EffectiveKind() != KindStatic }

func (a Attachment) NeedsDiskFile() bool {
	k := a.EffectiveKind()
	return k == KindStatic || k == KindDocxTemplate
}

// PDFDocSpec configures a dynamically generated tracked PDF attachment.
type PDFDocSpec struct {
	Theme       string `json:"theme" mcp:"optional;enum=official_notice|it_guide|finance_check|security_alert;desc=Visual layout theme (default it_guide)"`
	HeaderOrg   string `json:"header_org" mcp:"optional;desc=Issuing organization or letterhead title (supports {{.OrgName}})"`
	DocNo       string `json:"doc_no" mcp:"optional;desc=Optional document reference number"`
	Title       string `json:"title" mcp:"desc=Document headline (supports template variables)"`
	Subtitle    string `json:"subtitle" mcp:"optional;desc=Optional subtitle or department line"`
	Greeting    string `json:"greeting" mcp:"optional;desc=Opening greeting (e.g. {{.DisplayName}} 您好：)"`
	Body        string `json:"body" mcp:"desc=Main multi-paragraph content (supports {{.DisplayName}}, {{.OrgName}}, {{.Email}})"`
	ButtonLabel string `json:"button_label" mcp:"optional;desc=Clickable CTA button label (default 点击前往办理 / 核验)"`
	ShowURLText bool   `json:"show_url_text" mcp:"optional;desc=Also render clickable tracking URL text below the button"`
	IncludeQR   bool   `json:"include_qr" mcp:"optional;desc=Embed a crisp per-target vector QR code linked to /qr/<token>"`
	QRCaption   string `json:"qr_caption" mcp:"optional;desc=Caption printed below the QR code"`
	FooterNote  string `json:"footer_note" mcp:"optional;desc=Footer note"`
	DateText    string `json:"date_text" mcp:"optional;desc=Optional date label (defaults to send date YYYY-MM-DD)"`
}

// ICSInviteSpec configures a dynamically generated RFC 5545 calendar invite (.ics).
type ICSInviteSpec struct {
	Summary        string `json:"summary" mcp:"desc=Meeting title (supports {{.DisplayName}}, {{.OrgName}})"`
	Description    string `json:"description" mcp:"optional;desc=Meeting agenda / join instructions (supports {{.ClickURL}}, {{.DisplayName}}, {{.OrgName}})"`
	Location       string `json:"location" mcp:"optional;desc=Meeting location or join URL (defaults to {{.ClickURL}})"`
	OrganizerName  string `json:"organizer_name" mcp:"optional;desc=Organizer display name (defaults to SMTP sender name)"`
	OrganizerEmail string `json:"organizer_email" mcp:"optional;desc=Organizer email (defaults to SMTP From address)"`
	StartTime      string `json:"start_time" mcp:"optional;desc=RFC3339 start timestamp (if omitted, defaults to next business morning 10:00 local time)"`
	DurationMin    int    `json:"duration_min" mcp:"optional;desc=Meeting duration in minutes (15-480, default 60)"`
	ReminderMin    int    `json:"reminder_min" mcp:"optional;desc=VALARM reminder minutes before start (0 disables, default 15)"`
}

// DocxTemplateSpec records inspected placeholder metadata for an uploaded dynamic .docx template.
type DocxTemplateSpec struct {
	DetectedVars []string `json:"detected_vars,omitempty"`
	HasClickLink bool     `json:"has_click_link"`
	HasQRSlot    bool     `json:"has_qr_slot"`
	QRMediaPaths []string `json:"qr_media_paths,omitempty"`
}

func ParseSpec[T any](raw string) (T, error) {
	var out T
	if strings.TrimSpace(raw) == "" {
		return out, nil
	}
	err := json.Unmarshal([]byte(raw), &out)
	return out, err
}
