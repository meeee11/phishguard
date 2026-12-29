package flow

import (
	"context"
	"testing"

	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
)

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
