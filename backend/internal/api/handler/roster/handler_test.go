package roster

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"phishguard/internal/api/dto"
	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
)

func newTestHandler(t *testing.T) (*Handler, store.Store) {
	t.Helper()
	db, err := sqlite.OpenSQLiteAndMigrate(context.Background(), ":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	st := sqlite.New(db)
	return New(st, nil), st
}

func doReq(fn http.HandlerFunc, method, path, body string, pathVals map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range pathVals {
		req.SetPathValue(k, v)
	}
	rec := httptest.NewRecorder()
	fn(rec, req)
	return rec
}

func TestRosterCRUDAndVersionsSmoke(t *testing.T) {
	h, st := newTestHandler(t)
	ctx := context.Background()
	p1, err := st.CreatePerson(ctx, store.Person{DisplayName: "Alice", Addresses: []store.PersonAddress{{Address: "alice@example.com", IsPrimary: true}}})
	if err != nil {
		t.Fatalf("create p1: %v", err)
	}
	p2, err := st.CreatePerson(ctx, store.Person{DisplayName: "Bob", Addresses: []store.PersonAddress{{Address: "bob@example.com", IsPrimary: true}}})
	if err != nil {
		t.Fatalf("create p2: %v", err)
	}

	// Create + Get + List + Update
	rec := doReq(h.Create, http.MethodPost, "/api/rosters", `{"name":"Finance Q1","notes":"v1"}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	var created dto.RosterResponse
	_ = json.NewDecoder(rec.Body).Decode(&created)
	if rec := doReq(h.Get, http.MethodGet, "/api/rosters/"+created.ID, "", map[string]string{"id": created.ID}); rec.Code != http.StatusOK {
		t.Fatalf("get = %d", rec.Code)
	}
	if rec := doReq(h.List, http.MethodGet, "/api/rosters?q=Finance", "", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), created.ID) {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(h.Update, http.MethodPut, "/api/rosters/"+created.ID, `{"name":"Finance Q2"}`, map[string]string{"id": created.ID}); rec.Code != http.StatusOK {
		t.Fatalf("update = %d %s", rec.Code, rec.Body.String())
	}

	// Create v1, publish it (freezes mutations), create v2 with p2, diff v1->v2
	v1Rec := doReq(h.CreateVersion, http.MethodPost, "/api/rosters/"+created.ID+"/versions", `{"person_ids":["`+p1.ID+`"]}`, map[string]string{"id": created.ID})
	if v1Rec.Code != http.StatusCreated {
		t.Fatalf("v1 = %d %s", v1Rec.Code, v1Rec.Body.String())
	}
	var v1 dto.RosterVersionResponse
	_ = json.NewDecoder(v1Rec.Body).Decode(&v1)
	if rec := doReq(h.PublishVersion, http.MethodPost, "/api/roster-versions/"+v1.ID+"/publish", "", map[string]string{"vid": v1.ID}); rec.Code != http.StatusOK {
		t.Fatalf("publish = %d", rec.Code)
	}
	if rec := doReq(h.AddMembers, http.MethodPost, "/api/roster-versions/"+v1.ID+"/members", `{"person_ids":["`+p2.ID+`"]}`, map[string]string{"vid": v1.ID}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("mutate published = %d, want 422", rec.Code)
	}
	v2Rec := doReq(h.CreateVersion, http.MethodPost, "/api/rosters/"+created.ID+"/versions", `{"person_ids":["`+p2.ID+`"]}`, map[string]string{"id": created.ID})
	var v2 dto.RosterVersionResponse
	_ = json.NewDecoder(v2Rec.Body).Decode(&v2)
	diffRec := doReq(h.HandleVersionDiff, http.MethodGet, "/api/roster-versions/diff?from="+v1.ID+"&to="+v2.ID, "", nil)
	if diffRec.Code != http.StatusOK {
		t.Fatalf("diff = %d %s", diffRec.Code, diffRec.Body.String())
	}
	var diff dto.RosterDiffResponse
	_ = json.NewDecoder(diffRec.Body).Decode(&diff)
	if len(diff.Added) != 1 || len(diff.Removed) != 1 {
		t.Fatalf("diff = %+v", diff)
	}
	// Published roster cannot be deleted; draft version can.
	if rec := doReq(h.Delete, http.MethodDelete, "/api/rosters/"+created.ID, "", map[string]string{"id": created.ID}); rec.Code != http.StatusConflict {
		t.Fatalf("delete published roster = %d, want 409", rec.Code)
	}
	if rec := doReq(h.DeleteVersion, http.MethodDelete, "/api/roster-versions/"+v2.ID, "", map[string]string{"vid": v2.ID}); rec.Code != http.StatusNoContent {
		t.Fatalf("delete draft version = %d, want 204", rec.Code)
	}
}
