package drop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
)

func TestListDropEventsAcceptsAllSevenKinds(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "drops.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)
	h := New(st)

	for _, kind := range []string{
		store.DropEmailBlocked, store.DropDuplicateSubmit, store.DropScanner, store.DropInvalidToken,
		store.DropWrongPageType, store.DropTriggerRejected, store.DropStalePage,
	} {
		_ = st.WriteDropEvent(ctx, store.DropEvent{Kind: kind, Channel: "site", Detail: "test " + kind})
		req := httptest.NewRequest(http.MethodGet, "/api/drop-events?kind="+kind, nil)
		rec := httptest.NewRecorder()
		h.ListDropEvents(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET kind=%s status=%d body=%s", kind, rec.Code, rec.Body.String())
		}
		var payload struct {
			Total  int            `json:"total"`
			Counts map[string]int `json:"counts"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal kind=%s: %v", kind, err)
		}
		if payload.Total != 1 || payload.Counts[kind] != 1 {
			t.Fatalf("kind=%s payload=%+v, want total=1 counts[%s]=1", kind, payload, kind)
		}
	}
}
