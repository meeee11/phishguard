package flow

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	domainflow "fishtool/internal/domain/flow"
	"fishtool/internal/store"
	"fishtool/internal/store/sqlite"
	"fishtool/pkg/i18n"
)

func openAuditRound2FlowEnv(t *testing.T) (*FlowEngine, *sqlite.Store) {
	t.Helper()
	db, err := sqlite.OpenSQLiteAndMigrate(context.Background(), filepath.Join(t.TempDir(), "flow_r2.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)
	eng := NewFlowEngine(st, nil)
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

	eng.writeSubmissionEvent(ctx, &sess, page, map[string]string{"user": "alice"}, SubmitMeta{MountPrefix: "/portal"}, 1, false, nil)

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

// P1-21 (2): ActionWebhook fallback page references must work across extract/rewrite/remap/strip.
func TestActionWebhookFallbackRefsExtractRewriteRemap(t *testing.T) {
	// Form A: canonical path without leading slash
	refsA, err := domainflow.ExtractTransitionTargetRefs(string(domainflow.ActionWebhook), `{"url":"https://hook.test","fallback":"step2"}`)
	if err != nil || len(refsA) != 1 || refsA[0].Path != "step2" {
		t.Fatalf("canonical fallback refs = %+v err=%v", refsA, err)
	}
	rewA, changedA, err := domainflow.RewriteTransitionPageRefs(string(domainflow.ActionWebhook), `{"url":"https://hook.test","fallback":"step2"}`, "", "step2", "step-two")
	if err != nil || !changedA || !strings.Contains(rewA, `"step-two"`) {
		t.Fatalf("rewrite canonical fallback got (%s, %v, %v)", rewA, changedA, err)
	}

	// Form B: action-type fallback ("navigate") with path + target_page_id
	rawB := `{"url":"https://hook.test","fallback":"navigate","path":"done","target_page_id":"old-p1"}`
	refsB, err := domainflow.ExtractTransitionTargetRefs(string(domainflow.ActionWebhook), rawB)
	if err != nil || len(refsB) != 1 || refsB[0].Action != "navigate" || refsB[0].Path != "done" || refsB[0].TargetPageID != "old-p1" {
		t.Fatalf("action-type fallback refs = %+v err=%v", refsB, err)
	}
	remappedB := domainflow.RemapTransitionPageIDs(string(domainflow.ActionWebhook), rawB, map[string]string{"old-p1": "new-p1"}, nil)
	if !strings.Contains(remappedB, `"new-p1"`) {
		t.Fatalf("remap webhook target_page_id failed: %s", remappedB)
	}
	strippedB := domainflow.StripTransitionPageIDs(string(domainflow.ActionWebhook), remappedB)
	if strings.Contains(strippedB, "target_page_id") {
		t.Fatalf("strip webhook target_page_id failed: %s", strippedB)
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
		ActionType: "navigate", ActionConfig: `{"path":"p2"}`, Status: "active",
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
	resFB, err := eng.ProcessSubmit(ctx, i18n.ZH, &sess, p1, map[string]string{"go": "0"})
	if err != nil || resFB.Action != "feedback" || sess.HasSubmittedPage(p1.ID) {
		t.Fatalf("feedback submit should leave SubmitUnlimited unlocked, got res=%+v locked=%v err=%v", resFB, sess.HasSubmittedPage(p1.ID), err)
	}
	// Navigate submit sets LockPage=true -> marks submitted.
	resNav, err := eng.ProcessSubmit(ctx, i18n.ZH, &sess, p1, map[string]string{"go": "1"})
	if err != nil || resNav.Redirect != "/p2" || !sess.HasSubmittedPage(p1.ID) {
		t.Fatalf("navigate submit should lock page, got res=%+v locked=%v err=%v", resNav, sess.HasSubmittedPage(p1.ID), err)
	}
	// Returning to p1 and resubmitting MUST now be blocked!
	sess.CurrentPageID = p1.ID
	_ = eng.persistSession(ctx, &sess)
	resBlocked, err := eng.ProcessSubmit(ctx, i18n.ZH, &sess, p1, map[string]string{"go": "0"})
	if err != nil || resBlocked.Action != "alert" {
		t.Fatalf("expected locked SubmitUnlimited page to reject resubmit with alert, got res=%+v err=%v", resBlocked, err)
	}
	_ = p2
}
