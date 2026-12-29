package dto

import (
	"context"
	"strings"

	domainflow "phishguard/internal/domain/flow"
	"phishguard/pkg/validator"
)

type ScenarioAISiblingPage struct {
	Path     string `json:"path"`
	Title    string `json:"title"`
	PageType string `json:"page_type"`
}

type GenerateScenarioPageAIRequest struct {
	Prompt        string                  `json:"prompt"`
	Mode          string                  `json:"mode,omitempty"`      // generate | refine | polish | fix
	PageType      string                  `json:"page_type,omitempty"` // form | static | delay
	PageTitle     string                  `json:"page_title,omitempty"`
	PagePath      string                  `json:"page_path,omitempty"`
	SubmitPolicy  string                  `json:"submit_policy,omitempty"`
	StylePreset   string                  `json:"style_preset,omitempty"` // corporate_portal | security_notice | verification_card | awareness_debrief | minimal_modern
	Language      string                  `json:"language,omitempty"`     // zh-CN | en-US
	CurrentHTML   string                  `json:"current_html,omitempty"`
	QualityIssues []string                `json:"quality_issues,omitempty"`
	ScenarioName  string                  `json:"scenario_name,omitempty"`
	ThemeCSS      string                  `json:"theme_css,omitempty"`
	SiblingPages  []ScenarioAISiblingPage `json:"sibling_pages,omitempty"`
	ConfigID      string                  `json:"config_id,omitempty"`
	Model         string                  `json:"model,omitempty"`
}

func (r GenerateScenarioPageAIRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	mode := strings.TrimSpace(r.Mode)
	if mode == "" {
		mode = "generate"
	}
	v.OneOf("mode", mode, "generate", "refine", "polish", "fix")
	if mode == "generate" || mode == "refine" {
		v.Required("prompt", r.Prompt)
	}
	if (mode == "refine" || mode == "polish" || mode == "fix") && strings.TrimSpace(r.CurrentHTML) == "" {
		v.Required("current_html", r.CurrentHTML)
	}
	v.OneOf("page_type", strings.TrimSpace(r.PageType), "", "form", "static", "delay")
	v.OneOf("style_preset", strings.TrimSpace(r.StylePreset), "", "corporate_portal", "security_notice", "verification_card", "awareness_debrief", "minimal_modern")
	return v
}

type GenerateScenarioAIRequest struct {
	Prompt           string `json:"prompt" mcp:"desc=Natural-language description of the phishing drill scenario to generate (theme, target flow, brand/department context)"`
	ThemePreset      string `json:"theme_preset,omitempty" mcp:"optional;enum=retry_verify|multi_step_confirm|policy_ack|device_routing|custom;desc=Workflow blueprint preset (default custom)"`
	PageCount        int    `json:"page_count,omitempty" mcp:"optional;desc=Target number of pages (2-5)"`
	IncludeRetry     bool   `json:"include_retry,omitempty" mcp:"optional;desc=Include a first-submit retry/error-feedback step on the primary form"`
	IncludeAwareness *bool  `json:"include_awareness,omitempty" mcp:"optional;desc=Include a final security-awareness debrief page (default true)"`
	StylePreset      string `json:"style_preset,omitempty" mcp:"optional;enum=auto|corporate_portal|security_notice|verification_card|awareness_debrief|minimal_modern;desc=Visual design preset (default auto — lets the anti-slop theme dealer pick a grounded palette)"`
	Language         string `json:"language,omitempty" mcp:"optional;enum=zh-CN|en-US;desc=Generated copy language (default zh-CN)"`
	ConfigID         string `json:"config_id,omitempty" mcp:"optional;desc=Optional specific LLM config ID (defaults to first active config)"`
	Model            string `json:"model,omitempty" mcp:"optional;desc=Optional model name override"`
}

func (r GenerateScenarioAIRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	v.Required("prompt", r.Prompt)
	if r.PageCount != 0 {
		v.Range("page_count", r.PageCount, 2, 5)
	}
	v.OneOf("theme_preset", strings.TrimSpace(r.ThemePreset), "", "retry_verify", "multi_step_confirm", "policy_ack", "device_routing", "custom")
	v.OneOf("style_preset", strings.TrimSpace(r.StylePreset), "", "auto", "corporate_portal", "security_notice", "verification_card", "awareness_debrief", "minimal_modern")
	return v
}

type ScenarioAIGeneratedResponse struct {
	Scenario     ScenarioImportRequest          `json:"scenario"`
	Validation   ScenarioValidationResponse     `json:"validation"`
	PageQuality  []domainflow.PageQualityReport `json:"page_quality"`
	AverageScore int                            `json:"average_score"`
	Model        string                         `json:"model,omitempty"`
	Repairs      []string                       `json:"repairs,omitempty"`
}
