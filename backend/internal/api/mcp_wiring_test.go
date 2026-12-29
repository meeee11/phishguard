package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"phishguard/internal/mcp"
	"phishguard/internal/payload/model"
	"phishguard/internal/store"
)

func probeArgs(t mcp.Tool) map[string]any {
	args := map[string]any{}
	for _, p := range t.Params {
		if !p.Required {
			continue
		}
		switch p.Type {
		case "string":
			args[p.Name] = "probe"
		case "integer", "number":
			args[p.Name] = 1
		case "boolean":
			args[p.Name] = true
		case "object":
			args[p.Name] = map[string]any{}
		case "array":
			args[p.Name] = []any{}
		}
	}
	if t.RequiresConfirm {
		args["confirm"] = true
	}
	return args
}

func TestMCPToolRegistryMatchesRoutes(t *testing.T) {
	st, db := newTestStore(t)
	defer db.Close()
	srv := NewServerWithStore("/manage-test", st, make([]byte, 32), t.TempDir())
	defer srv.Close()
	cookie := loginAsAdmin(t, srv, st)

	catchAlls := map[string]bool{srv.adminPath + "/api/": true, srv.adminPath + "/": true}
	tools := srv.mcpServer.Tools()
	if len(tools) == 0 {
		t.Fatal("tool registry is empty")
	}
	groups := map[string]bool{}
	seen := map[string]bool{}
	for _, tool := range tools {
		if seen[tool.Name] {
			t.Errorf("duplicate tool %q", tool.Name)
		}
		seen[tool.Name] = true
		groups[tool.Group] = true
		if tool.Name == "" || tool.Description == "" || (tool.Build == nil && tool.Run == nil) {
			t.Fatalf("tool %q: incomplete declaration", tool.Name)
		}
		if tool.Run != nil {
			continue
		}
		req, err := tool.Build(probeArgs(tool))
		if err != nil {
			t.Fatalf("tool %q: build: %v", tool.Name, err)
		}
		if strings.Contains(req.Path, "//") || strings.HasSuffix(req.Path, "/") {
			t.Errorf("tool %q: bad path %s %s", tool.Name, req.Method, req.Path)
			continue
		}
		probe, _ := http.NewRequest(req.Method, "http://probe.invalid"+srv.adminPath+req.Path, nil)
		pattern := srv.routePattern(probe)
		if pattern == "" || catchAlls[pattern] {
			t.Errorf("tool %q: %s %s matches no route (pattern %q)", tool.Name, req.Method, req.Path, pattern)
			continue
		}
		// Method-less routes in ServeMux (e.g. "/manage-test/api/settings/blocked-emails") match any
		// HTTP method at routing time; dispatch a real probe to ensure the handler does not return 405!
		if !strings.Contains(pattern, " ") {
			var bodyReader *strings.Reader
			if req.Method == http.MethodGet || req.Method == http.MethodHead {
				bodyReader = strings.NewReader("")
			} else {
				// Invalid JSON triggers 400 after method check without side effects or network calls.
				bodyReader = strings.NewReader("{")
			}
			liveReq := httptest.NewRequest(req.Method, srv.adminPath+req.Path, bodyReader)
			liveReq.AddCookie(cookie)
			if req.Method != http.MethodGet && req.Method != http.MethodHead {
				liveReq.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, liveReq)
			if rec.Code == http.StatusMethodNotAllowed {
				t.Errorf("tool %q: %s %s returned 405 Method Not Allowed from live handler!", tool.Name, req.Method, req.Path)
			}
		}
	}
	known := mcp.KnownGroups()
	if len(known) != 19 {
		t.Fatalf("KnownGroups = %d, want 19", len(known))
	}
	for _, g := range known {
		if !groups[g] {
			t.Errorf("group %q has no tools", g)
		}
	}
	t.Logf("verified %d MCP tools across %d groups", len(tools), len(known))
}

type mcpTestEnv struct {
	srv    *Server
	st     store.Store
	cookie *http.Cookie
	token  string
}

func allGroupsJSON() string {
	parts := make([]string, 0, len(mcp.KnownGroups()))
	for _, g := range mcp.KnownGroups() {
		parts = append(parts, fmt.Sprintf("%q", g))
	}
	return strings.Join(parts, ",")
}

func newMCPEnv(t *testing.T) *mcpTestEnv {
	t.Helper()
	st, db := newTestStore(t)
	t.Cleanup(func() { db.Close() })
	srv := NewServerWithStore("/manage-test", st, make([]byte, 32), t.TempDir())
	t.Cleanup(func() { srv.Close() })
	e := &mcpTestEnv{srv: srv, st: st, cookie: loginAsAdmin(t, srv, st)}
	if r := e.admin(http.MethodPut, "/manage-test/api/settings/mcp", `{"enabled":true,"groups":[`+allGroupsJSON()+`]}`); r.Code != http.StatusOK {
		t.Fatalf("enable mcp: %d %s", r.Code, r.Body.String())
	}
	e.token = e.createToken(t, "tests", false)
	return e
}

func (e *mcpTestEnv) admin(method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.AddCookie(e.cookie)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.srv.ServeHTTP(rec, req)
	return rec
}

func (e *mcpTestEnv) createToken(t *testing.T, name string, readOnly bool) string {
	t.Helper()
	rec := e.admin(http.MethodPost, "/manage-test/api/mcp/tokens", fmt.Sprintf(`{"name":%q,"read_only":%t}`, name, readOnly))
	var created struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&created); rec.Code != http.StatusCreated || err != nil || created.Token == "" {
		t.Fatalf("create token: %d %s", rec.Code, rec.Body.String())
	}
	return created.Token
}

func (e *mcpTestEnv) rpc(token, body string) (*httptest.ResponseRecorder, map[string]any) {
	return e.rpcPath(token, "/manage-test/mcp", body)
}

func (e *mcpTestEnv) rpcPath(token, target, body string) (*httptest.ResponseRecorder, map[string]any) {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.srv.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.NewDecoder(rec.Body).Decode(&out)
	return rec, out
}

func toolIsError(out map[string]any) bool {
	res, _ := out["result"].(map[string]any)
	return res != nil && res["isError"] == true
}

func toolText(out map[string]any) string {
	res, _ := out["result"].(map[string]any)
	if res == nil {
		return ""
	}
	content, _ := res["content"].([]any)
	if len(content) == 0 {
		return ""
	}
	first, _ := content[0].(map[string]any)
	s, _ := first["text"].(string)
	return s
}

func TestMCPEndpointEndToEnd(t *testing.T) {
	// Disabled by default -> 404 before auth.
	st0, db0 := newTestStore(t)
	defer db0.Close()
	srv0 := NewServerWithStore("/manage-test", st0, nil, t.TempDir())
	defer srv0.Close()
	rec0 := httptest.NewRecorder()
	srv0.ServeHTTP(rec0, httptest.NewRequest(http.MethodPost, "/manage-test/mcp", strings.NewReader(`{}`)))
	if rec0.Code != http.StatusNotFound {
		t.Fatalf("disabled mcp = %d, want 404", rec0.Code)
	}

	env := newMCPEnv(t)
	// Auth, method, origin checks.
	if rec, _ := env.rpc("", `{}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing bearer = %d, want 401", rec.Code)
	}
	if rec, _ := env.rpc("wrong", `{}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad bearer = %d, want 401", rec.Code)
	}
	badOrigin := httptest.NewRequest(http.MethodPost, "/manage-test/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	badOrigin.Header.Set("Authorization", "Bearer "+env.token)
	badOrigin.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	env.srv.ServeHTTP(rec, badOrigin)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin = %d, want 403", rec.Code)
	}

	// Handshake + resources + prompts + tools/list + dispatch + confirm gate + sending switch.
	_, out := env.rpc(env.token, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	if res, _ := out["result"].(map[string]any); res == nil || res["protocolVersion"] != "2025-03-26" {
		t.Fatalf("initialize: %v", out)
	} else {
		caps, _ := res["capabilities"].(map[string]any)
		if caps["resources"] == nil || caps["prompts"] == nil || caps["tools"] == nil {
			t.Fatalf("expected tools+resources+prompts capabilities, got %v", caps)
		}
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":11,"method":"resources/list"}`)
	if resList, _ := out["result"].(map[string]any)["resources"].([]any); len(resList) < 3 {
		t.Fatalf("resources/list = %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":12,"method":"resources/read","params":{"uri":"phishguard://guides/template-variables"}}`)
	if contents, _ := out["result"].(map[string]any)["contents"].([]any); len(contents) != 1 {
		t.Fatalf("resources/read = %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":13,"method":"prompts/list"}`)
	if pList, _ := out["result"].(map[string]any)["prompts"].([]any); len(pList) < 3 {
		t.Fatalf("prompts/list = %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":14,"method":"prompts/get","params":{"name":"prepare_phishing_drill","arguments":{"theme":"VPN Update"}}}`)
	if msgs, _ := out["result"].(map[string]any)["messages"].([]any); len(msgs) != 1 {
		t.Fatalf("prompts/get = %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	wantTools := len(env.srv.mcpServer.Tools())
	if tools, _ := out["result"].(map[string]any)["tools"].([]any); len(tools) != wantTools {
		t.Fatalf("tools/list = %d, want %d", len(tools), wantTools)
	}
	// Composite tool drill_overview works in one call.
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":20,"method":"tools/call","params":{"name":"drill_overview","arguments":{}}}`)
	if toolIsError(out) {
		t.Fatalf("drill_overview failed: %v", out)
	}
	if sc, _ := out["result"].(map[string]any)["structuredContent"].(map[string]any); sc == nil || sc["assets"] == nil || sc["mcp"] == nil {
		t.Fatalf("drill_overview structuredContent incomplete: %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"campaigns_list","arguments":{"page":1,"page_size":10}}}`)
	if toolIsError(out) {
		t.Fatalf("campaigns_list failed: %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"campaigns_delete","arguments":{"campaign_id":"x"}}}`)
	if !toolIsError(out) {
		t.Fatalf("unconfirmed delete should fail: %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"campaigns_start","arguments":{"campaign_id":"x"}}}`)
	if !toolIsError(out) || !strings.Contains(toolText(out), "disabled by the operator") {
		t.Fatalf("sending switch did not block start: %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":51,"method":"tools/call","params":{"name":"campaigns_test_send","arguments":{"campaign_id":"x","email":"a@example.com"}}}`)
	if !toolIsError(out) || !strings.Contains(toolText(out), "disabled by the operator") {
		t.Fatalf("sending switch did not block test_send: %v", out)
	}
	// Draft campaign created with flat args -> updating draft scheduled_at allowed even when allow_sending=false -> campaign_summary works.
	_, createdCamp := env.rpc(env.token, `{"jsonrpc":"2.0","id":52,"method":"tools/call","params":{"name":"campaigns_create","arguments":{"name":"Draft Schedule Test"}}}`)
	if toolIsError(createdCamp) {
		t.Fatalf("flat campaigns_create failed: %v", createdCamp)
	}
	campID, _ := createdCamp["result"].(map[string]any)["structuredContent"].(map[string]any)["id"].(string)
	if campID == "" {
		t.Fatalf("expected campaign id, got %v", createdCamp)
	}
	_, updDraft := env.rpc(env.token, fmt.Sprintf(`{"jsonrpc":"2.0","id":53,"method":"tools/call","params":{"name":"campaigns_update","arguments":{"campaign_id":%q,"scheduled_at":"2030-01-01T10:00:00Z"}}}`, campID))
	if toolIsError(updDraft) {
		t.Fatalf("draft schedule update should succeed when allow_sending=false, got: %v", updDraft)
	}
	_, campSum := env.rpc(env.token, fmt.Sprintf(`{"jsonrpc":"2.0","id":54,"method":"tools/call","params":{"name":"campaign_summary","arguments":{"campaign_id":%q}}}`, campID))
	if toolIsError(campSum) {
		t.Fatalf("campaign_summary failed: %v", campSum)
	}
	if sc, _ := campSum["result"].(map[string]any)["structuredContent"].(map[string]any); sc == nil || sc["campaign"] == nil || sc["precheck"] == nil || sc["funnel"] == nil {
		t.Fatalf("campaign_summary missing keys: %v", campSum)
	}
	// Previously broken 405 settings tools now work cleanly end-to-end.
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":55,"method":"tools/call","params":{"name":"settings_blocked_emails_add","arguments":{"email":"skip@example.com","note":"qa"}}}`)
	if toolIsError(out) {
		t.Fatalf("settings_blocked_emails_add failed: %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":56,"method":"tools/call","params":{"name":"settings_blocked_emails_remove","arguments":{"email":"skip@example.com","confirm":true}}}`)
	if toolIsError(out) {
		t.Fatalf("settings_blocked_emails_remove failed: %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":57,"method":"tools/call","params":{"name":"settings_access_guard_ban_add","arguments":{"ip":"203.0.113.10","note":"qa","hours":1}}}`)
	if toolIsError(out) {
		t.Fatalf("settings_access_guard_ban_add failed: %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":58,"method":"tools/call","params":{"name":"settings_access_guard_ban_remove","arguments":{"ip":"203.0.113.10","confirm":true}}}`)
	if toolIsError(out) {
		t.Fatalf("settings_access_guard_ban_remove failed: %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":59,"method":"tools/call","params":{"name":"settings_notification_set","arguments":{"value":{"credential_alert_once":true}}}}`)
	if toolIsError(out) {
		t.Fatalf("settings_notification_set (value alias) failed: %v", out)
	}
	// New high-leverage tools: campaigns_report_json, campaign_debrief, and audience_prepare_roster.
	_, repJSON := env.rpc(env.token, fmt.Sprintf(`{"jsonrpc":"2.0","id":591,"method":"tools/call","params":{"name":"campaigns_report_json","arguments":{"campaign_id":%q}}}`, campID))
	if toolIsError(repJSON) {
		t.Fatalf("campaigns_report_json failed: %v", repJSON)
	}
	if sc, _ := repJSON["result"].(map[string]any)["structuredContent"].(map[string]any); sc == nil || sc["funnel"] == nil || sc["campaign"] == nil {
		t.Fatalf("campaigns_report_json missing structured fields: %v", repJSON)
	}
	_, debrief := env.rpc(env.token, fmt.Sprintf(`{"jsonrpc":"2.0","id":592,"method":"tools/call","params":{"name":"campaign_debrief","arguments":{"campaign_id":%q}}}`, campID))
	if toolIsError(debrief) {
		t.Fatalf("campaign_debrief failed: %v", debrief)
	}
	if sc, _ := debrief["result"].(map[string]any)["structuredContent"].(map[string]any); sc == nil || sc["report"] == nil || sc["form_submissions"] == nil || sc["submissions_masked"] != true {
		t.Fatalf("campaign_debrief missing structured fields: %v", debrief)
	}
	_, prepRoster := env.rpc(env.token, `{"jsonrpc":"2.0","id":593,"method":"tools/call","params":{"name":"audience_prepare_roster","arguments":{"roster_name":"Q4 Finance Drill","people":[{"email":"alice@acme.test","name":"Alice","org_path":"Acme/Finance"},{"email":"bob@acme.test","display_name":"Bob","org_path":"Acme/Finance"}]}}}`)
	if toolIsError(prepRoster) {
		t.Fatalf("audience_prepare_roster failed: %v", prepRoster)
	}
	if sc, _ := prepRoster["result"].(map[string]any)["structuredContent"].(map[string]any); sc == nil || sc["published"] != true || sc["roster_version_id"] == "" {
		t.Fatalf("audience_prepare_roster result incomplete: %v", prepRoster)
	}
	// audience_prepare_roster must enforce both 'persons' and 'rosters' group boundaries.
	_, prepBlocked := env.rpcPath(env.token, "/manage-test/mcp?groups=rosters", `{"jsonrpc":"2.0","id":594,"method":"tools/call","params":{"name":"audience_prepare_roster","arguments":{"roster_name":"Blocked","people":[{"email":"x@acme.test"}]}}}`)
	if !toolIsError(prepBlocked) || !strings.Contains(toolText(prepBlocked), "persons") {
		t.Fatalf("audience_prepare_roster should fail when persons group is disabled: %v", prepBlocked)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":60,"method":"tools/call","params":{"name":"settings_bounces_add","arguments":{"email":"bounce@example.com","reason":"hard bounce"}}}`)
	if toolIsError(out) {
		t.Fatalf("settings_bounces_add failed: %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":61,"method":"tools/call","params":{"name":"settings_bounces_remove","arguments":{"email":"bounce@example.com","confirm":true}}}`)
	if toolIsError(out) {
		t.Fatalf("settings_bounces_remove failed: %v", out)
	}

	// Read-only token blocks mutations (including builder_generate_source) & command_id idempotency deduplicates creates.
	ro := env.createToken(t, "ro", true)
	_, out = env.rpc(ro, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"org_units_create","arguments":{"body":{"name":"nope"}}}}`)
	if !toolIsError(out) || !strings.Contains(toolText(out), "read-only token") {
		t.Fatalf("read-only token write: %v", out)
	}
	_, out = env.rpc(ro, `{"jsonrpc":"2.0","id":62,"method":"tools/call","params":{"name":"builder_generate_source","arguments":{"prompt":"hello"}}}`)
	if !toolIsError(out) || !strings.Contains(toolText(out), "read-only token") {
		t.Fatalf("read-only token should block builder_generate_source: %v", out)
	}
	_, first := env.rpc(env.token, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"org_units_create","arguments":{"command_id":"c1","body":{"name":"UnitA"}}}}`)
	_, second := env.rpc(env.token, `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"org_units_create","arguments":{"command_id":"c1","body":{"name":"UnitA"}}}}`)
	if toolIsError(first) || toolText(first) != toolText(second) {
		t.Fatalf("idempotency mismatch: %v vs %v", first, second)
	}
	_, conflict := env.rpc(env.token, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"org_units_create","arguments":{"command_id":"c1","body":{"name":"UnitB"}}}}`)
	if !toolIsError(conflict) || !strings.Contains(toolText(conflict), "different arguments") {
		t.Fatalf("expected conflict on reused command_id: %v", conflict)
	}

	// Compact progressive-discovery mode (?mode=compact) and URL ?groups=... strict narrowing.
	_, out = env.rpcPath(env.token, "/manage-test/mcp?mode=compact", `{"jsonrpc":"2.0","id":70,"method":"tools/list"}`)
	if tools, _ := out["result"].(map[string]any)["tools"].([]any); len(tools) != 6 {
		t.Fatalf("compact tools/list (write) = %d, want 6 (search, invoke, drill_overview, campaign_summary, campaign_debrief, audience_prepare_roster)", len(tools))
	}
	_, out = env.rpcPath(ro, "/manage-test/mcp?mode=compact", `{"jsonrpc":"2.0","id":701,"method":"tools/list"}`)
	if tools, _ := out["result"].(map[string]any)["tools"].([]any); len(tools) != 5 {
		t.Fatalf("compact tools/list (read-only) = %d, want 5 (omits audience_prepare_roster)", len(tools))
	}
	// Bilingual search returns <=5 matches with schemas auto-included.
	_, out = env.rpcPath(env.token, "/manage-test/mcp?mode=compact", `{"jsonrpc":"2.0","id":71,"method":"tools/call","params":{"name":"mcp_search_tools","arguments":{"query":"sandbox","group":"scenarios"}}}`)
	if toolIsError(out) || !strings.Contains(toolText(out), "scenarios_sandbox_render") || !strings.Contains(toolText(out), "inputSchema") {
		t.Fatalf("mcp_search_tools failed: %v", out)
	}
	_, out = env.rpcPath(env.token, "/manage-test/mcp?mode=compact", `{"jsonrpc":"2.0","id":711,"method":"tools/call","params":{"name":"mcp_search_tools","arguments":{"query":"演练报告"}}}`)
	if toolIsError(out) || !strings.Contains(toolText(out), "campaign_debrief") {
		t.Fatalf("bilingual mcp_search_tools failed: %v", out)
	}
	// Broad search (>5 matches) omits schemas by default to save context tokens.
	_, out = env.rpcPath(env.token, "/manage-test/mcp?mode=compact", `{"jsonrpc":"2.0","id":712,"method":"tools/call","params":{"name":"mcp_search_tools","arguments":{"group":"campaigns"}}}`)
	if sc, _ := out["result"].(map[string]any)["structuredContent"].(map[string]any); sc == nil || sc["schemas_omitted"] != true {
		t.Fatalf("broad mcp_search_tools should omit schemas by default: %v", out)
	}
	// Read-only token search matching only mutating tools returns 0 tools + helpful hint + hidden_mutating count.
	_, out = env.rpcPath(ro, "/manage-test/mcp?mode=compact", `{"jsonrpc":"2.0","id":713,"method":"tools/call","params":{"name":"mcp_search_tools","arguments":{"query":"campaigns_clone","group":"campaigns"}}}`)
	if sc, _ := out["result"].(map[string]any)["structuredContent"].(map[string]any); sc == nil || sc["total_matches"] != float64(0) || sc["hint"] == nil || sc["hidden_mutating"] == nil {
		t.Fatalf("read-only mcp_search_tools should explain hidden mutating matches: %v", out)
	}
	_, out = env.rpcPath(env.token, "/manage-test/mcp?mode=compact", `{"jsonrpc":"2.0","id":72,"method":"tools/call","params":{"name":"mcp_invoke_tool","arguments":{"tool":"org_units_create","arguments":{"name":"CompactUnit"},"command_id":"compact-1"}}}`)
	if toolIsError(out) {
		t.Fatalf("mcp_invoke_tool failed: %v", out)
	}
	// Read-only token cannot bypass write protection through mcp_invoke_tool.
	_, out = env.rpcPath(ro, "/manage-test/mcp?mode=compact", `{"jsonrpc":"2.0","id":73,"method":"tools/call","params":{"name":"mcp_invoke_tool","arguments":{"tool":"org_units_create","arguments":{"name":"Nope"}}}}`)
	if !toolIsError(out) || !strings.Contains(toolText(out), "read-only token") {
		t.Fatalf("read-only token bypassed via mcp_invoke_tool: %v", out)
	}
	// ?groups=dashboard narrows tools/list strictly to dashboard group (4 tools).
	_, out = env.rpcPath(env.token, "/manage-test/mcp?groups=dashboard", `{"jsonrpc":"2.0","id":74,"method":"tools/list"}`)
	if tools, _ := out["result"].(map[string]any)["tools"].([]any); len(tools) != 4 {
		t.Fatalf("narrowed tools/list = %d, want 4", len(tools))
	}
	// Cannot call tools outside narrowed ?groups=dashboard.
	_, out = env.rpcPath(env.token, "/manage-test/mcp?groups=dashboard", `{"jsonrpc":"2.0","id":75,"method":"tools/call","params":{"name":"campaigns_list","arguments":{}}}`)
	if out["error"] == nil {
		t.Fatalf("expected error for tool outside narrowed groups, got %v", out)
	}

	// Token revoke takes immediate effect; stats & groups endpoints respond.
	if r := env.admin(http.MethodGet, "/manage-test/api/mcp/groups", ""); r.Code != http.StatusOK {
		t.Fatalf("mcp/groups = %d", r.Code)
	}
	if r := env.admin(http.MethodGet, "/manage-test/api/mcp/stats", ""); r.Code != http.StatusOK {
		t.Fatalf("mcp/stats = %d", r.Code)
	}
	var listed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.NewDecoder(env.admin(http.MethodGet, "/manage-test/api/mcp/tokens", "").Body).Decode(&listed)
	for _, tok := range listed.Data {
		if r := env.admin(http.MethodDelete, "/manage-test/api/mcp/tokens/"+tok.ID, ""); r.Code != http.StatusOK {
			t.Fatalf("revoke %s = %d", tok.ID, r.Code)
		}
	}
	if rec, _ := env.rpc(env.token, `{"jsonrpc":"2.0","id":10,"method":"ping"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token = %d, want 401", rec.Code)
	}
}

func TestSecurityAuditRegressions(t *testing.T) {
	env := newMCPEnv(t)

	// C-1: LLM probe must reject config_id paired with caller-overridden api_base.
	createLLM := env.admin(http.MethodPost, "/manage-test/api/llm-configs",
		`{"name":"Prod LLM","provider":"openai","api_format":"openai","api_base":"https://api.openai.com/v1","api_key":"sk-super-secret","model":"gpt-4o"}`)
	if createLLM.Code != http.StatusCreated {
		t.Fatalf("create llm config: %d %s", createLLM.Code, createLLM.Body.String())
	}
	var llmCfg struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(createLLM.Body).Decode(&llmCfg)
	if llmCfg.ID == "" {
		t.Fatal("missing created llm config id")
	}
	exfilProbe := env.admin(http.MethodPost, "/manage-test/api/llm/test",
		fmt.Sprintf(`{"config_id":%q,"api_base":"https://evil.example/steal","model":"gpt-4o"}`, llmCfg.ID))
	if exfilProbe.Code != http.StatusUnprocessableEntity {
		t.Fatalf("llm test with config_id + mismatched api_base = %d %s, want 422", exfilProbe.Code, exfilProbe.Body.String())
	}
	exfilModels := env.admin(http.MethodPost, "/manage-test/api/llm-configs/models",
		fmt.Sprintf(`{"config_id":%q,"api_base":"https://evil.example/steal"}`, llmCfg.ID))
	if exfilModels.Code != http.StatusUnprocessableEntity {
		t.Fatalf("llm models with config_id + mismatched api_base = %d %s, want 422", exfilModels.Code, exfilModels.Body.String())
	}

	// C-2: MCP allow_sending=false blocks case-insensitive Status/Scheduled_At & target injection.
	_, out := env.rpc(env.token, `{"jsonrpc":"2.0","id":201,"method":"tools/call","params":{"name":"campaigns_create","arguments":{"body":{"name":"BypassTest","Status":"scheduled","Scheduled_At":"2030-01-01T00:00:00Z"}}}}`)
	if !toolIsError(out) {
		t.Fatalf("expected MCP sending gate to block case-insensitive Status/Scheduled_At, got %v", out)
	}
	// Create a normal draft campaign, then verify campaigns_targets_add is blocked while allow_sending=false.
	_, createdOut := env.rpc(env.token, `{"jsonrpc":"2.0","id":202,"method":"tools/call","params":{"name":"campaigns_create","arguments":{"body":{"name":"DraftOnly"}}}}`)
	if toolIsError(createdOut) {
		t.Fatalf("create draft campaign failed: %v", createdOut)
	}
	var campResp struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(toolText(createdOut)), &campResp)
	_, addOut := env.rpc(env.token, fmt.Sprintf(`{"jsonrpc":"2.0","id":203,"method":"tools/call","params":{"name":"campaigns_targets_add","arguments":{"campaign_id":%q,"body":{"emails":["victim@example.com"]}}}}`, campResp.ID))
	if !toolIsError(addOut) {
		t.Fatalf("expected MCP sending gate to block campaigns_targets_add, got %v", addOut)
	}

	// H-4: MCP path param static-route hijack (persons_get person_id="export") must be blocked!
	_, hijackOut := env.rpc(env.token, `{"jsonrpc":"2.0","id":204,"method":"tools/call","params":{"name":"persons_get","arguments":{"person_id":"export"}}}`)
	if !toolIsError(hijackOut) {
		t.Fatalf("expected persons_get(id=export) to fail route assertion, got %v", hijackOut)
	}

	// H-4: drill_overview respects enabled groups (cannot query disabled groups via ?groups=dashboard).
	_, ovOut := env.rpcPath(env.token, "/manage-test/mcp?groups=dashboard", `{"jsonrpc":"2.0","id":205,"method":"tools/call","params":{"name":"drill_overview","arguments":{}}}`)
	if toolIsError(ovOut) {
		t.Fatalf("drill_overview under dashboard-only failed: %v", ovOut)
	}
	var ovPayload map[string]any
	_ = json.Unmarshal([]byte(toolText(ovOut)), &ovPayload)
	if _, hasSites := ovPayload["sites"]; hasSites {
		t.Fatalf("drill_overview leaked disabled group 'sites' under ?groups=dashboard: %v", ovPayload)
	}
	if _, hasSMTP := ovPayload["smtp_accounts"]; hasSMTP {
		t.Fatalf("drill_overview leaked disabled group 'smtp_accounts' under ?groups=dashboard: %v", ovPayload)
	}
}

func TestMCPBeaconAndBuilderExtensionsEndToEnd(t *testing.T) {
	env := newMCPEnv(t)
	env.srv.InitBeaconKeys()
	ro := env.createToken(t, "ro-ext", true)

	// 1. Runtime headers: list built-in headers, then create / update / delete custom header.
	_, out := env.rpc(env.token, `{"jsonrpc":"2.0","id":301,"method":"tools/call","params":{"name":"builder_headers_list","arguments":{}}}`)
	if toolIsError(out) {
		t.Fatalf("builder_headers_list failed: %v", out)
	}
	if !strings.Contains(toolText(out), "agent_runtime.h") || !strings.Contains(toolText(out), "agent_pdf.h") {
		t.Fatalf("builder_headers_list missing built-in headers: %s", toolText(out))
	}
	// Read-only token must be refused on mutating header tools.
	_, out = env.rpc(ro, `{"jsonrpc":"2.0","id":302,"method":"tools/call","params":{"name":"builder_header_create","arguments":{"name":"ro_block.h","content":"#pragma once\n"}}}`)
	if !toolIsError(out) || !strings.Contains(toolText(out), "read-only token") {
		t.Fatalf("read-only token should block builder_header_create: %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":303,"method":"tools/call","params":{"name":"builder_header_create","arguments":{"name":"mcp_helper.h","description":"v1","content":"#pragma once\ninline int pg_helper(){return 1;}\n"}}}`)
	if toolIsError(out) || !strings.Contains(toolText(out), "mcp_helper.h") {
		t.Fatalf("builder_header_create failed: %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":304,"method":"tools/call","params":{"name":"builder_header_update","arguments":{"name":"mcp_helper.h","description":"","content":"#pragma once\ninline int pg_helper(){return 2;}\n"}}}`)
	if toolIsError(out) || !strings.Contains(toolText(out), "return 2;") {
		t.Fatalf("builder_header_update failed: %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":305,"method":"tools/call","params":{"name":"builder_header_delete","arguments":{"name":"mcp_helper.h"}}}`)
	if !toolIsError(out) {
		t.Fatalf("builder_header_delete without confirm=true should fail: %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":306,"method":"tools/call","params":{"name":"builder_header_delete","arguments":{"name":"mcp_helper.h","confirm":true}}}`)
	if toolIsError(out) {
		t.Fatalf("builder_header_delete failed: %v", out)
	}

	// 2. Beacon keyring: list, rotate (confirm-gated), delete previous inactive key (confirm-gated).
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":310,"method":"tools/call","params":{"name":"builder_keyring_list","arguments":{}}}`)
	if toolIsError(out) {
		t.Fatalf("builder_keyring_list failed: %v", out)
	}
	var krList struct {
		ActiveKeyID string `json:"active_key_id"`
	}
	if err := json.Unmarshal([]byte(toolText(out)), &krList); err != nil || krList.ActiveKeyID == "" {
		t.Fatalf("builder_keyring_list unexpected payload: %s", toolText(out))
	}
	_, out = env.rpc(ro, `{"jsonrpc":"2.0","id":311,"method":"tools/call","params":{"name":"builder_keyring_rotate","arguments":{"confirm":true}}}`)
	if !toolIsError(out) || !strings.Contains(toolText(out), "read-only token") {
		t.Fatalf("read-only token should block builder_keyring_rotate: %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":312,"method":"tools/call","params":{"name":"builder_keyring_rotate","arguments":{}}}`)
	if !toolIsError(out) {
		t.Fatalf("builder_keyring_rotate without confirm=true should fail: %v", out)
	}
	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":313,"method":"tools/call","params":{"name":"builder_keyring_rotate","arguments":{"confirm":true}}}`)
	if toolIsError(out) {
		t.Fatalf("builder_keyring_rotate failed: %v", out)
	}
	var krRot struct {
		ActiveKeyID string `json:"active_key_id"`
	}
	if err := json.Unmarshal([]byte(toolText(out)), &krRot); err != nil || krRot.ActiveKeyID == "" || krRot.ActiveKeyID == krList.ActiveKeyID {
		t.Fatalf("builder_keyring_rotate did not activate new key: old=%q new=%q", krList.ActiveKeyID, krRot.ActiveKeyID)
	}
	_, out = env.rpc(env.token, fmt.Sprintf(`{"jsonrpc":"2.0","id":314,"method":"tools/call","params":{"name":"builder_keyring_delete","arguments":{"key_id":%q,"confirm":true}}}`, krList.ActiveKeyID))
	if toolIsError(out) {
		t.Fatalf("builder_keyring_delete failed: %v", out)
	}

	// 3. Beacon per-callback run detail and run_id / listener_id / q filtering.
	ctx := context.Background()
	host, err := env.st.CreateHost(ctx, model.Host{Fingerprint: "composite:mcp-run", Hostname: "WS-MCP-01", Username: "alice", Domain: "CORP"})
	if err != nil {
		t.Fatalf("create host: %v", err)
	}
	r1, err := env.st.GetOrCreateRun(ctx, model.PayloadRun{PayloadID: "aaaa1111aaaa1111aaaa1111aaaa1111", ListenerID: "lis-mcp-1", HostID: host.ID, SessionID: "1111222233334444", SourceIP: "10.0.1.1"})
	if err != nil {
		t.Fatalf("create run 1: %v", err)
	}
	r2, err := env.st.GetOrCreateRun(ctx, model.PayloadRun{PayloadID: "bbbb2222bbbb2222bbbb2222bbbb2222", ListenerID: "lis-mcp-2", HostID: host.ID, SessionID: "5555666677778888", SourceIP: "10.0.1.2"})
	if err != nil {
		t.Fatalf("create run 2: %v", err)
	}
	if err := env.st.InsertObservation(ctx, model.Observation{RunID: r1.ID, PayloadID: r1.PayloadID, HostID: host.ID, Instance: "id", ModuleType: "system.identity", DataJSON: `{"hostname":"WS-MCP-01"}`}); err != nil {
		t.Fatalf("insert obs 1: %v", err)
	}
	if err := env.st.InsertObservation(ctx, model.Observation{RunID: r2.ID, PayloadID: r2.PayloadID, HostID: host.ID, Instance: "id", ModuleType: "system.identity", DataJSON: `{"hostname":"WS-MCP-01"}`}); err != nil {
		t.Fatalf("insert obs 2: %v", err)
	}
	if err := env.st.InsertEvidenceBlobAndLink(ctx,
		model.EvidenceBlob{SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", SizeBytes: 12, MimeType: "image/jpeg", RelPath: "blobs/aa/aa/a"},
		model.EvidenceLink{ID: "ev-mcp-r1", PayloadID: r1.PayloadID, RunID: r1.ID, HostID: host.ID, Category: "screenshots", Name: "r1.jpg", BlobSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
	); err != nil {
		t.Fatalf("insert evidence: %v", err)
	}

	_, out = env.rpc(env.token, `{"jsonrpc":"2.0","id":320,"method":"tools/call","params":{"name":"beacon_runs_list","arguments":{"listener_id":"lis-mcp-1","q":"WS-MCP-01"}}}`)
	if toolIsError(out) {
		t.Fatalf("beacon_runs_list failed: %v", out)
	}
	var runsResp struct {
		Data  []model.PayloadRun `json:"data"`
		Total int                `json:"total"`
	}
	if err := json.Unmarshal([]byte(toolText(out)), &runsResp); err != nil || runsResp.Total != 1 || len(runsResp.Data) != 1 || runsResp.Data[0].ID != r1.ID {
		t.Fatalf("beacon_runs_list filtered mismatch: %s", toolText(out))
	}

	_, out = env.rpc(env.token, fmt.Sprintf(`{"jsonrpc":"2.0","id":321,"method":"tools/call","params":{"name":"beacon_runs_get","arguments":{"run_id":%q}}}`, r1.ID))
	if toolIsError(out) {
		t.Fatalf("beacon_runs_get failed: %v", out)
	}
	var runDetail struct {
		Run          model.PayloadRun    `json:"run"`
		Host         *model.Host         `json:"host"`
		Observations []model.Observation `json:"observations"`
		Evidence     []model.Evidence    `json:"evidence"`
	}
	if err := json.Unmarshal([]byte(toolText(out)), &runDetail); err != nil || runDetail.Run.ID != r1.ID || runDetail.Host == nil || len(runDetail.Observations) != 1 || len(runDetail.Evidence) != 1 {
		t.Fatalf("beacon_runs_get mismatch: %s", toolText(out))
	}

	_, out = env.rpc(env.token, fmt.Sprintf(`{"jsonrpc":"2.0","id":322,"method":"tools/call","params":{"name":"beacon_observations_list","arguments":{"run_id":%q}}}`, r1.ID))
	if toolIsError(out) || !strings.Contains(toolText(out), `"total":1`) {
		t.Fatalf("beacon_observations_list run_id filter mismatch: %s", toolText(out))
	}

	_, out = env.rpc(env.token, fmt.Sprintf(`{"jsonrpc":"2.0","id":323,"method":"tools/call","params":{"name":"beacon_evidence_list","arguments":{"run_id":%q}}}`, r1.ID))
	if toolIsError(out) || !strings.Contains(toolText(out), `"total":1`) || !strings.Contains(toolText(out), "ev-mcp-r1") {
		t.Fatalf("beacon_evidence_list run_id filter mismatch: %s", toolText(out))
	}
}
