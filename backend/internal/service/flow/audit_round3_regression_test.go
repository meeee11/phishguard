package flow

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	domainflow "fishtool/internal/domain/flow"
	"fishtool/internal/redact"
	"fishtool/internal/store"
	"fishtool/pkg/i18n"
)

// R3-06: emailBlocked must suppress writeEvent, decision_http, ProcessTrigger, and RenderPage page_load.
func TestEmailBlockedSuppressesEventsAndDecisionHTTP(t *testing.T) {
	ctx := context.Background()
	eng, st := openAuditRound2FlowEnv(t)
	eng.SetEmailBlocker(func(email string) bool { return strings.EqualFold(email, "blocked@x.test") })

	acc, _ := st.CreateSMTPAccount(ctx, store.SMTPAccount{Name: "a", Host: "127.0.0.1", Port: 25, TLSMode: "none", FromAddress: "a@x.test", Status: "active"})
	tpl, _ := st.CreateEmailTemplate(ctx, store.EmailTemplate{Name: "t", Subject: "s", HTMLBody: "<p>hi</p>", Status: "active"})
	site, _ := st.CreateSiteService(ctx, store.SiteService{Name: "s", ServingMode: "port", BindAddr: "127.0.0.1", Port: 18120, Scheme: "http", PublicURL: "http://127.0.0.1:18120"})
	camp, _ := st.CreateCampaign(ctx, store.Campaign{Name: "blk", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID, SiteServiceID: site.ID, Status: "running"})
	_, _ = st.AddTargets(ctx, camp.ID, []string{"blocked@x.test"})
	targets, _, _ := st.ListTargets(ctx, camp.ID, 1, 10)

	sc, _ := st.CreateScenario(ctx, store.Scenario{
		Name: "blk-sc", Status: "active",
		Config: domainflow.ScenarioConfig{DecisionHosts: []string{"decision.example.com"}},
	})
	p1, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "step1", PageType: "form", HTMLContent: "<form/>", Status: "active"})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID: sc.ID, FromPageID: p1.ID, TriggerType: string(domainflow.TriggerButtonClick),
		ActionType: string(domainflow.ActionPipeline),
		ActionConfig: `{"steps":[` +
			`{"type":"decision_http","url":"https://decision.example.com/check","method":"POST","field_map":{"u":"$target.email"}},` +
			`{"type":"end_flow","path":"step1"}` +
			`]}`,
	})

	validateCalled := 0
	eng.ValidateURL = func(string) error { validateCalled++; return nil }

	_, sess, err := eng.CreateSessionWithToken(ctx, "tokblk1234567890", sc.ID, camp.ID, targets[0].ID, p1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.ProcessTrigger(ctx, i18n.EN, &sess, p1, string(domainflow.TriggerButtonClick), map[string]string{}); err != nil {
		t.Fatalf("ProcessTrigger: %v", err)
	}
	if validateCalled != 0 {
		t.Fatalf("decision_http was executed for blocked email (validateCalled=%d)", validateCalled)
	}
	events, _, err := st.ListCampaignEvents(ctx, camp.ID, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if ev.EventType == "flow_completed" || ev.EventType == "education_opened" {
			t.Fatalf("blocked email wrote %q event into campaign_events", ev.EventType)
		}
	}
}

// R3-12: Stale session cache put must be rejected after shard epoch bumps on Delete/Set.
func TestSessionCacheEpochRejectsStalePut(t *testing.T) {
	cache := newSessionCache(time.Minute, time.Hour)
	defer cache.stop()

	hash := TokenHash("tok-epoch-test")
	ep := cache.shardEpoch(hash)
	// Simulate concurrent finishSession deleting the key and bumping epoch.
	cache.Delete(hash)
	stale := store.FlowSession{ID: "s1", PageTokenHash: hash, Status: "active"}
	cache.putEntryIfEpoch(hash, sessionEntry{session: &stale, expiresAt: time.Now().Add(time.Minute)}, true, ep)
	if fs, _, hit := cache.getState(hash); hit || fs != nil {
		t.Fatalf("stale put resurrected deleted session: hit=%v fs=%+v", hit, fs)
	}
}

// R3-13: executeDecisionHTTP checks decisionBreaker before URL/DNS validation.
func TestDecisionHTTPChecksBreakerBeforeValidateURL(t *testing.T) {
	eng, _ := openAuditRound2FlowEnv(t)
	validateCalls := 0
	eng.ValidateURL = func(string) error {
		validateCalls++
		return errors.New("dns timeout")
	}
	scCfg := domainflow.ScenarioConfig{DecisionHosts: []string{"slow.example.com"}}
	step := domainflow.PipelineStep{Type: "decision_http", URL: "https://slow.example.com/check", Method: "POST"}

	for i := 0; i < decisionBreakerThreshold; i++ {
		_ = eng.executeDecisionHTTP(context.Background(), scCfg, step, &varLookup{})
	}
	before := validateCalls
	res := eng.executeDecisionHTTP(context.Background(), scCfg, step, &varLookup{})
	if res["error"] != "circuit_open" {
		t.Fatalf("expected circuit_open after %d failures, got %+v", decisionBreakerThreshold, res)
	}
	if validateCalls != before {
		t.Fatalf("ValidateURL was called (%d -> %d) while circuit breaker was open", before, validateCalls)
	}
}

// R3-32: Condition compiler strict coercions and edge cases.
func TestConditionCompilerRound3EdgeCases(t *testing.T) {
	vars := &varLookup{maps: [8]map[string]string{
		nsInput: {"a": "", "d": " 2026-06-15 "},
	}}
	for _, tc := range []struct {
		name string
		raw  string
		want bool
	}{
		{"invalid_length_eq_fails_closed", `{"field":"$input.a","op":"length_eq","value":"abc"}`, false},
		{"not_in_non_array_fails_closed", `{"field":"$input.a","op":"not_in","value":"not-an-array"}`, false},
		{"empty_not_group_fails_closed", `{"logic":"not","rules":[]}`, false},
		{"unknown_empty_logic_fails_closed", `{"logic":"xor","rules":[]}`, false},
		{"uppercase_logic_supported", `{"logic":"AND","rules":[{"field":"$input.a","op":"is_empty"}]}`, true},
		{"date_with_whitespace", `{"field":"$input.d","op":"date_after","value":" 2026-06-01 "}`, true},
	} {
		ce := compileExpressionJSON(tc.raw)
		if got := ce != invalidExpr && ce.eval(vars); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// R3-33: Word-boundary short sensitive tokens and set_var literal constants.
func TestSensitiveFieldWordBoundariesAndLiteralSetVar(t *testing.T) {
	if redact.IsSensitiveField("shipping_address") || redact.IsSensitiveField("opinion") {
		t.Fatal("expected shipping_address and opinion NOT to match sensitive field tokens")
	}
	for _, wantSensitive := range []string{"pin", "user_pin", "sms_otp", "card_cvv", "mfa_code", "$input.password"} {
		if !redact.IsSensitiveField(wantSensitive) {
			t.Errorf("expected %q to be classified as sensitive", wantSensitive)
		}
	}
	if err := domainflow.ValidatePipelineStep(domainflow.PipelineStep{Type: "set_var", Key: "stage", Value: "otp_sent"}); err != nil {
		t.Fatalf("literal set_var value 'otp_sent' should be allowed, got: %v", err)
	}
	if err := domainflow.ValidatePipelineStep(domainflow.PipelineStep{Type: "set_var", Key: "stage", Value: "$input.password"}); err == nil {
		t.Fatal("expected set_var copying $input.password to be rejected")
	}
}

// R3-35: SimulateSandbox skips RenderPage after non-redirecting alert/feedback and
// returns ErrNoPublishedSnapshot when UsePublished is true without a snapshot.
func TestSimulateSandboxNonRedirectAndMissingSnapshot(t *testing.T) {
	ctx := context.Background()
	eng, st := openAuditRound2FlowEnv(t)

	sc, _ := st.CreateScenario(ctx, store.Scenario{Name: "sb-sc", Status: "active"})
	p1, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID: sc.ID, Path: "login", PageType: "form",
		ConfigJSON: `{"submit_policy":"allow_retry","max_submits":3}`, HTMLContent: "<form/>", Status: "active",
	})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID: sc.ID, FromPageID: p1.ID, TriggerType: string(domainflow.TriggerFormSubmit),
		ActionType: string(domainflow.ActionFeedback), ActionConfig: `{"message":"try again","feedback_mode":"inline"}`,
	})

	if _, err := eng.SimulateSandbox(ctx, sc.ID, SandboxRequest{UsePublished: true}); !errors.Is(err, ErrNoPublishedSnapshot) {
		t.Fatalf("UsePublished without snapshot err = %v, want ErrNoPublishedSnapshot", err)
	}
	res, err := eng.SimulateSandbox(ctx, sc.ID, SandboxRequest{
		PageID: p1.ID, TriggerType: string(domainflow.TriggerFormSubmit),
		FormData: map[string]string{"user": "alice"}, VisitedPages: []string{"/login"},
	})
	if err != nil {
		t.Fatalf("SimulateSandbox: %v", err)
	}
	if len(res.VisitedPages) != 1 {
		t.Fatalf("non-redirecting feedback inflated visited_pages: %v", res.VisitedPages)
	}
}

// R3-36: substituteLayoutVars avoids sentinel collisions and assemblePageHTML preserves ThemeCSS without </head>.
func TestLayoutVarsSentinelFreeAndThemeCSSFallback(t *testing.T) {
	layout := `<div>{{.target.Name}}</div><main>{{.content}}</main>`
	got := substituteLayoutVars(layout, map[string]string{"target.Name": "\x00PG_CONTENT\x00"})
	if !strings.Contains(got, "<main>{{.content}}</main>") || strings.Count(got, "{{.content}}") != 1 {
		t.Fatalf("substituteLayoutVars corrupted content placeholder: %q", got)
	}
	sc := store.Scenario{LayoutHTML: `<body>{{.content}}</body>`, ThemeCSS: `.box{color:red}`}
	page := store.ScenarioPage{Title: "T"}
	assembled := assemblePageHTML(sc, page, "<p>ok</p>")
	if !strings.Contains(assembled, "<style>.box{color:red}</style>") {
		t.Fatalf("ThemeCSS was dropped when LayoutHTML lacked </head>: %q", assembled)
	}
}
