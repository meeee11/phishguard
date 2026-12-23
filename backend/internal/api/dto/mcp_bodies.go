package dto

import (
	domainflow "fishtool/internal/domain/flow"
)

// Shared HTTP + MCP request body DTOs (single source of truth; eliminates MCP shadow DTO drift).

type (
	CampaignLinksRequest struct {
		Targets  []string `json:"targets" mcp:"optional;desc=Specific target IDs to generate links for (omit when all=true)"`
		All      bool     `json:"all" mcp:"optional;desc=Generate distribution links for all active targets (default false)"`
		MarkSent bool     `json:"mark_sent" mcp:"optional;desc=Also mark generated targets as sent (default false)"`
	}
	CampaignRevokeLinksRequest struct {
		Targets []string `json:"targets"`
	}
	CreateScenarioRequest struct {
		Name           string         `json:"name" mcp:"desc=Scenario name"`
		Description    string         `json:"description" mcp:"optional"`
		LayoutHTML     string         `json:"layout_html" mcp:"optional"`
		ThemeCSS       string         `json:"theme_css" mcp:"optional"`
		AccessPolicy   string         `json:"access_policy" mcp:"optional;enum=visited_or_current|current_only|open;desc=Controls multi-tab/back-button access (default visited_or_current)"`
		CompletionPath string         `json:"completion_path" mcp:"optional;desc=Path visitors are redirected to after completing the flow"`
		Config         map[string]any `json:"config,omitempty" mcp:"optional;desc=Extended scenario config (reentry_policy, decision_hosts, canvas_layout)"`
	}
	UpdateScenarioRequest struct {
		Name           *string                    `json:"name,omitempty"`
		Description    *string                    `json:"description,omitempty"`
		LayoutHTML     *string                    `json:"layout_html,omitempty"`
		ThemeCSS       *string                    `json:"theme_css,omitempty"`
		EntryPageID    *string                    `json:"entry_page_id,omitempty"`
		AccessPolicy   *string                    `json:"access_policy,omitempty" mcp:"enum=visited_or_current|current_only|open"`
		CompletionPath *string                    `json:"completion_path,omitempty"`
		Status         *string                    `json:"status,omitempty" mcp:"enum=active|draft|archived"`
		Config         *domainflow.ScenarioConfig `json:"config,omitempty" mcp:"optional;desc=Extended scenario config (reentry_policy, decision_hosts, canvas_layout)"`
	}
	CreateScenarioPageRequest struct {
		Path           string   `json:"path" mcp:"desc=URL path starting with / (e.g. /login)"`
		Title          string   `json:"title" mcp:"optional;desc=Human-readable page title shown in funnel & form submission views"`
		PageType       string   `json:"page_type" mcp:"optional;enum=form|static|redirect|delay|external|proxy;desc=Page behavior type (default form)"`
		HTMLContent    string   `json:"html_content" mcp:"optional;desc=HTML markup; form inputs must have name attributes to be captured"`
		ConfigJSON     JSONText `json:"config_json" mcp:"optional;json=object;desc=Page-type specific config and optional tracking rules (object or JSON string)"`
		TrackBehaviors JSONText `json:"track_behaviors" mcp:"optional;json=array;desc=Array (or JSON string) subset of: focus, blur, input, heartbeat, page_leave, link_click, download, button_click"`
		RequireToken   *int     `json:"require_token" mcp:"optional;desc=1 requires a tracking token (default 1), 0 allows anonymous access"`
		SortOrder      int      `json:"sort_order" mcp:"optional;desc=Ordering index in flow and multi-form tabs"`
		Status         string   `json:"status,omitempty" mcp:"enum=active|draft|archived"`
	}
	UpdateScenarioPageRequest struct {
		Path           *string   `json:"path,omitempty"`
		Title          *string   `json:"title,omitempty"`
		PageType       *string   `json:"page_type,omitempty" mcp:"enum=form|static|redirect|delay|external|proxy"`
		HTMLContent    *string   `json:"html_content,omitempty"`
		ConfigJSON     *JSONText `json:"config_json,omitempty" mcp:"json=object;desc=Page-type specific config and optional tracking rules (object or JSON string)"`
		TrackBehaviors *JSONText `json:"track_behaviors,omitempty" mcp:"json=array;desc=Array (or JSON string) subset of: focus, blur, input, heartbeat, page_leave, link_click, download, button_click"`
		RequireToken   *int      `json:"require_token,omitempty"`
		SortOrder      *int      `json:"sort_order,omitempty"`
		Status         *string   `json:"status,omitempty" mcp:"enum=active|draft|archived"`
	}
	CreateScenarioTransitionRequest struct {
		TriggerType    string   `json:"trigger_type" mcp:"enum=form_submit|button_click|auto_timer|page_load;desc=Event that triggers this transition"`
		TriggerConfig  JSONText `json:"trigger_config" mcp:"optional;json=object;desc=Trigger configuration (object or JSON string)"`
		ConditionsJSON JSONText `json:"conditions_json" mcp:"optional;json=object;desc=Conditional expression (object or JSON string); empty = unconditional"`
		Priority       int      `json:"priority" mcp:"optional;desc=Higher number runs first (e.g. 20 before 10)"`
		ActionType     string   `json:"action_type" mcp:"enum=navigate|redirect|landing|feedback|webhook|end_flow|pipeline;desc=Action performed when triggered"`
		ActionConfig   JSONText `json:"action_config" mcp:"optional;json=object;desc=Action configuration (object or JSON string), e.g. {\"path\":\"/step-2\"} or {\"steps\":[...]}"`
	}
	UpdateScenarioTransitionRequest struct {
		TriggerType    *string   `json:"trigger_type,omitempty" mcp:"enum=form_submit|button_click|auto_timer|page_load"`
		TriggerConfig  *JSONText `json:"trigger_config,omitempty" mcp:"json=object;desc=Trigger configuration (object or JSON string)"`
		ConditionsJSON *JSONText `json:"conditions_json,omitempty" mcp:"json=object;desc=Conditional expression (object or JSON string)"`
		Priority       *int      `json:"priority,omitempty" mcp:"desc=Higher number runs first"`
		ActionType     *string   `json:"action_type,omitempty" mcp:"enum=navigate|redirect|landing|feedback|webhook|end_flow|pipeline"`
		ActionConfig   *JSONText `json:"action_config,omitempty" mcp:"json=object;desc=Action configuration (object or JSON string)"`
		Status         *string   `json:"status,omitempty" mcp:"enum=active|disabled"`
	}
	ScenarioImportConfig struct {
		ReentryPolicy domainflow.ReentryPolicy            `json:"reentry_policy,omitempty" mcp:"optional"`
		DecisionHosts []string                            `json:"decision_hosts,omitempty" mcp:"optional"`
		CanvasLayout  map[string]domainflow.CanvasNodePos `json:"canvas_layout,omitempty" mcp:"optional"`
	}
	ScenarioImportPage struct {
		Path           string                            `json:"path" mcp:"desc=URL path starting with /"`
		Title          string                            `json:"title" mcp:"optional"`
		PageType       string                            `json:"page_type" mcp:"optional;enum=form|static|redirect|delay|external|proxy"`
		HTMLContent    string                            `json:"html_content" mcp:"optional"`
		ConfigJSON     JSONText                          `json:"config_json" mcp:"optional;json=object"`
		TrackBehaviors JSONText                          `json:"track_behaviors" mcp:"optional;json=array"`
		RequireToken   *int                              `json:"require_token" mcp:"optional"`
		SortOrder      int                               `json:"sort_order" mcp:"optional"`
		Transitions    []CreateScenarioTransitionRequest `json:"transitions" mcp:"optional"`
	}
	ScenarioImportRequest struct {
		FormatVersion  string                `json:"format_version" mcp:"desc=Export format version (must be 2.0)"`
		Name           string                `json:"name" mcp:"desc=Scenario name"`
		Description    string                `json:"description" mcp:"optional"`
		LayoutHTML     string                `json:"layout_html" mcp:"optional"`
		ThemeCSS       string                `json:"theme_css" mcp:"optional"`
		EntryPagePath  string                `json:"entry_page_path" mcp:"optional;desc=Path of the entry page"`
		AccessPolicy   string                `json:"access_policy" mcp:"optional;enum=visited_or_current|current_only|open"`
		CompletionPath string                `json:"completion_path" mcp:"optional"`
		Config         *ScenarioImportConfig `json:"config,omitempty" mcp:"optional"`
		Pages          []ScenarioImportPage  `json:"pages" mcp:"desc=Pages with optional nested transitions"`
	}
	SandboxRenderRequest struct {
		PageID         string            `json:"page_id,omitempty" mcp:"optional;desc=Specific page ID to render (defaults to entry page)"`
		PagePath       string            `json:"page_path,omitempty" mcp:"optional;desc=Alternative to page_id: page path such as /login"`
		Variables      map[string]string `json:"variables,omitempty" mcp:"optional;desc=Simulated session variables"`
		SessionState   map[string]string `json:"session_state,omitempty" mcp:"optional;desc=Simulated flow session state map"`
		SubmittedPages []string          `json:"submitted_pages,omitempty" mcp:"optional;desc=Paths already submitted in this simulated session"`
		VisitedPages   []string          `json:"visited_pages,omitempty" mcp:"optional;desc=Paths already visited in this simulated session"`
		TriggerType    string            `json:"trigger_type,omitempty" mcp:"optional;enum=form_submit|button_click|auto_timer|page_load;desc=Optional trigger to evaluate transitions against"`
		FormData       map[string]string `json:"form_data,omitempty" mcp:"optional;desc=Simulated form field values when trigger_type=form_submit"`
		FormID         string            `json:"form_id,omitempty" mcp:"optional"`
		ClickPath      string            `json:"click_path,omitempty" mcp:"optional;desc=Target path when trigger_type=button_click"`
		ButtonAction   string            `json:"button_action,omitempty" mcp:"optional"`
		SampleEmail    string            `json:"sample_email,omitempty" mcp:"optional"`
		SampleName     string            `json:"sample_name,omitempty" mcp:"optional"`
		SampleOrgPath  string            `json:"sample_org_path,omitempty" mcp:"optional"`
		SampleTags     string            `json:"sample_tags,omitempty" mcp:"optional"`
		DeviceType     string            `json:"device_type,omitempty" mcp:"optional;enum=desktop|mobile|tablet"`
		UsePublished   bool              `json:"use_published,omitempty" mcp:"optional;desc=Evaluate published snapshot instead of live draft"`
	}
	PortableTemplateItem struct {
		Name       string `json:"name" mcp:"desc=Template name"`
		Type       string `json:"type" mcp:"optional"`
		Subject    string `json:"subject" mcp:"desc=Email subject"`
		HTMLBody   string `json:"html_body" mcp:"optional"`
		TextBody   string `json:"text_body" mcp:"optional"`
		Notes      string `json:"notes" mcp:"optional"`
		Status     string `json:"status" mcp:"optional;enum=active|draft|archived"`
		LinkLabels string `json:"link_labels,omitempty" mcp:"optional"`
	}
	TemplateImportRequest struct {
		Template  *PortableTemplateItem  `json:"template,omitempty" mcp:"optional;desc=Single portable template object (from templates_export)"`
		Templates []PortableTemplateItem `json:"templates,omitempty" mcp:"optional;desc=Batch array of up to 50 portable templates"`
	}
	TunnelStartRequest struct {
		Mode          string `json:"mode,omitempty" mcp:"optional;enum=quick|named;desc=Cloudflare tunnel mode (default quick)"`
		SyncPublicURL bool   `json:"sync_public_url" mcp:"optional;desc=Automatically update the site public_url to the tunnel URL"`
		Protocol      string `json:"protocol" mcp:"optional;enum=auto|http2|quic;desc=Transport protocol"`
		TunnelToken   string `json:"tunnel_token,omitempty" mcp:"optional;desc=Named tunnel connector token (optional if stored on site)"`
	}
	CreatePostProcessProfileRequest struct {
		Name     string `json:"name" mcp:"desc=Profile name"`
		Template string `json:"template" mcp:"optional;desc=Template kind (default fire_and_forget)"`
		Config   string `json:"config" mcp:"optional;desc=Serialized JSON array of post-processing step configs"`
	}
	UpdatePostProcessProfileRequest struct {
		Name     *string `json:"name,omitempty" mcp:"optional"`
		Template *string `json:"template,omitempty" mcp:"optional"`
		Config   *string `json:"config,omitempty" mcp:"optional;desc=Serialized JSON array of post-processing step configs"`
	}
	NotificationSettingsRequest struct {
		CredentialAlertOnce bool `json:"credential_alert_once" mcp:"desc=Emit only one submission alert per target per campaign"`
	}
	UAFilterRuleRequest struct {
		ID      string `json:"id" mcp:"optional;desc=Rule ID (auto-generated if omitted)"`
		Name    string `json:"name" mcp:"optional;desc=Display name"`
		Pattern string `json:"pattern" mcp:"desc=User-Agent substring or regex pattern"`
		Enabled bool   `json:"enabled" mcp:"desc=Whether this filter rule is active"`
	}
	UAFiltersSettingsRequest struct {
		Rules []UAFilterRuleRequest `json:"rules" mcp:"desc=Full list of UA filter rules (max 200)"`
	}
	GeoIPZoneRuleRequest struct {
		CIDR  string `json:"cidr" mcp:"desc=IPv4/IPv6 CIDR subnet or single IP (e.g. 10.20.14.0/24)"`
		Label string `json:"label" mcp:"desc=Human-readable campus or office zone name (max 64 chars)"`
	}
	GeoIPZonesSettingsRequest struct {
		Zones []GeoIPZoneRuleRequest `json:"zones" mcp:"desc=Full list of custom intranet/egress CIDR location mappings (max 256; longest-prefix match wins)"`
	}
)
