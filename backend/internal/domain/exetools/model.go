package exetools

import "fishtool/internal/doctime"

const BuildKindFull, BuildKindBase, BuildKindPatch = "full", "base", "patch"

type CertInfo struct {
	Signed bool  `json:"signed"`
	Size   int64 `json:"size"`
}

type CodeTemplate struct {
	ID                   string          `json:"id"`
	Name                 string          `json:"name"`
	Description          string          `json:"description"`
	Code                 string          `json:"code"`
	ServerIP             string          `json:"server_ip"`
	ServerPort           int             `json:"server_port"`
	WebPort              int             `json:"web_port"`
	OutputName           string          `json:"output_name"`
	PostProcess          string          `json:"post_process"`
	PostProcessProfileID string          `json:"post_process_profile_id"`
	CreatedAt            doctime.Instant `json:"created_at"`
	UpdatedAt            doctime.Instant `json:"updated_at"`
}

type PostProcessProfile struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Template  string          `json:"template"`
	Config    string          `json:"config"`
	CreatedAt doctime.Instant `json:"created_at"`
	UpdatedAt doctime.Instant `json:"updated_at"`
}

type BuildAudit struct {
	ID               string          `json:"id"`
	CodeTemplateID   string          `json:"code_template_id"`
	CodeTemplateName string          `json:"code_template_name,omitempty"`
	ProfileID        string          `json:"profile_id"`
	StepNames        []string        `json:"step_names"`
	AttachmentIDs    []string        `json:"attachment_ids"`
	OutputKind       string          `json:"output_kind"`
	BuildKind        string          `json:"build_kind,omitempty"`
	PayloadID        string          `json:"payload_id"`
	CampaignID       string          `json:"campaign_id"`
	CampaignName     string          `json:"campaign_name,omitempty"`
	TargetID         string          `json:"target_id"`
	Result           string          `json:"result"`
	ErrorMessage     string          `json:"error_message,omitempty"`
	DurationMs       int64           `json:"duration_ms"`
	Revoked          bool            `json:"revoked"`
	CreatedAt        doctime.Instant `json:"created_at"`
}
