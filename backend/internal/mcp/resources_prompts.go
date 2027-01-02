package mcp

import (
	"fmt"
	"strings"
)

type resourceInfo struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MimeType    string `json:"mimeType"`
}

type resourceContent struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType"`
	Text     string `json:"text"`
}

type promptArg struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required,omitempty"`
}

type promptInfo struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Arguments   []promptArg `json:"arguments,omitempty"`
}

type promptMessage struct {
	Role    string      `json:"role"`
	Content textContent `json:"content"`
}

type builtinResource struct {
	info resourceInfo
	text string
}

var builtinResources = []builtinResource{
	{
		info: resourceInfo{
			URI:         "phishguard://guides/drill-sop",
			Name:        "Drill Preparation & Safety SOP",
			Description: "Authoritative step-by-step SOP, safety gates, public_url rules, and common pitfalls for preparing and analyzing drills.",
			MimeType:    "text/markdown",
		},
		text: `# PHISHGUARD Drill SOP (MCP Quick Reference)

## 1. Safety & Governance Gates
- Only authorized internal security-awareness drills are permitted.
- Destructive tools require confirm=true; check *_deletion_impact first when available.
- Sending switch (allow_sending, default false): when off, campaigns_start, campaigns_test_send, campaigns_resend, campaigns_retry_failed, real-send smtp_accounts_test/smtp_pools_test, and schedule edits on already-armed (scheduled/running) campaigns are blocked. Creating or editing draft schedules and validate_only=true SMTP probes are allowed.
- Mask sensitive captured fields (passwords/OTPs/tokens) when summarizing campaigns_form_submissions unless explicitly asked otherwise.

## 2. Standard Workflow (Minimal Tool Calls)
1. **Inventory**: Call drill_overview first (1 call replaces readiness + ops + mcp settings + asset listing). Reuse existing healthy SMTP/sites/templates/scenarios whenever possible.
2. **Audience**: Prefer audience_prepare_roster (1 call atomically upserts people with auto-created org_path placements, creates/appends the roster version, and publishes it). Passing the returned roster_version_id to campaigns_create automatically enrolls all members.
3. **Scenario & Template (Fast Paths First)**:
   - Prefer kits_list -> kits_instantiate for ready-made bundles, scenarios_create_from_blueprint for templates, or scenarios_ai_generate for one-shot AI scenario generation.
   - After manual edits, always run scenarios_validate and optionally dry-run with scenarios_sandbox_render before serving.
4. **Landing Site**:
   - Port mode: default bind_addr="0.0.0.0" (use 127.0.0.1 only for local-only tests). Always set a reachable public_url.
   - Check local port availability with check_port, start with sites_start, dry-run routing/policy with sites_simulate, and verify reachability with sites_probe_url + sites_preview_link.
5. **Campaign Assembly**:
   - Create draft with campaigns_create -> run campaigns_precheck (fix all blocking=true issues).
   - Default stop point: deliver a precheck-passing ready draft. Only call campaigns_test_send or campaigns_start if explicitly instructed and allow_sending=true.
6. **Monitoring & Debrief**:
   - Use campaign_summary for live progress (config + precheck + funnel + jobs in 1 call) and campaign_debrief for post-drill debriefs (1 call for structured JSON report + auto-masked form submissions). Drill further with campaigns_war_room, campaigns_report_json, campaigns_logs, and drop_events_list as needed.

## 3. Universal API Contracts
- Pagination: page is 1-based; page_size max is 100. Loop pages while page * page_size < total.
- Partial PUT (*_update): omit unchanged fields; pass "" to clear; never pass explicit null.
- Idempotency: pass a fresh unique command_id on mutating calls; reuse the same command_id only when retrying identical arguments.
- Optimistic locking: pass the resource's updated_at (UTC ms integer) as expected_revision when updating shared records.
- Errors: RFC 9457 problem JSON — branch on key and fields rather than prose.
`,
	},
	{
		info: resourceInfo{
			URI:         "phishguard://guides/template-variables",
			Name:        "Email Template Variables & Rules",
			Description: "Authoritative whitelist of Go template placeholders, QR code rules, and anti-patterns enforced by backend validation.",
			MimeType:    "text/markdown",
		},
		text: `# PHISHGUARD Email Template Contract

## Whitelisted Placeholders (Case-Sensitive)
- {{.DisplayName}} — recipient display name (falls back to mailbox local part)
- {{.Email}} — recipient email address
- {{.OrgName}} — campaign organization name
- {{.CampaignName}} — campaign name
- {{.ClickURL}} — primary tracked click URL (auto-adapts to site custom click prefix; preferred)
- {{.ClickURL:<Format>}} — a named entry-link format configured on the site (e.g. {{.ClickURL:path}}); the site's "default" format is used by {{.ClickURL}}. After the email first hop, in-site sessions strictly follow the site's entry_link.session_mode ("cookie": HttpOnly sid cookie only; "url": URL parameter/path token only)
- {{.ClickURL_<Label>}} / {{.ClickURL_<Label>:<Format>}} — labeled tracked click URL (must declare <Label> in comma-separated link_labels; optionally combined with a named site entry-link format)
- {{.TrackingBaseURL}} / {{.ClickToken}} / {{.ClickToken_<Label>}} — low-level components; manual natural links such as {{.TrackingBaseURL}}/sso/login?state={{.ClickToken}} or {{.TrackingBaseURL}}/sso/{{.ClickToken}} also work when the site enables entry links
- {{.QRCode}} — inline <img src="cid:..." /> tracked QR tag (HTML body only; scans record qr_scanned)
- {{.QRCodeURL}} — raw cid:... URL for custom <img> styling
- {{.QRCode_<Label>}} / {{.QRCodeURL_<Label>}} — labeled tracked QR codes (declare <Label> in link_labels)
- {{.AttachmentName}} — per-target generated payload filename when the campaign binds a Build Recipe (e.g. VPN-Security-Update.zip)
- {{.AttachmentPassword}} — per-target random AES-256 ZIP password when the campaign binds an encrypted archive Build Recipe
- {{.OpenToken}} — open-tracking token (rarely needed manually)

## Hard Rules
1. NEVER hand-write {{.TrackingPixel}} — the mailer auto-injects the 1x1 open pixel when track_pixel=1.
2. NEVER hardcode IP/host URLs in email bodies — always use {{.ClickURL}}, a named {{.ClickURL:<Format>}}, or a relative path built from {{.TrackingBaseURL}} and {{.ClickToken}}.
3. NEVER invent undefined placeholders (e.g. {{.Name}}, {{display_name}}, {{.URL}}) — backend rejects with 422.
4. Valid template status enum: active | draft | archived (never inactive).
5. When using {{.QRCode}}, ensure the bound site's public_url is reachable by mobile devices (not 127.0.0.1) and len(public_url) + 24 <= 213 bytes.
6. Run templates_spam_check before finalizing to catch spam triggers and missing text_body.
`,
	},
	{
		info: resourceInfo{
			URI:         "phishguard://guides/scenario-schema",
			Name:        "Scenario Authoring Schema & Enums",
			Description: "Authoritative enums, HTML capture rules, priority ordering, and JSON condition/action formats for scenarios.",
			MimeType:    "text/markdown",
		},
		text: `# PHISHGUARD Scenario Authoring Reference

## Enums
- access_policy: visited_or_current (recommended default) | current_only | open
- status: active | draft | archived
- page_type: form | static | redirect | delay | external | proxy
- track_behaviors (JSON array or string): subset of focus, blur, input, heartbeat, page_leave, link_click, download, button_click
- trigger_type: form_submit | button_click | auto_timer | page_load
- action_type: navigate | redirect | landing | feedback | webhook | end_flow | pipeline

## Critical Rules
1. **Priority order**: HIGHER integer runs FIRST (e.g. conditional retry rule priority=20, unconditional fallback priority=10).
2. **Form capture**: Every input to capture MUST have a name attribute. Use distinct field names across multi-page forms (e.g. username/password on /login, otp_code on /mfa) so per-target tables show all steps cleanly.
3. **No custom submit JS**: Do NOT write fetch/XHR submit handlers or hardcode /flow/{token}/submit. Standard <form method="post"> is intercepted automatically by the runtime script.
4. **Runtime HTML attributes**:
   - Inline retry error slot: <div data-flow-error role="alert" style="display:none"></div> (required for allow_retry / inline feedback)
   - Delay countdown holder: <span data-flow-countdown>5</span> (auto-updated on delay / auto_timer pages)
   - Button triggers: data-flow-action="<action>" or data-flow-navigate="/target-path" paired with button_click transitions (never wrap static action buttons inside <form>)
   - Multi-form selector: data-flow-form="<form_id>"
   - Fine-grained tracking: data-track-label="...", data-track-goal="1", data-no-track
5. **Page template variables & shared layout**:
   - Allowed page variables: {{.target.DisplayName}}, {{.target.Email}}, {{.target.OrgPath}}, {{.target.Tags}}, {{.campaign.OrgName}}, {{.campaign.Name}}, {{.page.Title}}, {{.page.Path}}, {{.flow.<field>}}, {{.flow.page_submit_count}}, {{.flow.total_submit_count}}, {{.var.<key>}}
   - Shared layout_html must use {{.content}} and {{.page.Title}} (never {{CONTENT}}); theme_css is auto-injected into <head> (never write {{.theme_css}}).
6. **JSON fields**: config_json, track_behaviors, trigger_config, conditions_json, and action_config accept either native JSON objects/arrays OR serialized JSON strings.
7. **Common action_config shapes**:
   - navigate / landing / end_flow: {"path": "/next-page"}
   - redirect: {"url": "https://example.com"}
   - feedback: {"message": "Invalid credentials, please try again", "feedback_mode": "inline"}
   - pipeline: {"steps": [{"type": "feedback", "message": "Verifying...", "feedback_mode": "inline"}, {"type": "navigate", "path": "/mfa"}]}
8. **Common conditions_json shapes**:
   - {"logic": "and", "rules": [{"field": "$flow.page_submit_count", "op": "eq", "value": "1"}]}
   - {"field": "otp_code", "op": "regex", "value": "^[0-9]{6}$"}
9. **Always validate**: Set entry_page_id via scenarios_update, run scenarios_validate (zero errors), and dry-run with scenarios_sandbox_render.
`,
	},
	{
		info: resourceInfo{
			URI:         "phishguard://guides/builder-v4",
			Name:        "Payload Builder v4 Contract & Workflow",
			Description: "Authoritative v4 resource model (C++17 behavior source), immutable revisions, protocol status codes, cache tiers, telemetry queries and safe workflow.",
			MimeType:    "text/markdown",
		},
		text: `# PHISHGUARD Payload Builder v4 (MCP Quick Reference)

## 1. Resource Model (4 immutable-versioned kinds)
- **behavior**: {schema_version: 4, custom_source: "<C++17 source>", files?: [...], compile?: {...}}; compiled with MinGW-w64 and must implement int main(). Built-in read-only headers (inspect full source via builder_headers_list): agent_runtime.h (auto-included: config(), Sink/Record/Field, records_json(), send_events_frame(), send_pending_artifacts()), agent_win.h, agent_crypto.h, agent_json.h, and opt-in agent_pdf.h (agentpdf::open_workspace / open_relative). Workspace files under resources/ are embedded as PE RT_RCDATA and accessible via auto-generated agent_workspace.h (agentws::read / drop_temp / exists); user-defined shared headers can be managed via builder_header_create / update / delete.
- **transport**: method POST|PUT, path, headers, user_agent, codec raw|json_b64|form_b64, response retry policy. Builtin presets are read-only: builtin-https-raw@v1, builtin-https-json@v1, builtin-https-form@v1.
- **packaging**: metadata (icon/resources/signature attachments, strip_manifest, version_info) + delivery tree (executable/document/text/shortcut, none|zip, none|aes256, fixed|per_target password).
- **recipe**: ONLY place with arch (x64|x86); explicit refs {behavior, packaging, transport?} with pin=latest (default streamlined flow) or pinned (revision>=1 required); endpoint listener/callback binding; output_name. Omitted transport defaults to builtin-https-raw@v1.

## 2. Workflow
1. Call builder_catalog, builder_defaults, builder_headers_list, and builder_schema_get(kind) before authoring configs or C++ behavior code.
2. Reuse existing profiles/recipes via list tools; create only when needed. Use builder_generate_source for behavior C++ candidates and builder_ai_draft for transport/packaging/recipe; review the result, then create explicitly — AI generation never saves.
3. Every save creates an immutable revision (rN). Updates take expected_revision (integer) and return 409 on conflict. Never silently repin recipe refs on update; when upgrading a pinned ref, compute diff first via builder_revision_diff, then PUT with the explicit new ref.
4. Inspect history with builder_revisions_list / builder_revision_get / builder_revision_diff; restore by appending via builder_revision_restore (never rewrites old revisions).
5. Validate build plan with builder_check (read-only: cache tier + historical p50 timings, no build). builder_build requires confirm=true, returns metadata (build_id/payload_id/sha256/hit_tier); download binary from console. Inspect or rotate ECDH keys via builder_keyring_list / builder_keyring_rotate (confirm=true) / builder_keyring_delete (confirm=true).
6. Telemetry: use beacon_hosts_list / beacon_runs_list (supports listener_id & q) / beacon_runs_get(run_id) / beacon_observations_list (supports run_id) / beacon_evidence_list (supports run_id) (server-side pagination, loop while page*page_size<total), beacon_evidence_quota, beacon_evidence_pin, beacon_host_merge (source_host_id into path target). Revoking a payload is irreversible (beacon_payload_revoke).

## 3. Protocol & Status Semantics (server-enforced)
- Envelope magic 0x04: ECDH P-256 + HKDF-SHA256(info="pg-env-v4"||header) + AES-256-GCM with full header AAD.
- Codecs: raw (<=12 MiB), json_b64/form_b64 (<=16 MiB); listener codec_mode locks codec. Request must match snapshot codec/method/path.
- 204 committed or duplicate-in-window; 410 revoked/expired; 429/503 retry with backoff; 400/403/413 drop.
- 64-frame sliding sequence window is committed atomically with telemetry rows.

## 4. Errors & Safety
- Errors are RFC 9457 problem JSON; branch on status/key, not prose. Deletion tools need confirm=true.
- Only authorized security-awareness drills. Never guess IDs; always take IDs from list/get output.
`,
	},
}

var builtinPrompts = []promptInfo{
	{
		Name:        "prepare_phishing_drill",
		Description: "Guided end-to-end phishing drill preparation workflow (inventory -> scenario/template -> site -> precheck-ready draft).",
		Arguments: []promptArg{
			{Name: "theme", Description: "Drill theme or pretext (e.g. 'IT SSO password expiry', 'HR annual benefits review')", Required: true},
			{Name: "audience", Description: "Target department, roster name, or list of email addresses", Required: false},
			{Name: "channel", Description: "Delivery channel: link | qr | multi_link | attachment (default link)", Required: false},
		},
	},
	{
		Name:        "analyze_campaign_results",
		Description: "Executive & tactical post-drill analysis covering funnel, department risk, form captures (masked), and drop reasons.",
		Arguments: []promptArg{
			{Name: "campaign_id", Description: "Target campaign ID to analyze", Required: true},
		},
	},
	{
		Name:        "troubleshoot_delivery",
		Description: "Diagnose why drill emails failed, bounced, or were dropped/filtered.",
		Arguments: []promptArg{
			{Name: "campaign_id", Description: "Optional campaign ID to inspect", Required: false},
		},
	},
}

func listResources() []resourceInfo {
	out := make([]resourceInfo, len(builtinResources))
	for i, r := range builtinResources {
		out[i] = r.info
	}
	return out
}

func readResource(uri string) (resourceContent, bool) {
	for _, r := range builtinResources {
		if r.info.URI == uri {
			return resourceContent{URI: r.info.URI, MimeType: r.info.MimeType, Text: r.text}, true
		}
	}
	return resourceContent{}, false
}

func listPrompts() []promptInfo {
	out := make([]promptInfo, len(builtinPrompts))
	copy(out, builtinPrompts)
	return out
}

func getPrompt(name string, args map[string]string) (string, []promptMessage, bool) {
	switch name {
	case "prepare_phishing_drill":
		theme := strings.TrimSpace(args["theme"])
		if theme == "" {
			theme = "internal IT security verification"
		}
		audience := strings.TrimSpace(args["audience"])
		if audience == "" {
			audience = "(inspect existing rosters/org units and ask the operator if unclear)"
		}
		channel := strings.TrimSpace(args["channel"])
		if channel == "" {
			channel = "link"
		}
		text := fmt.Sprintf(`Prepare an authorized PHISHGUARD security-awareness phishing drill with minimal unnecessary calls:
- Theme: %s
- Audience: %s
- Channel: %s

Execution steps:
1. Call drill_overview first to inspect readiness, allow_sending status, and existing reusable SMTP/sites/templates/scenarios/rosters.
2. Prepare new targets in one step via audience_prepare_roster (or reuse an existing published roster_version_id from drill_overview).
3. Check phishguard://guides/template-variables and phishguard://guides/scenario-schema if creating custom content.
4. Prefer kits_list -> kits_instantiate, scenarios_create_from_blueprint, or scenarios_ai_generate over building pages one by one.
5. Validate the scenario with scenarios_validate and dry-run key steps with scenarios_sandbox_render; verify email deliverability with templates_spam_check.
6. Bind/start the landing site (check_port if creating a new port-mode site; ensure public_url is reachable), then verify with sites_simulate and sites_probe_url.
7. Create the campaign draft via campaigns_create, run campaigns_precheck, and fix any blocking issues.
8. Stop at a precheck-passing ready draft and present a concise summary of all asset IDs, URLs, and precheck findings before sending anything.`, theme, audience, channel)
		return "Prepare a precheck-ready phishing drill draft", []promptMessage{{Role: "user", Content: textContent{Type: "text", Text: text}}}, true

	case "analyze_campaign_results":
		cid := strings.TrimSpace(args["campaign_id"])
		text := fmt.Sprintf(`Analyze PHISHGUARD campaign %q and produce a structured security-awareness debrief:
1. Call campaign_debrief(campaign_id=%q) for the structured JSON report (funnel, org-unit risk, link hotspots, daily trend, drop reasons, previous-drill comparison) plus auto-masked form submissions.
2. Call campaign_summary(campaign_id=%q) and campaigns_war_room(campaign_id=%q) if live send jobs, waves, or geo/device breakdowns are needed.
3. Check drop_events_list(campaign_id=%q) to inspect individual scanner-filtered or blocked events if drop counts are elevated.
4. Deliver: (a) executive funnel KPIs, (b) highest-risk departments & recurring patterns, (c) delivery/filtering anomalies, and (d) concrete remediation recommendations. Keep captured credentials masked unless explicitly asked otherwise.`, cid, cid, cid, cid, cid)
		return "Analyze phishing drill outcomes and risk hotspots", []promptMessage{{Role: "user", Content: textContent{Type: "text", Text: text}}}, true

	case "troubleshoot_delivery":
		cid := strings.TrimSpace(args["campaign_id"])
		scope := "the platform's SMTP and delivery pipeline"
		if cid != "" {
			scope = fmt.Sprintf("campaign %q", cid)
		}
		text := fmt.Sprintf(`Diagnose email delivery and tracking issues for %s:
1. Check campaigns_precheck and campaigns_logs (if campaign_id is provided) to identify exact SMTP errors or skipped targets.
2. Check smtp_accounts_list, run smtp_accounts_test with validate_only=true, and run smtp_accounts_dns_check for MX/SPF/DMARC/DKIM issues.
3. Check settings_bounces_list and drop_events_list for hard-bounce suppressions, blocked emails, or scanner filters.
4. Check settings_connectivity_get if private/loopback targets are failing.
5. Summarize root causes with exact RFC 9457 error keys and concrete fixes.`, scope)
		return "Troubleshoot phishing drill delivery and tracking issues", []promptMessage{{Role: "user", Content: textContent{Type: "text", Text: text}}}, true
	}
	return "", nil, false
}
