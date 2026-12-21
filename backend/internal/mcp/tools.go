package mcp

import (
	"net/url"
	"reflect"

	"fishtool/internal/api/dto"
	domainflow "fishtool/internal/domain/flow"
	"fishtool/internal/guard"
)

type (
	campaignBatchRemoveBody struct {
		IDs []string `json:"ids"`
	}
	campaignLinksBody struct {
		Targets  []string `json:"targets" mcp:"optional;desc=Specific target IDs to generate links for (omit when all=true)"`
		All      bool     `json:"all" mcp:"optional;desc=Generate distribution links for all active targets (default false)"`
		MarkSent bool     `json:"mark_sent" mcp:"optional;desc=Also mark generated targets as sent (default false)"`
	}
	campaignRevokeLinksBody struct {
		Targets []string `json:"targets"`
	}
	scenarioBody struct {
		Name           string         `json:"name" mcp:"desc=Scenario name"`
		Description    string         `json:"description" mcp:"optional"`
		LayoutHTML     string         `json:"layout_html" mcp:"optional"`
		ThemeCSS       string         `json:"theme_css" mcp:"optional"`
		AccessPolicy   string         `json:"access_policy" mcp:"optional;enum=visited_or_current|current_only|open;desc=Controls multi-tab/back-button access (default visited_or_current)"`
		CompletionPath string         `json:"completion_path" mcp:"optional;desc=Path visitors are redirected to after completing the flow"`
		Config         map[string]any `json:"config,omitempty" mcp:"optional;desc=Extended scenario config (reentry_policy, decision_hosts, canvas_layout)"`
	}
	scenarioPatchBody struct {
		Name           *string        `json:"name,omitempty"`
		Description    *string        `json:"description,omitempty"`
		LayoutHTML     *string        `json:"layout_html,omitempty"`
		ThemeCSS       *string        `json:"theme_css,omitempty"`
		EntryPageID    *string        `json:"entry_page_id,omitempty"`
		AccessPolicy   *string        `json:"access_policy,omitempty" mcp:"enum=visited_or_current|current_only|open"`
		CompletionPath *string        `json:"completion_path,omitempty"`
		Status         *string        `json:"status,omitempty" mcp:"enum=active|draft|archived"`
		Config         map[string]any `json:"config,omitempty" mcp:"optional;desc=Extended scenario config (reentry_policy, decision_hosts, canvas_layout, publish_mode)"`
	}
	scenarioPageBody struct {
		Path           string       `json:"path" mcp:"desc=URL path starting with / (e.g. /login)"`
		Title          string       `json:"title" mcp:"optional;desc=Human-readable page title shown in funnel & form submission views"`
		PageType       string       `json:"page_type" mcp:"optional;enum=form|static|redirect|delay|external|proxy;desc=Page behavior type (default form)"`
		HTMLContent    string       `json:"html_content" mcp:"optional;desc=HTML markup; form inputs must have name attributes to be captured"`
		ConfigJSON     dto.JSONText `json:"config_json" mcp:"optional;json=object;desc=Page-type specific config and optional tracking rules (object or JSON string)"`
		TrackBehaviors dto.JSONText `json:"track_behaviors" mcp:"optional;json=array;desc=Array (or JSON string) subset of: focus, blur, input, heartbeat, page_leave, link_click, download, button_click"`
		RequireToken   *int         `json:"require_token" mcp:"optional;desc=1 requires a tracking token (default 1), 0 allows anonymous access"`
		SortOrder      int          `json:"sort_order" mcp:"optional;desc=Ordering index in flow and multi-form tabs"`
		Status         string       `json:"status,omitempty" mcp:"enum=active|draft|archived"`
	}
	scenarioPagePatchBody struct {
		Path           *string       `json:"path,omitempty"`
		Title          *string       `json:"title,omitempty"`
		PageType       *string       `json:"page_type,omitempty" mcp:"enum=form|static|redirect|delay|external|proxy"`
		HTMLContent    *string       `json:"html_content,omitempty"`
		ConfigJSON     *dto.JSONText `json:"config_json,omitempty" mcp:"json=object;desc=Page-type specific config and optional tracking rules (object or JSON string)"`
		TrackBehaviors *dto.JSONText `json:"track_behaviors,omitempty" mcp:"json=array;desc=Array (or JSON string) subset of: focus, blur, input, heartbeat, page_leave, link_click, download, button_click"`
		RequireToken   *int          `json:"require_token,omitempty"`
		SortOrder      *int          `json:"sort_order,omitempty"`
		Status         *string       `json:"status,omitempty" mcp:"enum=active|draft|archived"`
	}
	scenarioTransitionBody struct {
		TriggerType    string       `json:"trigger_type" mcp:"enum=form_submit|button_click|auto_timer|page_load;desc=Event that triggers this transition"`
		TriggerConfig  dto.JSONText `json:"trigger_config" mcp:"optional;json=object;desc=Trigger configuration (object or JSON string)"`
		ConditionsJSON dto.JSONText `json:"conditions_json" mcp:"optional;json=object;desc=Conditional expression (object or JSON string); empty = unconditional"`
		Priority       int          `json:"priority" mcp:"optional;desc=Higher number runs first (e.g. 20 before 10)"`
		ActionType     string       `json:"action_type" mcp:"enum=navigate|redirect|landing|alert|feedback|webhook|end_flow|pipeline;desc=Action performed when triggered"`
		ActionConfig   dto.JSONText `json:"action_config" mcp:"optional;json=object;desc=Action configuration (object or JSON string), e.g. {\"path\":\"/step-2\"} or {\"steps\":[...]}"`
	}
	scenarioTransitionPatchBody struct {
		TriggerType    *string       `json:"trigger_type,omitempty" mcp:"enum=form_submit|button_click|auto_timer|page_load"`
		TriggerConfig  *dto.JSONText `json:"trigger_config,omitempty" mcp:"json=object;desc=Trigger configuration (object or JSON string)"`
		ConditionsJSON *dto.JSONText `json:"conditions_json,omitempty" mcp:"json=object;desc=Conditional expression (object or JSON string)"`
		Priority       *int          `json:"priority,omitempty" mcp:"desc=Higher number runs first"`
		ActionType     *string       `json:"action_type,omitempty" mcp:"enum=navigate|redirect|landing|alert|feedback|webhook|end_flow|pipeline"`
		ActionConfig   *dto.JSONText `json:"action_config,omitempty" mcp:"json=object;desc=Action configuration (object or JSON string)"`
	}
	scenarioImportConfigBody struct {
		ReentryPolicy domainflow.ReentryPolicy            `json:"reentry_policy,omitempty" mcp:"optional"`
		DecisionHosts []string                            `json:"decision_hosts,omitempty" mcp:"optional"`
		CanvasLayout  map[string]domainflow.CanvasNodePos `json:"canvas_layout,omitempty" mcp:"optional"`
	}
	scenarioImportPageBody struct {
		Path           string                   `json:"path" mcp:"desc=URL path starting with /"`
		Title          string                   `json:"title" mcp:"optional"`
		PageType       string                   `json:"page_type" mcp:"optional;enum=form|static|redirect|delay|external|proxy"`
		HTMLContent    string                   `json:"html_content" mcp:"optional"`
		ConfigJSON     dto.JSONText             `json:"config_json" mcp:"optional;json=object"`
		TrackBehaviors dto.JSONText             `json:"track_behaviors" mcp:"optional;json=array"`
		RequireToken   *int                     `json:"require_token" mcp:"optional"`
		SortOrder      int                      `json:"sort_order" mcp:"optional"`
		Transitions    []scenarioTransitionBody `json:"transitions" mcp:"optional"`
	}
	scenarioImportBody struct {
		FormatVersion  string                    `json:"format_version" mcp:"optional;desc=Export format version (e.g. 2.0)"`
		Name           string                    `json:"name" mcp:"desc=Scenario name"`
		Description    string                    `json:"description" mcp:"optional"`
		LayoutHTML     string                    `json:"layout_html" mcp:"optional"`
		ThemeCSS       string                    `json:"theme_css" mcp:"optional"`
		EntryPagePath  string                    `json:"entry_page_path" mcp:"optional;desc=Path of the entry page"`
		AccessPolicy   string                    `json:"access_policy" mcp:"optional;enum=visited_or_current|current_only|open"`
		CompletionPath string                    `json:"completion_path" mcp:"optional"`
		Config         *scenarioImportConfigBody `json:"config,omitempty" mcp:"optional"`
		Pages          []scenarioImportPageBody  `json:"pages" mcp:"desc=Pages with optional nested transitions"`
	}
	sandboxRenderBody struct {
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
	portableTemplateBody struct {
		Name       string `json:"name" mcp:"desc=Template name"`
		Type       string `json:"type" mcp:"optional"`
		Subject    string `json:"subject" mcp:"desc=Email subject"`
		HTMLBody   string `json:"html_body" mcp:"optional"`
		TextBody   string `json:"text_body" mcp:"optional"`
		Notes      string `json:"notes" mcp:"optional"`
		Status     string `json:"status" mcp:"optional;enum=active|draft|archived"`
		LinkLabels string `json:"link_labels,omitempty" mcp:"optional"`
	}
	templateImportBody struct {
		Template  *portableTemplateBody  `json:"template,omitempty" mcp:"optional;desc=Single portable template object (from templates_export)"`
		Templates []portableTemplateBody `json:"templates,omitempty" mcp:"optional;desc=Batch array of up to 50 portable templates"`
	}
	tunnelStartBody struct {
		Mode          string `json:"mode,omitempty" mcp:"optional;enum=quick|named;desc=Cloudflare tunnel mode (default quick)"`
		SyncPublicURL bool   `json:"sync_public_url" mcp:"optional;desc=Automatically update the site public_url to the tunnel URL"`
		Protocol      string `json:"protocol" mcp:"optional;enum=auto|http2|quic;desc=Transport protocol"`
		TunnelToken   string `json:"tunnel_token,omitempty" mcp:"optional;desc=Named tunnel connector token (optional if stored on site)"`
	}
	postProcessProfileBody struct {
		Name     string `json:"name" mcp:"desc=Profile name"`
		Template string `json:"template" mcp:"optional;desc=Template kind (default fire_and_forget)"`
		Config   string `json:"config" mcp:"optional;desc=Serialized JSON array of post-processing step configs"`
	}
	postProcessProfilePatchBody struct {
		Name     *string `json:"name,omitempty" mcp:"optional"`
		Template *string `json:"template,omitempty" mcp:"optional"`
		Config   *string `json:"config,omitempty" mcp:"optional;desc=Serialized JSON array of post-processing step configs"`
	}
	notificationSettingsBody struct {
		CredentialAlertOnce bool `json:"credential_alert_once" mcp:"desc=Emit only one submission alert per target per campaign"`
	}
	uaFilterRuleBody struct {
		ID      string `json:"id" mcp:"optional;desc=Rule ID (auto-generated if omitted)"`
		Name    string `json:"name" mcp:"optional;desc=Display name"`
		Pattern string `json:"pattern" mcp:"desc=User-Agent substring or regex pattern"`
		Enabled bool   `json:"enabled" mcp:"desc=Whether this filter rule is active"`
	}
	uaFiltersSettingsBody struct {
		Rules []uaFilterRuleBody `json:"rules" mcp:"desc=Full list of UA filter rules (max 200)"`
	}
	geoipZoneRuleBody struct {
		CIDR  string `json:"cidr" mcp:"desc=IPv4/IPv6 CIDR subnet or single IP (e.g. 10.20.14.0/24)"`
		Label string `json:"label" mcp:"desc=Human-readable campus or office zone name (max 64 chars)"`
	}
	geoipZonesSettingsBody struct {
		Zones []geoipZoneRuleBody `json:"zones" mcp:"desc=Full list of custom intranet/egress CIDR location mappings (max 256; longest-prefix match wins)"`
	}
)

func registerTools() []Tool {
	tools := make([]Tool, 0, 260)
	add := func(g string, specs ...toolSpec) { tools = addSpecs(tools, g, specs...) }

	// Campaigns
	add("campaigns",
		epPage("campaigns_list", "GET /api/campaigns", "List campaigns (newest first), paginated.", ps("q", "Search over campaign names."), ps("status", "Filter by lifecycle status: draft|scheduled|running|paused|completed|cancelled, or archived for the cold-storage view.")),
		ep("campaigns_get", "GET /api/campaigns/{campaign_id}", "Get one campaign with its full configuration."),
		epCustom("campaign_summary", "Aggregate campaign config, send precheck (skipped for finished/archived drills), delivery funnel, and send jobs in one call.", fReadSafe, runCampaignSummary, idParam("campaign_id")),
		epCustom("campaign_debrief", "One-call post-drill debrief: structured JSON report (funnel, org-unit risk, link hotspots, daily trend, drop reasons, previous-drill delta) plus auto-masked form submissions.", fReadSafe, runCampaignDebrief,
			idParam("campaign_id"),
			pb("include_submissions", "Include auto-masked form submission rows (default true)."),
			pi("submission_limit", "Max form submission rows to include (default 50, max 100).")),
		epBody[dto.CreateCampaignRequest]("campaigns_create", "POST /api/campaigns", "Create a campaign (draft). Bind a target roster, SMTP account, email template and landing site.", "Campaign fields; see schema.", fBodyReq),
		epBody[dto.UpdateCampaignRequest]("campaigns_update", "PUT /api/campaigns/{campaign_id}", "Update a campaign. Absent fields keep their value; empty string clears; explicit null is rejected. Note: batch_schedule uses FULL REPLACEMENT (to append a wave, first read existing waves via campaigns_get and re-send the complete array); on an already-armed scheduled/running campaign, changing batch_schedule or scheduled_at cancels and rebuilds all pending jobs under a new schedule version.", "Fields to change.", 0),
		epD("campaigns_delete", "DELETE /api/campaigns/{campaign_id}", "Delete a campaign and its dependent data. Check campaigns_deletion_impact first."),
		ep("campaigns_clone", "POST /api/campaigns/{campaign_id}/clone", "Duplicate a campaign as a new draft."),
		ep("campaigns_start", "POST /api/campaigns/{campaign_id}/start", "Start a drill (or arm a draft's saved scheduled_at/batch_schedule into status=scheduled, or resume a scheduled/paused campaign). Runs precheck first; a not-ready campaign is rejected with blockers. Requires \"Allow MCP to send\" in System Settings → MCP."),
		epBody[dto.CampaignTestSendRequest]("campaigns_test_send", "POST /api/campaigns/{campaign_id}/test-send", "Send a single preview email for this campaign to verify rendering, DKIM, inline QR, and attachments before launching. Requires \"Allow MCP to send\" in System Settings → MCP.", "Recipient email and optional display_name.", fBodyReq),
		ep("campaigns_pause", "POST /api/campaigns/{campaign_id}/pause", "Pause a running campaign; unsent targets stay pending for resume."),
		ep("campaigns_complete", "POST /api/campaigns/{campaign_id}/complete", "Mark a campaign completed (stops further sending)."),
		ep("campaigns_cancel", "POST /api/campaigns/{campaign_id}/cancel", "Cancel a campaign (stopped, distinct from completed)."),
		epD("campaigns_archive", "POST /api/campaigns/{campaign_id}/archive", "Archive a finished drill (completed/cancelled only): revokes its tracking links, packs its rows and evidence into a server-side ZIP, prunes them from the live database, and stamps the campaign as archived. Reversible with campaigns_restore; download the ZIP from the console."),
		ep("campaigns_restore", "POST /api/campaigns/{campaign_id}/restore", "Restore an archived drill from its server-side ZIP: re-inserts the pruned rows and evidence files and clears the archive stamp."),
		ep("campaigns_precheck", "GET /api/campaigns/{campaign_id}/precheck", "Run the send precheck: readiness, blockers and warnings (SMTP health, template/site bindings, MX reachability)."),
		ep("campaigns_deletion_impact", "GET /api/campaigns/{campaign_id}/deletion-impact", "Preview what deleting this campaign would remove (events, logs, links)."),
		ep("campaigns_jobs", "GET /api/campaigns/{campaign_id}/jobs", "List the campaign's send jobs/schedule batches with their state."),
		ep("campaigns_job_targets", "GET /api/campaigns/{campaign_id}/jobs/{job_id}/targets", "Inspect which recipients a send job or scheduled wave will send to (curated targets or pending-pool preview) or already sent to (execution logs)."),
		ep("campaigns_funnel", "GET /api/campaigns/{campaign_id}/funnel", "Delivery funnel counters: sent → opened → clicked → submitted."),
		ep("campaigns_war_room", "GET /api/campaigns/{campaign_id}/war-room", "Real-time tactical War Room telemetry snapshot for a campaign (risk index, funnel, pulse timeline, top departments, geo hotspots, device breakdown, waves, shield, and live feed)."),
		ep("campaigns_compare", "GET /api/analytics/campaigns/compare", "Side-by-side comparison of up to 10 campaigns (funnel rates and org-unit breakdown).", rs("ids", "Comma-separated campaign IDs to compare (up to 10).")),
		epPage("campaigns_stats", "GET /api/campaigns/{campaign_id}/stats", "Per-target outcome statistics, paginated, with stage/UA filters.", ps("stage", "Filter by behavior stage (sent|opened|clicked|interacted|page_linked|downloaded|submitted)."), ps("ua_filter", "UA filter mode."), ps("q", "Search over target name/address.")),
		ep("campaigns_link_stats", "GET /api/campaigns/{campaign_id}/link-stats", "Aggregated page-level link click and file download hotspot statistics for a campaign."),
		epPage("campaigns_targets_list", "GET /api/campaigns/{campaign_id}/targets", "List the campaign's targets with per-target send status.", ps("q", "Search over target name/address."), ps("send_status", "Filter by send status (pending|sent|failed|skipped...).")),
		epBody[dto.AddCampaignTargetsRequest]("campaigns_targets_add", "POST /api/campaigns/{campaign_id}/targets", "Add targets to a campaign using ONE source (priority order: roster_version_id > org_unit_id > person_ids > addresses). Only pass the chosen source field; include_descendants (default false) only applies to org_unit_id.", "Target source (provide one of roster_version_id, org_unit_id, person_ids, or addresses).", fBodyReq),
		epBody[campaignBatchRemoveBody]("campaigns_targets_batch_remove", "POST /api/campaigns/{campaign_id}/targets/batch-remove", "Remove up to 1000 targets from a campaign by id.", "Target ids to remove.", fBodyReq|fConfirm),
		epD("campaigns_target_remove", "DELETE /api/campaigns/{campaign_id}/targets/{target_id}", "Remove one target from a campaign."),
		ep("campaigns_target_events", "GET /api/campaigns/{campaign_id}/targets/{target_id}/events", "Behavior timeline of one target (opens, clicks, submissions, payload execution)."),
		ep("campaigns_resend", "POST /api/campaigns/{campaign_id}/resend/{target_id}", "Resend the email to one target (e.g. after a transient failure). Requires the operator to enable \"Allow MCP to send\"."),
		ep("campaigns_retry_failed", "POST /api/campaigns/{campaign_id}/retry-failed", "Requeue all failed targets of a campaign for another attempt. Requires the operator to enable \"Allow MCP to send\"."),
		ep("campaigns_org_unit_stats", "GET /api/campaigns/{campaign_id}/org-unit-stats", "Outcome statistics aggregated by target organization unit."),
		epPage("campaigns_form_submissions", "GET /api/campaigns/{campaign_id}/form-submissions", "Credentials/forms captured by the campaign's scenario pages, with per-page summaries (pages[]) and chronological step history (steps[]).", ps("q", "Search over target email, name, page path/title, or field values."), Param{Name: "mode", Type: "string", Enum: []string{"target", "entry"}, Description: "target (default, merged per target with full steps[]) or entry (one row per submission event, no overwrites)."}, ps("page_path", "Filter to one scenario form page path (e.g. /login or /mfa); narrows field_keys to that page.")),
		epFn("campaigns_report_json", "GET /api/campaigns/{campaign_id}/report", "Generate the structured JSON drill report (funnel, org-unit risk, link hotspots, daily trend, drop reasons, and previous-drill comparison). Download PDF/DOCX/HTML reports from the web console.", fReadSafe,
			func(a Args) (Request, error) {
				return Request{
					Method: "GET",
					Path:   "/api/campaigns/" + url.PathEscape(a.String("campaign_id")) + "/report",
					Query:  url.Values{"format": {"json"}, "download": {"0"}},
				}, nil
			}, idParam("campaign_id")),
		epPage("campaigns_logs", "GET /api/campaigns/{campaign_id}/logs", "Send logs (per-message delivery attempts)."),
		epPage("campaigns_links_list", "GET /api/campaigns/{campaign_id}/links", "List distribution links (non-email channel) with per-target status.", ps("q", "Search over targets.")),
		epBody[campaignLinksBody]("campaigns_links_generate", "POST /api/campaigns/{campaign_id}/links", "Generate tracked distribution links for selected targets (spread via WeChat/SMS/QR yourself).", "Target ids, or all=true; mark_sent flags targets as externally delivered.", fBodyReq),
		epBody[campaignRevokeLinksBody]("campaigns_links_revoke", "POST /api/campaigns/{campaign_id}/links/revoke", "Revoke distribution links for the given targets (links and open pixels stop working immediately).", "Target ids whose links to revoke.", fBodyReq|fConfirm),
		ep("campaigns_attachment_status", "GET /api/campaigns/{campaign_id}/attachments/status", "Per-target build status of the campaign's EXE attachment (download binary archives from the web console).", ps("target_id", "Optional single-target filter.")),
	)
	// Sites
	add("sites",
		epPage("sites_list", "GET /api/site-services", "List landing-site services with derived runtime status.", ps("q", "Search over name/hostname."), ps("status", "Filter by status.")),
		ep("sites_get", "GET /api/site-services/{site_id}", "Get one site service (mode, ports/hostnames, routing, status)."),
		epBody[dto.CreateSiteServiceRequest]("sites_create", "POST /api/site-services", "Create a landing-site service (port or domain mode).", "Site configuration.", fBodyReq),
		epBody[dto.UpdateSiteServiceRequest]("sites_update", "PUT /api/site-services/{site_id}", "Update a site service.", "Fields to change.", 0),
		epD("sites_delete", "DELETE /api/site-services/{site_id}", "Delete a site service (must be stopped; check sites_deletion_impact first)."),
		ep("sites_deletion_impact", "GET /api/site-services/{site_id}/deletion-impact", "Preview what deleting this site would remove (routes, assets, visit logs)."),
		ep("sites_start", "POST /api/site-services/{site_id}/start", "Start serving a site (binds its listener / joins the shared vhost)."),
		ep("sites_stop", "POST /api/site-services/{site_id}/stop", "Stop serving a site."),
		ep("sites_preview_link", "POST /api/site-services/{site_id}/preview-link", "Mint a preview link for a site page (operator-side preview, not a tracked target link)."),
		epR("sites_probe_url", "POST /api/site-services/{site_id}/probe-url", "Probe the site's effective public_url from this server via a side-effect-free HEAD /<open_prefix>/probe request (default /o/probe; checks DNS, TCP, TLS, and PHISHGUARD listener fingerprint). Note: server-side self-probe may fail on cloud VMs without EIP hairpin NAT and cannot guarantee external security-group ingress; pair with external verification of sites_preview_link."),
		ep("sites_routes", "GET /api/site-services/{site_id}/routes", "List the site's effective routes (custom prefixes, primary scenario pages, extra mounts, assets, system routes)."),
		epBody[dto.SiteSimulateRequest]("sites_simulate", "POST /api/site-services/{site_id}/simulate", "Dry-run a synthetic visitor request against the site's compiled configuration (access policy CIDR/GeoIP/time window, custom route prefixes, extra mounts, scenario pages, fallback, and custom response headers) without touching the network or writing telemetry.", "Synthetic visitor request (ip, path, optional method/user_agent/has_token/at).", fBodyReq|fReadSafe),
		epShort("sites_timeline", "GET /api/site-services/{site_id}/timeline", "Site activity timeline (page requests merged with the campaign events of targets that hit this site).", ps("target", "Filter by one target."), ps("event", "Filter by event type (visit keeps page requests)."), pb("targets", "true = return only the distinct targets present in the timeline.")),
		ep("sites_certificate_list", "GET /api/site-services/{site_id}/certificate", "List the site's certificates (per-hostname certs in domain mode or the 'port' cert in port-mode HTTPS; uploaded PEMs override ACME/self-signed)."),
		ep("sites_certificate_set", "POST /api/site-services/{site_id}/certificate", "Install an uploaded certificate for one hostname (domain mode) or 'port' (port-mode HTTPS), with zero-downtime live hot-reload on running sites. PEM text is JSON-carried, so this needs no file upload.", rs("hostname", "Hostname the certificate serves (or 'port' for port-mode HTTPS)."), rs("certificate", "PEM-encoded certificate chain (text)."), rs("private_key", "PEM-encoded private key (text).")),
		epD("sites_certificate_delete", "DELETE /api/site-services/{site_id}/certificate", "Remove a site's uploaded certificate for one hostname (or 'port' for port-mode HTTPS), with zero-downtime live hot-reload.", rs("hostname", "Hostname whose uploaded certificate to remove (or 'port' for port-mode HTTPS).")),
		epPage("sites_callbacks_list", "GET /api/site-services/{site_id}/callbacks", "List auto-redacted callback captures (CORS / CSRF / redirect_url / OAuth drill evidence) recorded by allowlisted rules on this site.", ps("q", "Search over path, query, body preview, email, IP, or origin."), pe("attributed", "Filter by target token attribution.", "all", "true", "false")),
		epD("sites_callback_delete", "DELETE /api/site-services/{site_id}/callbacks/{capture_id}", "Delete one callback capture record.", rs("capture_id", "Capture id from sites_callbacks_list.")),
		epD("sites_callbacks_clear", "DELETE /api/site-services/{site_id}/callbacks", "Delete all callback capture records for this site."),
		ep("sites_network_interfaces", "GET /api/network-interfaces", "List the host's network interfaces (for choosing site bind addresses)."),
		epR("check_port", "POST /api/check-port", "Check whether a local TCP port is free to bind on bind_addr (defaults to 127.0.0.1 when omitted) to avoid port conflicts. Only checks local bind availability — does NOT verify cloud security groups, host firewalls, or external reachability (use sites_probe_url + external preview verification for reachability).", ps("bind_addr", "Local IP address to probe (optional; defaults to 127.0.0.1)."), ri("port", "Port to probe (1-65535).")),
		ep("sites_tunnel_status", "GET /api/site-services/{site_id}/tunnel", "Read the Cloudflare Tunnel runtime status for one landing site."),
		epBody[tunnelStartBody]("sites_tunnel_start", "POST /api/site-services/{site_id}/tunnel/start", "Start a Cloudflare Quick or Named Tunnel for a running landing site.", "Optional tunnel mode, protocol, sync_public_url, and tunnel_token.", 0),
		ep("sites_tunnel_stop", "POST /api/site-services/{site_id}/tunnel/stop", "Stop the running Cloudflare Tunnel for a landing site."),
		ep("sites_tunnel_preview_link", "POST /api/site-services/{site_id}/tunnel/preview-link", "Mint a preview link routed through the site's active Cloudflare Tunnel URL."),
	)
	// SMTP
	add("smtp",
		epPage("smtp_accounts_list", "GET /api/smtp-accounts", "List SMTP accounts (credentials are never returned).", ps("q", "Search over name/host."), ps("health", "Filter by health state.")),
		ep("smtp_accounts_get", "GET /api/smtp-accounts/{account_id}", "Get one SMTP account."),
		epBody[dto.CreateSMTPAccountRequest]("smtp_accounts_create", "POST /api/smtp-accounts", "Create an SMTP account (relay or direct-MX).", "Account configuration incl. credentials.", fBodyReq),
		epBody[dto.UpdateSMTPAccountRequest]("smtp_accounts_update", "PUT /api/smtp-accounts/{account_id}", "Update an SMTP account; password left blank/absent keeps the stored one.", "Fields to change.", 0),
		epD("smtp_accounts_delete", "DELETE /api/smtp-accounts/{account_id}", "Delete an SMTP account (refused while campaigns use it)."),
		epBody[dto.TestSMTPConnectionRequest]("smtp_accounts_test", "POST /api/smtp-accounts/{account_id}/test", "Test SMTP connectivity and credentials. Pass validate_only=true to verify TCP/TLS/EHLO/AUTH without sending an email (relay mode only; works even when \"Allow MCP to send\" is off). Sending a real test_email requires \"Allow MCP to send\".", "Test configuration (test_email or validate_only=true).", fBodyReq),
		epR("smtp_accounts_dns_check", "POST /api/smtp-accounts/{account_id}/dns-check", "Run a live MX, SPF, DMARC, and DKIM DNS deliverability check for the SMTP account's sending domain."),
		ep("smtp_accounts_set_default", "POST /api/smtp-accounts/{account_id}/default", "Mark an account as the default sender."),
		ep("smtp_accounts_clear_default", "DELETE /api/smtp-accounts/{account_id}/default", "Remove the default-sender mark from an account."),
		ep("smtp_pools_list", "GET /api/smtp-pools", "List sender pools (multi-account routing with failover)."),
		ep("smtp_pools_get", "GET /api/smtp-pools/{pool_id}", "Get one sender pool with its members and routes."),
		epBody[dto.SmtpPoolRequest]("smtp_pools_create", "POST /api/smtp-pools", "Create a sender pool.", "Pool members, routes and strategy.", fBodyReq),
		epBody[dto.SmtpPoolRequest]("smtp_pools_update", "PUT /api/smtp-pools/{pool_id}", "Update a sender pool.", "Full pool configuration (replaces).", fBodyReq),
		epD("smtp_pools_delete", "DELETE /api/smtp-pools/{pool_id}", "Delete a sender pool."),
		epBody[dto.TestSMTPConnectionRequest]("smtp_pools_test", "POST /api/smtp-pools/{pool_id}/test", "Batch-test all member accounts in a sender pool. Pass validate_only=true for non-sending handshake probes; sending a real test_email requires \"Allow MCP to send\".", "Test configuration (test_email or validate_only=true).", fBodyReq),
	)
	// Email templates
	add("templates",
		epPage("templates_list", "GET /api/email-templates", "List email templates.", ps("q", "Search over name/subject."), ps("type", "Filter by template type."), ps("status", "Filter by status.")),
		ep("templates_get", "GET /api/email-templates/{template_id}", "Get one email template (subject/body/attachment bindings)."),
		epBody[dto.CreateEmailTemplateRequest]("templates_create", "POST /api/email-templates", "Create an email template. Tracking pixels/links are injected at send time — do not hand-write them.", "Template fields.", fBodyReq),
		epBody[dto.UpdateEmailTemplateRequest]("templates_update", "PUT /api/email-templates/{template_id}", "Update an email template.", "Fields to change.", 0),
		epD("templates_delete", "DELETE /api/email-templates/{template_id}", "Delete an email template (refused while campaigns use it)."),
		ep("templates_clone", "POST /api/email-templates/{template_id}/clone", "Clone an existing email template into a new draft copy."),
		ep("templates_export", "GET /api/email-templates/{template_id}/export", "Export one email template as portable JSON (re-importable via templates_import)."),
		epBody[templateImportBody]("templates_import", "POST /api/email-templates/import", "Import one portable template (template) or a batch of up to 50 templates (templates).", "Portable template document.", fBodyReq),
		epFn("templates_spam_check", "POST /api/email-templates/spam-check", "Evaluate heuristic deliverability and spam-filter triggers on an email subject/body without persisting changes.", fReadSafe,
			func(a Args) (Request, error) {
				return Request{Method: "POST", Path: "/api/email-templates/spam-check", Body: map[string]any{"subject": a.String("subject"), "html_body": a.String("html_body"), "text_body": a.String("text_body")}}, nil
			}, ps("subject", "Email subject line to evaluate."), ps("html_body", "HTML email body to evaluate."), ps("text_body", "Optional plain-text email body.")),
	)
	// Scenarios & flow analytics
	add("scenarios",
		epPage("scenarios_list", "GET /api/scenarios/catalog", "Enriched paginated list of existing scenarios (with status, entry path, page/transition counts, and site bindings). For enum definitions read resource phishguard://guides/scenario-schema.", ps("q", "Search over scenario name/description."), ps("status", "Filter by scenario status (active|draft|archived).")),
		ep("scenarios_get", "GET /api/scenarios/{scenario_id}", "Get one scenario with its metadata and pages (transitions come from scenario_transitions_list or scenarios_flow_graph)."),
		epBody[scenarioBody]("scenarios_create", "POST /api/scenarios", "Create a scenario container. Prefer kits_instantiate, scenarios_create_from_blueprint, or scenarios_ai_generate for faster creation; set entry_page_id afterwards via scenarios_update.", "Scenario fields; name is required.", fBodyReq),
		epBody[dto.GenerateScenarioAIRequest]("scenarios_ai_generate", "POST /api/scenarios/ai/generate", "Generate a complete multi-page scenario in one step using the configured LLM, with automatic graph validation, anti-slop visual styling, quality scoring, and repair.", "Prompt and generation options.", fBodyReq),
		epBody[scenarioPatchBody]("scenarios_update", "PUT /api/scenarios/{scenario_id}", "Update scenario metadata or its entry page. `entry_page_id` is how a page becomes the flow's entry.", "Fields to change (absent = keep).", 0),
		epD("scenarios_delete", "DELETE /api/scenarios/{scenario_id}", "Delete a scenario (refused while sites/campaigns use it)."),
		ep("scenarios_duplicate", "POST /api/scenarios/{scenario_id}/duplicate", "Duplicate a scenario."),
		ep("scenarios_export", "GET /api/scenarios/{scenario_id}/export", "Export a scenario as portable JSON (feed it to scenarios_import to copy across instances)."),
		epBodyAlias[scenarioImportBody]("scenarios_import", "POST /api/scenarios/import", "Atomically import a complete scenario document (format_version, name, entry_page_path, pages[] with nested transitions[]).", "Scenario document matching scenarios_export.", fBodyReq, "scenario"),
		epBody[sandboxRenderBody]("scenarios_sandbox_render", "POST /api/scenarios/{scenario_id}/sandbox/render", "Dry-run render a scenario page and simulate triggers/transitions/pipelines in an isolated sandbox without writing telemetry.", "Optional page selector, session state, trigger_type, and form_data.", fReadSafe),
		ep("scenarios_validate", "GET /api/scenarios/{scenario_id}/validate", "Validate a scenario's graph (dangling transitions, missing entry/completion targets, trigger rules). Errors must be fixed before a site serves it."),
		ep("scenarios_flow_graph", "GET /api/scenarios/{scenario_id}/flow-graph", "The scenario's graph (nodes/edges) for visualization or analysis."),
		ep("scenarios_blueprints", "GET /api/scenarios/blueprints", "List built-in scenario workflow blueprints."),
		ep("scenarios_create_from_blueprint", "POST /api/scenarios/from-blueprint", "Create a ready-to-edit scenario from a built-in blueprint.", rs("blueprint_id", "Blueprint id from scenarios_blueprints."), ps("name", "Optional custom scenario name.")),
		ep("scenarios_publish_status", "GET /api/scenarios/{scenario_id}/publish", "Get draft/published snapshot status for a scenario."),
		ep("scenarios_publish", "POST /api/scenarios/{scenario_id}/publish", "Validate and atomically publish an immutable scenario snapshot for zero-downtime hot reload on running sites."),
		epBody[scenarioPageBody]("scenario_pages_create", "POST /api/scenarios/{scenario_id}/pages", "Add a page. `path` is the URL segment (canonicalized server-side) and `html_content` carries the markup; form inputs need a `name` attribute to be captured.", "Page definition (path, page_type, html_content, ...).", fBodyReq),
		ep("scenario_page_get", "GET /api/scenarios/{scenario_id}/pages/{page_id}", "Get one scenario page."),
		epBody[scenarioPagePatchBody]("scenario_page_update", "PUT /api/scenarios/{scenario_id}/pages/{page_id}", "Partially update one scenario page (absent fields keep their current value; stop bound running sites before editing unless draft-publish mode is active).", "Only the fields to change.", 0),
		epD("scenario_page_delete", "DELETE /api/scenarios/{scenario_id}/pages/{page_id}", "Delete one scenario page."),
		ep("scenario_transitions_list", "GET /api/scenarios/{scenario_id}/pages/{page_id}/transitions", "List transitions of one page."),
		epBody[scenarioTransitionBody]("scenario_transitions_create", "POST /api/scenarios/{scenario_id}/pages/{page_id}/transitions", "Add a transition to a page. Higher priority runs first. trigger_config, conditions_json, and action_config accept native JSON objects or serialized JSON strings.", "Transition definition.", fBodyReq),
		epBody[scenarioTransitionPatchBody]("scenario_transition_update", "PUT /api/scenarios/{scenario_id}/pages/{page_id}/transitions/{transition_id}", "Partially update one transition (absent fields keep their value).", "Only the fields to change.", 0),
		epD("scenario_transition_delete", "DELETE /api/scenarios/{scenario_id}/pages/{page_id}/transitions/{transition_id}", "Delete one transition."),
		ep("flow_funnel", "GET /api/flow/funnel", "Flow funnel for one campaign: page visits → form submissions.", rs("campaign_id", "Campaign whose flow sessions to aggregate.")),
		ep("flow_branches", "GET /api/flow/branches", "Branch statistics for one campaign: which transitions targets actually took.", rs("campaign_id", "Campaign whose flow sessions to aggregate.")),
		ep("flow_journey", "GET /api/flow/journey", "One target's journey through the scenario pages, keyed by its flow token.", rs("token", "Flow token of the target session.")),
		ep("flow_status", "GET /api/flow/status", "Live flow-session status for one target, by flow token or target id.", ps("token", "Flow token of the target session."), ps("target_id", "Target id (alternative to token).")),
	)
	// Template Hub (kits)
	add("templates", ep("kits_list", "GET /api/kits", "List Template Hub items (built-in demo fixtures and user-created custom bundles, standalone email templates, and standalone scenarios).", ps("source", "Filter by source (builtin|custom)."), ps("kind", "Filter by kind (bundle|email|scenario)."), ps("category", "Filter by category."), ps("channel", "Filter by channel (link|qr|multi_link|attachment)."), ps("difficulty", "Filter by difficulty (easy|medium|hard)."), ps("has_email", "Set to '1' to return only items containing an email template."), ps("has_scenario", "Set to '1' to return only items containing a scenario."), ps("q", "Search query over name, description, and tags."), ps("locale", "Preferred locale for built-in items (zh-CN|en-US).")))
	add("scenarios", ep("kits_page_presets", "GET /api/kits/page-presets", "List built-in reusable starter page presets for scenario authoring.", ps("locale", "Preferred locale (zh-CN|en-US).")))
	add("templates",
		ep("kits_get", "GET /api/kits/{kit_id}", "Get full details (including email and/or scenario snapshots) for one built-in or custom kit.", ps("locale", "Preferred locale (zh-CN|en-US).")),
		epBody[dto.CreateDrillKitRequest]("kits_create", "POST /api/kits", "Create a custom Template Hub item (bundle, standalone email, or standalone scenario) directly or by capturing existing email_template/scenario/campaign IDs.", "Kit fields or source asset IDs.", fBodyReq),
		epBody[dto.UpdateDrillKitRequest]("kits_update", "PUT /api/kits/{kit_id}", "Update a user-created custom kit's metadata or snapshots (built-in items are read-only).", "Kit fields to update.", 0),
		epD("kits_delete", "DELETE /api/kits/{kit_id}", "Delete a user-created custom kit."),
		ep("kits_clone", "POST /api/kits/{kit_id}/clone", "Clone any built-in or custom kit into a new editable custom kit.", ps("name", "Optional name for the cloned custom kit."), ps("locale", "Locale when cloning a built-in kit (zh-CN|en-US).")),
		ep("kits_instantiate", "POST /api/kits/{kit_id}/instantiate", "Atomically instantiate a kit into working email_template and/or scenario records ready for drills.", pb("create_email", "Whether to create an email template (defaults to kit.has_email)."), pb("create_scenario", "Whether to create a scenario (defaults to kit.has_scenario)."), pKeep("name_prefix", "Optional name prefix for created assets."), pKeep("email_name", "Optional explicit email template name."), pKeep("scenario_name", "Optional explicit scenario name."), pKeep("accent_color", "Optional hex accent color (#RRGGBB)."), pKeep("locale", "Locale when instantiating a built-in kit (zh-CN|en-US).")),
		ep("kits_export", "GET /api/kits/{kit_id}/export", "Export any built-in or custom kit as a portable JSON document.", ps("locale", "Locale when exporting a built-in kit.")),
		epBodyAlias[dto.DrillKitExportDocument]("kits_import", "POST /api/kits/import", "Import a portable kit JSON document as a new custom Template Hub item.", "Portable kit document matching kits_export.", fBodyReq, "kit"),
	)
	// Attachments
	add("attachments",
		epPage("attachments_list", "GET /api/attachments", "List email attachments including static files and dynamic tracked documents (pdf_doc, docx_template, ics_invite). Upload binary files via the web console.", ps("q", "Search over filename or kind.")),
		ep("attachments_get", "GET /api/attachments/{attachment_id}", "Get one attachment's metadata and dynamic spec_json."),
		epBody[dto.CreateDynamicAttachmentRequest]("attachments_create_dynamic", "POST /api/attachments/dynamic", "Create a dynamic per-target tracked PDF notice (pdf_doc) or RFC 5545 calendar invite (ics_invite) attachment ready to bind to email templates.", "Attachment filename, kind (pdf_doc|ics_invite), and spec.", fBodyReq),
		epBody[dto.UpdateAttachmentRequest]("attachments_update", "PUT /api/attachments/{attachment_id}", "Update an attachment's name, dynamic spec, or toggle an uploaded .docx between static and docx_template mode.", "Fields to update.", 0),
		epD("attachments_delete", "DELETE /api/attachments/{attachment_id}", "Delete an attachment."),
	)
	// Organization units
	add("org-units",
		ep("org_units_list", "GET /api/org-units", "List the organization tree (company → departments).", pb("stats", "Include org stats (required for as_of to take effect)."), ps("as_of", "Historical view date (YYYY-MM-DD, RFC3339, or epoch ms); default now.")),
		ep("org_units_get", "GET /api/org-units/{org_unit_id}", "Get one organization unit."),
		epBody[dto.CreateOrgUnitRequest]("org_units_create", "POST /api/org-units", "Create an organization unit.", "Unit name and parent.", fBodyReq),
		epBody[dto.UpdateOrgUnitRequest]("org_units_update", "PUT /api/org-units/{org_unit_id}", "Update an organization unit.", "Fields to change.", 0),
		epD("org_units_delete", "DELETE /api/org-units/{org_unit_id}", "Delete an organization unit (refused with members; check org_units_deletion_impact first)."),
		ep("org_units_deletion_impact", "GET /api/org-units/{org_unit_id}/deletion-impact", "Preview what deleting this unit would cascade to."),
		epBody[dto.MoveOrgUnitRequest]("org_units_move", "POST /api/org-units/{org_unit_id}/move", "Move a unit under a different parent.", "New parent (empty = root).", fBodyReq),
		epShort("org_unit_members", "GET /api/org-units/{org_unit_id}/members", "People currently placed in a unit (direct or subtree).", ps("q", "Search over name/email."), ps("as_of", "Historical view instant/date.")),
		ep("org_unit_memberships_list", "GET /api/org-units/{org_unit_id}/memberships", "Placement records (with time ranges) inside a unit."),
		ep("org_unit_membership_end", "DELETE /api/org-units/{org_unit_id}/memberships/{membership_id}", "Close one placement record (person leaves the unit)."),
		ep("org_unit_membership_promote", "PUT /api/org-units/{org_unit_id}/memberships/{membership_id}/primary", "Make one placement the person's primary."),
		ep("org_unit_risk_trend", "GET /api/org-units/{org_unit_id}/risk-trend", "Cross-campaign risk trend (open/click/submit rates over time) for an organization unit.", pb01("include_descendants", "Include child units (default true).")),
	)
	// Persons
	add("persons",
		epPage("persons_list", "GET /api/persons", "List/search people (the drill target directory).", ps("q", "Search over name/email."), ps("org_unit_id", "Restrict to a unit's subtree."), ps("status", "Filter by person status."), ps("roster_version_id", "Restrict to a roster version's members.")),
		ep("persons_get", "GET /api/persons/{person_id}", "Get one person with addresses and placements."),
		epBody[dto.CreatePersonRequest]("persons_create", "POST /api/persons", "Create a person. Passing org_unit_id or org_path automatically creates an active org membership placement (no separate membership call needed for initial placement).", "Person fields incl. mailboxes and optional org_unit_id/org_path.", fBodyReq),
		epBody[dto.UpdatePersonRequest]("persons_update", "PUT /api/persons/{person_id}", "Update a person.", "Fields to change.", 0),
		epD("persons_delete", "DELETE /api/persons/{person_id}", "Delete a person."),
		epBody[dto.ImportPeopleRequest]("persons_import", "POST /api/persons/import", "Bulk-import people as JSON rows (idempotent by address; per-row diagnostics on failure).", "Import rows.", fBodyReq),
		epR("persons_resolve_addresses", "POST /api/persons/resolve", "Resolve email addresses to existing people (pre-flight for imports/targets).", req("addresses", "array", "Email addresses to resolve (array of strings).")),
		ep("persons_memberships_list", "GET /api/persons/{person_id}/memberships", "A person's placement history."),
		epBody[dto.AssignMembershipRequest]("persons_memberships_assign", "POST /api/persons/{person_id}/memberships", "Place a person in a unit (time-ranged record).", "Unit and placement window.", fBodyReq),
		ep("persons_rosters", "GET /api/persons/{person_id}/rosters", "Rosters a person belongs to (current version)."),
		ep("persons_risk", "GET /api/persons/{person_id}/risk", "Cross-campaign risk profile of a person (which drills caught them, when)."),
		epPage("persons_submissions", "GET /api/persons/{person_id}/submissions", "Paginated historical form submissions across all drills for one person."),
	)
	// Rosters & versions
	add("rosters",
		epCustom("audience_prepare_roster", "One-call audience setup: atomically upsert people (with auto-created org_path placements), create or append a roster version, and publish it so roster_version_id is immediately ready for campaigns_create. Requires both 'persons' and 'rosters' groups.", 0, runAudiencePrepareRoster,
			ps("roster_name", "Target roster name (creates a new roster or appends a new version to an existing uniquely named roster; required unless roster_id is provided)."),
			ps("roster_id", "Optional existing roster ID to append the new version to instead of matching by roster_name."),
			Param{Name: "people", Type: "array", Required: true, Description: "Array of people to upsert (each object needs email or addresses, plus optional display_name, org_path, org_unit_id, title, tags).", Schema: schemaFor(reflect.TypeFor[[]dto.CreatePersonRequest]())},
			ps("note", "Optional version note."),
			pe("placement_mode", "How org placement updates existing memberships: move (default) or add.", "move", "add"),
			pb("publish", "Publish the created roster version immediately (default true).")),
		epPage("rosters_list", "GET /api/rosters", "List rosters (versioned target lists).", ps("q", "Search over name."), ps("org_unit_id", "Restrict to a unit.")),
		ep("rosters_get", "GET /api/rosters/{roster_id}", "Get one roster."),
		epBody[dto.CreateRosterRequest]("rosters_create", "POST /api/rosters", "Create a roster container (starts with version_count=0; call roster_versions_create with at least one member to create version 1).", "Roster name etc.", fBodyReq),
		epBody[dto.UpdateRosterRequest]("rosters_update", "PUT /api/rosters/{roster_id}", "Update roster metadata.", "Fields to change.", 0),
		epD("rosters_delete", "DELETE /api/rosters/{roster_id}", "Delete a roster and its versions (refused while campaigns bind a version)."),
		ep("roster_versions_list", "GET /api/rosters/{roster_id}/versions", "List a roster's versions."),
		epBody[dto.CreateRosterVersionRequest]("roster_versions_create", "POST /api/rosters/{roster_id}/versions", "Create a new draft version of a roster.", "Version basis/description.", fBodyReq),
		ep("roster_version_get", "GET /api/roster-versions/{version_id}", "Get one roster version with its members."),
		epD("roster_version_delete", "DELETE /api/roster-versions/{version_id}", "Delete a draft roster version (published versions are refused)."),
		ep("roster_version_publish", "POST /api/roster-versions/{version_id}/publish", "Publish a draft roster version (becomes the roster's active version)."),
		ep("roster_version_usage", "GET /api/roster-versions/{version_id}/usage", "Which campaigns use this roster version."),
		epFn("roster_version_diff", "GET /api/roster-versions/diff", "Member diff between two roster versions.", fReadSafe,
			func(a Args) (Request, error) {
				return Request{
					Method: "GET",
					Path:   "/api/roster-versions/diff",
					Query:  url.Values{"from": {a.String("from_version_id")}, "to": {a.String("to_version_id")}},
				}, nil
			}, rs("from_version_id", "Baseline version id."), rs("to_version_id", "Comparison version id.")),
		epBody[dto.AddRosterMembersRequest]("roster_version_members_add", "POST /api/roster-versions/{version_id}/members", "Add people to a draft roster version.", "Person ids to add.", fBodyReq),
		ep("roster_version_members_remove", "DELETE /api/roster-versions/{version_id}/members/{person_id}", "Remove one person from a draft roster version."),
	)
	// Settings
	add("settings",
		ep("settings_mcp", "GET /api/settings/mcp", "Read the MCP service settings (enabled flag, exposed tool groups, allow_sending). Read-only through MCP: changing them is an operator action in System Settings → MCP."),
		ep("mcp_tool_stats", "GET /api/mcp/stats", "Read aggregated MCP tool invocation counts (overall summary, per-tool call/success/error counts and avg latency, per-group and per-token totals).", ps("group", "Optional tool group filter."), ps("token_id", "Optional MCP token ID filter."), ps("q", "Optional search substring over tool name or group.")),
		ep("settings_geoip_status", "GET /api/settings/geoip", "Read offline GeoIP database installation, download status, and configured intranet CIDR zones."),
		ep("settings_geoip_lookup", "GET /api/settings/geoip/lookup", "Resolve an IP address using custom intranet CIDR zones and the installed offline GeoIP database.", rs("ip", "IPv4 or IPv6 address to look up.")),
		epBodyAlias[geoipZonesSettingsBody]("settings_geoip_zones_set", "PUT /api/settings/geoip/zones", "Replace custom intranet/egress CIDR-to-location label mappings (longest-prefix match wins).", "Intranet CIDR zones configuration.", fBodyReq, "value"),
		ep("settings_llm_get", "GET /api/settings/llm", "Read the LLM private-endpoint policy (allow_private_endpoints; operator-only to change in System Settings)."),
		ep("settings_connectivity_get", "GET /api/settings/connectivity", "Read the connectivity policy (allow_private_targets for internal/loopback probe and webhook targets; operator-only to change in System Settings)."),
		ep("settings_notification_get", "GET /api/settings/notification", "Read notification behaviour (credential_alert_once)."),
		epBodyAlias[notificationSettingsBody]("settings_notification_set", "PUT /api/settings/notification", "Replace notification behaviour settings.", "Notification settings.", fBodyReq, "value"),
		ep("settings_webhooks_get", "GET /api/settings/webhooks", "Read multi-channel notification webhooks (feishu, wecom, dingtalk, custom webhook)."),
		epBodyAlias[dto.UpdateNotificationWebhooksRequest]("settings_webhooks_set", "PUT /api/settings/webhooks", "Replace multi-channel notification webhooks. Read current config via settings_webhooks_get first; omit secret to keep existing stored secret.", "Multi-channel webhook settings.", fBodyReq, "value"),
		epBody[dto.WebhookTestRequest]("settings_webhooks_test", "POST /api/settings/webhooks/test", "Send a test notification through one configured (or unsaved) webhook channel (feishu, wecom, dingtalk, webhook).", "Channel and optional unsaved url/secret override.", fBodyReq),
		ep("settings_retention_get", "GET /api/settings/retention", "Read data retention windows in days (audit_log_days, visit_log_days, event_archive_days, notification_days)."),
		epBodyAlias[dto.RetentionPolicy]("settings_retention_set", "PUT /api/settings/retention", "Replace data retention windows in days.", "Retention policy settings.", fBodyReq, "value"),
		epD("settings_retention_run", "POST /api/settings/retention/run", "Execute the configured data retention purge immediately (deletes expired logs/notifications/sessions per policy)."),
		ep("settings_ua_filters_get", "GET /api/settings/ua-filters", "Read visitor-side User-Agent filter rules."),
		epBodyAlias[uaFiltersSettingsBody]("settings_ua_filters_set", "PUT /api/settings/ua-filters", "Replace visitor-side User-Agent filter rules (read current rules first).", "Full UA filter rule list.", fBodyReq, "value"),
		ep("settings_blocked_emails_get", "GET /api/settings/blocked-emails", "Read the email blocklist (silently drops submissions and callbacks from listed addresses; does not skip sends)."),
		ep("settings_blocked_emails_add", "POST /api/settings/blocked-emails", "Add one email address to the submission/callback blocklist.", rs("email", "Email address to block."), ps("note", "Optional reason or note.")),
		epFn("settings_blocked_emails_remove", "DELETE /api/settings/blocked-emails", "Remove one email address from the blocklist.", fConfirm,
			func(a Args) (Request, error) {
				return Request{Method: "DELETE", Path: "/api/settings/blocked-emails", Body: map[string]any{"email": a.String("email")}}, nil
			}, rs("email", "Email address to remove from the blocklist.")),
		epPage("settings_bounces_list", "GET /api/settings/bounces", "List suppressed hard-bounced email addresses.", ps("q", "Search over email or bounce reason.")),
		ep("settings_bounces_add", "POST /api/settings/bounces", "Add an email address to the hard-bounce suppression list.", rs("email", "Email address to suppress."), ps("reason", "Optional suppression reason (defaults to manual suppression).")),
		epD("settings_bounces_remove", "DELETE /api/settings/bounces", "Remove an email address from the bounce suppression list so future drills can send to it again.", rs("email", "Email address to unsuppress.")),
		ep("settings_access_guard_get", "GET /api/settings/access-guard", "Read access-guard configuration, active rate-limit events, drop stats, and manual_bans list."),
		epBodyAlias[guard.Config]("settings_access_guard_set", "PUT /api/settings/access-guard", "Replace the access-guard rate-limit configuration (read current config via settings_access_guard_get first).", "Access-guard configuration object.", fBodyReq, "value"),
		ep("settings_access_guard_ban_add", "POST /api/settings/access-guard/bans", "Add a manual IP ban in access-guard (1 to 720 hours; default 24).", rs("ip", "IPv4 or IPv6 address to ban."), ps("note", "Optional reason."), pi("hours", "Ban duration in hours (1-720, default 24).")),
		epFn("settings_access_guard_ban_remove", "DELETE /api/settings/access-guard/bans", "Remove a manual IP ban listed in settings_access_guard_get.manual_bans.", fConfirm,
			func(a Args) (Request, error) {
				return Request{Method: "DELETE", Path: "/api/settings/access-guard/bans", Body: map[string]any{"ip": a.String("ip")}}, nil
			}, rs("ip", "IP address to unban.")),
		ep("settings_access_guard_unban", "POST /api/settings/access-guard/unban", "Lift one automatic rate-limit block listed in settings_access_guard_get.events (for manual IP bans use settings_access_guard_ban_remove).",
			re("rule", "Guard rule name from events[].rule.", guard.RuleC2Payload, guard.RuleC2IP, guard.RuleAnonVisitIP, guard.RuleFormTarget, guard.RuleFormIP),
			rs("key", "Blocked key (IP, payload, or target) from events[].key.")),
	)
	// Dashboard, Search, Notifications, Audit, Drops, Ops
	add("dashboard",
		epCustom("drill_overview", "One-call platform snapshot: readiness checklist, ops status, MCP settings (incl. allow_sending), compact inventories of SMTP/sites/scenarios/templates/rosters, and recent campaigns. Call this first before planning any drill.", fReadSafe, runDrillOverview),
		ep("dashboard_summary", "GET /api/dashboard/summary", "Console overview: KPIs and the running-campaign stage bars."),
		ep("dashboard_readiness", "GET /api/dashboard/readiness", "Readiness checklist: what blocks the next drill (SMTP/site/template gaps)."),
		ep("dashboard_timeseries", "GET /api/dashboard/timeseries", "Delivery trend time series (sent/opened/clicked/submitted per day).", pi("days", "Window in days.")),
	)
	add("search", ep("global_search", "GET /api/search", "Global search across campaigns, sites, people, templates, scenarios.", rs("q", "Search text."), pi("limit", "Max results per type.")))
	add("notifications",
		epShort("notifications_list", "GET /api/notifications", "List in-app notifications (pass unread=\"1\" to inspect unread items and total).", ps("unread", "Set to \"1\" to keep unread only."), ps("types", "Comma-separated type filter.")),
	)
	add("audit",
		epPage("audit_logs_list", "GET /api/audit-logs", "Audit trail: who did what to which resource, paginated and filterable.", ps("action", "Filter by action name (e.g. campaign.send, settings_updated)."), ps("resource_type", "Filter by resource type."), ps("q", "Free-text search over the log rows."), ps("from", "Created-from instant/date."), ps("to", "Created-to instant/date.")),
	)
	add("drops", epPage("drop_events_list", "GET /api/drop-events", "List intentional drops/exclusions (blocked addresses, scanner-filtered events).", ps("campaign_id", "Filter by campaign."), ps("kind", "Filter by drop kind.")))
	add("ops",
		ep("ops_health_detail", "GET /api/healthz/detail", "Deep health: subsystem inventory (campaign counts, SMTP accounts, running sites)."),
		ep("ops_status", "GET /api/operations/status", "Operational status snapshot (scheduler, listeners, background workers)."),
	)
	// Beacon
	add("beacon",
		ep("beacon_listeners_list", "GET /api/beacon-listeners", "List beacon listeners with runtime status."),
		ep("beacon_listeners_get", "GET /api/beacon-listeners/{listener_id}", "Get one listener (bind address, TLS, disguise)."),
		epBody[dto.CreateListenerRequest]("beacon_listeners_create", "POST /api/beacon-listeners", "Create a beacon listener (HTTPS-disguised TLS endpoint).", "Listener configuration.", fBodyReq),
		epBody[dto.UpdateListenerRequest]("beacon_listeners_update", "PUT /api/beacon-listeners/{listener_id}", "Update a listener.", "Fields to change.", 0),
		epD("beacon_listeners_delete", "DELETE /api/beacon-listeners/{listener_id}", "Delete a listener."),
		ep("beacon_listeners_start", "POST /api/beacon-listeners/{listener_id}/start", "Start listening."),
		ep("beacon_listeners_stop", "POST /api/beacon-listeners/{listener_id}/stop", "Stop listening."),
		epD("beacon_payload_revoke", "POST /api/beacon-payloads/{payload_id}/revoke", "Revoke one payload's callback credential (running executables stop being accepted; audit row kept)."),
		epPage("beacon_victims_list", "GET /api/beacon-victims", "List callback hosts with activity counters, paginated.", ps("listener_id", "Filter by listener."), ps("q", "Search over hostname, username, IP, payload_id, or target."), pe("activity", "Filter by activity state.", "active", "recent", "offline")),
		ep("beacon_victims_get", "GET /api/beacon-victims/{victim_id}", "One host's detail: system info, activity timeline, screenshot references."),
		epD("beacon_victim_delete", "DELETE /api/beacon-victims/{victim_id}", "Delete one callback record and its evidence."),
		epFn("beacon_victims_bulk_delete", "POST /api/beacon-victims/bulk-delete", "Delete selected callback records in one call.", fConfirm,
			func(a Args) (Request, error) {
				return Request{Method: "POST", Path: "/api/beacon-victims/bulk-delete", Body: map[string]any{"ids": a.Raw("victim_ids")}}, nil
			}, req("victim_ids", "array", "Callback record ids (array of strings).")),
		ep("beacon_victim_screenshots", "GET /api/beacon-victims/{victim_id}/screenshots", "Screenshot evidence list for one callback host (metadata; download images via the console)."),
	)
	// ExeTools
	add("exetools",
		epShort("exetools_templates_list", "GET /api/exetools/code-templates", "List C++ code templates (attachment sources)."),
		ep("exetools_templates_get", "GET /api/exetools/code-templates/{template_id}", "Get one code template (source, compile flags, slot contract)."),
		epBody[dto.CreateCodeTemplateRequest]("exetools_templates_create", "POST /api/exetools/code-templates", "Create a code template.", "Template source and flags.", fBodyReq),
		epBody[dto.UpdateCodeTemplateRequest]("exetools_templates_update", "PUT /api/exetools/code-templates/{template_id}", "Update a code template.", "Fields to change.", 0),
		epD("exetools_templates_delete", "DELETE /api/exetools/code-templates/{template_id}", "Delete a code template."),
		ep("exetools_default_template", "GET /api/exetools/default-template", "The seeded default C++ template (starting point for custom templates)."),
		epBody[dto.GenerateCodeRequest]("exetools_generate_code", "POST /api/exetools/generate-code", "Generate C++ template source from a natural-language prompt via the configured LLM (no compile; consumes LLM tokens and writes an audit record).", "Prompt and optional config_id/model.", fBodyReq),
		ep("exetools_mingw_check", "GET /api/exetools/mingw-check", "Check MinGW cross-compiler availability (both architectures)."),
		ep("exetools_check_connectivity", "POST /api/exetools/check-connectivity", "Probe a listener's reachability from this host.", rs("host", "Host to probe."), ri("port", "Port to probe.")),
		ep("exetools_postprocess_steps", "GET /api/exetools/post-process-steps", "Catalog of available build post-processing steps."),
		ep("exetools_postprocess_profiles_list", "GET /api/exetools/post-process-profiles", "List saved post-processing profiles."),
		ep("exetools_postprocess_profile_get", "GET /api/exetools/post-process-profiles/{profile_id}", "Get one post-processing profile."),
		epBody[postProcessProfileBody]("exetools_postprocess_profile_create", "POST /api/exetools/post-process-profiles", "Create a saved build post-processing profile.", "Profile name, template kind, and step config JSON.", fBodyReq),
		epBody[postProcessProfilePatchBody]("exetools_postprocess_profile_update", "PUT /api/exetools/post-process-profiles/{profile_id}", "Update a saved build post-processing profile.", "Fields to update.", 0),
		epD("exetools_postprocess_profile_delete", "DELETE /api/exetools/post-process-profiles/{profile_id}", "Delete a saved post-processing profile."),
		epShort("exetools_build_audits", "GET /api/exetools/build-audits", "Build audit log (who built what, artifact ids, revocation state).", ps("code_template_id", "Filter to one code template's builds.")),
	)
	// LLM
	add("llm",
		epPage("llm_configs_list", "GET /api/llm-configs", "List configured LLM endpoints (API keys never returned).", ps("q", "Search over name/model.")),
		ep("llm_configs_get", "GET /api/llm-configs/{config_id}", "Get one LLM endpoint configuration."),
		epBody[dto.CreateLLMConfigRequest]("llm_configs_create", "POST /api/llm-configs", "Register an OpenAI/Anthropic-compatible LLM endpoint.", "Endpoint incl. API key.", fBodyReq),
		epBody[dto.UpdateLLMConfigRequest]("llm_configs_update", "PUT /api/llm-configs/{config_id}", "Update an LLM endpoint; api_key blank/absent keeps the stored key.", "Fields to change.", 0),
		epD("llm_configs_delete", "DELETE /api/llm-configs/{config_id}", "Delete an LLM endpoint configuration."),
		epBody[dto.TestLLMRequest]("llm_configs_probe", "POST /api/llm/test", "Statelessly probe an unsaved (or saved via config_id) LLM endpoint connection without persisting changes.", "Endpoint credentials/config_id and model to test.", fBodyReq),
		epBody[dto.FetchLLMModelsRequest]("llm_models_probe", "POST /api/llm-configs/models", "Fetch the model list for a specific saved config_id or unsaved LLM endpoint.", "Endpoint parameters or config_id.", fBodyReq),
		epBody[dto.GenerateLLMRequest]("llm_generate", "POST /api/llm/generate", "One-shot LLM text generation (e.g. drafting a training email template for review).", "Prompt and parameters.", fBodyReq),
	)
	return tools
}
