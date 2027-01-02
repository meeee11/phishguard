package dto

import (
	domainflow "phishguard/internal/domain/flow"
	"phishguard/internal/geoip"
	"phishguard/internal/payload/model"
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
		Name           string                     `json:"name" mcp:"desc=Scenario name"`
		Description    string                     `json:"description" mcp:"optional"`
		LayoutHTML     string                     `json:"layout_html" mcp:"optional"`
		ThemeCSS       string                     `json:"theme_css" mcp:"optional"`
		AccessPolicy   string                     `json:"access_policy" mcp:"optional;enum=visited_or_current|current_only|open;desc=Controls multi-tab/back-button access (default visited_or_current)"`
		CompletionPath string                     `json:"completion_path" mcp:"optional;desc=Path visitors are redirected to after completing the flow"`
		Config         *domainflow.ScenarioConfig `json:"config,omitempty" mcp:"optional;desc=Extended scenario config (reentry_policy, decision_hosts, canvas_layout)"`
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
		FormatVersion  string                `json:"format_version" mcp:"desc=Export format version (must be 1.0)"`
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
	SaveProfileRequest struct {
		Name             string         `json:"name" mcp:"desc=Profile name"`
		Description      string         `json:"description" mcp:"optional"`
		Config           map[string]any `json:"config" mcp:"desc=Profile configuration object validated against GET /api/builder/schemas/{kind}"`
		ExpectedRevision int64          `json:"expected_revision" mcp:"optional;desc=Optimistic concurrency revision for updates"`
		Note             string         `json:"note" mcp:"optional;desc=Revision note"`
	}
	SaveRecipeRequest struct {
		Name             string                `json:"name" mcp:"desc=Recipe name"`
		Description      string                `json:"description" mcp:"optional"`
		Arch             string                `json:"arch" mcp:"optional;enum=x64|x86"`
		Refs             model.RecipeRefs      `json:"refs" mcp:"desc=Immutable behavior/packaging/transport resource references (pinned or latest)"`
		Endpoint         model.EndpointBinding `json:"endpoint,omitempty" mcp:"optional;desc=Listener or explicit callback host/port binding"`
		OutputName       string                `json:"output_name" mcp:"optional"`
		ExpectedRevision int64                 `json:"expected_revision" mcp:"optional;desc=Optimistic concurrency revision for updates"`
		Note             string                `json:"note" mcp:"optional;desc=Revision note"`
	}
	BuilderRestoreRequest struct {
		Revision int    `json:"revision" mcp:"desc=Revision number to restore as a new current revision"`
		Note     string `json:"note" mcp:"optional;desc=Revision note (defaults to restore from rN)"`
	}
	BuilderMergeHostRequest struct {
		SourceHostID string `json:"source_host_id" mcp:"desc=Source host ID to merge into the path target host"`
	}
	BuilderPinEvidenceRequest struct {
		Pinned bool `json:"pinned" mcp:"desc=True to pin evidence against automatic quota pruning, false to unpin"`
	}
	BuilderAIDraftRequest struct {
		Kind     string   `json:"kind" mcp:"enum=transport|packaging|recipe;desc=Resource kind to draft (behavior is C++: use builder_generate_source)"`
		Prompt   string   `json:"prompt" mcp:"desc=Natural-language description of desired configuration"`
		Current  JSONText `json:"current" mcp:"optional;json=object;desc=Existing draft to modify"`
		ConfigID string   `json:"config_id" mcp:"optional;desc=LLM endpoint config ID"`
		Model    string   `json:"model" mcp:"optional;desc=Model override"`
	}
	BuilderBuildRequest struct {
		RecipeID     string `json:"recipe_id" mcp:"desc=Build recipe ID"`
		ListenerID   string `json:"listener_id" mcp:"optional"`
		CallbackHost string `json:"callback_host" mcp:"optional"`
		CallbackPort int    `json:"callback_port" mcp:"optional"`
		CampaignID   string `json:"campaign_id" mcp:"optional"`
		TargetID     string `json:"target_id" mcp:"optional"`
		TargetLabel  string `json:"target_label" mcp:"optional"`
		Source       string `json:"source" mcp:"optional;enum=manual|campaign|distribution"`
		OutputName   string `json:"output_name" mcp:"optional"`
		ExpiresInSec int    `json:"expires_in_sec" mcp:"optional;desc=Payload credential TTL in seconds (0 = no expiry)"`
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
	GeoIPZonesSettingsRequest struct {
		Zones []geoip.IntranetZone `json:"zones" mcp:"desc=Full list of custom intranet/egress CIDR location mappings (max 256; longest-prefix match wins)"`
	}
)
