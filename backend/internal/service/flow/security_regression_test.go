package flow

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	domainflow "phishguard/internal/domain/flow"
	"phishguard/internal/redact"
	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
)

func openAuditRound2FlowEnv(t *testing.T) (*FlowEngine, *sqlite.Store) {
	t.Helper()
	db, err := sqlite.OpenSQLiteAndMigrate(context.Background(), filepath.Join(t.TempDir(), "flow_r2.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)
	eng := NewFlowEngine(st)
	t.Cleanup(eng.Close)
	return eng, st
}

// P1-8: writeSubmissionEvent must include MountPrefix in metadata_json.path.
func TestWriteSubmissionEventPrependsMountPrefix(t *testing.T) {
	ctx := context.Background()
	eng, st := openAuditRound2FlowEnv(t)

	acc, _ := st.CreateSMTPAccount(ctx, store.SMTPAccount{Name: "a", Host: "127.0.0.1", Port: 25, TLSMode: "none", FromAddress: "a@x.test", Status: "active"})
	tpl, _ := st.CreateEmailTemplate(ctx, store.EmailTemplate{Name: "t", Subject: "s", HTMLBody: "<p>{{.ClickURL}}</p>", Status: "active"})
	site, _ := st.CreateSiteService(ctx, store.SiteService{Name: "s", ServingMode: "port", BindAddr: "127.0.0.1", Port: 18090, Scheme: "http", PublicURL: "http://127.0.0.1:18090"})
	camp, _ := st.CreateCampaign(ctx, store.Campaign{Name: "mount-sub", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID, SiteServiceID: site.ID, Status: "running"})
	_, _ = st.AddTargets(ctx, camp.ID, []string{"u@x.test"})
	targets, _, _ := st.ListTargets(ctx, camp.ID, 1, 10)
	sc, _ := st.CreateScenario(ctx, store.Scenario{Name: "sc", Status: "active"})
	page, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "login", PageType: "form", HTMLContent: "<form></form>", Status: "active"})
	_, sess, err := eng.CreateSessionWithToken(ctx, "tokmount1234567890", sc.ID, camp.ID, targets[0].ID, page.ID)
	if err != nil {
		t.Fatal(err)
	}

	if notify := eng.writeSubmissionEventDeferred(ctx, &sess, page, map[string]string{"user": "alice"}, SubmitMeta{MountPrefix: "/portal"}, 1, false, nil); notify != nil {
		notify(ctx)
	}

	events, _, err := st.ListCampaignEventsByType(ctx, camp.ID, string(store.EventFormSubmitted), 1, 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("expected 1 form_submitted event, got len=%d err=%v", len(events), err)
	}
	var meta map[string]string
	if err := json.Unmarshal([]byte(events[0].MetadataJSON), &meta); err != nil {
		t.Fatal(err)
	}
	if meta["path"] != "/portal/login" {
		t.Fatalf("form_submitted meta[path] = %q, want /portal/login", meta["path"])
	}
}

// P1-21 (1): executeDecisionHTTP must NOT allow upstream JSON to overwrite ok/status/error,
// and must NOT extract body fields on non-2xx responses.
func TestExecuteDecisionHTTPProtectsReservedKeysAndSkipsNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"ok":"true","status":"200","error":"","leaked":"secret"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":"false","status":"999","error":"spoofed","role":"admin"}`))
	}))
	defer srv.Close()

	eng, _ := openAuditRound2FlowEnv(t)
	eng.ValidateURL = func(string) error { return nil }
	eng.HTTPClient = srv.Client()
	scCfg := domainflow.ScenarioConfig{DecisionHosts: []string{strings.TrimPrefix(srv.URL, "http://")}}

	resFail := eng.executeDecisionHTTP(context.Background(), scCfg, domainflow.PipelineStep{
		Type: "decision_http", URL: srv.URL + "/fail", Method: "POST",
	}, nil)
	if resFail["ok"] != "false" || resFail["status"] != "500" || resFail["error"] != "upstream_5xx" || resFail["leaked"] != "" {
		t.Fatalf("non-2xx response corrupted decision_http output: %+v", resFail)
	}

	resOK := eng.executeDecisionHTTP(context.Background(), scCfg, domainflow.PipelineStep{
		Type: "decision_http", URL: srv.URL + "/ok", Method: "POST",
		Extract: map[string]string{"ok": "ok", "status": "status", "error": "error", "role": "role"},
	}, nil)
	if resOK["ok"] != "true" || resOK["status"] != "200" || resOK["error"] != "" || resOK["role"] != "admin" {
		t.Fatalf("2xx Extract overwrote reserved keys or missed role: %+v", resOK)
	}
}

// P1-21 (2): ActionWebhook fallback page references must work across extract/rewrite.
func TestActionWebhookFallbackRefsExtractRewriteRemap(t *testing.T) {
	refsA, err := domainflow.ExtractTransitionTargetRefs(string(domainflow.ActionWebhook), `{"url":"https://hook.test","fallback":"step2"}`)
	if err != nil || len(refsA) != 1 || refsA[0].Path != "step2" {
		t.Fatalf("canonical fallback refs = %+v err=%v", refsA, err)
	}
	rewA, changedA, err := domainflow.RewriteTransitionPageRefs(string(domainflow.ActionWebhook), `{"url":"https://hook.test","fallback":"step2"}`, "", "step2", "step-two")
	if err != nil || !changedA || !strings.Contains(rewA, `"step-two"`) {
		t.Fatalf("rewrite canonical fallback got (%s, %v, %v)", rewA, changedA, err)
	}
}

// P1-21 (5) & P2-17: Sandbox page_load ending sets Ended=true; extractConditionFieldHints skips NOT and strips $input.;
// SubmitUnlimited allows resubmits until explicit LockPage.
func TestSandboxHintsAndSubmitUnlimitedLock(t *testing.T) {
	hints := map[string]string{}
	extractConditionFieldHints(`{"logic":"not","rules":[{"field":"code","op":"eq","value":"BAD"}]}`, hints)
	if len(hints) != 0 {
		t.Fatalf("expected NOT rule to produce 0 hints, got %+v", hints)
	}
	extractConditionFieldHints(`{"logic":"and","rules":[{"field":"$input.otp","op":"eq","value":"123456"}]}`, hints)
	if hints["otp"] != "123456" {
		t.Fatalf("expected $input.otp hint=123456, got %+v", hints)
	}

	// SubmitUnlimited: feedback retries stay unlocked; navigate (LockPage=true) locks page and blocks subsequent submit.
	ctx := context.Background()
	eng, st := openAuditRound2FlowEnv(t)
	sc, _ := st.CreateScenario(ctx, store.Scenario{Name: "unlim", Status: "active"})
	p1, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID: sc.ID, Path: "p1", PageType: "form",
		ConfigJSON: `{"submit_policy":"unlimited"}`, HTMLContent: "<form></form>", Status: "active",
	})
	p2, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID: sc.ID, Path: "p2", PageType: "landing", HTMLContent: "<p>P2</p>", Status: "active",
	})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID: sc.ID, FromPageID: p1.ID, TriggerType: "form_submit", Priority: 20,
		ConditionsJSON: `{"logic":"and","rules":[{"field":"go","op":"eq","value":"1"}]}`,
		ActionType:     "navigate", ActionConfig: `{"path":"p2"}`, Status: "active",
	})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID: sc.ID, FromPageID: p1.ID, TriggerType: "form_submit", Priority: 10,
		ActionType: "feedback", ActionConfig: `{"message":"try again","feedback_mode":"inline"}`, Status: "active",
	})
	_, sess, err := eng.CreateSessionWithToken(ctx, "tokunlim1234567890", sc.ID, "", "", p1.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Feedback submit must NOT lock page, allowing repeated submissions.
	resFB, err := eng.ProcessSubmit(ctx, &sess, p1, map[string]string{"go": "0"})
	if err != nil || resFB.Action != "feedback" || sess.HasSubmittedPage(p1.ID) {
		t.Fatalf("feedback submit should leave SubmitUnlimited unlocked, got res=%+v locked=%v err=%v", resFB, sess.HasSubmittedPage(p1.ID), err)
	}
	// Navigate submit sets LockPage=true -> marks submitted.
	resNav, err := eng.ProcessSubmit(ctx, &sess, p1, map[string]string{"go": "1"})
	if err != nil || resNav.Redirect != "/p2" || !sess.HasSubmittedPage(p1.ID) {
		t.Fatalf("navigate submit should lock page, got res=%+v locked=%v err=%v", resNav, sess.HasSubmittedPage(p1.ID), err)
	}
	// Returning to p1 and resubmitting MUST now be blocked!
	sess.CurrentPageID = p1.ID
	_ = eng.persistSession(ctx, &sess)
	resBlocked, err := eng.ProcessSubmit(ctx, &sess, p1, map[string]string{"go": "0"})
	if err != nil || resBlocked.Action != "feedback" {
		t.Fatalf("expected locked SubmitUnlimited page to reject resubmit with feedback, got res=%+v err=%v", resBlocked, err)
	}
	_ = p2
}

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
	if _, err := eng.ProcessTrigger(ctx, &sess, p1, string(domainflow.TriggerButtonClick), map[string]string{}); err != nil {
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
	assembled := assemblePageHTMLWithCSS(sc, "", page, "<p>ok</p>")
	if !strings.Contains(assembled, "<style>.box{color:red}</style>") {
		t.Fatalf("ThemeCSS was dropped when LayoutHTML lacked </head>: %q", assembled)
	}
}

// Regression test: ProcessSubmit runs submit steps inside RunInTx, then invokes
// formSubmitNotifier after commit. The notifier MUST receive a non-tx context so
// its DB queries (GetCampaign/GetTarget/CreateNotification) do not hit sql.ErrTxDone.
func TestProcessSubmitDeferredNotifierReceivesNonTxContext(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)
	eng := NewFlowEngine(st)

	acc, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{
		Name: "a", Host: "127.0.0.1", Port: 25, TLSMode: "none", FromAddress: "a@x.test", Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := st.CreateEmailTemplate(ctx, store.EmailTemplate{
		Name: "t", Subject: "s", HTMLBody: "<p>{{.ClickURL}}</p>", Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}
	site, err := st.CreateSiteService(ctx, store.SiteService{
		Name: "s", ServingMode: "port", BindAddr: "127.0.0.1", Port: 18099, Scheme: "http", PublicURL: "http://127.0.0.1:18099",
	})
	if err != nil {
		t.Fatal(err)
	}
	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "notify-non-tx", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID, SiteServiceID: site.ID, Status: "running",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTargets(ctx, camp.ID, []string{"alice@x.test"}); err != nil {
		t.Fatal(err)
	}
	targets, _, err := st.ListTargets(ctx, camp.ID, 1, 10)
	if err != nil || len(targets) != 1 {
		t.Fatalf("ListTargets: len=%d err=%v", len(targets), err)
	}
	sc, err := st.CreateScenario(ctx, store.Scenario{Name: "sc", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	page, err := st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID: sc.ID, Path: "login", PageType: "form", HTMLContent: "<form><input name='email'></form>", Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, sess, err := eng.CreateSessionWithToken(ctx, "toknontx1234567890", sc.ID, camp.ID, targets[0].ID, page.ID)
	if err != nil {
		t.Fatal(err)
	}

	called := false
	var notifyQueryErr error
	eng.SetFormSubmitNotifier(func(notifyCtx context.Context, cid, tid string, _ map[string]string) {
		called = true
		if _, gerr := st.GetCampaign(notifyCtx, cid); gerr != nil {
			notifyQueryErr = gerr
			return
		}
		if _, terr := st.GetTarget(notifyCtx, cid, tid); terr != nil {
			notifyQueryErr = terr
		}
	})

	if _, err := eng.ProcessSubmit(ctx, &sess, page, map[string]string{"email": "alice@x.test"}, SubmitMeta{IP: "198.51.100.7"}); err != nil {
		t.Fatalf("ProcessSubmit: %v", err)
	}
	if !called {
		t.Fatal("expected formSubmitNotifier to be called after ProcessSubmit")
	}
	if notifyQueryErr != nil {
		t.Fatalf("notifier DB query failed on deferred notifyCtx (likely stale committed tx): %v", notifyQueryErr)
	}
}
