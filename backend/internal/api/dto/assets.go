package dto

import (
	"context"
	"strings"
	"unicode"

	"fishtool/internal/doctime"
	"fishtool/internal/domain/template"
	"fishtool/internal/service/exebuild"
	"fishtool/internal/store"
	"fishtool/pkg/msg"
	"fishtool/pkg/validator"
)

type CreateEmailTemplateRequest struct {
	Name           string   `json:"name" mcp:"desc=Template name"`
	Subject        string   `json:"subject" mcp:"desc=Email subject (supports {{.DisplayName}}, {{.Email}}, {{.OrgName}}, {{.CampaignName}})"`
	HTMLBody       string   `json:"html_body" mcp:"optional;desc=HTML body; use {{.TrackingBaseURL}}/r/{{.ClickToken}} for links and {{.QRCode}} for QR (do not hand-write {{.TrackingPixel}})"`
	TextBody       string   `json:"text_body" mcp:"optional;desc=Plain-text fallback body (at least one of html_body or text_body is required)"`
	Notes          string   `json:"notes" mcp:"optional"`
	Type           string   `json:"type" mcp:"optional"`
	Status         string   `json:"status" mcp:"optional;enum=active|draft|archived;desc=Template status (default active)"`
	AttachmentIDs  []string `json:"attachment_ids" mcp:"optional;desc=Attachment IDs from attachments_list"`
	CodeTemplateID string   `json:"code_template_id" mcp:"optional;desc=Optional EXE code template ID"`
	LinkLabels     string   `json:"link_labels" mcp:"optional;desc=Comma-separated labels required before using {{.ClickToken_<label>}} or {{.QRCode_<label>}}"`
}

func (r CreateEmailTemplateRequest) Validate(ctx context.Context) *validator.Validator {
	return ValidateEmailTemplate(ctx, r.EmailTemplate())
}

func (r CreateEmailTemplateRequest) EmailTemplate() store.EmailTemplate {
	return store.EmailTemplate{
		Name: r.Name, Subject: r.Subject, HTMLBody: r.HTMLBody, TextBody: r.TextBody, Notes: r.Notes,
		Type: r.Type, Status: r.Status, AttachmentIDs: r.AttachmentIDs, CodeTemplateID: r.CodeTemplateID, LinkLabels: r.LinkLabels,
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
	CodeTemplateID   *string   `json:"code_template_id"`
	LinkLabels       *string   `json:"link_labels"`
}

func (r UpdateEmailTemplateRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valOptName(v, r.Name, 0)
	valOptOneOf(v, "status", r.Status, string(store.StatusDraft), "active", "archived", "")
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
	setPtr(&t.CodeTemplateID, r.CodeTemplateID)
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
	ConfigID  string `json:"config_id,omitempty" mcp:"optional;desc=Saved LLM config ID whose stored API key will be reused if api_key is omitted"`
	Provider  string `json:"provider" mcp:"desc=Provider identifier"`
	APIFormat string `json:"api_format" mcp:"enum=openai|anthropic;desc=Wire protocol format"`
	APIBase   string `json:"api_base" mcp:"desc=API base URL"`
	APIKey    string `json:"api_key" mcp:"optional;desc=Optional API key override (omit when using config_id)"`
	Model     string `json:"model" mcp:"optional;desc=Model name to probe"`
}

func (r TestLLMRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	validateLLMConn(v, r.Provider, r.APIFormat, r.APIBase)
	if strings.TrimSpace(r.ConfigID) == "" && strings.ToLower(strings.TrimSpace(r.Provider)) != "ollama" {
		v.Required("api_key", r.APIKey)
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

type CreateCodeTemplateRequest struct {
	Name                 string   `json:"name" mcp:"desc=Code template name"`
	Description          string   `json:"description" mcp:"optional"`
	Code                 string   `json:"code" mcp:"optional;desc=C++ beacon source code"`
	ServerIP             string   `json:"server_ip" mcp:"desc=C2 callback host or IP"`
	ServerPort           int      `json:"server_port" mcp:"desc=C2 callback port 1-65535"`
	OutputName           string   `json:"output_name" mcp:"optional;desc=Output executable filename"`
	PostProcess          JSONText `json:"post_process" mcp:"optional;desc=JSON array string (or native JSON array) of {step, params}"`
	PostProcessProfileID string   `json:"post_process_profile_id" mcp:"optional;desc=Saved post-process profile ID"`
}

func (r CreateCodeTemplateRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valName(v, r.Name, 0)
	v.Required("server_ip", r.ServerIP)
	v.Range("server_port", r.ServerPort, 1, 65535)
	validateOutputName(v, r.OutputName)
	validatePostProcessJSON(v, string(r.PostProcess))
	return v
}

func (r CreateCodeTemplateRequest) CodeTemplate() store.CodeTemplate {
	return store.CodeTemplate{
		Name: r.Name, Description: r.Description, Code: r.Code, ServerIP: r.ServerIP, ServerPort: r.ServerPort,
		OutputName: r.OutputName, PostProcess: string(r.PostProcess), PostProcessProfileID: r.PostProcessProfileID,
	}
}

type UpdateCodeTemplateRequest struct {
	Name                 *string   `json:"name"`
	Description          *string   `json:"description"`
	Code                 *string   `json:"code"`
	ServerIP             *string   `json:"server_ip"`
	ServerPort           *int      `json:"server_port"`
	OutputName           *string   `json:"output_name"`
	PostProcess          *JSONText `json:"post_process" mcp:"desc=JSON array string (or native JSON array) of {step, params}"`
	PostProcessProfileID *string   `json:"post_process_profile_id"`
}

func (r UpdateCodeTemplateRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valOptName(v, r.Name, 0)
	valOptReq(v, "server_ip", r.ServerIP)
	valOptRange(v, "server_port", r.ServerPort, 1, 65535)
	if r.OutputName != nil {
		validateOutputName(v, *r.OutputName)
	}
	if r.PostProcess != nil {
		validatePostProcessJSON(v, string(*r.PostProcess))
	}
	return v
}

func (r UpdateCodeTemplateRequest) ApplyTo(c *store.CodeTemplate) {
	setPtr(&c.Name, r.Name)
	setPtr(&c.Description, r.Description)
	setPtr(&c.Code, r.Code)
	setPtr(&c.ServerIP, r.ServerIP)
	setPtr(&c.ServerPort, r.ServerPort)
	setPtr(&c.OutputName, r.OutputName)
	setJSONText(&c.PostProcess, r.PostProcess)
	setPtr(&c.PostProcessProfileID, r.PostProcessProfileID)
}

func validateOutputName(v *validator.Validator, value string) {
	value = strings.TrimSpace(value)
	switch {
	case value == "":
	case len([]rune(value)) > 128:
		v.CustomKey("output_name", "validator.max_length", msg.Params{"max": 128})
	case strings.ContainsAny(value, `/\:"<>|`):
		v.CustomKey("output_name", "validator.no_path_chars", nil)
	default:
		for _, r := range value {
			if unicode.IsControl(r) {
				v.CustomKey("output_name", "validator.no_control_chars", nil)
				return
			}
		}
	}
}

func validatePostProcessJSON(v *validator.Validator, raw string) {
	if _, err := exebuild.ParseStepConfigs(raw); err != nil {
		v.CustomKey("post_process", "validator.post_process_json", nil)
	}
}

type CodeTemplateSummary struct {
	ID                   string          `json:"id"`
	Name                 string          `json:"name"`
	Description          string          `json:"description"`
	ServerIP             string          `json:"server_ip"`
	ServerPort           int             `json:"server_port"`
	OutputName           string          `json:"output_name"`
	PostProcess          string          `json:"post_process"`
	PostProcessProfileID string          `json:"post_process_profile_id"`
	CreatedAt            doctime.Instant `json:"created_at"`
	UpdatedAt            doctime.Instant `json:"updated_at"`
}

func CodeTemplateSummaryFromStore(c store.CodeTemplate) CodeTemplateSummary {
	return CodeTemplateSummary{
		ID: c.ID, Name: c.Name, Description: c.Description, ServerIP: c.ServerIP, ServerPort: c.ServerPort,
		OutputName: c.OutputName, PostProcess: c.PostProcess, PostProcessProfileID: c.PostProcessProfileID,
		CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}

func CodeTemplateSummariesFromStore(templates []store.CodeTemplate) []CodeTemplateSummary {
	return mapSlice(templates, CodeTemplateSummaryFromStore)
}

type CodeTemplateResponse struct {
	ID                   string          `json:"id"`
	Name                 string          `json:"name"`
	Description          string          `json:"description"`
	Code                 string          `json:"code"`
	ServerIP             string          `json:"server_ip"`
	ServerPort           int             `json:"server_port"`
	OutputName           string          `json:"output_name"`
	PostProcess          string          `json:"post_process"`
	PostProcessProfileID string          `json:"post_process_profile_id"`
	CreatedAt            doctime.Instant `json:"created_at"`
	UpdatedAt            doctime.Instant `json:"updated_at"`
}

func CodeTemplateResponseFromStore(c store.CodeTemplate) CodeTemplateResponse {
	return CodeTemplateResponse{
		ID: c.ID, Name: c.Name, Description: c.Description, Code: c.Code, ServerIP: c.ServerIP, ServerPort: c.ServerPort,
		OutputName: c.OutputName, PostProcess: c.PostProcess, PostProcessProfileID: c.PostProcessProfileID,
		CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}

type GenerateCodeRequest struct {
	Prompt   string `json:"prompt" mcp:"desc=Natural-language specification of the C++ beacon behavior to generate via LLM"`
	ConfigID string `json:"config_id,omitempty" mcp:"optional;desc=Optional specific LLM config ID (defaults to first active config)"`
	Model    string `json:"model,omitempty" mcp:"optional;desc=Optional model name override"`
}

func (r GenerateCodeRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	v.Required("prompt", r.Prompt)
	return v
}

type GenerateCodeResponse struct {
	Code string `json:"code"`
}

type CreateDynamicAttachmentRequest struct {
	Name string   `json:"name" mcp:"desc=Output filename (e.g. 年度福利通知.pdf or 季度安全例会.ics)"`
	Kind string   `json:"kind" mcp:"enum=pdf_doc|ics_invite;desc=Dynamic attachment type: pdf_doc (tracked PDF notice with clickable link & optional QR) or ics_invite (RFC 5545 calendar invite)"`
	Spec JSONText `json:"spec" mcp:"json=object;desc=PDFDocSpec (theme, header_org, title, greeting, body, button_label, show_url_text, include_qr, qr_caption, footer_note) or ICSInviteSpec (summary, description, location, organizer_name, organizer_email, start_time, duration_min, reminder_min)"`
}

type UpdateAttachmentRequest struct {
	Name *string   `json:"name,omitempty" mcp:"optional;desc=New filename"`
	Kind *string   `json:"kind,omitempty" mcp:"optional;enum=static|docx_template|pdf_doc|ics_invite;desc=Switch static .docx <-> docx_template, or keep existing dynamic kind"`
	Spec *JSONText `json:"spec,omitempty" mcp:"optional;json=object;desc=Updated PDFDocSpec or ICSInviteSpec object/JSON string"`
}

type PreviewAttachmentRequest struct {
	Email       string `json:"email,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	OrgName     string `json:"org_name,omitempty"`
	ClickURL    string `json:"click_url,omitempty"`
	QRURL       string `json:"qr_url,omitempty"`
}

type CreateListenerRequest struct {
	Name     string `json:"name" mcp:"desc=Listener display name"`
	BindAddr string `json:"bind_addr" mcp:"optional;desc=Listen IP address (default 0.0.0.0)"`
	Port     int    `json:"port" mcp:"desc=Listen port 1-65535"`
}

func (r CreateListenerRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valName(v, r.Name, 0)
	v.Range("port", r.Port, 1, 65535)
	validateBindAddr(v, r.BindAddr)
	return v
}

func (r CreateListenerRequest) Listener() store.BeaconListener {
	bindAddr := r.BindAddr
	if bindAddr == "" {
		bindAddr = "0.0.0.0"
	}
	return store.BeaconListener{Name: r.Name, BindAddr: bindAddr, Port: r.Port}
}

type UpdateListenerRequest struct {
	Name     *string `json:"name"`
	BindAddr *string `json:"bind_addr"`
	Port     *int    `json:"port"`
}

func (r UpdateListenerRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valOptName(v, r.Name, 0)
	valOptRange(v, "port", r.Port, 1, 65535)
	if r.BindAddr != nil {
		validateBindAddr(v, *r.BindAddr)
	}
	return v
}

func (r UpdateListenerRequest) ApplyTo(l *store.BeaconListener) {
	setPtr(&l.Name, r.Name)
	setPtr(&l.BindAddr, r.BindAddr)
	setPtr(&l.Port, r.Port)
}

type ListenerResponse struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	BindAddr  string          `json:"bind_addr"`
	Port      int             `json:"port"`
	Status    string          `json:"status"`
	CreatedAt doctime.Instant `json:"created_at"`
	UpdatedAt doctime.Instant `json:"updated_at"`
}

func ListenerResponseFromStore(l store.BeaconListener) ListenerResponse {
	return ListenerResponse{ID: l.ID, Name: l.Name, BindAddr: l.BindAddr, Port: l.Port, Status: l.Status, CreatedAt: l.CreatedAt, UpdatedAt: l.UpdatedAt}
}

func ListenerResponsesFromStore(listeners []store.BeaconListener) []ListenerResponse {
	return mapSlice(listeners, ListenerResponseFromStore)
}

type VictimResponse struct {
	ID              string          `json:"id"`
	ListenerID      string          `json:"listener_id"`
	PayloadID       string          `json:"payload_id"`
	CampaignID      string          `json:"campaign_id"`
	TargetID        string          `json:"target_id"`
	Hostname        string          `json:"hostname"`
	Username        string          `json:"username"`
	MACAddress      string          `json:"mac_address"`
	InternalIPs     string          `json:"internal_ips"`
	PublicIP        string          `json:"public_ip"`
	OSVersion       string          `json:"os_version"`
	Uptime          string          `json:"uptime"`
	ScreenshotFile  string          `json:"screenshot_file"`
	ScreenshotLocal string          `json:"screenshot_local"`
	SocketSourceIP  string          `json:"socket_source_ip"`
	ExtraJSON       string          `json:"extra_data"`
	FirstSeenAt     doctime.Instant `json:"first_seen_at"`
	LastSeenAt      doctime.Instant `json:"last_seen_at"`
	CreatedAt       doctime.Instant `json:"created_at"`
	UpdatedAt       doctime.Instant `json:"updated_at"`
}

func VictimResponseFromStore(v store.BeaconVictim) VictimResponse {
	return VictimResponse{
		ID: v.ID, ListenerID: v.ListenerID, PayloadID: v.PayloadID, CampaignID: v.CampaignID, TargetID: v.TargetID,
		Hostname: v.Hostname, Username: v.Username, MACAddress: v.MACAddress, InternalIPs: v.InternalIPs,
		PublicIP: v.PublicIP, OSVersion: v.OSVersion, Uptime: v.Uptime, ScreenshotFile: v.ScreenshotFile,
		ScreenshotLocal: v.ScreenshotLocal, SocketSourceIP: v.SocketSourceIP, ExtraJSON: v.ExtraJSON,
		FirstSeenAt: v.FirstSeenAt, LastSeenAt: v.LastSeenAt, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt,
	}
}

func VictimResponsesFromStore(victims []store.BeaconVictim) []VictimResponse {
	return mapSlice(victims, VictimResponseFromStore)
}

type GenerateEXERequest struct {
	ListenerID string `json:"listener_id"`
	IncludePDF bool   `json:"include_pdf"`
}

func (r GenerateEXERequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	v.Required("listener_id", r.ListenerID)
	return v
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
