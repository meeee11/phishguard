package mcp

import (
	"fmt"
	"net/url"
	"reflect"
	"strconv"

	"phishguard/internal/api/dto"
	flowsvc "phishguard/internal/service/flow"
)

func builderProfileBasePath(kind string) (string, error) {
	switch kind {
	case "behavior", "transport", "packaging":
		return "/api/builder/" + kind + "-profiles", nil
	default:
		return "", fmt.Errorf("invalid profile kind %q (expected behavior, transport, or packaging)", kind)
	}
}

func registerTools() []Tool {
	tools := make([]Tool, 0, 128)
	add := func(g string, specs ...toolSpec) { tools = addSpecs(tools, g, specs...) }

	// 1. Overview & Audit (6 read-only tools)
	add("overview",
		epCustom("drill_overview", "One-call platform snapshot: readiness checklist, ops status, MCP settings (incl. allow_sending), compact inventories of SMTP/sites/scenarios/templates/rosters, and recent campaigns. Call this first before planning any drill.", fReadSafe, runDrillOverview),
		ep("global_search", "GET /api/search", "Global search across campaigns, sites, people, templates, and scenarios.", rs("q", "Search text."), pi("limit", "Max results per type.")),
		ep("ops_status", "GET /api/operations/status", "Operational status snapshot (scheduler, listeners, background workers)."),
		ep("dashboard_timeseries", "GET /api/dashboard/timeseries", "Delivery trend time series (sent/opened/clicked/submitted per day).", pi("days", "Window in days.")),
		epPage("audit_logs_list", "GET /api/audit-logs", "Audit trail: who did what to which resource, paginated and filterable.", ps("action", "Filter by action name (e.g. campaign.send, settings_updated)."), ps("resource_type", "Filter by resource type."), ps("q", "Free-text search over the log rows."), ps("from", "Created-from instant/date."), ps("to", "Created-to instant/date.")),
		epPage("drop_events_list", "GET /api/drop-events", "List intentional drops/exclusions (blocked addresses, scanner-filtered events, invalid tokens).", ps("campaign_id", "Filter by campaign."), ps("kind", "Filter by drop kind.")),
	)

	// 2. Audience & Organization (16 tools)
	add("audience",
		epCustom("audience_prepare_roster", "One-call audience setup: atomically upsert people (with auto-created org_path placements), create or append a roster version, and publish it so roster_version_id is immediately ready for campaigns_create.", 0, runAudiencePrepareRoster,
			ps("roster_name", "Target roster name (creates a new roster or appends a new version to an existing uniquely named roster; required unless roster_id is provided)."),
			ps("roster_id", "Optional existing roster ID to append the new version to instead of matching by roster_name."),
			Param{Name: "people", Type: "array", Required: true, Description: "Array of people to upsert (each object needs email or addresses, plus optional display_name, org_path, org_unit_id, title, tags).", Schema: schemaFor(reflect.TypeFor[[]dto.CreatePersonRequest]())},
			ps("note", "Optional version note."),
			pe("placement_mode", "How org placement updates existing memberships: move (default) or add.", "move", "add"),
			pb("publish", "Publish the created roster version immediately (default true).")),
		ep("org_units_list", "GET /api/org-units", "List the organization tree (company → departments).", pb("stats", "Include org stats (required for as_of to take effect)."), ps("as_of", "Historical view date (YYYY-MM-DD, RFC3339, or epoch ms); default now.")),
		epBody[dto.CreateOrgUnitRequest]("org_units_create", "POST /api/org-units", "Create an organization unit.", "Unit name and parent.", fBodyReq),
		epBody[dto.UpdateOrgUnitRequest]("org_units_update", "PUT /api/org-units/{org_unit_id}", "Update an organization unit.", "Fields to change.", 0),
		epD("org_units_delete", "DELETE /api/org-units/{org_unit_id}", "Delete an organization unit (refused while it has child units or active members)."),
		ep("org_unit_risk_trend", "GET /api/org-units/{org_unit_id}/risk-trend", "Cross-campaign risk trend (open/click/submit rates over time) for an organization unit.", pb01("include_descendants", "Include child units (default true).")),
		epPage("persons_list", "GET /api/persons", "List/search people (the drill target directory).", ps("q", "Search over name/email."), ps("org_unit_id", "Restrict to a unit's subtree."), ps("status", "Filter by person status."), ps("roster_version_id", "Restrict to a roster version's members.")),
		ep("persons_get", "GET /api/persons/{person_id}", "Get one person with addresses and placements."),
		epBody[dto.CreatePersonRequest]("persons_create", "POST /api/persons", "Create a person. Passing org_unit_id or org_path automatically creates an active org membership placement.", "Person fields incl. mailboxes and optional org_unit_id/org_path.", fBodyReq),
		epBody[dto.UpdatePersonRequest]("persons_update", "PUT /api/persons/{person_id}", "Update a person.", "Fields to change.", 0),
		epBody[dto.ImportPeopleRequest]("persons_import", "POST /api/persons/import", "Bulk-import people as JSON rows (idempotent by address; per-row diagnostics on failure).", "Import rows.", fBodyReq),
		ep("persons_risk", "GET /api/persons/{person_id}/risk", "Cross-campaign risk profile of a person (which drills caught them, when)."),
		epPage("persons_submissions", "GET /api/persons/{person_id}/submissions", "Paginated historical form submissions across all drills for one person (auto-masked)."),
		epPage("rosters_list", "GET /api/rosters", "List rosters (versioned target lists).", ps("q", "Search over name."), ps("org_unit_id", "Restrict to a unit.")),
		ep("roster_versions_list", "GET /api/rosters/{roster_id}/versions", "List a roster's versions."),
		ep("roster_version_get", "GET /api/roster-versions/{version_id}", "Get one roster version with its members."),
	)

	// 3. Content: Kits, Email Templates, Scenarios & Attachments (31 tools)
	add("content",
		ep("kits_list", "GET /api/kits", "List Template Hub items (built-in and custom bundles, standalone email templates, and standalone scenarios).", ps("source", "Filter by source (builtin|custom)."), ps("kind", "Filter by kind (bundle|email|scenario)."), ps("category", "Filter by category."), ps("channel", "Filter by channel (link|qr|multi_link|attachment)."), ps("difficulty", "Filter by difficulty (easy|medium|hard)."), ps("has_email", "Set to '1' to return only items containing an email template."), ps("has_scenario", "Set to '1' to return only items containing a scenario."), ps("q", "Search query over name, description, and tags."), ps("locale", "Preferred locale for built-in items (zh-CN|en-US).")),
		ep("kits_get", "GET /api/kits/{kit_id}", "Get full details (including email and/or scenario snapshots) for one built-in or custom kit.", ps("locale", "Preferred locale (zh-CN|en-US).")),
		epBody[dto.CreateDrillKitRequest]("kits_create", "POST /api/kits", "Create a custom Template Hub item directly or by capturing existing email_template/scenario/campaign IDs.", "Kit fields or source asset IDs.", fBodyReq),
		ep("kits_instantiate", "POST /api/kits/{kit_id}/instantiate", "Atomically instantiate a kit into working email_template and/or scenario records ready for drills.", pb("create_email", "Whether to create an email template (defaults to kit.has_email)."), pb("create_scenario", "Whether to create a scenario (defaults to kit.has_scenario)."), pKeep("name_prefix", "Optional name prefix for created assets."), pKeep("email_name", "Optional explicit email template name."), pKeep("scenario_name", "Optional explicit scenario name."), pKeep("accent_color", "Optional hex accent color (#RRGGBB)."), pKeep("locale", "Locale when instantiating a built-in kit (zh-CN|en-US).")),
		epPage("templates_list", "GET /api/email-templates", "List email templates.", ps("q", "Search over name/subject."), ps("type", "Filter by template type."), ps("status", "Filter by status.")),
		ep("templates_get", "GET /api/email-templates/{template_id}", "Get one email template (subject/body/attachment bindings)."),
		epBody[dto.CreateEmailTemplateRequest]("templates_create", "POST /api/email-templates", "Create an email template. Tracking pixels/links are injected at send time — do not hand-write them.", "Template fields.", fBodyReq),
		epBody[dto.UpdateEmailTemplateRequest]("templates_update", "PUT /api/email-templates/{template_id}", "Update an email template.", "Fields to change.", 0),
		ep("templates_clone", "POST /api/email-templates/{template_id}/clone", "Clone an existing email template into a new draft copy."),
		epD("templates_delete", "DELETE /api/email-templates/{template_id}", "Delete an email template (refused while campaigns use it)."),
		epFn("templates_spam_check", "POST /api/email-templates/spam-check", "Evaluate heuristic deliverability and spam-filter triggers on an email subject/body without persisting changes.", fReadSafe,
			func(a Args) (Request, error) {
				return Request{Method: "POST", Path: "/api/email-templates/spam-check", ExpectedRoute: "POST /api/email-templates/spam-check", Body: map[string]any{"subject": a.String("subject"), "html_body": a.String("html_body"), "text_body": a.String("text_body")}}, nil
			}, ps("subject", "Email subject line to evaluate."), ps("html_body", "HTML email body to evaluate."), ps("text_body", "Optional plain-text email body.")),
		epPage("attachments_list", "GET /api/attachments", "List uploaded email attachments and payload asset files (for binding attachment IDs; upload binary files via the web console).", ps("q", "Search over filename, content type, or SHA-256.")),
		epPage("scenarios_list", "GET /api/scenarios/catalog", "Enriched paginated list of existing scenarios (with status, entry path, page/transition counts, and site bindings). For enum definitions read resource phishguard://guides/scenario-schema.", ps("q", "Search over scenario name/description."), ps("status", "Filter by scenario status (active|draft|archived).")),
		ep("scenarios_get", "GET /api/scenarios/{scenario_id}", "Get one scenario with its metadata and pages (fetch per-page transitions via scenario_transitions_list)."),
		ep("scenarios_blueprints", "GET /api/scenarios/blueprints", "List built-in scenario workflow blueprints."),
		ep("scenarios_create_from_blueprint", "POST /api/scenarios/from-blueprint", "Create a ready-to-edit scenario from a built-in blueprint.", rs("blueprint_id", "Blueprint id from scenarios_blueprints."), ps("name", "Optional custom scenario name.")),
		epBody[dto.CreateScenarioRequest]("scenarios_create", "POST /api/scenarios", "Create a scenario container. Prefer kits_instantiate, scenarios_create_from_blueprint, or scenarios_import for faster multi-page creation; set entry_page_id afterwards via scenarios_update.", "Scenario fields; name is required.", fBodyReq),
		epBody[dto.UpdateScenarioRequest]("scenarios_update", "PUT /api/scenarios/{scenario_id}", "Update scenario metadata or its entry page (`entry_page_id`).", "Fields to change (absent = keep).", 0),
		epD("scenarios_delete", "DELETE /api/scenarios/{scenario_id}", "Delete a scenario (refused while sites/campaigns use it)."),
		epBody[dto.ScenarioImportRequest]("scenarios_import", "POST /api/scenarios/import", "Atomically create a complete multi-page scenario document (format_version \"1.0\", name, entry_page_path, pages[] with nested transitions[]).", "Complete scenario document.", fBodyReq),
		ep("scenarios_validate", "GET /api/scenarios/{scenario_id}/validate", "Validate a scenario's graph (dangling transitions, missing entry/completion targets, trigger rules). Errors must be fixed before a site serves it."),
		epBody[flowsvc.SandboxRequest]("scenarios_sandbox_render", "POST /api/scenarios/{scenario_id}/sandbox/render", "Dry-run render a scenario page and simulate triggers/transitions/pipelines in an isolated sandbox without writing telemetry.", "Optional page selector, session state, trigger_type, and form_data.", fReadSafe),
		ep("scenarios_publish", "POST /api/scenarios/{scenario_id}/publish", "Validate and atomically publish an immutable scenario snapshot for zero-downtime hot reload on running sites."),
		epBody[dto.CreateScenarioPageRequest]("scenario_pages_create", "POST /api/scenarios/{scenario_id}/pages", "Add a page. `path` is the URL segment and `html_content` carries the markup; form inputs need a `name` attribute to be captured.", "Page definition (path, page_type, html_content, ...).", fBodyReq),
		ep("scenario_page_get", "GET /api/scenarios/{scenario_id}/pages/{page_id}", "Get one scenario page."),
		epBody[dto.UpdateScenarioPageRequest]("scenario_page_update", "PUT /api/scenarios/{scenario_id}/pages/{page_id}", "Partially update one scenario page (absent fields keep their current value).", "Only the fields to change.", 0),
		epD("scenario_page_delete", "DELETE /api/scenarios/{scenario_id}/pages/{page_id}", "Delete one scenario page."),
		ep("scenario_transitions_list", "GET /api/scenarios/{scenario_id}/pages/{page_id}/transitions", "List transitions of one page."),
		epBody[dto.CreateScenarioTransitionRequest]("scenario_transitions_create", "POST /api/scenarios/{scenario_id}/pages/{page_id}/transitions", "Add a transition to a page. Higher priority runs first. trigger_config, conditions_json, and action_config accept native JSON objects or serialized JSON strings.", "Transition definition.", fBodyReq),
		epBody[dto.UpdateScenarioTransitionRequest]("scenario_transition_update", "PUT /api/scenarios/{scenario_id}/pages/{page_id}/transitions/{transition_id}", "Partially update one transition (absent fields keep their value).", "Only the fields to change.", 0),
		epD("scenario_transition_delete", "DELETE /api/scenarios/{scenario_id}/pages/{page_id}/transitions/{transition_id}", "Delete one transition."),
	)

	// 4. Landing Sites (12 tools)
	add("sites",
		epPage("sites_list", "GET /api/site-services", "List landing-site services with derived runtime status.", ps("q", "Search over name/hostname."), ps("status", "Filter by status.")),
		ep("sites_get", "GET /api/site-services/{site_id}", "Get one site service (mode, ports/hostnames, routing, status)."),
		epBody[dto.CreateSiteServiceRequest]("sites_create", "POST /api/site-services", "Create a landing-site service (port or domain mode).", "Site configuration.", fBodyReq),
		epBody[dto.UpdateSiteServiceRequest]("sites_update", "PUT /api/site-services/{site_id}", "Update a site service.", "Fields to change.", 0),
		epD("sites_delete", "DELETE /api/site-services/{site_id}", "Delete a site service (must be stopped first)."),
		ep("sites_start", "POST /api/site-services/{site_id}/start", "Start serving a site (binds its listener / joins the shared vhost)."),
		ep("sites_stop", "POST /api/site-services/{site_id}/stop", "Stop serving a site."),
		epR("check_port", "POST /api/check-port", "Check whether a local TCP port is free to bind on bind_addr (defaults to 127.0.0.1 when omitted). Only checks local bind availability — pair with sites_probe_url for external reachability.", ps("bind_addr", "Local IP address to probe (optional; defaults to 127.0.0.1)."), ri("port", "Port to probe (1-65535).")),
		ep("sites_routes", "GET /api/site-services/{site_id}/routes", "List the site's effective routes (custom prefixes, primary scenario pages, extra mounts, assets, system routes)."),
		epBody[dto.SiteSimulateRequest]("sites_simulate", "POST /api/site-services/{site_id}/simulate", "Dry-run a synthetic visitor request against the site's compiled configuration (access policy CIDR/GeoIP/time window, custom route prefixes, extra mounts, scenario pages, fallback, headers) without touching the network or writing telemetry.", "Synthetic visitor request (ip, path, optional method/user_agent/has_token/at).", fBodyReq|fReadSafe),
		epR("sites_probe_url", "POST /api/site-services/{site_id}/probe-url", "Probe the site's effective public_url from this server via a side-effect-free HEAD /<open_prefix>/probe request (checks DNS, TCP, TLS, and PHISHGUARD listener fingerprint)."),
		epPage("sites_callbacks_list", "GET /api/site-services/{site_id}/callbacks", "List auto-redacted callback captures (CORS / CSRF / redirect_url / OAuth drill evidence) recorded by allowlisted rules on this site.", ps("q", "Search over path, query, body preview, email, IP, or origin."), pe("attributed", "Filter by target token attribution.", "all", "true", "false")),
	)

	// 5. SMTP & Probes (7 tools — credential creation/rotation stays in web console)
	add("smtp",
		epPage("smtp_accounts_list", "GET /api/smtp-accounts", "List SMTP accounts (credentials are never returned).", ps("q", "Search over name/host."), ps("health", "Filter by health state.")),
		ep("smtp_accounts_get", "GET /api/smtp-accounts/{account_id}", "Get one SMTP account."),
		epBody[dto.TestSMTPConnectionRequest]("smtp_accounts_test", "POST /api/smtp-accounts/{account_id}/test", "Test SMTP connectivity and credentials. Pass validate_only=true to verify TCP/TLS/EHLO/AUTH without sending an email (relay mode; works even when \"Allow MCP to send\" is off). Sending a real test_email requires \"Allow MCP to send\".", "Test configuration (test_email or validate_only=true).", fBodyReq),
		epR("smtp_accounts_dns_check", "POST /api/smtp-accounts/{account_id}/dns-check", "Run a live MX, SPF, DMARC, and DKIM DNS deliverability check for the SMTP account's sending domain."),
		ep("smtp_pools_list", "GET /api/smtp-pools", "List sender pools (multi-account round-robin, weighted, or failover scheduling)."),
		ep("smtp_pools_get", "GET /api/smtp-pools/{pool_id}", "Get one sender pool with its members and hydrated account guardrails."),
		epBody[dto.TestSMTPConnectionRequest]("smtp_pools_test", "POST /api/smtp-pools/{pool_id}/test", "Batch-test all member accounts in a sender pool. Pass validate_only=true for non-sending handshake probes; sending a real test_email requires \"Allow MCP to send\".", "Test configuration (test_email or validate_only=true).", fBodyReq),
	)

	// 6. Campaigns (28 tools)
	add("campaigns",
		epPage("campaigns_list", "GET /api/campaigns", "List campaigns (newest first), paginated.", ps("q", "Search over campaign names."), ps("status", "Filter by lifecycle status: draft|scheduled|running|paused|completed|cancelled, or archived for the cold-storage view.")),
		ep("campaigns_get", "GET /api/campaigns/{campaign_id}", "Get one campaign with its full configuration."),
		epCustom("campaign_summary", "Aggregate campaign config, send precheck (skipped for finished/archived drills), delivery funnel, and send jobs in one call.", fReadSafe, runCampaignSummary, idParam("campaign_id")),
		epCustom("campaign_debrief", "One-call post-drill debrief: structured JSON report (funnel, org-unit risk, link hotspots, daily trend, drop reasons, previous-drill delta) plus auto-masked form submissions.", fReadSafe, runCampaignDebrief,
			idParam("campaign_id"),
			pb("include_submissions", "Include auto-masked form submission rows (default true)."),
			pi("submission_limit", "Max form submission rows to include (default 50, max 100).")),
		epBody[dto.CreateCampaignRequest]("campaigns_create", "POST /api/campaigns", "Create a campaign (draft). Bind a target roster, SMTP account/pool, email template and landing site.", "Campaign fields; see schema.", fBodyReq),
		epBody[dto.UpdateCampaignRequest]("campaigns_update", "PUT /api/campaigns/{campaign_id}", "Update a campaign. Absent fields keep their value; empty string clears; explicit null is rejected. Note: batch_schedule uses FULL REPLACEMENT; on an already-armed scheduled/running campaign, changing batch_schedule or scheduled_at cancels and rebuilds all pending jobs under a new schedule version.", "Fields to change.", 0),
		ep("campaigns_clone", "POST /api/campaigns/{campaign_id}/clone", "Duplicate a campaign as a new draft."),
		epD("campaigns_delete", "DELETE /api/campaigns/{campaign_id}", "Delete a campaign and its dependent data."),
		ep("campaigns_precheck", "GET /api/campaigns/{campaign_id}/precheck", "Run the send precheck: readiness, blockers and warnings (SMTP health, template/site bindings, MX reachability)."),
		ep("campaigns_start", "POST /api/campaigns/{campaign_id}/start", "Start a drill (or arm a draft's saved scheduled_at/batch_schedule into status=scheduled, or resume a scheduled/paused campaign). Runs precheck first. Requires \"Allow MCP to send\" in System Settings → AI & MCP."),
		epBody[dto.CampaignTestSendRequest]("campaigns_test_send", "POST /api/campaigns/{campaign_id}/test-send", "Send a single preview email for this campaign to verify rendering, DKIM, inline QR, and attachments before launching. Requires \"Allow MCP to send\".", "Recipient email and optional display_name.", fBodyReq),
		ep("campaigns_pause", "POST /api/campaigns/{campaign_id}/pause", "Pause a running campaign; unsent targets stay pending for resume."),
		epD("campaigns_complete", "POST /api/campaigns/{campaign_id}/complete", "Mark a campaign completed (stops further sending)."),
		epD("campaigns_cancel", "POST /api/campaigns/{campaign_id}/cancel", "Cancel a campaign (stopped, distinct from completed)."),
		ep("campaigns_resend", "POST /api/campaigns/{campaign_id}/resend/{target_id}", "Resend the email to one target (e.g. after a transient failure). Requires \"Allow MCP to send\"."),
		ep("campaigns_retry_failed", "POST /api/campaigns/{campaign_id}/retry-failed", "Requeue all failed targets of a campaign for another attempt. Requires \"Allow MCP to send\"."),
		epPage("campaigns_targets_list", "GET /api/campaigns/{campaign_id}/targets", "List the campaign's targets with per-target send status.", ps("q", "Search over target name/address."), ps("send_status", "Filter by send status (pending|sent|failed|skipped...).")),
		epBody[dto.AddCampaignTargetsRequest]("campaigns_targets_add", "POST /api/campaigns/{campaign_id}/targets", "Add targets to a campaign using ONE source (priority order: roster_version_id > org_unit_id > person_ids > addresses). Only pass the chosen source field; include_descendants (default false) only applies to org_unit_id.", "Target source (provide one of roster_version_id, org_unit_id, person_ids, or addresses).", fBodyReq),
		epBody[dto.BatchIDsRequest]("campaigns_targets_batch_remove", "POST /api/campaigns/{campaign_id}/targets/batch-remove", "Remove 1 to 1000 targets from a campaign by id.", "Target ids to remove.", fBodyReq|fConfirm),
		epPage("campaigns_links_list", "GET /api/campaigns/{campaign_id}/links", "List distribution links (non-email channel) with per-target status.", ps("q", "Search over targets.")),
		epBody[dto.CampaignLinksRequest]("campaigns_links_generate", "POST /api/campaigns/{campaign_id}/links", "Generate tracked distribution links for selected targets (spread via WeChat/SMS/QR).", "Target ids, or all=true; mark_sent flags targets as externally delivered.", fBodyReq),
		epBody[dto.CampaignRevokeLinksRequest]("campaigns_links_revoke", "POST /api/campaigns/{campaign_id}/links/revoke", "Revoke distribution links for the given targets (links and open pixels stop working immediately).", "Target ids whose links to revoke.", fBodyReq|fConfirm),
		ep("campaigns_jobs", "GET /api/campaigns/{campaign_id}/jobs", "List the campaign's send jobs/schedule batches with their state."),
		epPage("campaigns_stats", "GET /api/campaigns/{campaign_id}/stats", "Per-target outcome statistics, paginated, with stage/UA filters.", ps("stage", "Filter by behavior stage (sent|opened|clicked|interacted|page_linked|downloaded|submitted)."), ps("ua_filter", "UA filter mode."), ps("q", "Search over target name/address.")),
		ep("campaigns_org_unit_stats", "GET /api/campaigns/{campaign_id}/org-unit-stats", "Outcome statistics aggregated by target organization unit."),
		epPage("campaigns_form_submissions", "GET /api/campaigns/{campaign_id}/form-submissions", "Credentials/forms captured by the campaign's scenario pages (auto-masked), with per-page summaries (pages[]) and chronological step history (steps[]).", ps("q", "Search over target email, name, page path/title, or field values."), Param{Name: "mode", Type: "string", Enum: []string{"target", "entry"}, Description: "target (default, merged per target with full steps[]) or entry (one row per submission event, no overwrites)."}, ps("page_path", "Filter to one scenario form page path (e.g. /login or /mfa); narrows field_keys to that page.")),
		epPage("campaigns_logs", "GET /api/campaigns/{campaign_id}/logs", "Send logs (per-message delivery attempts)."),
		ep("campaigns_compare", "GET /api/analytics/campaigns/compare", "Side-by-side comparison of up to 10 campaigns (funnel rates and org-unit breakdown).", rs("ids", "Comma-separated campaign IDs to compare (up to 10).")),
	)

	// 7. Beacon Telemetry (11 tools)
	add("beacon",
		epPage("beacon_listeners_list", "GET /api/beacon/listeners", "List beacon listeners with runtime status and transport codec mode.", ps("q", "Search name/bind/host/port.")),
		ep("beacon_listeners_create", "POST /api/beacon/listeners", "Create a beacon listener.", rs("name", "Listener name."), ps("bind_addr", "Bind IP (default 0.0.0.0)."), ps("callback_host", "Callback host advertised to payloads."), ri("port", "Listen port."), ps("codec_mode", "Optional codec mode: raw | json_b64 | form_b64.")),
		ep("beacon_listeners_update", "PUT /api/beacon/listeners/{listener_id}", "Update a listener.", ps("name", "New name."), ps("bind_addr", "New bind IP."), ps("callback_host", "New callback host."), pi("port", "New port."), ps("codec_mode", "New codec mode: raw | json_b64 | form_b64 (empty = auto).")),
		epD("beacon_listeners_delete", "DELETE /api/beacon/listeners/{listener_id}", "Delete a listener."),
		ep("beacon_listeners_start", "POST /api/beacon/listeners/{listener_id}/start", "Start listening."),
		ep("beacon_listeners_stop", "POST /api/beacon/listeners/{listener_id}/stop", "Stop listening."),
		epPage("beacon_hosts_list", "GET /api/telemetry/hosts", "List aggregated callback hosts (server-side paginated).", ps("campaign_id", "Filter by campaign."), ps("listener_id", "Filter by listener."), ps("q", "Search hostname/username/domain/IP/MAC/OS/machine id."), pe("activity", "Filter by activity state.", "active", "offline", "history"), ps("sort", "Sort order.")),
		ep("beacon_hosts_get", "GET /api/telemetry/hosts/{host_id}", "One host detail: identity links, runs, observations and evidence."),
		epPage("beacon_runs_list", "GET /api/telemetry/runs", "List payload execution runs (server-side paginated).", ps("campaign_id", "Filter by campaign."), ps("listener_id", "Filter by listener."), ps("payload_id", "Filter by payload."), ps("host_id", "Filter by host."), ps("q", "Search over hostname, username, domain, IP, payload id, or target label.")),
		ep("beacon_runs_get", "GET /api/telemetry/runs/{run_id}", "Get one payload execution run detail: run metadata, associated host, and observations/evidence captured in this specific callback."),
		epD("beacon_payload_revoke", "POST /api/beacon/payloads/{payload_id}/revoke", "Revoke one issued payload credential."),
	)

	// 8. Payload Builder (13 tools — unified profile CRUD by kind)
	add("builder",
		epFn("builder_profiles_list", "GET /api/builder/{kind}-profiles", "List payload builder profiles by kind (behavior, transport, or packaging).", fReadSafe|fShortPage,
			func(a Args) (Request, error) {
				base, err := builderProfileBasePath(a.String("kind"))
				if err != nil {
					return Request{}, err
				}
				q := url.Values{}
				if v := a.String("q"); v != "" {
					q.Set("q", v)
				}
				if a.Has("page") {
					q.Set("page", strconv.Itoa(a.Int("page")))
				}
				if a.Has("page_size") {
					q.Set("page_size", strconv.Itoa(a.Int("page_size")))
				}
				return Request{Method: "GET", Path: base, Query: q, ExpectedRoute: "GET " + base}, nil
			}, re("kind", "Profile kind.", "behavior", "transport", "packaging"), ps("q", "Search name/description.")),
		epFn("builder_profiles_get", "GET /api/builder/{kind}-profiles/{profile_id}", "Get one builder profile (optionally at a specific immutable revision).", fReadSafe,
			func(a Args) (Request, error) {
				base, err := builderProfileBasePath(a.String("kind"))
				if err != nil {
					return Request{}, err
				}
				pid := a.String("profile_id")
				if err := validatePathParam("profile_id", pid); err != nil {
					return Request{}, err
				}
				q := url.Values{}
				if a.Has("revision") {
					q.Set("revision", strconv.Itoa(a.Int("revision")))
				}
				return Request{Method: "GET", Path: base + "/" + url.PathEscape(pid), Query: q, ExpectedRoute: "GET " + base + "/{profile_id}"}, nil
			}, re("kind", "Profile kind.", "behavior", "transport", "packaging"), idParam("profile_id"), pi("revision", "Optional immutable revision snapshot.")),
		toolSpec{
			name: "builder_profiles_create", route: "POST /api/builder/{kind}-profiles",
			desc:     "Create an immutable-versioned builder profile (behavior: C++17 custom_source + optional workspace files/compile; transport: HTTP codec/retry; packaging: delivery tree/PE metadata). Read phishguard://guides/builder for schema details.",
			flags:    fBodyReq,
			params:   []Param{re("kind", "Profile kind.", "behavior", "transport", "packaging")},
			bodyType: reflect.TypeFor[dto.SaveProfileRequest](),
			bodyDesc: "Profile name, description, config, and optional note.",
			build: func(a Args) (Request, error) {
				base, err := builderProfileBasePath(a.String("kind"))
				if err != nil {
					return Request{}, err
				}
				return Request{Method: "POST", Path: base, Body: a.Raw("body"), ExpectedRoute: "POST " + base}, nil
			},
		},
		toolSpec{
			name: "builder_profiles_update", route: "PUT /api/builder/{kind}-profiles/{profile_id}",
			desc:     "Update a builder profile (creates a new immutable revision; pass expected_revision for optimistic locking; builtin transport presets are read-only).",
			flags:    fBodyReq,
			params:   []Param{re("kind", "Profile kind.", "behavior", "transport", "packaging"), idParam("profile_id")},
			bodyType: reflect.TypeFor[dto.SaveProfileRequest](),
			bodyDesc: "Updated profile name, description, config, expected_revision, and optional note.",
			build: func(a Args) (Request, error) {
				base, err := builderProfileBasePath(a.String("kind"))
				if err != nil {
					return Request{}, err
				}
				pid := a.String("profile_id")
				if err := validatePathParam("profile_id", pid); err != nil {
					return Request{}, err
				}
				return Request{Method: "PUT", Path: base + "/" + url.PathEscape(pid), Body: a.Raw("body"), ExpectedRoute: "PUT " + base + "/{profile_id}"}, nil
			},
		},
		epFn("builder_profiles_delete", "DELETE /api/builder/{kind}-profiles/{profile_id}", "Delete a builder profile (refused for builtin presets or profiles referenced by a recipe).", fConfirm,
			func(a Args) (Request, error) {
				base, err := builderProfileBasePath(a.String("kind"))
				if err != nil {
					return Request{}, err
				}
				pid := a.String("profile_id")
				if err := validatePathParam("profile_id", pid); err != nil {
					return Request{}, err
				}
				return Request{Method: "DELETE", Path: base + "/" + url.PathEscape(pid), ExpectedRoute: "DELETE " + base + "/{profile_id}"}, nil
			}, re("kind", "Profile kind.", "behavior", "transport", "packaging"), idParam("profile_id")),
		epShort("builder_recipes_list", "GET /api/builder/recipes", "List build recipes.", ps("q", "Search name/description.")),
		ep("builder_recipe_get", "GET /api/builder/recipes/{recipe_id}", "Get one build recipe (optionally ?revision=N).", pi("revision", "Optional immutable revision snapshot.")),
		epBody[dto.SaveRecipeRequest]("builder_recipe_create", "POST /api/builder/recipes", "Create a build recipe with explicit behavior/packaging/transport refs and endpoint binding.", "Recipe configuration.", fBodyReq),
		epBody[dto.SaveRecipeRequest]("builder_recipe_update", "PUT /api/builder/recipes/{recipe_id}", "Update a build recipe (omitted refs preserve existing pins; never silently repins).", "Recipe configuration.", fBodyReq),
		epD("builder_recipe_delete", "DELETE /api/builder/recipes/{recipe_id}", "Delete a build recipe."),
		ep("builder_toolchain", "GET /api/builder/toolchain", "MinGW toolchain status for x64 and x86."),
		epBody[dto.BuilderBuildRequest]("builder_check", "POST /api/builder/check", "Resolve a recipe, validate toolchain/refs and report whether caches are warm (read-only plan preview, no full build).", "Build request.", fReadSafe),
		toolSpec{
			name: "builder_build", route: "POST /api/builder/build",
			desc:     "Build one target deliverable from a recipe and issue a payload credential. Returns build metadata (build_id/payload_id/filename/sha256/manifest/cache tier); download the artifact binary from the web console.",
			flags:    fConfirm | fBodyReq,
			bodyType: reflect.TypeFor[dto.BuilderBuildRequest](),
			bodyDesc: "Build request.",
			build: func(a Args) (Request, error) {
				return Request{Method: "POST", Path: "/api/builder/build", Query: url.Values{"meta": {"1"}}, Body: a.Raw("body"), ExpectedRoute: "POST /api/builder/build"}, nil
			},
		},
	)

	return tools
}
