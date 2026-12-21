package flow

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	domainflow "fishtool/internal/domain/flow"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/store"
	"fishtool/internal/store/sqlite"
	"fishtool/pkg/contract"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

func noErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newRuntimeEngine(t *testing.T) (*FlowEngine, *sqlite.Store) {
	t.Helper()
	db, err := sqlite.OpenSQLiteAndMigrate(context.Background(), filepath.Join(t.TempDir(), "runtime.db"))
	noErr(t, err)
	t.Cleanup(func() { _ = db.Close() })
	eng := NewFlowEngine(sqlite.New(db), nil)
	t.Cleanup(eng.Close)
	return eng, eng.Store.(*sqlite.Store)
}

func addCampaignTarget(t *testing.T, st *sqlite.Store, email string) (store.Campaign, store.CampaignTarget) {
	t.Helper()
	ctx := context.Background()
	c, err := st.CreateCampaign(ctx, store.Campaign{Name: "c-" + email})
	noErr(t, err)
	_, err = st.AddTargets(ctx, c.ID, []string{email})
	noErr(t, err)
	targets, _, err := st.ListTargets(ctx, c.ID, 1, 10)
	if err != nil || len(targets) != 1 {
		t.Fatalf("targets=%v err=%v", targets, err)
	}
	return c, targets[0]
}

func startSessionAt(t *testing.T, eng *FlowEngine, tok, scID, pageID, cID, tID string) store.FlowSession {
	t.Helper()
	ctx := context.Background()
	_, s, err := eng.CreateSessionWithToken(ctx, tok, scID, cID, tID)
	noErr(t, err)
	s.CurrentPageID = pageID
	s, err = eng.Store.UpdateFlowSession(ctx, s)
	noErr(t, err)
	eng.Cache.Set(s.PageTokenHash, &s)
	return s
}

func TestRuntimeSubmitDedupRetryWebhookAndRender(t *testing.T) {
	eng, st := newRuntimeEngine(t)
	ctx := context.Background()

	var hookHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hookHits.Add(1); w.WriteHeader(http.StatusOK) }))
	defer srv.Close()
	eng.ValidateURL, eng.HTTPClient = func(string) error { return nil }, srv.Client()

	// Concurrent submit dedup + tracking token linking.
	sc, _ := st.CreateScenario(ctx, store.Scenario{Name: "dedup", AccessPolicy: "open"})
	pForm, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "form", Title: "Form", PageType: "form"})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{ScenarioID: sc.ID, FromPageID: pForm.ID, TriggerType: "form_submit", ConditionsJSON: `{}`, ActionType: "alert", ActionConfig: `{"message":"ok"}`})
	camp, tgt := addCampaignTarget(t, st, "user@example.test")
	tok, _ := st.CreateTrackingToken(ctx, store.TrackingToken{CampaignID: camp.ID, TargetID: tgt.ID, TokenHash: TokenHash("j-tok"), TokenType: "page"})
	sess := startSessionAt(t, eng, "j-tok", sc.ID, pForm.ID, camp.ID, tgt.ID)
	s1, s2 := sess, sess
	var wg sync.WaitGroup
	resCh := make(chan *TransitionResult, 2)
	for _, s := range []*store.FlowSession{&s1, &s2} {
		wg.Add(1)
		go func(fs *store.FlowSession) {
			defer wg.Done()
			r, err := eng.ProcessSubmit(ctx, i18n.ZH, fs, pForm, map[string]string{"email": "user@example.test"})
			if err != nil {
				t.Errorf("submit err: %v", err)
			}
			resCh <- r
		}(s)
	}
	wg.Wait()
	close(resCh)
	dups := 0
	for r := range resCh {
		if r.Message.Key == contract.FlowAlertDuplicateSubmit {
			dups++
		}
	}
	if events, total, _ := st.ListCampaignEvents(ctx, camp.ID, 1, 10); dups != 1 || total != 1 || events[0].TokenID != tok.ID {
		t.Fatalf("dedup/token failed: dups=%d total=%d events=%+v", dups, total, events)
	}

	// allow_retry + inline feedback + RenderPage HTML escape + webhook + end_flow completion.
	sc2, _ := st.CreateScenario(ctx, store.Scenario{Name: "retry", AccessPolicy: "visited_or_current"})
	p1, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc2.ID, Path: "verify", Title: "Verify", PageType: "form", ConfigJSON: `{"submit_policy":"allow_retry","max_submits":3}`})
	p2, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc2.ID, Path: "done", Title: "Done", PageType: "static", HTMLContent: `<p>{{.flow.code}}</p>`})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID: sc2.ID, FromPageID: p1.ID, TriggerType: "form_submit", TriggerConfig: `{"form_id":"f1"}`, Priority: 20,
		ConditionsJSON: `{"logic":"and","rules":[{"field":"$flow.page_submit_count","op":"eq","value":"1"}]}`,
		ActionType:     "feedback", ActionConfig: `{"message":"retry","feedback_mode":"inline","clear_fields":["code"],"focus_field":"code","delay_ms":200}`,
	})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{ScenarioID: sc2.ID, FromPageID: p1.ID, TriggerType: "form_submit", TriggerConfig: `{"form_id":"f1"}`, ConditionsJSON: `{}`, Priority: 10, ActionType: "webhook", ActionConfig: `{"url":"` + srv.URL + `","fallback":"/done"}`})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{ScenarioID: sc2.ID, FromPageID: p2.ID, TriggerType: "auto_timer", ConditionsJSON: `{}`, ActionType: "end_flow"})
	rs := startSessionAt(t, eng, "retry-tok", sc2.ID, p1.ID, "", "")
	if r1, err := eng.ProcessSubmit(ctx, i18n.ZH, &rs, p1, map[string]string{"code": "<b>1</b>"}, SubmitMeta{FormID: "f1"}); err != nil || r1.Render(i18n.ZH).FeedbackMode != "inline" || rs.HasSubmittedPage(p1.ID) {
		t.Fatalf("attempt 1 failed: res=%+v err=%v", r1, err)
	}
	if r2, err := eng.ProcessSubmit(ctx, i18n.ZH, &rs, p1, map[string]string{"code": "<script>x</script>"}, SubmitMeta{FormID: "f1"}); err != nil || r2.Redirect != "/done" || !rs.HasSubmittedPage(p1.ID) {
		t.Fatalf("attempt 2 failed: res=%+v err=%v", r2, err)
	}
	if htmlOut, err := eng.RenderPage(ctx, i18n.ZH, &rs, p2, nil); err != nil || !strings.Contains(htmlOut, "&lt;script&gt;x&lt;/script&gt;") {
		t.Fatalf("RenderPage escaping failed: err=%v html=%s", err, htmlOut)
	}
	_, err := eng.ProcessTrigger(ctx, i18n.ZH, &rs, p2, "auto_timer", nil)
	noErr(t, err)
	if _, err := eng.GetSession(ctx, "retry-tok"); !errors.Is(err, ErrSessionInactive) {
		t.Fatalf("want ErrSessionInactive, got %v", err)
	}
	for deadline := time.Now().Add(2 * time.Second); hookHits.Load() == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
	}
	if hookHits.Load() == 0 {
		t.Fatal("webhook was not delivered")
	}
	var nilRes *TransitionResult
	alertRes := &TransitionResult{Action: "alert", Message: msg.M(contract.FlowAlertDuplicateSubmit, nil)}
	if nilRes.Render(i18n.EN).Message != "" || alertRes.Render(i18n.ZH).Message == alertRes.Render(i18n.EN).Message || alertRes.Render(i18n.EN).Message == "" {
		t.Fatal("TransitionResult.Render check failed")
	}
}

func TestRuntimePipelineDecisionSnapshotCycleAndBlockedEmail(t *testing.T) {
	eng, st := newRuntimeEngine(t)
	ctx := context.Background()

	// Pipeline: set_var + decision_http + $check.* branching + {{.var.*}}.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		route := "retry"
		if body["code"] == "OK" {
			route = "vip"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"route": route}})
	}))
	defer srv.Close()
	eng.ValidateURL = func(string) error { return nil }
	eng.HTTPClient = srv.Client()
	u, _ := url.Parse(srv.URL)

	sc, _ := st.CreateScenario(ctx, store.Scenario{Name: "pipe", AccessPolicy: "open", Config: domainflow.ScenarioConfig{DecisionHosts: []string{u.Host}}})
	p1, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "check", Title: "Check", PageType: "form", ConfigJSON: `{"submit_policy":"allow_retry","max_submits":3}`})
	pVip, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "vip", Title: "VIP", PageType: "static", HTMLContent: `<p>{{.var.stage}}</p>`})
	pipeBytes, _ := json.Marshal(domainflow.ActionConfig{Steps: []domainflow.PipelineStep{
		{Type: "set_var", Key: "stage", Value: "checked"},
		{Type: "decision_http", URL: srv.URL + "/d", Method: "POST", FieldMap: map[string]string{"code": "$input.code"}, Extract: map[string]string{"route": "data.route"}},
		{Type: "navigate", When: json.RawMessage(`{"logic":"and","rules":[{"field":"$check.route","op":"eq","value":"vip"}]}`), TargetPageID: pVip.ID, Path: "vip"},
		{Type: "feedback", Message: "bad", FeedbackMode: domainflow.FeedbackInline},
	}})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{ScenarioID: sc.ID, FromPageID: p1.ID, TriggerType: "form_submit", ActionType: "pipeline", ActionConfig: string(pipeBytes)})

	ps := startSessionAt(t, eng, "pipe-tok", sc.ID, p1.ID, "", "")
	if res, err := eng.ProcessSubmit(ctx, i18n.ZH, &ps, p1, map[string]string{"code": "NO"}); err != nil || res.Render(i18n.ZH).Message != "bad" || ps.GetFlowVars()["stage"] != "checked" {
		t.Fatalf("pipeline branch 1 failed: res=%+v err=%v vars=%v", res, err, ps.GetFlowVars())
	}
	if res, err := eng.ProcessSubmit(ctx, i18n.ZH, &ps, p1, map[string]string{"code": "OK"}); err != nil || res.Redirect != "/vip" {
		t.Fatalf("pipeline branch 2 failed: res=%+v err=%v", res, err)
	}
	if out, err := eng.RenderPage(ctx, i18n.ZH, &ps, pVip, nil); err != nil || !strings.Contains(out, "<p>checked</p>") {
		t.Fatalf("pipeline var render failed: err=%v out=%s", err, out)
	}

	// Published snapshot isolation + $env.device_type mobile page_load + button_click action.
	scSnap, _ := st.CreateScenario(ctx, store.Scenario{Name: "snap", AccessPolicy: "open"})
	pA, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: scSnap.ID, Path: "a", Title: "A", PageType: "static", HTMLContent: "<p>v1</p>"})
	pMob, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: scSnap.ID, Path: "mob", Title: "Mob", PageType: "static"})
	trMob, _ := st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID: scSnap.ID, FromPageID: pA.ID, TriggerType: "page_load",
		ConditionsJSON: `{"logic":"and","rules":[{"field":"$env.device_type","op":"eq","value":"mobile"}]}`, ActionType: "navigate", ActionConfig: `{"path":"mob"}`,
	})
	trBtn, _ := st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID: scSnap.ID, FromPageID: pMob.ID, TriggerType: "button_click", TriggerConfig: `{"action":"ack"}`, ActionType: "landing", ActionConfig: `{"path":"a"}`,
	})
	scSnap.Config.PublishMode, scSnap.Config.PublishedVersion, scSnap.EntryPageID = domainflow.PublishModeSnapshot, 1, pA.ID
	scSnap, _ = st.UpdateScenario(ctx, scSnap)
	_ = st.SaveScenarioPublishedSnapshot(ctx, scSnap.ID, domainflow.ScenarioPublishedSnapshot{
		Version: 1, Scenario: scSnap, Pages: []store.ScenarioPage{pA, pMob}, Transitions: []store.ScenarioTransition{trMob, trBtn},
	})
	pA.HTMLContent = "<p>v2-draft</p>"
	_, _ = st.UpdateScenarioPage(ctx, pA)
	eng.InvalidateScenarioCache()
	if rt, err := eng.RuntimePageByPath(ctx, scSnap.ID, "a"); err != nil || rt.HTMLContent != "<p>v1</p>" {
		t.Fatalf("snapshot isolation failed: err=%v html=%q", err, rt.HTMLContent)
	}
	ms := startSessionAt(t, eng, "mob-tok", scSnap.ID, pA.ID, "", "")
	var redir *RedirectRequiredError
	if _, err := eng.RenderPage(ctx, i18n.ZH, &ms, pA, nil, RenderOptions{Meta: SubmitMeta{UserAgent: "iPhone Mobile"}}); !errors.As(err, &redir) || redir.URL != "/mob" {
		t.Fatalf("expected mobile redirect /mob, got %v", err)
	}
	if ok, decl, err := eng.ButtonClickAllowedFor(ctx, scSnap.ID, pMob.ID, "ack", ""); err != nil || !ok || !decl {
		t.Fatalf("ButtonClickAllowedFor = (%v,%v,%v)", ok, decl, err)
	}
	if res, err := eng.ProcessTrigger(ctx, i18n.ZH, &ms, pMob, "button_click", map[string]string{"action": "ack"}); err != nil || res.Redirect != "/a" {
		t.Fatalf("button_click ack failed: res=%+v err=%v", res, err)
	}

	// Page-load cycle protection (A -> B -> A) + drop event recorded.
	scLoop, _ := st.CreateScenario(ctx, store.Scenario{Name: "loop", AccessPolicy: "open"})
	pL1, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: scLoop.ID, Path: "l1", Title: "L1", PageType: "static"})
	pL2, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: scLoop.ID, Path: "l2", Title: "L2", PageType: "static"})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{ScenarioID: scLoop.ID, FromPageID: pL1.ID, TriggerType: "page_load", ActionType: "navigate", ActionConfig: `{"path":"l2"}`})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{ScenarioID: scLoop.ID, FromPageID: pL2.ID, TriggerType: "page_load", ActionType: "navigate", ActionConfig: `{"path":"l1"}`})
	cLoop, tLoop := addCampaignTarget(t, st, "loop@example.test")
	ls := startSessionAt(t, eng, "loop-tok", scLoop.ID, pL1.ID, cLoop.ID, tLoop.ID)
	if _, err := eng.RenderPage(ctx, i18n.ZH, &ls, pL1, nil); !errors.As(err, &redir) || redir.URL != "/l2" {
		t.Fatalf("L1->L2 expected redirect to /l2, got %v", err)
	}
	// L2->L1 immediately closes the L1->L2->L1 cycle and breaks without bouncing back to L1.
	if html, err := eng.RenderPage(ctx, i18n.ZH, &ls, pL2, nil); err != nil || html == "" {
		t.Fatalf("cycle break on L2->L1 failed: err=%v", err)
	}
	if kinds, _ := st.CountDropEventsByKind(ctx, cLoop.ID); kinds[store.DropTriggerRejected] == 0 {
		t.Fatal("expected DropTriggerRejected for blocked page_load cycle")
	}

	// Pipeline page_load cycle protection (P1 -> P2 -> P1 via ActionPipeline).
	scPipeLoop, _ := st.CreateScenario(ctx, store.Scenario{Name: "pipe-loop", AccessPolicy: "open"})
	pPL1, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: scPipeLoop.ID, Path: "pl1", Title: "PL1", PageType: "static"})
	pPL2, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: scPipeLoop.ID, Path: "pl2", Title: "PL2", PageType: "static"})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID: scPipeLoop.ID, FromPageID: pPL1.ID, TriggerType: "page_load",
		ActionType: "pipeline", ActionConfig: `{"steps":[{"type":"navigate","path":"pl2"}]}`,
	})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID: scPipeLoop.ID, FromPageID: pPL2.ID, TriggerType: "page_load",
		ActionType: "pipeline", ActionConfig: `{"steps":[{"type":"navigate","path":"pl1"}]}`,
	})
	cPL, tPL := addCampaignTarget(t, st, "pipeloop@example.test")
	pls := startSessionAt(t, eng, "pipe-loop-tok", scPipeLoop.ID, pPL1.ID, cPL.ID, tPL.ID)
	if _, err := eng.RenderPage(ctx, i18n.ZH, &pls, pPL1, nil); !errors.As(err, &redir) || redir.URL != "/pl2" {
		t.Fatalf("PL1->PL2 pipeline expected redirect to /pl2, got %v", err)
	}
	if html, err := eng.RenderPage(ctx, i18n.ZH, &pls, pPL2, nil); err != nil || html == "" {
		t.Fatalf("pipeline cycle break on PL2->PL1 failed: err=%v", err)
	}
	if kinds, _ := st.CountDropEventsByKind(ctx, cPL.ID); kinds[store.DropTriggerRejected] == 0 {
		t.Fatal("expected DropTriggerRejected for blocked pipeline page_load cycle")
	}

	// Blocked email suppresses event + notifier, keeps pre-ban history, restores after unblock.
	cBlk, tBlk := addCampaignTarget(t, st, "junk@example.test")
	scBlk, _ := st.CreateScenario(ctx, store.Scenario{Name: "blk", AccessPolicy: "open"})
	pBlk, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: scBlk.ID, Path: "f", Title: "F", PageType: "form"})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{ScenarioID: scBlk.ID, FromPageID: pBlk.ID, TriggerType: "form_submit", ActionType: "alert", ActionConfig: `{"message":"ok"}`})
	alerts := 0
	eng.SetFormSubmitNotifier(func(context.Context, string, string, map[string]string) { alerts++ })
	blocked := true
	eng.SetEmailBlocker(func(email string) bool { return blocked && email == "junk@example.test" })
	bs1 := startSessionAt(t, eng, "blk-1", scBlk.ID, pBlk.ID, cBlk.ID, tBlk.ID)
	if res, err := eng.ProcessSubmit(ctx, i18n.ZH, &bs1, pBlk, map[string]string{"u": "1"}); err != nil || res == nil || alerts != 0 {
		t.Fatalf("blocked submit failed: res=%+v err=%v alerts=%d", res, err, alerts)
	}
	if _, total, _ := st.ListCampaignEvents(ctx, cBlk.ID, 1, 10); total != 0 {
		t.Fatalf("blocked submit wrote %d events", total)
	}
	blocked = false
	bs2 := startSessionAt(t, eng, "blk-2", scBlk.ID, pBlk.ID, cBlk.ID, tBlk.ID)
	if _, err := eng.ProcessSubmit(ctx, i18n.ZH, &bs2, pBlk, map[string]string{"u": "2"}); err != nil || alerts != 1 {
		t.Fatalf("unblocked submit failed: err=%v alerts=%d", err, alerts)
	}
	if _, total, _ := st.ListCampaignEvents(ctx, cBlk.ID, 1, 10); total != 1 {
		t.Fatalf("expected 1 event after unblock, got %d", total)
	}
}

func TestSimulateSandboxAndEditor(t *testing.T) {
	eng, st := newRuntimeEngine(t)
	ctx := context.Background()

	sc, _ := st.CreateScenario(ctx, store.Scenario{Name: "sb", AccessPolicy: "open"})
	p1, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "login", Title: "SSO", PageType: "form", HTMLContent: `<html><head></head><body><h1>{{.page.Title}}</h1><p>{{.target.Email}}</p></BODY></html>`})
	p2, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "mfa", Title: "MFA", PageType: "static", HTMLContent: `<p>{{.flow.account}}</p>`})
	sc.EntryPageID, sc.CompletionPath = p1.ID, "/mfa"
	sc, _ = st.UpdateScenario(ctx, sc)
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID: sc.ID, FromPageID: p1.ID, TriggerType: "form_submit",
		ConditionsJSON: `{"logic":"and","rules":[{"field":"$input.account","op":"is_not_empty"}]}`, ActionType: "navigate", ActionConfig: `{"path":"/mfa"}`,
	})
	if sb1, err := eng.SimulateSandbox(ctx, sc.ID, SandboxRequest{SampleEmail: "bob@corp.test"}); err != nil || !strings.Contains(sb1.HTML, "<h1>SSO</h1>") || !strings.Contains(sb1.HTML, "bob@corp.test") || sb1.TransitionCount != 1 {
		t.Fatalf("sandbox initial failed: err=%v count=%d", err, sb1.TransitionCount)
	}
	if sbNone, err := eng.SimulateSandbox(ctx, sc.ID, SandboxRequest{PageID: p1.ID, TriggerType: "auto_timer"}); err != nil || sbNone.ActionType != "none" {
		t.Fatalf("sandbox no-match failed: err=%v action=%q", err, sbNone.ActionType)
	}
	if sb2, err := eng.SimulateSandbox(ctx, sc.ID, SandboxRequest{PageID: p1.ID, TriggerType: "form_submit", FormData: map[string]string{"account": "bob"}}); err != nil || sb2.PageID != p2.ID || !strings.Contains(sb2.HTML, "<p>bob</p>") || len(sb2.Trace) == 0 {
		t.Fatalf("sandbox submit failed: err=%v page=%s trace=%d", err, sb2.PageID, len(sb2.Trace))
	}
	ed := NewEditor(st)
	p2.Path = "otp"
	_, err := ed.UpdatePage(ctx, p2, "mfa")
	noErr(t, err)
	if updatedSc, _ := st.GetScenario(ctx, sc.ID); updatedSc.CompletionPath != "otp" {
		t.Fatalf("CompletionPath=%q, want otp", updatedSc.CompletionPath)
	}
	if err := ed.DeletePage(ctx, p2); err != nil {
		t.Fatalf("DeletePage err: %v", err)
	}
	if trs, _, _ := st.ListScenarioTransitions(ctx, p1.ID); len(trs) != 0 {
		t.Fatalf("expected transitions targeting deleted page removed, got %d", len(trs))
	}
}

func TestFlowSecurityReservedKeysAndPasswordRedaction(t *testing.T) {
	eng, st := newRuntimeEngine(t)
	ctx := context.Background()

	sc, _ := st.CreateScenario(ctx, store.Scenario{Name: "sec", AccessPolicy: "open"})
	p, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID:  sc.ID,
		Path:        "login",
		Title:       "Login",
		PageType:    "form",
		ConfigJSON:  `{"submit_policy":"allow_retry","max_submits":3,"redact_passwords":true}`,
		HTMLContent: `<form><input name="password.confirm" type="password"><input name="登录密码" type="text"></form>`,
	})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID: sc.ID, FromPageID: p.ID, TriggerType: "form_submit",
		ActionType: "feedback", ActionConfig: `{"message":"try again"}`,
	})
	camp, tgt := addCampaignTarget(t, st, "sec@example.test")
	sess := startSessionAt(t, eng, "sec-tok", sc.ID, p.ID, camp.ID, tgt.ID)

	// Attacker tries to inject reserved internal variable keys (__sc:, __v:, _page_submit_count)
	// and submits nested/Chinese password fields.
	_, err := eng.ProcessSubmit(ctx, i18n.ZH, &sess, p, map[string]string{
		"__sc:" + p.ID:       "99",
		"__v:is_admin":       "true",
		"_page_submit_count": "99",
		"password.confirm":   "NestedPw!123",
		"登录密码":               "ChinesePw!99",
		"username":           "alice",
	})
	noErr(t, err)

	updated, err := st.GetFlowSessionByToken(ctx, sess.PageTokenHash)
	noErr(t, err)
	for _, forbidden := range []string{"__v:is_admin", "NestedPw!123", "ChinesePw!99"} {
		if strings.Contains(updated.VariablesJSON, forbidden) {
			t.Fatalf("forbidden value %q found in VariablesJSON: %s", forbidden, updated.VariablesJSON)
		}
	}
	if strings.Contains(updated.VariablesJSON, `"__sc:`+p.ID+`":"99"`) {
		t.Fatalf("attacker forged submit count in VariablesJSON: %s", updated.VariablesJSON)
	}
	if !strings.Contains(updated.VariablesJSON, `[REDACTED:len=12]`) {
		t.Fatalf("expected password.confirm to be redacted in VariablesJSON: %s", updated.VariablesJSON)
	}
}

func TestSimulateSandboxAutoplayHints(t *testing.T) {
	eng, st := newRuntimeEngine(t)
	ctx := context.Background()

	sc, _ := st.CreateScenario(ctx, store.Scenario{Name: "autoplay-hints", AccessPolicy: "open"})
	pForm, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID:  sc.ID,
		Path:        "login",
		Title:       "Login",
		PageType:    "form",
		ConfigJSON:  `{"submit_policy":"allow_retry","max_submits":3}`,
		HTMLContent: `<form id="sso-form"><input name="corp_code" /><input name="otp" /><button type="submit">Go</button></form>`,
	})
	pChoice, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID:  sc.ID,
		Path:        "choice",
		Title:       "Choice",
		PageType:    "static",
		HTMLContent: `<button data-flow-action="back" data-flow-navigate="/login">Back</button><button data-flow-action="next" data-flow-navigate="/wait">Next</button>`,
	})
	pDelay, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID:  sc.ID,
		Path:        "wait",
		Title:       "Wait",
		PageType:    "delay",
		HTMLContent: `<p>Checking...</p>`,
	})
	pEnd, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID:  sc.ID,
		Path:        "done",
		Title:       "Done",
		PageType:    "static",
		HTMLContent: `<p>Finished</p>`,
	})
	sc.EntryPageID, sc.CompletionPath = pForm.ID, "/done"
	sc, _ = st.UpdateScenario(ctx, sc)

	// High-priority retry feedback rule should NOT pollute advancing FieldHints.
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID:     sc.ID,
		FromPageID:     pForm.ID,
		TriggerType:    "form_submit",
		TriggerConfig:  `{"form_id":"sso-form"}`,
		Priority:       30,
		ConditionsJSON: `{"logic":"and","rules":[{"field":"corp_code","op":"eq","value":"WRONG"},{"field":"$flow.page_submit_count","op":"eq","value":"1"}]}`,
		ActionType:     "feedback",
		ActionConfig:   `{"message":"Try again","feedback_mode":"inline","clear_fields":["otp"],"focus_field":"otp"}`,
	})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID:     sc.ID,
		FromPageID:     pForm.ID,
		TriggerType:    "form_submit",
		TriggerConfig:  `{"form_id":"sso-form"}`,
		Priority:       10,
		ConditionsJSON: `{"logic":"and","rules":[{"field":"corp_code","op":"eq","value":"ACME-9"},{"field":"otp","op":"regex","value":"^\\d{6}$"}]}`,
		ActionType:     "navigate",
		ActionConfig:   `{"path":"/choice"}`,
	})
	// Extra button branch alongside form to exercise OtherBranches.
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID:    sc.ID,
		FromPageID:    pForm.ID,
		TriggerType:   "button_click",
		TriggerConfig: `{"action":"skip"}`,
		Priority:      5,
		ActionType:    "navigate",
		ActionConfig:  `{"path":"/done"}`,
	})
	// Choice page: higher-priority button points back to already-visited /login, lower-priority points to unvisited /wait.
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID:    sc.ID,
		FromPageID:    pChoice.ID,
		TriggerType:   "button_click",
		TriggerConfig: `{"action":"back"}`,
		Priority:      20,
		ActionType:    "navigate",
		ActionConfig:  `{"path":"/login"}`,
	})
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID:    sc.ID,
		FromPageID:    pChoice.ID,
		TriggerType:   "button_click",
		TriggerConfig: `{"action":"next"}`,
		Priority:      10,
		ActionType:    "navigate",
		ActionConfig:  `{"path":"/wait"}`,
	})
	// Delay page auto_timer -> /done.
	_, _ = st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID:    sc.ID,
		FromPageID:    pDelay.ID,
		TriggerType:   "auto_timer",
		TriggerConfig: `{"seconds":5}`,
		Priority:      10,
		ActionType:    "landing",
		ActionConfig:  `{"path":"/done"}`,
	})

	// 1) Entry form page hint
	resForm, err := eng.SimulateSandbox(ctx, sc.ID, SandboxRequest{})
	noErr(t, err)
	if resForm.AutoplayHint == nil || resForm.AutoplayHint.Action != "form_submit" {
		t.Fatalf("expected form_submit hint, got %+v", resForm.AutoplayHint)
	}
	if resForm.AutoplayHint.FormID != "sso-form" || resForm.AutoplayHint.OtherBranches != 1 {
		t.Fatalf("unexpected form hint metadata: %+v", resForm.AutoplayHint)
	}
	if resForm.AutoplayHint.FieldHints["corp_code"] != "ACME-9" || resForm.AutoplayHint.FieldHints["otp"] != "654321" {
		t.Fatalf("unexpected field hints: %+v", resForm.AutoplayHint.FieldHints)
	}
	if !strings.Contains(resForm.HTML, "pg-sandbox-play-step") || !strings.Contains(resForm.HTML, "pgRipple") {
		t.Fatalf("expected virtual cursor bridge injected into sandbox HTML")
	}
	if csp := SandboxBridgeCSPSource(); !strings.HasPrefix(csp, "'sha256-") || !strings.HasSuffix(csp, "'") {
		t.Fatalf("unexpected SandboxBridgeCSPSource: %q", csp)
	}
	if !strings.Contains(resForm.HTML, `<script id="__pg_sb_cfg" type="application/json">`) || !strings.Contains(resForm.HTML, `<script>`+sandboxBridgeScriptBody+`</script>`) {
		t.Fatalf("expected JSON config tag + exact static CSP-hashed bridge script in sandbox HTML")
	}

	// 2) Button page skips visited /login and chooses unvisited /wait
	resChoice, err := eng.SimulateSandbox(ctx, sc.ID, SandboxRequest{
		PageID:       pChoice.ID,
		VisitedPages: []string{"/login"},
	})
	noErr(t, err)
	if resChoice.AutoplayHint == nil || resChoice.AutoplayHint.Action != "button_click" || resChoice.AutoplayHint.ButtonAction != "next" || resChoice.AutoplayHint.ButtonPath != "/wait" || resChoice.AutoplayHint.OtherBranches != 1 {
		t.Fatalf("unexpected button_click hint: %+v", resChoice.AutoplayHint)
	}

	// 3) Delay page returns auto_timer with clamped DelayMs
	resDelay, err := eng.SimulateSandbox(ctx, sc.ID, SandboxRequest{PageID: pDelay.ID})
	noErr(t, err)
	if resDelay.AutoplayHint == nil || resDelay.AutoplayHint.Action != "auto_timer" || resDelay.AutoplayHint.DelayMs != 1750 {
		t.Fatalf("unexpected auto_timer hint: %+v", resDelay.AutoplayHint)
	}

	// 4) Terminal page returns end
	resEnd, err := eng.SimulateSandbox(ctx, sc.ID, SandboxRequest{PageID: pEnd.ID})
	noErr(t, err)
	if resEnd.AutoplayHint == nil || resEnd.AutoplayHint.Action != "end" {
		t.Fatalf("expected end hint on terminal page, got %+v", resEnd.AutoplayHint)
	}
}

func TestConditionToStringScalarTypesAndPageLoadCyclePreservesState(t *testing.T) {
	// P1-15: toString handles boolean and integer JSON condition values instead of returning "".
	if got := toString(true); got != "true" {
		t.Fatalf("toString(true) = %q, want \"true\"", got)
	}
	if got := toString(false); got != "false" {
		t.Fatalf("toString(false) = %q, want \"false\"", got)
	}
	if got := toString(42); got != "42" {
		t.Fatalf("toString(42) = %q, want \"42\"", got)
	}

	// P1-6: page_load cycle detection blocks BEFORE mutating session.CurrentPageID or finishing session.
	ctx := context.Background()
	eng, st := newRuntimeEngine(t)
	camp, tgt := addCampaignTarget(t, st, "cycle@example.test")
	sc, err := st.CreateScenario(ctx, store.Scenario{Name: "Cycle Preserve", Status: "active"})
	noErr(t, err)
	p1, err := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "a", Title: "A", PageType: "static", HTMLContent: "<h1>A</h1>", RequireToken: 1, SortOrder: 1})
	noErr(t, err)
	p2, err := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "b", Title: "B", PageType: "static", HTMLContent: "<h1>B</h1>", RequireToken: 1, SortOrder: 2})
	noErr(t, err)
	sc.EntryPageID = p1.ID
	_, err = st.UpdateScenario(ctx, sc)
	noErr(t, err)
	// /a -> /b on page_load, /b -> /a on page_load (cycle!)
	_, err = st.CreateScenarioTransition(ctx, store.ScenarioTransition{ScenarioID: sc.ID, FromPageID: p1.ID, TriggerType: "page_load", Priority: 10, ActionType: "navigate", ActionConfig: `{"path":"/b"}`})
	noErr(t, err)
	_, err = st.CreateScenarioTransition(ctx, store.ScenarioTransition{ScenarioID: sc.ID, FromPageID: p2.ID, TriggerType: "page_load", Priority: 10, ActionType: "navigate", ActionConfig: `{"path":"/a"}`})
	noErr(t, err)

	sess, err := st.CreateFlowSession(ctx, store.FlowSession{PageTokenHash: "cycle-hash", ScenarioID: sc.ID, CampaignID: camp.ID, TargetID: tgt.ID, CurrentPageID: p1.ID, Status: "active"})
	noErr(t, err)

	// Step 1: Visit /a -> redirects to /b and persists chain [p1.ID].
	_, err = eng.RenderPage(ctx, i18n.ZH, &sess, p1, domaintracking.Behaviors{})
	var redir *RedirectRequiredError
	if !errors.As(err, &redir) || !strings.Contains(redir.URL, "/b") {
		t.Fatalf("expected redirect from /a to /b, got %v", err)
	}
	sessAfterA, err := st.GetFlowSessionByToken(ctx, "cycle-hash")
	noErr(t, err)
	if sessAfterA.CurrentPageID != p2.ID {
		t.Fatalf("expected CurrentPageID=%s after /a->/b, got %s", p2.ID, sessAfterA.CurrentPageID)
	}

	// Step 2: Visit /b -> cycle back to /a must be blocked BEFORE mutating session.CurrentPageID back to p1!
	html, err := eng.RenderPage(ctx, i18n.ZH, &sessAfterA, p2, domaintracking.Behaviors{})
	noErr(t, err)
	if !strings.Contains(html, "<h1>B</h1>") {
		t.Fatalf("expected /b HTML to render on cycle break, got %q", html)
	}
	sessAfterB, err := st.GetFlowSessionByToken(ctx, "cycle-hash")
	noErr(t, err)
	if sessAfterB.CurrentPageID != p2.ID || sessAfterB.Status != "active" {
		t.Fatalf("cycle break mutated session state: current=%s status=%s (want %s / active)", sessAfterB.CurrentPageID, sessAfterB.Status, p2.ID)
	}
}
