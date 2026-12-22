package response

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExportCSVInitialErrorReturns500AndSecurityHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	ExportCSV(rec, "test.csv", []string{"col1", "col2"}, func(write func(...string)) error {
		return errors.New("db offline")
	})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := rec.Header().Get("Content-Disposition"); got != "" {
		t.Fatalf("expected empty Content-Disposition on pre-flush error, got %q", got)
	}
	if strings.Contains(rec.Body.String(), "db offline") {
		t.Fatalf("raw internal error leaked in response body: %s", rec.Body.String())
	}
}

func TestExportCSVSuccessSetsNoStoreAndBOM(t *testing.T) {
	rec := httptest.NewRecorder()
	ExportCSV(rec, "ok.csv", []string{"a", "b"}, func(write func(...string)) error {
		write("1", "2")
		return nil
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing security headers: %+v", rec.Header())
	}
	if !strings.HasPrefix(rec.Body.String(), "\xEF\xBB\xBFa,b\r\n1,2\r\n") {
		t.Fatalf("unexpected CSV body: %q", rec.Body.String())
	}
}
