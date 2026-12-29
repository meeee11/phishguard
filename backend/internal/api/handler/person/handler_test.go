package person

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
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

func TestPersonCRUDImportAndResolveSmoke(t *testing.T) {
	h, _ := newTestHandler(t)

	// Create with org_path auto-creation + Get + List + Update + Resolve + Facets
	rec := doReq(h.Create, http.MethodPost, "/api/persons", `{"email":"alice@acme.test","display_name":"Alice","org_path":"ACME/Finance","tags":["vip"]}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	var detail dto.PersonDetailResponse
	_ = json.NewDecoder(rec.Body).Decode(&detail)
	if detail.Person.PrimaryAddress != "alice@acme.test" || len(detail.Memberships) != 1 {
		t.Fatalf("detail = %+v", detail)
	}
	id := detail.Person.ID
	if r := doReq(h.Get, http.MethodGet, "/api/persons/"+id, "", map[string]string{"id": id}); r.Code != http.StatusOK {
		t.Fatalf("get = %d", r.Code)
	}
	if r := doReq(h.List, http.MethodGet, "/api/persons?q=alice", "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), id) {
		t.Fatalf("list = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(h.Update, http.MethodPut, "/api/persons/"+id, `{"display_name":"Alice Chen"}`, map[string]string{"id": id}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "Alice Chen") {
		t.Fatalf("update = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(h.ResolveAddresses, http.MethodPost, "/api/persons/resolve", `{"addresses":["alice@acme.test"]}`, nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), id) {
		t.Fatalf("resolve = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(h.Facets, http.MethodGet, "/api/persons/facets", "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "vip") {
		t.Fatalf("facets = %d %s", r.Code, r.Body.String())
	}

	// CSV import + JSON import + Delete + BatchDelete
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "people.csv")
	_, _ = fw.Write([]byte("email,name,org_path\nbob@acme.test,Bob,ACME/IT\n,MissingEmail,\n"))
	_ = mw.WriteField("roster_name", "CSV Roster")
	_ = mw.Close()
	csvReq := httptest.NewRequest(http.MethodPost, "/api/persons/import-csv", &buf)
	csvReq.Header.Set("Content-Type", mw.FormDataContentType())
	csvRec := httptest.NewRecorder()
	h.ImportCSV(csvRec, csvReq)
	if csvRec.Code != http.StatusOK || !strings.Contains(csvRec.Body.String(), `"created":1`) || !strings.Contains(csvRec.Body.String(), `"skipped"`) {
		t.Fatalf("import-csv = %d %s", csvRec.Code, csvRec.Body.String())
	}
	if r := doReq(h.Delete, http.MethodDelete, "/api/persons/"+id, "", map[string]string{"id": id}); r.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", r.Code)
	}
	if r := doReq(h.BatchDelete, http.MethodPost, "/api/persons/batch-delete", `{"ids":["missing-id"]}`, nil); r.Code != http.StatusOK {
		t.Fatalf("batch-delete = %d %s", r.Code, r.Body.String())
	}
}
