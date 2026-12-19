package flow

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"fishtool/internal/api/dto"
	domainflow "fishtool/internal/domain/flow"
	domainsite "fishtool/internal/domain/site"
	flowengine "fishtool/internal/service/flow"
	"fishtool/internal/store"
	"fishtool/internal/store/sqlite"
	"fishtool/pkg/i18n"
)

func newFlowTestHarness(t *testing.T) (*Handler, *sqlite.Store) {
	t.Helper()
	_ = i18n.Load()
	db, err := sqlite.OpenSQLiteAndMigrate(context.Background(), filepath.Join(t.TempDir(), "flow.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)
	return New(st, flowengine.NewFlowEngine(st, make([]byte, 32))), st
}

func doFlowReq(fn http.HandlerFunc, method, target, body string, params map[string]string) *httptest.ResponseRecorder {
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, target, nil)
	}
	for k, v := range params {
		r.SetPathValue(k, v)
	}
	rec := httptest.NewRecorder()
	fn(rec, r)
	return rec
}

func TestScenarioPagesTransitionsAndTrackBehaviors(t *testing.T) {
	h, st := newFlowTestHarness(t)
	ctx := context.Background()

	// Create + partial update preserving omitted fields.
	rec := doFlowReq(h.Create, http.MethodPost, "/", `{"name":"Login Flow","description":"desc","layout_html":"<main>{{.content}}</main>","access_policy":"current_only"}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("Create = %d (%s)", rec.Code, rec.Body.String())
	}
	var sc store.Scenario
	_ = json.Unmarshal(rec.Body.Bytes(), &sc)

	// Reserved path prefix rejected; legacy track_behaviors rejected; native JSON JSONText accepted.
	if r := doFlowReq(h.Pages, http.MethodPost, "/", `{"path":"qr/evil","title":"Bad"}`, map[string]string{"id": sc.ID}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("reserved prefix = %d, want 422", r.Code)
	}
	if r := doFlowReq(h.Pages, http.MethodPost, "/", `{"path":"login","title":"Login","track_behaviors":"focus,blur"}`, map[string]string{"id": sc.ID}); r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body.String(), "track_behaviors") {
		t.Fatalf("legacy track_behaviors = %d (%s)", r.Code, r.Body.String())
	}
	p1Rec := doFlowReq(h.Pages, http.MethodPost, "/", `{"path":"/login","title":"Login","page_type":"form","html_content":"<form><input name='u'></form>","track_behaviors":["focus","heartbeat"],"config_json":{"delay_ms":1000}}`, map[string]string{"id": sc.ID})
	if p1Rec.Code != http.StatusCreated {
		t.Fatalf("CreatePage login = %d (%s)", p1Rec.Code, p1Rec.Body.String())
	}
	var p1, p2 store.ScenarioPage
	_ = json.Unmarshal(p1Rec.Body.Bytes(), &p1)
	p2Rec := doFlowReq(h.Pages, http.MethodPost, "/", `{"path":"/done","title":"Done","page_type":"static","html_content":"<h1>OK</h1>"}`, map[string]string{"id": sc.ID})
	if p2Rec.Code != http.StatusCreated {
		t.Fatalf("CreatePage done = %d (%s)", p2Rec.Code, p2Rec.Body.String())
	}
	_ = json.Unmarshal(p2Rec.Body.Bytes(), &p2)

	// UpdateScenario sets entry_page_id without clobbering description/layout; PageByID rejects bad track_behaviors & reorders.
	if r := doFlowReq(h.UpdateScenario, http.MethodPut, "/", `{"name":"Login Flow v2","entry_page_id":"`+p1.ID+`"}`, map[string]string{"id": sc.ID}); r.Code != http.StatusOK {
		t.Fatalf("UpdateScenario = %d (%s)", r.Code, r.Body.String())
	}
	if got, _ := st.GetScenario(ctx, sc.ID); got.Description != "desc" || got.EntryPageID != p1.ID {
		t.Fatalf("partial update clobbered: %+v", got)
	}
	if r := doFlowReq(h.PageByID, http.MethodPut, "/", `{"track_behaviors":"[\"focus\",\"invalid\"]"}`, map[string]string{"id": sc.ID, "pid": p1.ID}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("update invalid track_behaviors = %d, want 422", r.Code)
	}
	ordBody, _ := json.Marshal(map[string][]string{"page_ids": {p2.ID, p1.ID}})
	if r := doFlowReq(h.PagesOrder, http.MethodPut, "/", string(ordBody), map[string]string{"id": sc.ID}); r.Code != http.StatusOK {
		t.Fatalf("PagesOrder = %d (%s)", r.Code, r.Body.String())
	}

	// Transitions CRUD + target validation + sync.
	tRec := doFlowReq(h.Transitions, http.MethodPost, "/", `{"trigger_type":"form_submit","action_type":"end_flow","action_config":{"path":"/done"}}`, map[string]string{"id": sc.ID, "pid": p1.ID})
	if tRec.Code != http.StatusCreated {
		t.Fatalf("CreateTransition = %d (%s)", tRec.Code, tRec.Body.String())
	}
	var tr store.ScenarioTransition
	_ = json.Unmarshal(tRec.Body.Bytes(), &tr)
	if r := doFlowReq(h.TransitionByID, http.MethodPut, "/", `{"priority":5}`, map[string]string{"id": sc.ID, "pid": p1.ID, "tid": tr.ID}); r.Code != http.StatusOK {
		t.Fatalf("UpdateTransition = %d", r.Code)
	}

	// Validate, FlowGraph, Export -> Import round-trip, Duplicate, BatchDelete.
	if r := doFlowReq(h.ValidateScenario, http.MethodPost, "/", "", map[string]string{"id": sc.ID}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"valid":true`) {
		t.Fatalf("ValidateScenario = %d (%s)", r.Code, r.Body.String())
	}
	if r := doFlowReq(h.FlowGraph, http.MethodGet, "/", "", map[string]string{"id": sc.ID}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), p2.ID) {
		t.Fatalf("FlowGraph = %d", r.Code)
	}
	exp := doFlowReq(h.ExportScenario, http.MethodGet, "/", "", map[string]string{"id": sc.ID})
	if exp.Code != http.StatusOK {
		t.Fatalf("ExportScenario = %d", exp.Code)
	}
	imp := doFlowReq(h.HandleScenarioImport, http.MethodPost, "/", exp.Body.String(), nil)
	if imp.Code != http.StatusCreated {
		t.Fatalf("ImportScenario = %d (%s)", imp.Code, imp.Body.String())
	}
	var impResp dto.ScenarioImportResponse
	_ = json.Unmarshal(imp.Body.Bytes(), &impResp)
	dup := doFlowReq(h.DuplicateScenario, http.MethodPost, "/", "", map[string]string{"id": sc.ID})
	if dup.Code != http.StatusCreated {
		t.Fatalf("DuplicateScenario = %d", dup.Code)
	}
	if r := doFlowReq(h.TransitionByID, http.MethodDelete, "/", "", map[string]string{"id": sc.ID, "pid": p1.ID, "tid": tr.ID}); r.Code != http.StatusNoContent {
		t.Fatalf("DeleteTransition = %d", r.Code)
	}
	delBody, _ := json.Marshal(map[string][]string{"ids": {sc.ID, impResp.Scenario.ID}})
	if r := doFlowReq(h.BatchDeleteScenarios, http.MethodPost, "/", string(delBody), nil); r.Code != http.StatusOK {
		t.Fatalf("BatchDeleteScenarios = %d", r.Code)
	}
}

func TestPublishInUseGuardSandboxAndStatsSmoke(t *testing.T) {
	h, st := newFlowTestHarness(t)
	ctx := context.Background()

	// Create from blueprint + bind running site via mount.
	bpRec := doFlowReq(h.CreateFromBlueprint, http.MethodPost, "/", `{"blueprint_id":"first_error_retry_check","name":"Retry Flow"}`, nil)
	if bpRec.Code != http.StatusCreated {
		t.Fatalf("CreateFromBlueprint = %d (%s)", bpRec.Code, bpRec.Body.String())
	}
	var sc store.Scenario
	_ = json.Unmarshal(bpRec.Body.Bytes(), &sc)
	if _, err := st.CreateSiteService(ctx, store.SiteService{
		Name: "runner", Port: 9201, BindAddr: "127.0.0.1", ServingMode: "port", Status: "running",
		Config: domainsite.Config{Mounts: []domainsite.RouteMount{{PathPrefix: "/check", Kind: domainsite.MountKindScenario, ScenarioID: sc.ID}}},
	}); err != nil {
		t.Fatal(err)
	}
	h.SetSiteRuntime(func(string) bool { return true })

	// Live mode blocks edit (409), allows layout update; Publish enables snapshot mode & fires invalidator.
	if r := doFlowReq(h.UpdateScenario, http.MethodPut, "/", `{"name":"Blocked"}`, map[string]string{"id": sc.ID}); r.Code != http.StatusConflict {
		t.Fatalf("live mode edit = %d, want 409", r.Code)
	}
	if r := doFlowReq(h.UpdateLayout, http.MethodPut, "/", `{"canvas_layout":{"`+sc.EntryPageID+`":{"x":10,"y":20}}}`, map[string]string{"id": sc.ID}); r.Code != http.StatusOK {
		t.Fatalf("UpdateLayout = %d", r.Code)
	}
	invalidated := 0
	h.SetRenderCacheInvalidator(func() { invalidated++ })
	pub := doFlowReq(h.PublishScenario, http.MethodPost, "/", "", map[string]string{"id": sc.ID})
	var pubSt dto.ScenarioPublishStatusResponse
	_ = json.Unmarshal(pub.Body.Bytes(), &pubSt)
	if pub.Code != http.StatusOK || pubSt.PublishMode != string(domainflow.PublishModeSnapshot) || pubSt.PublishedVersion != 1 || !pubSt.EditableWhileRunning || invalidated == 0 {
		t.Fatalf("PublishScenario = %d st=%+v inv=%d", pub.Code, pubSt, invalidated)
	}

	// Snapshot mode allows draft edit & marks draft_dirty=true; delete still blocked (409).
	if r := doFlowReq(h.UpdateScenario, http.MethodPut, "/", `{"name":"Draft v2"}`, map[string]string{"id": sc.ID}); r.Code != http.StatusOK {
		t.Fatalf("snapshot draft edit = %d (%s)", r.Code, r.Body.String())
	}
	stRec := doFlowReq(h.GetPublishStatus, http.MethodGet, "/", "", map[string]string{"id": sc.ID})
	_ = json.Unmarshal(stRec.Body.Bytes(), &pubSt)
	if !pubSt.DraftDirty {
		t.Fatal("expected draft_dirty=true after snapshot edit")
	}
	if r := doFlowReq(h.DeleteScenario, http.MethodDelete, "/", "", map[string]string{"id": sc.ID}); r.Code != http.StatusConflict {
		t.Fatalf("DeleteScenario in use = %d, want 409", r.Code)
	}

	// Sandbox render + stats/funnel/branches/status smoke.
	if r := doFlowReq(h.SandboxRender, http.MethodPost, "/", `{}`, map[string]string{"id": sc.ID}); r.Code != http.StatusOK {
		t.Fatalf("SandboxRender = %d (%s)", r.Code, r.Body.String())
	}
	if r := doFlowReq(h.HandleScenarioStats, http.MethodGet, "/", "", nil); r.Code != http.StatusOK {
		t.Fatalf("HandleScenarioStats = %d", r.Code)
	}
	if r := doFlowReq(h.HandleFlowFunnel, http.MethodGet, "/?campaign_id=c1", "", nil); r.Code != http.StatusOK {
		t.Fatalf("HandleFlowFunnel = %d", r.Code)
	}
	if r := doFlowReq(h.HandleFlowBranches, http.MethodGet, "/?campaign_id=c1", "", nil); r.Code != http.StatusOK {
		t.Fatalf("HandleFlowBranches = %d", r.Code)
	}
	if r := doFlowReq(h.HandleFlowStatus, http.MethodGet, "/?target_id=missing", "", nil); r.Code != http.StatusNotFound {
		t.Fatalf("HandleFlowStatus missing = %d, want 404", r.Code)
	}
}
