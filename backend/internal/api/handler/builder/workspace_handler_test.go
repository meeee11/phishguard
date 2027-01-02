package builder

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"phishguard/internal/payload/model"
)

func TestBehaviorWorkspaceListStrippingDetailAndBodyLimit(t *testing.T) {
	h, _ := newTestBuilderHandler(t)

	// 3.5 MiB binary -> ~4.67 MiB base64, exceeding the default 4 MiB JSON body cap
	// but well within the 24 MiB behavior profile limit and 4 MiB per-file limit.
	bigBin := make([]byte, 3<<20+512<<10)
	for i := range bigBin {
		bigBin[i] = byte(i % 251)
	}
	bp := model.BehaviorProfile{
		SchemaVersion: 1,
		CustomSource:  "int main() { return 0; }",
		Compile:       &model.CompileOptions{Std: "c++20"},
		Files: []model.WorkspaceFile{
			{Path: "include/a.h", Content: "#pragma once\n"},
			{Path: "resources/big.bin", ContentBase64: base64.StdEncoding.EncodeToString(bigBin)},
		},
	}
	body, _ := json.Marshal(map[string]any{"name": "ws-prof", "config": bp})
	if len(body) <= 4<<20 {
		t.Fatalf("expected test body > 4 MiB, got %d", len(body))
	}
	req := httptest.NewRequest(http.MethodPost, "/api/builder/behavior-profiles", bytes.NewReader(body))
	req.URL.Path = "/api/builder/behavior-profiles"
	rec := httptest.NewRecorder()
	h.CreateProfile(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create workspace profile status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var created model.ProfileRecord
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	// List should omit inline bytes and carry summaries.
	lreq := httptest.NewRequest(http.MethodGet, "/api/builder/behavior-profiles", nil)
	lreq.URL.Path = "/api/builder/behavior-profiles"
	lreq.SetPathValue("kind", model.KindBehavior)
	lrec := httptest.NewRecorder()
	h.ListProfiles(lrec, lreq)
	if lrec.Code != http.StatusOK {
		t.Fatalf("list status = %d", lrec.Code)
	}
	if strings.Contains(lrec.Body.String(), "content_base64") {
		t.Fatal("list response leaked content_base64")
	}
	var listResp struct {
		Data []model.ProfileRecord `json:"data"`
	}
	if err := json.Unmarshal(lrec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range listResp.Data {
		if item.ID != created.ID {
			continue
		}
		found = true
		var m map[string]any
		_ = json.Unmarshal(item.Config, &m)
		files := m["files"].([]any)
		if len(files) != 2 {
			t.Fatalf("expected 2 file summaries, got %v", files)
		}
		first := files[0].(map[string]any)
		if first["path"] == nil || first["size"] == nil || first["sha256"] == nil {
			t.Fatalf("summary missing fields: %v", first)
		}
	}
	if !found {
		t.Fatal("created profile not found in list")
	}

	// GetProfile returns full inline content for editing.
	greq := httptest.NewRequest(http.MethodGet, "/api/builder/behavior-profiles/"+created.ID, nil)
	greq.URL.Path = "/api/builder/behavior-profiles/" + created.ID
	greq.SetPathValue("kind", model.KindBehavior)
	greq.SetPathValue("id", created.ID)
	grec := httptest.NewRecorder()
	h.GetProfile(grec, greq)
	if grec.Code != http.StatusOK {
		t.Fatalf("get status = %d", grec.Code)
	}
	var full model.ProfileRecord
	if err := json.Unmarshal(grec.Body.Bytes(), &full); err != nil {
		t.Fatal(err)
	}
	var gotCfg model.BehaviorProfile
	if err := json.Unmarshal(full.Config, &gotCfg); err != nil {
		t.Fatal(err)
	}
	if len(gotCfg.Files) != 2 || gotCfg.Files[1].ContentBase64 != base64.StdEncoding.EncodeToString(bigBin) {
		t.Fatal("GetProfile did not return full inline workspace file content")
	}

	// Unsafe path is rejected with 422.
	bad := model.BehaviorProfile{
		SchemaVersion: 1, CustomSource: "int main() { return 0; }",
		Files: []model.WorkspaceFile{{Path: "../outside.h", Content: "x"}},
	}
	badBody, _ := json.Marshal(map[string]any{"name": "bad", "config": bad})
	breq := httptest.NewRequest(http.MethodPost, "/api/builder/behavior-profiles", bytes.NewReader(badBody))
	breq.URL.Path = "/api/builder/behavior-profiles"
	brec := httptest.NewRecorder()
	h.CreateProfile(brec, breq)
	if brec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for traversal path, got %d", brec.Code)
	}
}
