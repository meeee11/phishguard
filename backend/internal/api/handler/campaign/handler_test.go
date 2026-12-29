package campaign

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phishguard/internal/api/dto"
	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	"phishguard/internal/geoip"
	campaignservice "phishguard/internal/service/campaign"
	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
	"phishguard/pkg/i18n"
)

func newCampaignTestHarness(t *testing.T) (*Handler, store.Store, *campaignservice.Service) {
	t.Helper()
	_ = i18n.Load()
	db, err := sqlite.OpenSQLiteAndMigrate(context.Background(), filepath.Join(t.TempDir(), "campaign.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)
	root := t.TempDir()
	svc := campaignservice.New(st, nil, nil, nil)
	svc.SetArchiveDirs(filepath.Join(root, "archives"), filepath.Join(root, "evidence"))
	geo := geoip.New(t.TempDir())
	t.Cleanup(geo.Close)
	h := New(st, svc, nil, nil, nil)
	h.SetGeoIP(geo)
	return h, st, svc
}

func doReq(fn http.HandlerFunc, method, target, body string, params map[string]string, lang i18n.Language) *httptest.ResponseRecorder {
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
	if lang != "" {
		r = r.WithContext(i18n.WithLang(r.Context(), lang))
	}
	rec := httptest.NewRecorder()
	fn(rec, r)
	return rec
}

func TestCampaignCRUDTargetsAndResumeGuard(t *testing.T) {
	h, _, _ := newCampaignTestHarness(t)

	// Create campaign with targets.
	rec := doReq(h.Create, http.MethodPost, "/admin/api/campaigns", `{"name":"Q4 Drill","org_name":"ACME","targets":["alice@acme.test","bob@acme.test"]}`, nil, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("Create = %d (%s)", rec.Code, rec.Body.String())
	}
	var created store.Campaign
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.ID == "" || created.TargetCount != 2 {
		t.Fatalf("created = %+v", created)
	}

	// Get + Update + Revision conflict + Missing 404.
	if r := doReq(h.Get, http.MethodGet, "/admin/api/campaigns/"+created.ID, "", map[string]string{"id": created.ID}, ""); r.Code != http.StatusOK {
		t.Fatalf("Get = %d", r.Code)
	}
	if r := doReq(h.Get, http.MethodGet, "/admin/api/campaigns/missing", "", map[string]string{"id": "missing"}, ""); r.Code != http.StatusNotFound {
		t.Fatalf("Get missing = %d, want 404", r.Code)
	}
	if r := doReq(h.Update, http.MethodPut, "/admin/api/campaigns/"+created.ID, `{"name":"Conflict","expected_revision":123}`, map[string]string{"id": created.ID}, ""); r.Code != http.StatusConflict {
		t.Fatalf("Update stale revision = %d, want 409", r.Code)
	}
	if r := doReq(h.Update, http.MethodPut, "/admin/api/campaigns/"+created.ID, `{"name":"Q4 Drill v2"}`, map[string]string{"id": created.ID}, ""); r.Code != http.StatusOK {
		t.Fatalf("Update = %d (%s)", r.Code, r.Body.String())
	}

	// Targets add, list, remove, batch remove.
	if r := doReq(h.AddTargets, http.MethodPost, "/admin/api/campaigns/"+created.ID+"/targets", `{"addresses":["carol@acme.test"]}`, map[string]string{"id": created.ID}, ""); r.Code != http.StatusCreated {
		t.Fatalf("AddTargets = %d (%s)", r.Code, r.Body.String())
	}
	listRec := doReq(h.ListTargets, http.MethodGet, "/admin/api/campaigns/"+created.ID+"/targets", "", map[string]string{"id": created.ID}, "")
	var targets store.PaginatedResponse[store.CampaignTarget]
	_ = json.Unmarshal(listRec.Body.Bytes(), &targets)
	if len(targets.Data) != 3 {
		t.Fatalf("targets len = %d, want 3", len(targets.Data))
	}
	if r := doReq(h.RemoveTarget, http.MethodDelete, "/", "", map[string]string{"id": created.ID, "targetId": targets.Data[0].ID}, ""); r.Code != http.StatusNoContent {
		t.Fatalf("RemoveTarget = %d", r.Code)
	}
	bBody, _ := json.Marshal(map[string][]string{"ids": {targets.Data[1].ID}})
	if r := doReq(h.BatchRemoveTargets, http.MethodPost, "/", string(bBody), map[string]string{"id": created.ID}, ""); r.Code != http.StatusOK {
		t.Fatalf("BatchRemoveTargets = %d", r.Code)
	}

	// Paused resume guard.
	noPend := campaignservice.PrecheckResult{Items: []campaignservice.PrecheckItem{{Key: "targets", Blocking: true}}, NoPendingTargets: true}
	if !canResumePausedActivityWithoutPending(store.Campaign{Status: "paused"}, noPend) ||
		canResumePausedActivityWithoutPending(store.Campaign{Status: "running"}, noPend) ||
		canResumePausedActivityWithoutPending(store.Campaign{Status: "paused"}, campaignservice.PrecheckResult{Items: []campaignservice.PrecheckItem{{Key: "targets", Blocking: true}, {Key: "site", Blocking: true}}, NoPendingTargets: true}) {
		t.Fatal("canResumePausedActivityWithoutPending mismatch")
	}

	// Clone + BatchDelete.
	cloneRec := doReq(h.Clone, http.MethodPost, "/", "", map[string]string{"id": created.ID}, "")
	if cloneRec.Code != http.StatusCreated {
		t.Fatalf("Clone = %d", cloneRec.Code)
	}
	var cloned store.Campaign
	_ = json.Unmarshal(cloneRec.Body.Bytes(), &cloned)
	delBody, _ := json.Marshal(map[string][]string{"ids": {created.ID, cloned.ID}})
	if r := doReq(h.BatchDelete, http.MethodPost, "/", string(delBody), nil, ""); r.Code != http.StatusOK {
		t.Fatalf("BatchDelete = %d", r.Code)
	}
}

func TestWarRoomFormSubmissionsArchiveAndExportSmoke(t *testing.T) {
	h, st, _ := newCampaignTestHarness(t)
	ctx := context.Background()

	sc, _ := st.CreateScenario(ctx, store.Scenario{Name: "Multi-Form", Status: "active"})
	pLogin, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "/login", Title: "Login", PageType: "form", SortOrder: 1, Status: "active"})
	pSurvey, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "/survey", Title: "Survey", PageType: "form", SortOrder: 2, Status: "active"})
	site, _ := st.CreateSiteService(ctx, store.SiteService{Name: "Site", ScenarioID: sc.ID, BindAddr: "127.0.0.1", Port: 18999, Status: "stopped"})
	camp, err := st.CreateCampaign(ctx, store.Campaign{Name: "Telemetry Drill", OrgName: "ACME", SiteServiceID: site.ID, Status: "completed"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.AddTargets(ctx, camp.ID, []string{"alice@acme.test", "bob@acme.test"})
	targets, _, _ := st.ListTargets(ctx, camp.ID, 1, 10)
	now := time.Now().UTC()
	for _, ev := range []store.CampaignEvent{
		{CampaignID: camp.ID, TargetID: targets[0].ID, EventType: "email_sent", CreatedAt: doctime.New(now.Add(-20 * time.Minute))},
		{CampaignID: camp.ID, TargetID: targets[0].ID, EventType: "link_clicked", IP: "10.0.0.15", UserAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0) wxwork/4.1", CreatedAt: doctime.New(now.Add(-10 * time.Minute))},
		{CampaignID: camp.ID, TargetID: targets[0].ID, PageID: pLogin.ID, EventType: "form_submitted", IP: "10.0.0.15", MetadataJSON: `{"fields":{"username":"alice","secret":"TopSecret123!"}}`, CreatedAt: doctime.New(now.Add(-6 * time.Minute))},
		{CampaignID: camp.ID, TargetID: targets[0].ID, PageID: pSurvey.ID, EventType: "form_submitted", IP: "10.0.0.15", MetadataJSON: `{"fields":{"dept":"sec"}}`, CreatedAt: doctime.New(now.Add(-4 * time.Minute))},
	} {
		if err := st.WriteCampaignEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}

	// War-room telemetry, masking, EN localization & cache invalidation.
	wr := doReq(h.WarRoom, http.MethodGet, "/admin/api/campaigns/"+camp.ID+"/war-room", "", map[string]string{"id": camp.ID}, i18n.EN)
	if wr.Code != http.StatusOK || strings.Contains(wr.Body.String(), "TopSecret123!") {
		t.Fatalf("WarRoom = %d (leaked secret=%v)", wr.Code, strings.Contains(wr.Body.String(), "TopSecret123!"))
	}
	var wrResp domaincampaign.CampaignWarRoomResponse
	_ = json.Unmarshal(wr.Body.Bytes(), &wrResp)
	if wrResp.Funnel.Submitted != 1 || len(wrResp.LiveFeed) == 0 || wrResp.LiveFeed[0].IPMasked != "10.0.*.*" {
		t.Fatalf("unexpected war room: funnel=%+v feed=%+v", wrResp.Funnel, wrResp.LiveFeed)
	}
	h.InvalidateWarRoom(camp.ID)

	// Form submissions: target mode vs entry mode + page filter + CSV export.
	fsT := doReq(h.FormSubmissions, http.MethodGet, "/?mode=target", "", map[string]string{"id": camp.ID}, "")
	var targetResp dto.FormSubmissionsResponse
	_ = json.Unmarshal(fsT.Body.Bytes(), &targetResp)
	if fsT.Code != http.StatusOK || targetResp.Total != 1 || len(targetResp.Pages) != 2 {
		t.Fatalf("FormSubmissions target = %d total=%d pages=%d", fsT.Code, targetResp.Total, len(targetResp.Pages))
	}
	fsE := doReq(h.FormSubmissions, http.MethodGet, "/?mode=entry&page_path=/survey", "", map[string]string{"id": camp.ID}, "")
	var entryResp dto.FormSubmissionsResponse
	_ = json.Unmarshal(fsE.Body.Bytes(), &entryResp)
	if entryResp.Total != 1 || entryResp.Submissions[0].PagePath != "/survey" {
		t.Fatalf("FormSubmissions entry filter = %+v", entryResp)
	}
	if exp := doReq(h.ExportFormSubmissions, http.MethodGet, "/?mode=entry", "", map[string]string{"id": camp.ID}, ""); exp.Code != http.StatusOK || !strings.Contains(exp.Body.String(), "alice@acme.test") {
		t.Fatalf("ExportFormSubmissions = %d", exp.Code)
	}
	if exp := doReq(h.ExportStats, http.MethodGet, "/", "", map[string]string{"id": camp.ID}, ""); exp.Code != http.StatusOK || !strings.Contains(exp.Body.String(), "alice@acme.test") {
		t.Fatalf("ExportStats = %d", exp.Code)
	}
	if rep := doReq(h.Report, http.MethodGet, "/?format=json&download=0", "", map[string]string{"id": camp.ID}, ""); rep.Code != http.StatusOK || !strings.Contains(rep.Body.String(), "Telemetry Drill") {
		t.Fatalf("Report JSON = %d", rep.Code)
	}

	// Archive -> download -> block mutation (409) -> restore -> report 404 on missing.
	if arch := doReq(h.HandleArchive, http.MethodPost, "/", "", map[string]string{"id": camp.ID}, ""); arch.Code != http.StatusOK {
		t.Fatalf("HandleArchive = %d (%s)", arch.Code, arch.Body.String())
	}
	if dl := doReq(h.HandleArchiveDownload, http.MethodGet, "/", "", map[string]string{"id": camp.ID}, ""); dl.Code != http.StatusOK || !bytes.HasPrefix(dl.Body.Bytes(), []byte("PK")) {
		t.Fatalf("HandleArchiveDownload = %d", dl.Code)
	}
	if blk := doReq(h.Update, http.MethodPut, "/", `{"name":"Blocked"}`, map[string]string{"id": camp.ID}, ""); blk.Code != http.StatusConflict {
		t.Fatalf("archived Update = %d, want 409", blk.Code)
	}
	if rest := doReq(h.HandleRestore, http.MethodPost, "/", "", map[string]string{"id": camp.ID}, ""); rest.Code != http.StatusOK {
		t.Fatalf("HandleRestore = %d (%s)", rest.Code, rest.Body.String())
	}
	if miss := doReq(h.Report, http.MethodGet, "/?format=json", "", map[string]string{"id": "missing"}, ""); miss.Code != http.StatusNotFound {
		t.Fatalf("Report missing = %d, want 404", miss.Code)
	}
}

func TestCampaignAutoResolvesOrgNameAndWarRoomIntranetZones(t *testing.T) {
	h, st, _ := newCampaignTestHarness(t)
	ctx := context.Background()

	org1, err := st.CreateUnit(ctx, store.OrgUnit{Name: "星辰科技集团", Kind: "company"})
	if err != nil {
		t.Fatalf("CreateUnit 1: %v", err)
	}
	org2, err := st.CreateUnit(ctx, store.OrgUnit{Name: "研发中心", Kind: "department", ParentID: org1.ID})
	if err != nil {
		t.Fatalf("CreateUnit 2: %v", err)
	}

	// Create with org_unit_id only -> org_name auto-resolved.
	rec := doReq(h.Create, http.MethodPost, "/admin/api/campaigns", `{"name":"Auto Org Drill","org_unit_id":"`+org1.ID+`","targets":["u1@demo.test"]}`, nil, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("Create = %d (%s)", rec.Code, rec.Body.String())
	}
	var created store.Campaign
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.OrgName != "星辰科技集团" {
		t.Fatalf("auto-resolved OrgName = %q, want 星辰科技集团", created.OrgName)
	}

	// Update org_unit_id without org_name -> org_name refreshes to new unit.
	upd := doReq(h.Update, http.MethodPut, "/admin/api/campaigns/"+created.ID, `{"org_unit_id":"`+org2.ID+`"}`, map[string]string{"id": created.ID}, "")
	if upd.Code != http.StatusOK {
		t.Fatalf("Update = %d (%s)", upd.Code, upd.Body.String())
	}
	var updated store.Campaign
	_ = json.Unmarshal(upd.Body.Bytes(), &updated)
	if updated.OrgName != "研发中心" {
		t.Fatalf("updated OrgName = %q, want 研发中心", updated.OrgName)
	}

	// Configure intranet CIDR zone and verify War Room breaks out custom zone + count.
	if _, err := h.geoip.SetIntranetZones([]geoip.IntranetZone{{CIDR: "10.20.14.0/24", Label: "北京总部 · 研发办公网"}}); err != nil {
		t.Fatalf("SetIntranetZones: %v", err)
	}
	tgts, _, _ := st.ListTargets(ctx, created.ID, 1, 10)
	if err := st.WriteCampaignEvent(ctx, store.CampaignEvent{
		CampaignID: created.ID, TargetID: tgts[0].ID, EventType: "link_clicked",
		IP: "10.20.14.22", UserAgent: "Mozilla/5.0 Chrome/131.0", CreatedAt: doctime.New(time.Now()),
	}); err != nil {
		t.Fatalf("WriteCampaignEvent: %v", err)
	}
	h.InvalidateAllWarRooms()

	wrRec := doReq(h.WarRoom, http.MethodGet, "/admin/api/campaigns/"+created.ID+"/war-room", "", map[string]string{"id": created.ID}, "")
	if wrRec.Code != http.StatusOK {
		t.Fatalf("WarRoom = %d (%s)", wrRec.Code, wrRec.Body.String())
	}
	var wr domaincampaign.CampaignWarRoomResponse
	_ = json.Unmarshal(wrRec.Body.Bytes(), &wr)
	if wr.IntranetZoneCount != 1 {
		t.Fatalf("IntranetZoneCount = %d, want 1", wr.IntranetZoneCount)
	}
	if len(wr.GeoRegions) != 1 || wr.GeoRegions[0].Region != "北京总部 · 研发办公网" || !wr.GeoRegions[0].IsZone {
		t.Fatalf("GeoRegions = %+v, want custom zone 北京总部 · 研发办公网", wr.GeoRegions)
	}

	// Clearing org_unit_id without explicit org_name also clears stale org_name.
	clr := doReq(h.Update, http.MethodPut, "/admin/api/campaigns/"+created.ID, `{"org_unit_id":""}`, map[string]string{"id": created.ID}, "")
	if clr.Code != http.StatusOK {
		t.Fatalf("Clear org_unit_id = %d (%s)", clr.Code, clr.Body.String())
	}
	var cleared store.Campaign
	_ = json.Unmarshal(clr.Body.Bytes(), &cleared)
	if cleared.OrgName != "" || cleared.OrgUnitID != "" {
		t.Fatalf("expected cleared OrgUnitID and OrgName, got id=%q name=%q", cleared.OrgUnitID, cleared.OrgName)
	}

	// Invalid .pgbundle payload must return 422 validation error, never 500.
	badImport := doReq(h.ImportBundle, http.MethodPost, "/admin/api/campaigns/bundle/import", "not-a-zip-archive", nil, "")
	if badImport.Code != http.StatusUnprocessableEntity {
		t.Fatalf("ImportBundle invalid archive = %d, want 422 (%s)", badImport.Code, badImport.Body.String())
	}
}
