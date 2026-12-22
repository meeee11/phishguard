package mcp

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestSchemaReflectionAndEnums(t *testing.T) {
	type node struct {
		Next *node `json:"next,omitempty"`
	}
	type sample struct {
		A string          `json:"a"`
		B int             `json:"b,omitempty"`
		C []node          `json:"c"`
		D *string         `json:"d"`
		E string          `json:"e" mcp:"optional;enum=x|y;desc=mode"`
		F map[string]bool `json:"f,omitempty"`
	}
	s := schemaFor(reflect.TypeFor[sample]())
	props := s["properties"].(map[string]any)
	if req, _ := s["required"].([]string); strings.Join(req, ",") != "a,c" {
		t.Fatalf("required = %v, want [a c]", req)
	}
	e := props["e"].(map[string]any)
	if enums, _ := e["enum"].([]string); strings.Join(enums, ",") != "x,y" || e["description"] != "mode" {
		t.Fatalf("mcp tag schema = %v", e)
	}
	if props["c"].(map[string]any)["type"] != "array" {
		t.Fatalf("slice schema = %v", props["c"])
	}
	byName := map[string]Tool{}
	for _, tool := range registerTools() {
		byName[tool.Name] = tool
		// Ensure zero untyped object blind boxes across the entire registry.
		for _, pr := range tool.Params {
			if pr.Type == "object" {
				if pr.Schema == nil {
					t.Errorf("tool %q param %q has untyped object schema (nil Schema)", tool.Name, pr.Name)
				} else if ps, _ := pr.Schema["properties"].(map[string]any); len(ps) == 0 {
					t.Errorf("tool %q param %q has empty object properties", tool.Name, pr.Name)
				}
			}
		}
	}
	if byName["campaigns_create"].inputSchema()["properties"].(map[string]any)["body"].(map[string]any)["required"].([]string)[0] != "name" {
		t.Fatal("campaigns_create body.required mismatch")
	}
	if enums, _ := byName["scenario_page_update"].inputSchema()["properties"].(map[string]any)["body"].(map[string]any)["properties"].(map[string]any)["page_type"].(map[string]any)["enum"].([]string); len(enums) != 6 {
		t.Fatalf("scenario_page_update page_type enum = %v", enums)
	}
	// JSONText fields emit oneOf accepting string or native JSON object/array.
	acSchema := byName["scenario_transitions_create"].inputSchema()["properties"].(map[string]any)["body"].(map[string]any)["properties"].(map[string]any)["action_config"].(map[string]any)
	if oneOf, _ := acSchema["oneOf"].([]any); len(oneOf) != 2 {
		t.Fatalf("action_config schema = %v, want oneOf[string, object]", acSchema)
	}
	// Outbound probe / paid LLM / audit-writing tools must NOT be read-safe.
	for _, name := range []string{"exetools_generate_code", "llm_configs_probe", "llm_models_probe", "exetools_check_connectivity"} {
		if deriveReadOnly(byName[name]) {
			t.Fatalf("%s must not be read-only", name)
		}
	}
	// scenarios_sandbox_render MUST be read-safe.
	if !deriveReadOnly(byName["scenarios_sandbox_render"]) {
		t.Fatal("scenarios_sandbox_render should be read-only")
	}
}

func TestParseArgsBodyAliasesAndFlatPacking(t *testing.T) {
	byName := map[string]Tool{}
	for _, tool := range registerTools() {
		tool.readOnly = deriveReadOnly(tool)
		byName[tool.Name] = tool
	}
	// Flat top-level fields auto-pack into body.
	args, errResp := parseArgs(byName["campaigns_create"], json.RawMessage(`{"name":"Q4 Drill","org_name":"SecOps"}`))
	if errResp != nil {
		t.Fatalf("flat args rejected: %v", errResp.Error)
	}
	body, _ := args.Raw("body").(map[string]any)
	if body == nil || body["name"] != "Q4 Drill" || body["org_name"] != "SecOps" {
		t.Fatalf("packed body = %v", body)
	}
	// Legacy `value` alias on settings_*_set maps cleanly into body.
	args, errResp = parseArgs(byName["settings_notification_set"], json.RawMessage(`{"value":{"credential_alert_once":true}}`))
	if errResp != nil {
		t.Fatalf("legacy value alias rejected: %v", errResp.Error)
	}
	if b, _ := args.Raw("body").(map[string]any); b == nil || b["credential_alert_once"] != true {
		t.Fatalf("aliased body = %v", b)
	}
	// Flat top-level fields on settings_*_set also work.
	args, errResp = parseArgs(byName["settings_notification_set"], json.RawMessage(`{"credential_alert_once":false}`))
	if errResp != nil {
		t.Fatalf("flat settings args rejected: %v", errResp.Error)
	}
	if b, _ := args.Raw("body").(map[string]any); b == nil || b["credential_alert_once"] != false {
		t.Fatalf("flat settings body = %v", b)
	}
	// Unknown typo keys are still strictly rejected and include allowed-arg self-healing hints.
	if _, errResp := parseArgs(byName["campaigns_create"], json.RawMessage(`{"name":"Q4","bogus_field":1}`)); errResp == nil ||
		!strings.Contains(errResp.Error.Message, "bogus_field") ||
		!strings.Contains(errResp.Error.Message, "allowed:") ||
		!strings.Contains(errResp.Error.Message, "flat body fields:") {
		t.Fatalf("expected unknown argument error with allowed hints, got %v", errResp)
	}
	// Missing required arguments also include allowed-arg hints.
	if _, errResp := parseArgs(byName["campaigns_get"], json.RawMessage(`{}`)); errResp == nil ||
		!strings.Contains(errResp.Error.Message, "missing required argument: campaign_id") ||
		!strings.Contains(errResp.Error.Message, "allowed: campaign_id") {
		t.Fatalf("expected missing required argument hint, got %v", errResp)
	}
	// Mixing body wrapper and flat body field is rejected cleanly.
	if _, errResp := parseArgs(byName["campaigns_create"], json.RawMessage(`{"body":{"name":"Q4"},"org_name":"Sec"}`)); errResp == nil {
		t.Fatal("expected error when mixing body wrapper and flat body field")
	}
}

func TestMaskSensitiveFieldsAndBilingualSearch(t *testing.T) {
	payload := map[string]any{
		"submissions": []any{
			map[string]any{
				"fields": map[string]any{
					"username":     "alice@acme.test",
					"password":     "SuperSecret123",
					"otp_code":     "654321",
					"country_code": "CN",
					"密码":           "12345678",
				},
				"steps": []any{
					map[string]any{
						"fields": map[string]any{
							"password":   "SuperSecret123",
							"department": "Finance",
						},
					},
				},
			},
		},
	}
	maskFormSubmissionsPayload(payload)
	row := payload["submissions"].([]any)[0].(map[string]any)
	fields := row["fields"].(map[string]any)
	if fields["username"] != "alice@acme.test" || fields["country_code"] != "CN" {
		t.Fatalf("benign fields unexpectedly modified: %v", fields)
	}
	if fields["password"] != "*** (14 chars)" || fields["otp_code"] != "*** (6 chars)" || fields["密码"] != "*** (8 chars)" {
		t.Fatalf("sensitive fields not masked properly: %v", fields)
	}
	stepFields := row["steps"].([]any)[0].(map[string]any)["fields"].(map[string]any)
	if stepFields["password"] != "*** (14 chars)" || stepFields["department"] != "Finance" {
		t.Fatalf("step fields masking mismatch: %v", stepFields)
	}

	tools := registerTools()
	hasMatch := func(query, wantTool string) bool {
		clauses := buildSearchClauses(query)
		joined := strings.Join(strings.Fields(strings.ToLower(query)), "_")
		for _, tool := range tools {
			if tool.Name == wantTool {
				_, ok := scoreToolForQuery(tool, clauses, joined)
				return ok
			}
		}
		return false
	}
	for _, tc := range []struct {
		query, want string
	}{
		{"查看演练报告", "campaign_debrief"},
		{"演练报告", "campaigns_report_json"},
		{"创建受众名单", "audience_prepare_roster"},
		{"垃圾邮件检测", "templates_spam_check"},
		{"内网网段", "settings_geoip_zones_set"},
	} {
		if !hasMatch(tc.query, tc.want) {
			t.Errorf("bilingual search %q did not match expected tool %q", tc.query, tc.want)
		}
	}
}

func TestResourcesAndPromptsCatalog(t *testing.T) {
	resources := listResources()
	if len(resources) < 3 {
		t.Fatalf("expected >= 3 built-in resources, got %d", len(resources))
	}
	for _, r := range resources {
		content, ok := readResource(r.URI)
		if !ok || strings.TrimSpace(content.Text) == "" {
			t.Fatalf("failed to read resource %q", r.URI)
		}
	}
	prompts := listPrompts()
	if len(prompts) < 3 {
		t.Fatalf("expected >= 3 built-in prompts, got %d", len(prompts))
	}
	for _, p := range prompts {
		desc, msgs, ok := getPrompt(p.Name, map[string]string{"theme": "SSO", "campaign_id": "c-1"})
		if !ok || desc == "" || len(msgs) == 0 || msgs[0].Content.Text == "" {
			t.Fatalf("failed to render prompt %q", p.Name)
		}
	}
}

func TestIdempotencyRegistry(t *testing.T) {
	reg := newIdemRegistry()
	fp1 := idemFingerprint("org_units_create", Args{"command_id": "k1", "body": map[string]any{"name": "A"}})
	fp2 := idemFingerprint("org_units_create", Args{"command_id": "k2", "body": map[string]any{"name": "A"}})
	fpDiff := idemFingerprint("org_units_create", Args{"command_id": "k1", "body": map[string]any{"name": "B"}})
	if fp1 != fp2 || fp1 == fpDiff {
		t.Fatalf("fingerprint mismatch: %s / %s / %s", fp1, fp2, fpDiff)
	}
	assertStatus := func(key, fp string, want idemStatus) callToolResult {
		t.Helper()
		res, st := reg.begin(key, fp)
		if st != want {
			t.Fatalf("begin(%q) = %v, want %v", key, st, want)
		}
		return res
	}
	assertStatus("k", fp1, idemProceed)
	assertStatus("k", fp1, idemInFlight)
	reg.abort("k")
	assertStatus("k", fp1, idemProceed)
	reg.finish("k", fp1, callText("err", true, nil))
	assertStatus("k", fp1, idemProceed)
	want := callText(`{"id":"1"}`, false, map[string]any{"id": "1"})
	reg.finish("k", fp1, want)
	if got := assertStatus("k", fp1, idemReplay); got.Content[0].Text != want.Content[0].Text {
		t.Fatalf("replay text = %q, want %q", got.Content[0].Text, want.Content[0].Text)
	}
	assertStatus("k", fpDiff, idemConflict)
	if !requiresSendingEnabled("campaigns_start", Args{}) ||
		!requiresSendingEnabled("campaigns_test_send", Args{}) ||
		requiresSendingEnabled("smtp_accounts_test", Args{"body": map[string]any{"validate_only": true}}) ||
		!mapResponse(200, http.Header{"Content-Type": []string{"application/json"}}, make([]byte, textCap+1)).IsError ||
		!mapResponse(200, http.Header{"Content-Type": []string{"application/octet-stream"}}, make([]byte, binaryCap+1)).IsError {
		t.Fatal("sending gate or oversize cap check failed")
	}
}

func TestMCPAuditV3GuardsAndCompaction(t *testing.T) {
	// P0-3: smtp_pools_test respects validate_only and blocks real test sends when AllowSending is false.
	if !requiresSendingEnabled("smtp_pools_test", Args{"body": map[string]any{"test_email": "victim@example.com"}}) {
		t.Fatal("smtp_pools_test without validate_only must require sending enabled")
	}
	if requiresSendingEnabled("smtp_pools_test", Args{"body": map[string]any{"validate_only": true}}) {
		t.Fatal("smtp_pools_test with validate_only=true must NOT require sending enabled")
	}

	// P0-3: parseArgs must reject duplicate case-folded keys at top level and inside body.
	var poolTestTool Tool
	for _, tool := range registerTools() {
		if tool.Name == "smtp_pools_test" {
			poolTestTool = tool
			break
		}
	}
	if poolTestTool.Name == "" {
		t.Fatal("smtp_pools_test tool not found")
	}
	if _, errResp := parseArgs(poolTestTool, json.RawMessage(`{"pool_id":"p1","validate_only":true,"Validate_Only":false}`)); errResp == nil {
		t.Fatal("expected parseArgs to reject top-level duplicate case-folded keys")
	}
	if _, errResp := parseArgs(poolTestTool, json.RawMessage(`{"pool_id":"p1","body":{"validate_only":true,"VALIDATE_ONLY":false}}`)); errResp == nil {
		t.Fatal("expected parseArgs to reject nested duplicate case-folded keys")
	}

	// P1-22: compactAssetRows handles top-level []any responses (e.g. GET /api/smtp-pools) and computes member_count.
	rawPools := []any{
		map[string]any{"id": "pool-1", "name": "Primary", "strategy": "failover", "members": []any{map[string]any{"id": "m1"}, map[string]any{"id": "m2"}}},
	}
	compact := compactAssetRows(rawPools, []string{"id", "name", "strategy", "member_count"})
	if compact["total"] != 1 {
		t.Fatalf("compact total = %v, want 1", compact["total"])
	}
	items, ok := compact["items"].([]map[string]any)
	if !ok || len(items) != 1 || items[0]["member_count"] != 2 {
		t.Fatalf("compact items mismatch: %#v", compact["items"])
	}
}

func TestMCPRateLimiterDoesNotSelfEvictAtCapacity(t *testing.T) {
	srv := New(nil, "/manage")
	// Fill ipLimiter and limiter to capacity with distinct keys.
	for i := 0; i < srv.ipLimiter.Cap()+5; i++ {
		_ = srv.ipRateLimited("198.51.100." + string(rune('a'+i%26)) + ":" + string(rune('A'+i/26)))
	}
	for i := 0; i < srv.limiter.Cap()+5; i++ {
		_ = srv.rateLimited("tok-fill-" + string(rune('a'+i%26)) + "-" + string(rune('A'+i/26)))
	}

	// A brand-new abusive IP must accumulate hits instead of being self-evicted on its first request.
	hitLimit := false
	for i := 0; i < ipRateMax+5; i++ {
		if srv.ipRateLimited("203.0.113.99") {
			hitLimit = true
			break
		}
	}
	if !hitLimit {
		t.Fatal("ipRateLimited failed to enforce limit when map was at capacity (self-eviction regression)")
	}

	// Same for token rate limiter.
	tokHitLimit := false
	for i := 0; i < rateMax+5; i++ {
		if srv.rateLimited("tok-abuser") {
			tokHitLimit = true
			break
		}
	}
	if !tokHitLimit {
		t.Fatal("rateLimited failed to enforce limit when map was at capacity (self-eviction regression)")
	}
}
