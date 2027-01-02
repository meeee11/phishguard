package api

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
)

func newTestStore(t *testing.T) (store.Store, *sql.DB) {
	t.Helper()
	name := strings.NewReplacer("/", "_", " ", "_", "#", "_", ":", "_").Replace(t.Name())
	db, err := sqlite.OpenSQLiteAndMigrate(context.Background(), fmt.Sprintf("file:testdb_%s?mode=memory&cache=shared", name))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	return sqlite.New(db), db
}

func loginAsAdmin(t *testing.T, srv *Server, st store.Store) *http.Cookie {
	t.Helper()
	u, p, err := st.EnsureAdmin(context.Background())
	if err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, srv.adminPath+"/api/auth/login", strings.NewReader(`{"username":"`+u+`","password":"`+p+`"}`))
	req.Header.Set("Content-Type", "application/json")
	srv.ServeHTTP(rr, req)
	resp := rr.Result()
	defer resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.Name == "phishguard_session" {
			return c
		}
	}
	t.Fatalf("no session cookie in login response (status %d)", resp.StatusCode)
	return nil
}
