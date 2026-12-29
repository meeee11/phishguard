package dto

import (
	"context"
	"strings"

	"phishguard/internal/doctime"
	"phishguard/internal/domain/template"
	"phishguard/internal/store"
	"phishguard/pkg/msg"
	"phishguard/pkg/validator"
)

type CreateEmailTemplateRequest struct {
	Name           string   `json:"name" mcp:"desc=Template name"`
	Subject        string   `json:"subject" mcp:"desc=Email subject (supports {{.DisplayName}}, {{.Email}}, {{.OrgName}}, {{.CampaignName}})"`
	HTMLBody       string   `json:"html_body" mcp:"optional;desc=HTML body; use {{.ClickURL}} (or {{.ClickURL:<Format>}} for a site-configured entry link format, or {{.TrackingBaseURL}}/r/{{.ClickToken}}) for links and {{.QRCode}} for QR (do not hand-write {{.TrackingPixel}})"`
	TextBody       string   `json:"text_body" mcp:"optional;desc=Plain-text fallback body (at least one of html_body or text_body is required)"`
	Notes          string   `json:"notes" mcp:"optional"`
	Type           string   `json:"type" mcp:"optional"`
	Status         string   `json:"status" mcp:"optional;enum=active|draft|archived;desc=Template status (default active)"`
	AttachmentIDs  []string `json:"attachment_ids" mcp:"optional;desc=Attachment IDs from attachments_list"`
	LinkLabels     string   `json:"link_labels" mcp:"optional;desc=Comma-separated labels required before using {{.ClickToken_<label>}} or {{.QRCode_<label>}}"`
}

func (r CreateEmailTemplateRequest) Validate(ctx context.Context) *validator.Validator {
	return ValidateEmailTemplate(ctx, r.EmailTemplate())
}

func (r CreateEmailTemplateRequest) EmailTemplate() store.EmailTemplate {
	return store.EmailTemplate{
		Name: r.Name, Subject: r.Subject, HTMLBody: r.HTMLBody, TextBody: r.TextBody, Notes: r.Notes,
		Type: r.Type, Status: r.Status, AttachmentIDs: r.AttachmentIDs, LinkLabels: r.LinkLabels,
	}
}

type UpdateEmailTemplateRequest struct {
	ExpectedRevision int64     `json:"expected_revision" mcp:"optional;desc=Optimistic concurrency token: pass the template's current updated_at (UTC milliseconds); 0 or omitted skips the check"`
	Name             *string   `json:"name"`
	Subject          *string   `json:"subject"`
	HTMLBody         *string   `json:"html_body"`
	TextBody         *string   `json:"text_body"`
	Notes            *string   `json:"notes"`
	Type             *string   `json:"type"`
	Status           *string   `json:"status" mcp:"enum=active|draft|archived"`
	AttachmentIDs    *[]string `json:"attachment_ids"`
	LinkLabels       *string   `json:"link_labels"`
}

func (r UpdateEmailTemplateRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valOptName(v, r.Name, 0)
	valOptOneOf(v, "status", r.Status, string(store.StatusDraft), "active", "archived")
	return v
}

func (r UpdateEmailTemplateRequest) ApplyTo(t *store.EmailTemplate) {
	setPtr(&t.Name, r.Name)
	setPtr(&t.Subject, r.Subject)
	setPtr(&t.HTMLBody, r.HTMLBody)
	setPtr(&t.TextBody, r.TextBody)
	setPtr(&t.Notes, r.Notes)
	setPtr(&t.Type, r.Type)
	setPtr(&t.Status, r.Status)
	setPtr(&t.AttachmentIDs, r.AttachmentIDs)
	setPtr(&t.LinkLabels, r.LinkLabels)
}

func ValidateEmailTemplate(ctx context.Context, t store.EmailTemplate) *validator.Validator {
	v := validator.NewCtx(ctx)
	valName(v, t.Name, 0)
	v.Required("subject", t.Subject)
	if strings.TrimSpace(t.HTMLBody) == "" && strings.TrimSpace(t.TextBody) == "" {
		v.CustomKey("body", "validator.body_required", nil)
	}
	if unknown := template.UnknownPlaceholders(t.LinkLabels, []string{t.Subject, t.HTMLBody, t.TextBody}); len(unknown) > 0 {
		v.CustomKey("body", "validator.template_unknown_vars", msg.Params{"vars": strings.Join(unknown, ", ")})
	}
	v.OneOf("status", t.Status, string(store.StatusDraft), "active", "archived", "")
	return v
}

type CreateLLMConfigRequest struct {
	Name      string   `json:"name" mcp:"desc=LLM endpoint display name"`
	Provider  string   `json:"provider" mcp:"optional;enum=openai|deepseek|anthropic|ollama|custom;desc=Provider preset"`
	APIBase   string   `json:"api_base" mcp:"optional;desc=Base URL (http/https)"`
	APIKey    string   `json:"api_key" mcp:"optional;desc=API key (optional for local ollama)"`
	APIFormat string   `json:"api_format" mcp:"enum=openai|anthropic;desc=Wire protocol format"`
	Models    []string `json:"models" mcp:"optional;desc=Optional list of available model IDs"`
	Model     string   `json:"model" mcp:"optional;desc=Default model ID"`
	Status    string   `json:"status" mcp:"optional;enum=active|disabled;desc=Endpoint status (default active)"`
	Notes     string   `json:"notes" mcp:"optional"`
}

func validateLLMConn(v *validator.Validator, provider, apiFormat, apiBase string) {
	v.OneOf("provider", provider, "openai", "deepseek", "anthropic", "ollama", "custom", "")
	v.OneOf("api_format", apiFormat, "openai", "anthropic")
	validateHTTPURL(v, "api_base", apiBase)
}

func (r CreateLLMConfigRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valName(v, r.Name, 0)
	validateLLMConn(v, r.Provider, r.APIFormat, r.APIBase)
	v.OneOf("status", r.Status, "active", "disabled", "")
	return v
}

func (r CreateLLMConfigRequest) LLMConfig() store.LLMConfig {
	model := r.Model
	if model == "" && len(r.Models) > 0 {
		model = r.Models[0]
	}
	return store.LLMConfig{
		Name: r.Name, Provider: r.Provider, APIBase: r.APIBase, APIFormat: r.APIFormat,
		Models: sanitizeLLMModels(r.Models), Model: model, Status: r.Status, Notes: r.Notes,
	}
}

func sanitizeLLMModels(models []string) []string {
	seen, out := make(map[string]struct{}, len(models)), make([]string, 0, len(models))
	for _, m := range models {
		if m = strings.TrimSpace(m); m != "" {
			if _, dup := seen[m]; !dup {
				seen[m] = struct{}{}
				out = append(out, m)
				if len(out) >= 100 {
					break
				}
			}
		}
	}
	return out
}

type UpdateLLMConfigRequest struct {
	Name      *string   `json:"name"`
	Provider  *string   `json:"provider" mcp:"enum=openai|deepseek|anthropic|ollama|custom"`
	APIBase   *string   `json:"api_base"`
	APIKey    *string   `json:"api_key"`
	APIFormat *string   `json:"api_format" mcp:"enum=openai|anthropic"`
	Models    *[]string `json:"models"`
	Model     *string   `json:"model"`
	Status    *string   `json:"status" mcp:"enum=active|disabled"`
	Notes     *string   `json:"notes"`
}

func (r UpdateLLMConfigRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valOptName(v, r.Name, 0)
	valOptOneOf(v, "provider", r.Provider, "openai", "deepseek", "anthropic", "ollama", "custom", "")
	valOptOneOf(v, "api_format", r.APIFormat, "openai", "anthropic")
	valOptOneOf(v, "status", r.Status, "active", "disabled", "")
	if r.APIBase != nil {
		validateHTTPURL(v, "api_base", *r.APIBase)
	}
	return v
}

func (r UpdateLLMConfigRequest) ApplyTo(c *store.LLMConfig) {
	setPtr(&c.Name, r.Name)
	setPtr(&c.Provider, r.Provider)
	setPtr(&c.APIBase, r.APIBase)
	setPtr(&c.APIFormat, r.APIFormat)
	if r.Models != nil {
		c.Models = sanitizeLLMModels(*r.Models)
	}
	setPtr(&c.Model, r.Model)
	setPtr(&c.Status, r.Status)
	setPtr(&c.Notes, r.Notes)
}

type FetchLLMModelsRequest struct {
	ConfigID  string `json:"config_id,omitempty" mcp:"optional;desc=Saved LLM config ID whose stored API key will be reused if api_key is omitted"`
	Provider  string `json:"provider" mcp:"desc=Provider identifier (e.g. openai, anthropic, deepseek, custom)"`
	APIFormat string `json:"api_format" mcp:"enum=openai|anthropic;desc=Wire protocol format"`
	APIBase   string `json:"api_base" mcp:"desc=API base URL"`
	APIKey    string `json:"api_key" mcp:"optional;desc=Optional API key override (omit when using config_id)"`
}

func (r FetchLLMModelsRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	validateLLMConn(v, r.Provider, r.APIFormat, r.APIBase)
	return v
}

type TestLLMRequest struct {
	ConfigID  string `json:"config_id,omitempty" mcp:"optional;desc=Saved LLM config ID whose stored API key and defaults will be reused if omitted"`
	Provider  string `json:"provider" mcp:"optional;desc=Provider identifier"`
	APIFormat string `json:"api_format" mcp:"optional;enum=openai|anthropic;desc=Wire protocol format"`
	APIBase   string `json:"api_base" mcp:"optional;desc=API base URL"`
	APIKey    string `json:"api_key" mcp:"optional;desc=Optional API key override (omit when using config_id)"`
	Model     string `json:"model" mcp:"optional;desc=Model name to probe"`
}

func (r TestLLMRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	if strings.TrimSpace(r.ConfigID) == "" {
		validateLLMConn(v, r.Provider, r.APIFormat, r.APIBase)
		if strings.ToLower(strings.TrimSpace(r.Provider)) != "ollama" {
			v.Required("api_key", r.APIKey)
		}
		return v
	}
	if strings.TrimSpace(r.Provider) != "" {
		v.OneOf("provider", r.Provider, "openai", "deepseek", "anthropic", "ollama", "custom")
	}
	if strings.TrimSpace(r.APIFormat) != "" {
		v.OneOf("api_format", r.APIFormat, "openai", "anthropic")
	}
	if strings.TrimSpace(r.APIBase) != "" {
		validateHTTPURL(v, "api_base", r.APIBase)
	}
	return v
}

type GenerateLLMRequest struct {
	Prompt       string   `json:"prompt"`
	SystemPrompt string   `json:"system_prompt,omitempty"`
	MaxTokens    int      `json:"max_tokens,omitempty"`
	Temperature  *float64 `json:"temperature,omitempty"`
	ConfigID     string   `json:"config_id,omitempty"`
	Model        string   `json:"model,omitempty"`
}

func (r GenerateLLMRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	v.Required("prompt", r.Prompt)
	if r.MaxTokens != 0 {
		v.Range("max_tokens", r.MaxTokens, 1, 16384)
	}
	if r.Temperature != nil && (*r.Temperature < 0 || *r.Temperature > 1.5) {
		v.Custom("temperature", func() string { return "temperature must be between 0 and 1.5" })
	}
	return v
}

type LLMConfigResponse struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Provider  string          `json:"provider"`
	APIBase   string          `json:"api_base"`
	APIFormat string          `json:"api_format"`
	Models    []string        `json:"models"`
	Model     string          `json:"model"`
	Status    string          `json:"status"`
	Notes     string          `json:"notes"`
	CreatedAt doctime.Instant `json:"created_at"`
	UpdatedAt doctime.Instant `json:"updated_at"`
}

func LLMConfigResponseFromStore(c store.LLMConfig) LLMConfigResponse {
	models := c.Models
	if models == nil {
		models = []string{}
	}
	return LLMConfigResponse{
		ID: c.ID, Name: c.Name, Provider: c.Provider, APIBase: c.APIBase, APIFormat: c.APIFormat,
		Models: models, Model: c.Model, Status: c.Status, Notes: c.Notes, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}

func LLMConfigResponsesFromStore(configs []store.LLMConfig) []LLMConfigResponse {
	return mapSlice(configs, LLMConfigResponseFromStore)
}

type CreateMCPTokenRequest struct {
	Name     string `json:"name"`
	ReadOnly bool   `json:"read_only"`
}

func (r CreateMCPTokenRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	name := strings.TrimSpace(r.Name)
	v.Required("name", name).MaxLength("name", name, 64)
	return v
}

type (
	MCPTokenResponse struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		ReadOnly   bool   `json:"read_only"`
		CreatedAt  int64  `json:"created_at"`
		LastUsedAt *int64 `json:"last_used_at"`
		RevokedAt  *int64 `json:"revoked_at"`
	}
	MCPTokenCreatedResponse struct {
		MCPTokenResponse
		Token string `json:"token"`
	}
	MCPToolCallStat struct {
		ToolName      string `json:"tool_name"`
		Group         string `json:"group"`
		CallCount     int64  `json:"call_count"`
		SuccessCount  int64  `json:"success_count"`
		ErrorCount    int64  `json:"error_count"`
		AvgDurationMs int64  `json:"avg_duration_ms"`
		LastCalledAt  *int64 `json:"last_called_at"`
	}
	MCPGroupCallStat struct {
		Group        string `json:"group"`
		CallCount    int64  `json:"call_count"`
		SuccessCount int64  `json:"success_count"`
		ErrorCount   int64  `json:"error_count"`
		LastCalledAt *int64 `json:"last_called_at"`
	}
	MCPTokenCallStat struct {
		TokenID      string `json:"token_id"`
		TokenName    string `json:"token_name"`
		Revoked      bool   `json:"revoked"`
		CallCount    int64  `json:"call_count"`
		SuccessCount int64  `json:"success_count"`
		ErrorCount   int64  `json:"error_count"`
		LastCalledAt *int64 `json:"last_called_at"`
	}
	MCPStatsSummary struct {
		TotalCalls   int64  `json:"total_calls"`
		SuccessCalls int64  `json:"success_calls"`
		ErrorCalls   int64  `json:"error_calls"`
		ActiveTools  int    `json:"active_tools"`
		LastCalledAt *int64 `json:"last_called_at"`
	}
	MCPStatsResponse struct {
		Summary   MCPStatsSummary    `json:"summary"`
		ToolStats []MCPToolCallStat  `json:"tools"`
		Groups    []MCPGroupCallStat `json:"groups"`
		Tokens    []MCPTokenCallStat `json:"tokens"`
	}
	MCPStatsResetResponse struct {
		Reset bool `json:"reset"`
	}
)

func optMillis(ts doctime.Instant) *int64 {
	if !ts.Valid() {
		return nil
	}
	ms := ts.UnixMilli()
	return &ms
}

func MCPTokenResponsesFromStore(rows []store.MCPToken) []MCPTokenResponse {
	return mapSlice(rows, func(t store.MCPToken) MCPTokenResponse {
		return MCPTokenResponse{
			ID: t.ID, Name: t.Name, ReadOnly: t.ReadOnly, CreatedAt: t.CreatedAt.UnixMilli(),
			LastUsedAt: optMillis(t.LastUsedAt), RevokedAt: optMillis(t.RevokedAt),
		}
	})
}
