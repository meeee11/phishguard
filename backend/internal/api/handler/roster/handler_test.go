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

func TestRosterCRUDAndMembersSmoke(t *testing.T) {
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
	rec := doReq(h.Create, http.MethodPost, "/api/rosters", `{"name":"Finance Q1","notes":"initial"}`, nil)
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

	// Add members, list members, remove member, export, delete roster
	if rec := doReq(h.AddMembers, http.MethodPost, "/api/rosters/"+created.ID+"/members", `{"person_ids":["`+p1.ID+`","`+p2.ID+`"]}`, map[string]string{"id": created.ID}); rec.Code != http.StatusOK {
		t.Fatalf("add members = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(h.ListMembers, http.MethodGet, "/api/rosters/"+created.ID+"/members", "", map[string]string{"id": created.ID}); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "alice@example.com") {
		t.Fatalf("list members = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(h.RemoveMember, http.MethodDelete, "/api/rosters/"+created.ID+"/members/"+p1.ID, "", map[string]string{"id": created.ID, "pid": p1.ID}); rec.Code != http.StatusNoContent {
		t.Fatalf("remove member = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(h.Usage, http.MethodGet, "/api/rosters/"+created.ID+"/usage", "", map[string]string{"id": created.ID}); rec.Code != http.StatusOK {
		t.Fatalf("usage = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(h.Export, http.MethodGet, "/api/rosters/"+created.ID+"/export", "", map[string]string{"id": created.ID}); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "bob@example.com") {
		t.Fatalf("export = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(h.Delete, http.MethodDelete, "/api/rosters/"+created.ID, "", map[string]string{"id": created.ID}); rec.Code != http.StatusNoContent {
		t.Fatalf("delete roster = %d, want 204", rec.Code)
	}
}
