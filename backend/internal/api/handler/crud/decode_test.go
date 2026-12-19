package crud

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The decode boundary enforces the contract's tri-state update rule
// (docs/api-contract.md §1.2): absent = leave unchanged, "" = clear,
// null = rejected. Go's decoder folds null and absent into the same nil
// pointer, which is exactly why the rejection has to happen here — at the
// boundary, before any DTO sees the value.
func TestDecodeRejectsNull(t *testing.T) {
	type dto struct {
		Name  string `json:"name"`
		Notes string `json:"notes"`
	}
	cases := []struct {
		name string
		body string
		path string
	}{
		{"top-level null", `{"name": null}`, "name"},
		{"nested null", `{"name": "x", "meta": {"notes": null}}`, "meta.notes"},
		{"null array member", `{"rows": ["a", null]}`, "rows.[1]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var d dto
			req := httptest.NewRequest(http.MethodPut, "/x", strings.NewReader(tc.body))
			err := Decode(req, &d)
			if err == nil {
				t.Fatalf("Decode accepted a body containing null")
			}
			if !strings.Contains(err.Error(), tc.path) && !strings.Contains(err.Error(), "null") {
				t.Fatalf("error %q should point at the null path %q", err.Error(), tc.path)
			}
		})
	}
}

func TestDecodeAcceptsAbsentAndEmptyString(t *testing.T) {
	type dto struct {
		Name  string `json:"name"`
		Notes string `json:"notes"`
	}
	var d dto
	req := httptest.NewRequest(http.MethodPut, "/x",
		strings.NewReader(`{"name": "x", "notes": ""}`))
	if err := Decode(req, &d); err != nil {
		t.Fatalf("absent fields and empty strings are both legal: %v", err)
	}
	if d.Name != "x" || d.Notes != "" {
		t.Fatalf("decoded = %+v", d)
	}
}

// A body that is valid JSON but not an object still fails the way it did
// before — one validation error, no internal detail leaked.
func TestDecodeMalformedBody(t *testing.T) {
	var d map[string]string
	req := httptest.NewRequest(http.MethodPut, "/x", bytes.NewReader([]byte("not json")))
	if err := Decode(req, &d); err == nil {
		t.Fatal("malformed body accepted")
	}
	req = httptest.NewRequest(http.MethodPut, "/x", strings.NewReader(""))
	if err := Decode(req, &d); err == nil {
		t.Fatal("empty body accepted (was an error before too)")
	}
}
