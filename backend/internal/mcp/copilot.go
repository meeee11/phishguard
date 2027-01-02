package mcp

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"phishguard/internal/api/shared"
	"phishguard/internal/store"
)

// CopilotToolPolicy defines the 3-tier safety classification enforced for the
// built-in console AI Copilot Agent.
type CopilotToolPolicy string

const (
	// CopilotPolicyAuto allows immediate read-only execution without user confirmation.
	CopilotPolicyAuto CopilotToolPolicy = "auto"
	// CopilotPolicyConfirm pauses the agent and requires explicit admin approval via UI.
	CopilotPolicyConfirm CopilotToolPolicy = "confirm"
	// CopilotPolicyBlocked unconditionally refuses execution (sending, destructive, infra/auth/settings).
	CopilotPolicyBlocked CopilotToolPolicy = "blocked"

	copilotTextCap = 16 << 10
)

// CopilotToolSpec describes an MCP tool exposed to the built-in AI Copilot LLM.
type CopilotToolSpec struct {
	Name        string
	Group       string
	Description string
	Parameters  map[string]any
	Policy      CopilotToolPolicy
}

// CopilotResourceLink points the frontend to the resource created or updated by a tool.
type CopilotResourceLink struct {
	Kind  string `json:"kind"`
	ID    string `json:"id,omitempty"`
	Name  string `json:"name,omitempty"`
	Route string `json:"route"`
}

// CopilotExecResult is the outcome of executing an internal MCP tool on behalf of Copilot.
type CopilotExecResult struct {
	Text       string               `json:"text"`
	Structured any                  `json:"structured,omitempty"`
	IsError    bool                 `json:"is_error"`
	Resource   *CopilotResourceLink `json:"resource,omitempty"`
}

// Curated explicit allowlists (fail-closed): only reviewed, high-signal tools are exposed
// to the in-console Copilot Agent. Any newly registered MCP tool defaults to blocked.
var (
	copilotAutoOrder = []string{
		"drill_overview",
		"global_search",
		"campaigns_list",
		"campaigns_get",
		"campaign_summary",
		"campaign_debrief",
		"campaigns_precheck",
		"campaigns_org_unit_stats",
		"campaigns_targets_list",
		"templates_list",
		"templates_get",
		"templates_spam_check",
		"kits_list",
		"scenarios_list",
		"scenarios_get",
		"scenarios_blueprints",
		"scenarios_validate",
		"sites_list",
		"smtp_accounts_list",
		"smtp_pools_list",
		"org_units_list",
		"persons_list",
		"rosters_list",
		"roster_versions_list",
	}

	copilotConfirmOrder = []string{
		"templates_create",
		"templates_update",
		"templates_clone",
		"kits_instantiate",
		"kits_create",
		"campaigns_create",
		"campaigns_update",
		"campaigns_clone",
		"campaigns_targets_add",
		"scenarios_create",
		"scenarios_create_from_blueprint",
		"scenarios_import",
		"sites_create",
		"sites_update",
		"org_units_create",
		"persons_create",
		"audience_prepare_roster",
	}

	copilotAutoSet    = toStringSet(copilotAutoOrder)
	copilotConfirmSet = toStringSet(copilotConfirmOrder)
)

func toStringSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, item := range items {
		out[item] = true
	}
	return out
}

func copilotMCPSettings() Settings {
	return Settings{
		Enabled: true,
		Groups: []string{
			"campaigns", "sites", "smtp", "templates", "scenarios",
			"attachments", "org-units", "persons", "rosters",
			"dashboard", "search", "ops",
		},
		AllowSending: false,
	}
}

func sanitizeCopilotSchema(raw map[string]any) map[string]any {
	out := maps.Clone(raw)
	if props, ok := raw["properties"].(map[string]any); ok {
		cleanProps := maps.Clone(props)
		delete(cleanProps, "command_id")
		out["properties"] = cleanProps
	}
	return out
}

// CopilotTools returns the curated Tier-1 (read-only) and Tier-2 (approval-gated)
// tool definitions suitable for LLM function calling.
func (s *Server) CopilotTools() []CopilotToolSpec {
	specs := make([]CopilotToolSpec, 0, len(copilotAutoOrder)+len(copilotConfirmOrder))
	appendTool := func(name string, policy CopilotToolPolicy) {
		t, ok := s.byName[name]
		if !ok || t.RequiresConfirm {
			return
		}
		if policy == CopilotPolicyAuto && !t.readOnly {
			return
		}
		specs = append(specs, CopilotToolSpec{
			Name:        t.Name,
			Group:       t.Group,
			Description: t.Description,
			Parameters:  sanitizeCopilotSchema(t.inputSchema()),
			Policy:      policy,
		})
	}
	for _, name := range copilotAutoOrder {
		appendTool(name, CopilotPolicyAuto)
	}
	for _, name := range copilotConfirmOrder {
		appendTool(name, CopilotPolicyConfirm)
	}
	return specs
}

// ValidateAndClassifyCopilotTool applies the 3-tier safety policy and validates arguments.
// When validationErr is non-empty, the tool is permitted in principle (auto/confirm) but
// the supplied JSON arguments are malformed or missing required fields so the LLM can fix them.
func (s *Server) ValidateAndClassifyCopilotTool(
	ctx context.Context,
	toolName string,
	rawArgs json.RawMessage,
) (policy CopilotToolPolicy, blockReason string, parsedArgs map[string]any, validationErr string) {
	tool, ok := s.byName[toolName]
	if !ok {
		return CopilotPolicyBlocked, "Unknown tool: " + toolName, nil, ""
	}
	if tool.RequiresConfirm {
		return CopilotPolicyBlocked,
			"Destructive or irreversible actions (delete, cancel, complete, archive, revoke) are blocked in AI Copilot. Please perform them manually in the web console.",
			nil, ""
	}

	isAuto := copilotAutoSet[toolName] && tool.readOnly
	isConfirm := copilotConfirmSet[toolName]
	if !isAuto && !isConfirm {
		return CopilotPolicyBlocked, blockedToolReason(tool), nil, ""
	}

	args, errResp := parseArgs(tool, rawArgs)
	if errResp != nil {
		msg := "invalid arguments"
		if errResp.Error != nil && errResp.Error.Message != "" {
			msg = errResp.Error.Message
		}
		if isAuto {
			return CopilotPolicyAuto, "", nil, msg
		}
		return CopilotPolicyConfirm, "", nil, msg
	}

	if isAuto {
		return CopilotPolicyAuto, "", map[string]any(args), ""
	}

	// Dynamic Tier-3 guardrails on Tier-2 tools: never allow live sending, schedule arming,
	// or modifying non-draft campaign sending/targets via Copilot.
	if blocked, reason := s.checkDynamicCopilotBlock(ctx, tool.Name, args); blocked {
		return CopilotPolicyBlocked, reason, nil, ""
	}
	return CopilotPolicyConfirm, "", map[string]any(args), ""
}

func blockedToolReason(tool Tool) string {
	switch tool.Name {
	case "campaigns_start", "campaigns_test_send", "campaigns_resend", "campaigns_retry_failed", "campaigns_pause":
		return "Starting, pausing, or sending emails for a campaign is blocked in AI Copilot for safety. Create or inspect drafts here, then launch manually from the Campaigns console."
	case "sites_start", "sites_stop", "sites_tunnel_start", "sites_tunnel_stop", "sites_certificate_set":
		return "Starting/stopping landing sites, tunnels, or certificates is blocked in AI Copilot. Please operate directly from the Landing Sites console."
	case "smtp_accounts_create", "smtp_accounts_update", "smtp_accounts_test", "smtp_pools_test":
		return "Managing SMTP credentials or sending SMTP test emails is blocked in AI Copilot. Please configure and test senders in the SMTP console."
	}
	switch tool.Group {
	case "settings", "llm", "beacon", "exetools", "audit", "notifications":
		return "System settings, credentials, beacons, payload builds, and governance operations are blocked in AI Copilot."
	default:
		return "Tool " + tool.Name + " is not enabled for AI Copilot execution. Please perform this action in the web console."
	}
}

func (s *Server) checkDynamicCopilotBlock(ctx context.Context, toolName string, args Args) (bool, string) {
	if toolName == "campaigns_create" || toolName == "campaigns_update" {
		if body, ok := args.Raw("body").(map[string]any); ok && body != nil {
			if rawSt, ok := bodyFieldFold(body, "status"); ok {
				st, _ := rawSt.(string)
				st = strings.ToLower(strings.TrimSpace(st))
				if st != "" && st != "draft" {
					return true, "AI Copilot can only create or edit draft campaigns (status must be draft). Launch or arm schedules manually in the Campaigns console."
				}
			}
		}
	}
	if s.requiresSendingForCall(ctx, toolName, args) {
		return true, "Sending emails, arming active schedules, or modifying targets on a non-draft campaign is blocked in AI Copilot. Operate on drafts only, then start sending manually in the Campaigns console."
	}
	return false, ""
}

// ExecuteCopilotTool runs a validated Tier-1 or explicitly approved Tier-2 MCP tool
// in-process as the authenticated console admin with full audit provenance and
// sending unconditionally disabled.
func (s *Server) ExecuteCopilotTool(
	ctx context.Context,
	outer *http.Request,
	actor store.User,
	toolName string,
	rawArgs json.RawMessage,
	expectedPolicy CopilotToolPolicy,
) CopilotExecResult {
	policy, blockReason, parsed, validationErr := s.ValidateAndClassifyCopilotTool(ctx, toolName, rawArgs)
	if validationErr != "" {
		return CopilotExecResult{Text: "Argument validation error: " + validationErr, IsError: true}
	}
	if policy == CopilotPolicyBlocked {
		return CopilotExecResult{Text: "Blocked by Copilot policy: " + blockReason, IsError: true}
	}
	if expectedPolicy != "" && policy != expectedPolicy {
		return CopilotExecResult{Text: "Refused: tool policy mismatch for " + toolName, IsError: true}
	}

	tool := s.byName[toolName]
	args := Args(parsed)

	acqTimer := time.NewTimer(callSemAcquireTimeout)
	select {
	case s.callSem <- struct{}{}:
		acqTimer.Stop()
		defer func() { <-s.callSem }()
	case <-acqTimer.C:
		return CopilotExecResult{Text: "Server busy: too many concurrent tool calls; retry shortly.", IsError: true}
	case <-ctx.Done():
		acqTimer.Stop()
		return CopilotExecResult{Text: "Request cancelled while waiting for execution slot.", IsError: true}
	}

	if isSlowMCPTool(tool.Name) && s.slowCallSem != nil {
		slowTimer := time.NewTimer(callSemAcquireTimeout)
		select {
		case s.slowCallSem <- struct{}{}:
			slowTimer.Stop()
			defer func() { <-s.slowCallSem }()
		case <-slowTimer.C:
			return CopilotExecResult{Text: "Server busy: too many concurrent slow tool calls; retry shortly.", IsError: true}
		case <-ctx.Done():
			slowTimer.Stop()
			return CopilotExecResult{Text: "Request cancelled while waiting for slow execution slot.", IsError: true}
		}
	}

	execCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	execCtx = withMCPSettings(execCtx, copilotMCPSettings())
	execCtx = withMCPTokenID(execCtx, "copilot:"+actor.ID)
	execCtx = shared.WithInternalActor(execCtx, actor)
	execCtx = shared.WithMCPPolicy(execCtx, shared.MCPPolicy{AllowSending: false})

	provenance := "copilot:" + actor.Username
	var res callToolResult
	if tool.Run != nil {
		res = s.executeComposite(execCtx, outer, tool, args, provenance)
	} else {
		internal, err := tool.Build(args)
		if err != nil {
			return CopilotExecResult{Text: "Bad arguments: " + err.Error(), IsError: true}
		}
		res = s.execute(execCtx, outer, internal, provenance)
	}
	res = maskSensitiveToolResult(tool.Name, res)

	text := ""
	if len(res.Content) > 0 {
		text = res.Content[0].Text
	}
	if len(text) > copilotTextCap {
		text = text[:copilotTextCap] + "\n... [output truncated at 16 KiB; narrow filters or inspect details in the web console]"
	}

	var resource *CopilotResourceLink
	if !res.IsError {
		resource = InferCopilotResourceLink(tool.Name, parsed, res.StructuredContent)
	}
	return CopilotExecResult{
		Text:       text,
		Structured: res.StructuredContent,
		IsError:    res.IsError,
		Resource:   resource,
	}
}

// CopilotRouteHint returns the console section route associated with a tool before execution
// (used for pending approval cards and blocked-action notices).
func CopilotRouteHint(toolName string, args map[string]any) string {
	switch {
	case strings.HasPrefix(toolName, "campaigns_"):
		if id := stringField(args, "campaign_id"); id != "" {
			return "/campaigns/" + id
		}
		return "/campaigns"
	case strings.HasPrefix(toolName, "templates_"):
		return "/templates"
	case strings.HasPrefix(toolName, "kits_"):
		return "/kits"
	case strings.HasPrefix(toolName, "scenarios_") || strings.HasPrefix(toolName, "scenario_"):
		if id := stringField(args, "scenario_id"); id != "" {
			return "/scenarios/" + id
		}
		return "/scenarios"
	case strings.HasPrefix(toolName, "sites_"):
		if id := stringField(args, "site_id"); id != "" {
			return "/sites/" + id
		}
		return "/sites"
	case strings.HasPrefix(toolName, "smtp_"):
		return "/smtp"
	case strings.HasPrefix(toolName, "org_unit"):
		return "/targets?tab=org"
	case strings.HasPrefix(toolName, "persons_"):
		return "/targets?tab=people"
	case strings.HasPrefix(toolName, "roster") || toolName == "audience_prepare_roster":
		return "/targets?tab=rosters"
	case strings.HasPrefix(toolName, "settings_") || strings.HasPrefix(toolName, "llm_"):
		return "/settings"
	default:
		return "/dashboard"
	}
}

// InferCopilotResourceLink derives a clickable frontend route from a tool's structured response.
func InferCopilotResourceLink(toolName string, args map[string]any, structured any) *CopilotResourceLink {
	m, _ := structured.(map[string]any)
	id := stringField(m, "id")
	name := stringField(m, "name")

	switch toolName {
	case "templates_create", "templates_update", "templates_clone":
		if id == "" {
			id = stringField(args, "template_id")
		}
		return &CopilotResourceLink{Kind: "template", ID: id, Name: name, Route: "/templates"}
	case "kits_create":
		return &CopilotResourceLink{Kind: "kit", ID: id, Name: name, Route: "/kits"}
	case "kits_instantiate":
		if sc, ok := m["scenario"].(map[string]any); ok {
			if scID := stringField(sc, "id"); scID != "" {
				return &CopilotResourceLink{Kind: "scenario", ID: scID, Name: stringField(sc, "name"), Route: "/scenarios/" + scID}
			}
		}
		if tpl, ok := m["email_template"].(map[string]any); ok {
			if tplID := stringField(tpl, "id"); tplID != "" {
				return &CopilotResourceLink{Kind: "template", ID: tplID, Name: stringField(tpl, "name"), Route: "/templates"}
			}
		}
		return &CopilotResourceLink{Kind: "kit", Route: "/kits"}
	case "campaigns_create", "campaigns_update", "campaigns_clone":
		if id == "" {
			id = stringField(args, "campaign_id")
		}
		route := "/campaigns"
		if id != "" {
			route = "/campaigns/" + id
		}
		return &CopilotResourceLink{Kind: "campaign", ID: id, Name: name, Route: route}
	case "campaigns_targets_add":
		cid := stringField(args, "campaign_id")
		route := "/campaigns"
		if cid != "" {
			route = "/campaigns/" + cid
		}
		return &CopilotResourceLink{Kind: "campaign", ID: cid, Route: route}
	case "scenarios_create", "scenarios_create_from_blueprint", "scenarios_import":
		route := "/scenarios"
		if id != "" {
			route = "/scenarios/" + id
		}
		return &CopilotResourceLink{Kind: "scenario", ID: id, Name: name, Route: route}
	case "sites_create", "sites_update":
		if id == "" {
			id = stringField(args, "site_id")
		}
		route := "/sites"
		if id != "" {
			route = "/sites/" + id
		}
		return &CopilotResourceLink{Kind: "site", ID: id, Name: name, Route: route}
	case "org_units_create":
		route := "/targets?tab=org"
		if id != "" {
			route = "/org/" + id
		}
		return &CopilotResourceLink{Kind: "org_unit", ID: id, Name: name, Route: route}
	case "persons_create":
		if name == "" {
			name = stringField(m, "display_name")
		}
		return &CopilotResourceLink{Kind: "person", ID: id, Name: name, Route: "/targets?tab=people"}
	case "audience_prepare_roster":
		rid := stringField(m, "roster_id")
		route := "/targets?tab=rosters"
		if rid != "" {
			route = "/rosters/" + rid
		}
		return &CopilotResourceLink{Kind: "roster", ID: rid, Name: stringField(args, "roster_name"), Route: route}
	default:
		if slices.Contains(copilotConfirmOrder, toolName) {
			return &CopilotResourceLink{Kind: toolName, ID: id, Name: name, Route: CopilotRouteHint(toolName, args)}
		}
		return nil
	}
}

func stringField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return strings.TrimSpace(v)
}
