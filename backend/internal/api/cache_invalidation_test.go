package api

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"phishguard/internal/api/dto"
	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	domaintracking "phishguard/internal/domain/tracking"
	eventservice "phishguard/internal/service/events"
	"phishguard/internal/store"
	"phishguard/pkg/i18n"
)

func TestReadCacheInvalidatesImmediatelyOnWritesAndBrokerEvents(t *testing.T) {
	if err := i18n.Load(); err != nil {
		t.Fatalf("i18n.Load: %v", err)
	}
	st, db := newTestStore(t)
	defer db.Close()
	srv := NewServerWithStore("/manage-test", st, nil, t.TempDir())
	defer srv.Close()
	cookie := loginAsAdmin(t, srv, st)

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(cookie)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// 1. Readiness cache invalidates on org create.
	var r1, r2 struct {
		Steps []struct {
			Key  string `json:"key"`
			Done bool   `json:"done"`
		} `json:"steps"`
	}
	_ = json.Unmarshal(doReq(http.MethodGet, "/manage-test/api/dashboard/readiness", "").Body.Bytes(), &r1)
	if len(r1.Steps) == 0 || r1.Steps[0].Key != "org" || r1.Steps[0].Done {
		t.Fatalf("expected org step false, got %+v", r1.Steps)
	}
	if rec := doReq(http.MethodPost, "/manage-test/api/org-units", `{"name":"ACME HQ","kind":"company"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create org = %d: %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(doReq(http.MethodGet, "/manage-test/api/dashboard/readiness", "").Body.Bytes(), &r2)
	if !r2.Steps[0].Done {
		t.Fatalf("readiness cache returned stale org=false")
	}

	// 2. Summary cache invalidates on campaign create.
	var sum1, sum2 dto.DashboardSummaryResponse
	_ = json.Unmarshal(doReq(http.MethodGet, "/manage-test/api/dashboard/summary", "").Body.Bytes(), &sum1)
	if sum1.CampaignTotal != 0 {
		t.Fatalf("summary #1 CampaignTotal = %d, want 0", sum1.CampaignTotal)
	}
	campRec := doReq(http.MethodPost, "/manage-test/api/campaigns", `{"name":"Cache Test Drill"}`)
	var createdCamp struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(campRec.Body.Bytes(), &createdCamp); campRec.Code != http.StatusCreated || err != nil || createdCamp.ID == "" {
		t.Fatalf("create campaign = %d: %s", campRec.Code, campRec.Body.String())
	}
	_ = json.Unmarshal(doReq(http.MethodGet, "/manage-test/api/dashboard/summary", "").Body.Bytes(), &sum2)
	if sum2.CampaignTotal != 1 {
		t.Fatalf("summary #2 CampaignTotal = %d, want 1", sum2.CampaignTotal)
	}

	// 3. War Room language isolation + broker invalidation + gzip.
	ctx := context.Background()
	if _, err := st.AddTargets(ctx, createdCamp.ID, []string{"alice@acme.test"}); err != nil {
		t.Fatalf("AddTargets: %v", err)
	}
	targets, _, _ := st.ListTargets(ctx, createdCamp.ID, 1, 10)
	_ = st.WriteCampaignEvent(ctx, store.CampaignEvent{
		CampaignID: createdCamp.ID, TargetID: targets[0].ID,
		EventType: string(domaintracking.EventLinkClicked), IP: "10.0.0.5", CreatedAt: doctime.New(time.Now().UTC()),
	})
	srv.broker.Publish(eventservice.Event{Topic: eventservice.CampaignTopic(createdCamp.ID), Type: eventservice.TypeCampaignActivity, CampaignID: createdCamp.ID})

	fetchWR := func(lang string) domaincampaign.CampaignWarRoomResponse {
		rec := doReq(http.MethodGet, "/manage-test/api/campaigns/"+createdCamp.ID+"/war-room?lang="+lang, "")
		var out domaincampaign.CampaignWarRoomResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("war-room(%s) = %d err=%v", lang, rec.Code, err)
		}
		return out
	}
	if wrZH := fetchWR("zh"); len(wrZH.GeoRegions) != 1 || wrZH.GeoRegions[0].Region != "内网 / LAN" {
		t.Fatalf("ZH region = %+v", wrZH.GeoRegions)
	}
	if wrEN := fetchWR("en"); len(wrEN.GeoRegions) != 1 || wrEN.GeoRegions[0].Region != "Private / LAN" || wrEN.Funnel.Submitted != 0 {
		t.Fatalf("EN war-room = %+v", wrEN)
	}
	_ = st.WriteCampaignEvent(ctx, store.CampaignEvent{
		CampaignID: createdCamp.ID, TargetID: targets[0].ID,
		EventType: string(store.EventFormSubmitted), IP: "10.0.0.5", CreatedAt: doctime.New(time.Now().UTC()),
	})
	srv.broker.Publish(eventservice.Event{Topic: eventservice.CampaignTopic(createdCamp.ID), Type: eventservice.TypeCampaignActivity, CampaignID: createdCamp.ID})
	if wrAfter := fetchWR("en"); wrAfter.Funnel.Submitted != 1 {
		t.Fatalf("post-broker Submitted = %d, want 1", wrAfter.Funnel.Submitted)
	}

	gzReq := httptest.NewRequest(http.MethodGet, "/manage-test/api/campaigns/"+createdCamp.ID+"/war-room?lang=en", nil)
	gzReq.Header.Set("Accept-Encoding", "gzip")
	gzReq.AddCookie(cookie)
	gzRec := httptest.NewRecorder()
	srv.ServeHTTP(gzRec, gzReq)
	if gzRec.Code != http.StatusOK || gzRec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("gzip war-room = %d ce=%q", gzRec.Code, gzRec.Header().Get("Content-Encoding"))
	}
	gr, err := gzip.NewReader(gzRec.Body)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer gr.Close()
	raw, _ := io.ReadAll(gr)
	var decoded domaincampaign.CampaignWarRoomResponse
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded.Funnel.Submitted != 1 {
		t.Fatalf("gunzipped war-room err=%v submitted=%d", err, decoded.Funnel.Submitted)
	}
}
