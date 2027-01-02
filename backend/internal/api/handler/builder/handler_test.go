package builder

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"phishguard/internal/api/shared"
	"phishguard/internal/crypto"
	"phishguard/internal/payload/build"
	"phishguard/internal/payload/model"
	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
)

func newTestBuilderHandler(t *testing.T) (*Handler, *sqlite.Store) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "builder_handler.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)
	kr, err := crypto.EnsureBeaconKeyring(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	buildSvc := build.New(st, kr, build.NewCompiler(), nil)
	h := New(Options{Store: st, BuildSvc: buildSvc, ArtifactDir: t.TempDir()})
	h.SetKeyring(kr)
	return h, st
}

func TestCatalogAndSchemasEndpoints(t *testing.T) {
	h, _ := newTestBuilderHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/api/builder/catalog", nil)
	rec := httptest.NewRecorder()
	h.Catalog(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /builder/catalog status = %d body = %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Codecs     []string `json:"codecs"`
		Modules    []any    `json:"modules"`
		Actions    []any    `json:"actions"`
		Deliveries []string `json:"delivery_node_types"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}
	if len(payload.Codecs) != 3 || len(payload.Modules) != 0 || len(payload.Actions) != 0 || len(payload.Deliveries) == 0 {
		t.Fatalf("unexpected catalog: codecs=%v modules=%d actions=%d deliveries=%v", payload.Codecs, len(payload.Modules), len(payload.Actions), payload.Deliveries)
	}
	for _, kind := range []string{"behavior", "transport", "packaging", "recipe"} {
		sreq := httptest.NewRequest(http.MethodGet, "/api/builder/schemas/"+kind, nil)
		sreq.SetPathValue("kind", kind)
		srec := httptest.NewRecorder()
		h.Schema(srec, sreq)
		if srec.Code != http.StatusOK {
			t.Fatalf("schema %s status = %d", kind, srec.Code)
		}
		var schema map[string]any
		if err := json.Unmarshal(srec.Body.Bytes(), &schema); err != nil {
			t.Fatalf("schema %s invalid JSON: %v", kind, err)
		}
		if schema["$schema"] != "https://json-schema.org/draft/2020-12/schema" {
			t.Fatalf("schema %s draft mismatch: %v", kind, schema["$schema"])
		}
	}
}

func TestProfileOptimisticLockInUseAndRecipePinPreservation(t *testing.T) {
	h, st := newTestBuilderHandler(t)
	_ = st
	behavior := model.BehaviorProfile{SchemaVersion: 1, CustomSource: "int main() { return 0; }\n"}
	body, _ := json.Marshal(map[string]any{"name": "p1", "config": behavior})
	req := httptest.NewRequest(http.MethodPost, "/api/builder/behavior-profiles", bytes.NewReader(body))
	req.URL.Path = "/api/builder/behavior-profiles"
	rec := httptest.NewRecorder()
	h.CreateProfile(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create behavior status = %d body = %s", rec.Code, rec.Body.String())
	}
	var ap model.ProfileRecord
	if err := json.Unmarshal(rec.Body.Bytes(), &ap); err != nil {
		t.Fatal(err)
	}
	// Update advances revision 1 -> 2.
	updBody, _ := json.Marshal(map[string]any{"name": "p1-v2", "config": behavior, "expected_revision": 1})
	updReq := httptest.NewRequest(http.MethodPut, "/api/builder/behavior-profiles/"+ap.ID, bytes.NewReader(updBody))
	updReq.SetPathValue("id", ap.ID)
	updReq.URL.Path = "/api/builder/behavior-profiles/" + ap.ID
	updRec := httptest.NewRecorder()
	h.UpdateProfile(updRec, updReq)
	if updRec.Code != http.StatusOK {
		t.Fatalf("update status = %d body = %s", updRec.Code, updRec.Body.String())
	}
	// Stale expected_revision -> 409.
	staleBody, _ := json.Marshal(map[string]any{"name": "p1-v3", "config": behavior, "expected_revision": 1})
	staleReq := httptest.NewRequest(http.MethodPut, "/api/builder/behavior-profiles/"+ap.ID, bytes.NewReader(staleBody))
	staleReq.SetPathValue("id", ap.ID)
	staleReq.URL.Path = "/api/builder/behavior-profiles/" + ap.ID
	staleRec := httptest.NewRecorder()
	h.UpdateProfile(staleRec, staleReq)
	if staleRec.Code != http.StatusConflict {
		t.Fatalf("stale update status = %d want 409 (%s)", staleRec.Code, staleRec.Body.String())
	}

	pkg := model.PackagingProfile{SchemaVersion: 1, Delivery: model.DeliveryProfileConfig{SchemaVersion: 1, Entry: "exe", Nodes: []model.DeliveryNode{{ID: "exe", Type: "executable", Filename: "a.exe"}}}}
	pkgBody, _ := json.Marshal(map[string]any{"name": "d1", "config": pkg})
	pkgReq := httptest.NewRequest(http.MethodPost, "/api/builder/packaging-profiles", bytes.NewReader(pkgBody))
	pkgReq.URL.Path = "/api/builder/packaging-profiles"
	pkgRec := httptest.NewRecorder()
	h.CreateProfile(pkgRec, pkgReq)
	if pkgRec.Code != http.StatusCreated {
		t.Fatalf("create packaging status = %d body = %s", pkgRec.Code, pkgRec.Body.String())
	}
	var dp model.ProfileRecord
	_ = json.Unmarshal(pkgRec.Body.Bytes(), &dp)

	recipe := model.BuildRecipe{
		Name: "r1", Arch: model.ArchX64,
		Refs: model.RecipeRefs{
			Behavior:  model.ResourceRef{ID: ap.ID, Revision: 2, Pin: "pinned"},
			Packaging: model.ResourceRef{ID: dp.ID, Revision: 1, Pin: "pinned"},
		},
		Endpoint:   model.EndpointBinding{CallbackHost: "127.0.0.1", CallbackPort: 443},
		OutputName: "a.exe",
	}
	recipeBody, _ := json.Marshal(recipe)
	rReq := httptest.NewRequest(http.MethodPost, "/api/builder/recipes", bytes.NewReader(recipeBody))
	rRec := httptest.NewRecorder()
	h.CreateRecipe(rRec, rReq)
	if rRec.Code != http.StatusCreated {
		t.Fatalf("create recipe status = %d body = %s", rRec.Code, rRec.Body.String())
	}
	var created model.BuildRecipe
	_ = json.Unmarshal(rRec.Body.Bytes(), &created)

	// Publish behavior r3 with an extra field, then update only the recipe description.
	behaviorV3 := behavior
	behaviorV3.CustomSource = "int main() { return 1; }\n"
	updBody2, _ := json.Marshal(map[string]any{"name": "p1-v3", "config": behaviorV3, "expected_revision": 2})
	updReq2 := httptest.NewRequest(http.MethodPut, "/api/builder/behavior-profiles/"+ap.ID, bytes.NewReader(updBody2))
	updReq2.SetPathValue("id", ap.ID)
	updReq2.URL.Path = "/api/builder/behavior-profiles/" + ap.ID
	updRec2 := httptest.NewRecorder()
	h.UpdateProfile(updRec2, updReq2)
	if updRec2.Code != http.StatusOK {
		t.Fatalf("second update status = %d", updRec2.Code)
	}
	descBody, _ := json.Marshal(map[string]any{
		"name": created.Name, "description": "only a note", "arch": created.Arch,
		"endpoint": created.Endpoint, "output_name": created.OutputName, "expected_revision": created.Revision,
	})
	rUpdReq := httptest.NewRequest(http.MethodPut, "/api/builder/recipes/"+created.ID, bytes.NewReader(descBody))
	rUpdReq.SetPathValue("id", created.ID)
	rUpdRec := httptest.NewRecorder()
	h.UpdateRecipe(rUpdRec, rUpdReq)
	if rUpdRec.Code != http.StatusOK {
		t.Fatalf("update recipe status = %d body = %s", rUpdRec.Code, rUpdRec.Body.String())
	}
	var updated model.BuildRecipe
	_ = json.Unmarshal(rUpdRec.Body.Bytes(), &updated)
	if updated.Refs.Behavior.Revision != 2 || updated.Refs.Behavior.Pin != "pinned" {
		t.Fatalf("recipe silently repinned behavior: %+v", updated.Refs.Behavior)
	}

	// Revision listing and diff.
	revReq := httptest.NewRequest(http.MethodGet, "/api/builder/behavior/"+ap.ID+"/revisions", nil)
	revReq.SetPathValue("kind", "behavior")
	revReq.SetPathValue("id", ap.ID)
	revRec := httptest.NewRecorder()
	h.ListRevisions(revRec, revReq)
	if revRec.Code != http.StatusOK {
		t.Fatalf("list revisions status = %d body = %s", revRec.Code, revRec.Body.String())
	}
	diffReq := httptest.NewRequest(http.MethodGet, "/api/builder/behavior/"+ap.ID+"/diff?from=1&to=3", nil)
	diffReq.SetPathValue("kind", "behavior")
	diffReq.SetPathValue("id", ap.ID)
	diffRec := httptest.NewRecorder()
	h.DiffRevisions(diffRec, diffReq)
	if diffRec.Code != http.StatusOK {
		t.Fatalf("diff status = %d body = %s", diffRec.Code, diffRec.Body.String())
	}
	var diff struct {
		Changes []model.JSONChange `json:"changes"`
	}
	_ = json.Unmarshal(diffRec.Body.Bytes(), &diff)
	if len(diff.Changes) == 0 {
		t.Fatal("expected non-empty diff between r1 and r3")
	}

	// Delete in-use profile returns 409.
	delReq := httptest.NewRequest(http.MethodDelete, "/api/builder/behavior-profiles/"+ap.ID, nil)
	delReq.SetPathValue("id", ap.ID)
	delReq.URL.Path = "/api/builder/behavior-profiles/" + ap.ID
	delRec := httptest.NewRecorder()
	h.DeleteProfile(delRec, delReq)
	if delRec.Code != http.StatusConflict {
		t.Fatalf("delete in-use status = %d want 409 (%s)", delRec.Code, delRec.Body.String())
	}
}

func TestUpdateRecipePreservesOmittedRefsRecordsActorAndEmptyDiffArray(t *testing.T) {
	h, st := newTestBuilderHandler(t)
	ctx := context.Background()
	withActor := func(req *http.Request, username string) *http.Request {
		return req.WithContext(shared.WithActor(req.Context(), store.User{Username: username}))
	}
	do := func(method, path string, body any, actor string) *httptest.ResponseRecorder {
		t.Helper()
		var reader *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			reader = bytes.NewReader(raw)
		} else {
			reader = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, reader)
		req.URL.Path = strings.SplitN(path, "?", 2)[0]
		if actor != "" {
			req = withActor(req, actor)
		}
		rec := httptest.NewRecorder()
		switch {
		case method == http.MethodPost && strings.HasSuffix(path, "/behavior-profiles"):
			h.CreateProfile(rec, req)
		case method == http.MethodPut && strings.Contains(path, "/behavior-profiles/"):
			req.SetPathValue("id", strings.TrimPrefix(path, "/api/builder/behavior-profiles/"))
			h.UpdateProfile(rec, req)
		case method == http.MethodPost && strings.HasSuffix(path, "/packaging-profiles"):
			h.CreateProfile(rec, req)
		case method == http.MethodPost && strings.HasSuffix(path, "/transport-profiles"):
			h.CreateProfile(rec, req)
		case method == http.MethodPost && path == "/api/builder/recipes":
			h.CreateRecipe(rec, req)
		case method == http.MethodPut && strings.HasPrefix(path, "/api/builder/recipes/"):
			req.SetPathValue("id", strings.TrimPrefix(path, "/api/builder/recipes/"))
			h.UpdateRecipe(rec, req)
		default:
			t.Fatalf("unsupported route %s %s", method, path)
		}
		return rec
	}

	behavior := model.BehaviorProfile{SchemaVersion: 1, CustomSource: "int main() { return 0; }\n"}
	rec := do(http.MethodPost, "/api/builder/behavior-profiles", map[string]any{"name": "beh", "config": behavior}, "alice")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create behavior = %d %s", rec.Code, rec.Body.String())
	}
	var beh model.ProfileRecord
	_ = json.Unmarshal(rec.Body.Bytes(), &beh)

	pkg := model.PackagingProfile{SchemaVersion: 1, Delivery: model.DeliveryProfileConfig{SchemaVersion: 1, Entry: "exe", Nodes: []model.DeliveryNode{{ID: "exe", Type: "executable", Filename: "a.exe"}}}}
	rec = do(http.MethodPost, "/api/builder/packaging-profiles", map[string]any{"name": "pkg", "config": pkg}, "alice")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create packaging = %d %s", rec.Code, rec.Body.String())
	}
	var pack model.ProfileRecord
	_ = json.Unmarshal(rec.Body.Bytes(), &pack)

	transportCfg := model.TransportProfile{SchemaVersion: 1, Transport: "https_post", Method: "PUT", Path: "/custom/telemetry", Codec: "json_b64", Response: model.ResponsePolicy{MaxRetries: 2, BaseBackoffMs: 100, MaxBackoffMs: 1000, Jitter: true}}
	rec = do(http.MethodPost, "/api/builder/transport-profiles", map[string]any{"name": "custom-transport", "config": transportCfg}, "alice")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create transport = %d %s", rec.Code, rec.Body.String())
	}
	var tr model.ProfileRecord
	_ = json.Unmarshal(rec.Body.Bytes(), &tr)

	recipeBody := map[string]any{
		"name": "partial-refs", "arch": "x64",
		"refs": map[string]any{
			"behavior":  map[string]any{"id": beh.ID, "revision": 1, "pin": "pinned"},
			"packaging": map[string]any{"id": pack.ID, "revision": 1, "pin": "pinned"},
			"transport": map[string]any{"id": tr.ID, "revision": 1, "pin": "pinned"},
		},
		"endpoint":    map[string]any{"callback_host": "127.0.0.1", "callback_port": 443},
		"output_name": "a.exe",
	}
	rec = do(http.MethodPost, "/api/builder/recipes", recipeBody, "alice")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create recipe = %d %s", rec.Code, rec.Body.String())
	}
	var recipe model.BuildRecipe
	_ = json.Unmarshal(rec.Body.Bytes(), &recipe)

	// Publish behavior revision 2, then update recipe with refs.behavior only.
	behaviorV2 := behavior
	behaviorV2.CustomSource = "int main() { return 2; }\n"
	rec = do(http.MethodPut, "/api/builder/behavior-profiles/"+beh.ID, map[string]any{"name": "beh-v2", "config": behaviorV2, "expected_revision": 1}, "alice")
	if rec.Code != http.StatusOK {
		t.Fatalf("update behavior = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPut, "/api/builder/recipes/"+recipe.ID, map[string]any{
		"name": "partial-refs", "arch": "x64",
		"refs":        map[string]any{"behavior": map[string]any{"id": beh.ID, "revision": 2, "pin": "pinned"}},
		"endpoint":    map[string]any{"callback_host": "127.0.0.1", "callback_port": 443},
		"output_name": "a.exe",
	}, "bob")
	if rec.Code != http.StatusOK {
		t.Fatalf("partial recipe update = %d %s", rec.Code, rec.Body.String())
	}
	var updated model.BuildRecipe
	_ = json.Unmarshal(rec.Body.Bytes(), &updated)
	if updated.Refs.Behavior.Revision != 2 {
		t.Fatalf("behavior ref not updated: %+v", updated.Refs.Behavior)
	}
	if updated.Refs.Packaging.ID != pack.ID || updated.Refs.Packaging.Revision != 1 {
		t.Fatalf("omitted packaging ref was dropped: %+v", updated.Refs.Packaging)
	}
	if updated.Refs.Transport == nil || updated.Refs.Transport.ID != tr.ID || updated.Refs.Transport.Revision != 1 {
		t.Fatalf("omitted custom transport ref was dropped: %+v", updated.Refs.Transport)
	}

	rev1, err := st.GetRevision(ctx, model.KindRecipe, recipe.ID, 1)
	if err != nil || rev1.CreatedBy != "alice" {
		t.Fatalf("recipe r1 created_by = %q err=%v", rev1.CreatedBy, err)
	}
	rev2, err := st.GetRevision(ctx, model.KindRecipe, recipe.ID, 2)
	if err != nil || rev2.CreatedBy != "bob" {
		t.Fatalf("recipe r2 created_by = %q err=%v", rev2.CreatedBy, err)
	}

	// Same-revision diff must return [] rather than null.
	diffReq := httptest.NewRequest(http.MethodGet, "/api/builder/recipe/"+recipe.ID+"/diff?from=1&to=1", nil)
	diffReq.SetPathValue("kind", "recipe")
	diffReq.SetPathValue("id", recipe.ID)
	diffRec := httptest.NewRecorder()
	h.DiffRevisions(diffRec, diffReq)
	if diffRec.Code != http.StatusOK {
		t.Fatalf("same revision diff = %d %s", diffRec.Code, diffRec.Body.String())
	}
	if !strings.Contains(diffRec.Body.String(), `"changes":[]`) {
		t.Fatalf("same revision diff must serialize changes as [] not null: %s", diffRec.Body.String())
	}

	// RestoreRevision on a profile must preserve the caller's custom note.
	restoreBody, _ := json.Marshal(map[string]any{"revision": 1, "note": "rollback after QA"})
	restoreReq := withActor(httptest.NewRequest(http.MethodPost, "/api/builder/behavior/"+beh.ID+"/restore", bytes.NewReader(restoreBody)), "carol")
	restoreReq.SetPathValue("kind", "behavior")
	restoreReq.SetPathValue("id", beh.ID)
	restoreRec := httptest.NewRecorder()
	h.RestoreRevision(restoreRec, restoreReq)
	if restoreRec.Code != http.StatusOK {
		t.Fatalf("restore profile = %d %s", restoreRec.Code, restoreRec.Body.String())
	}
	rev3, err := st.GetRevision(ctx, model.KindBehavior, beh.ID, 3)
	if err != nil || rev3.Note != "rollback after QA" || rev3.CreatedBy != "carol" {
		t.Fatalf("restored profile revision metadata = %+v err=%v", rev3, err)
	}
}

func TestRuntimeHeadersCRUDAndBuiltinProtection(t *testing.T) {
	h, _ := newTestBuilderHandler(t)

	// 1) GET lists all 4 built-in headers and empty custom slice.
	req := httptest.NewRequest(http.MethodGet, "/api/builder/headers", nil)
	rec := httptest.NewRecorder()
	h.ListHeaders(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /builder/headers status = %d body = %s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Builtin []model.RuntimeHeader `json:"builtin"`
		Custom  []model.RuntimeHeader `json:"custom"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode headers: %v", err)
	}
	if len(listResp.Builtin) != 5 || len(listResp.Custom) != 0 {
		t.Fatalf("unexpected header counts: builtin=%d custom=%d", len(listResp.Builtin), len(listResp.Custom))
	}
	for _, b := range listResp.Builtin {
		if !b.Builtin || strings.TrimSpace(b.Content) == "" {
			t.Fatalf("builtin header invalid: %+v", b)
		}
	}

	// 2) Built-in names cannot be created, updated, or deleted (case-insensitively).
	for _, builtinName := range []string{"agent_runtime.h", "AGENT_WIN.H", "agent_pdf.h"} {
		body, _ := json.Marshal(map[string]any{"name": builtinName, "content": "#pragma once\n"})
		creq := httptest.NewRequest(http.MethodPost, "/api/builder/headers", bytes.NewReader(body))
		crec := httptest.NewRecorder()
		h.CreateHeader(crec, creq)
		if crec.Code != http.StatusConflict {
			t.Fatalf("create colliding builtin %q = %d want 409 (%s)", builtinName, crec.Code, crec.Body.String())
		}

		ureq := httptest.NewRequest(http.MethodPut, "/api/builder/headers/"+builtinName, bytes.NewReader(body))
		ureq.SetPathValue("name", builtinName)
		urec := httptest.NewRecorder()
		h.UpdateHeader(urec, ureq)
		if urec.Code != http.StatusConflict {
			t.Fatalf("update builtin %q = %d want 409 (%s)", builtinName, urec.Code, urec.Body.String())
		}

		dreq := httptest.NewRequest(http.MethodDelete, "/api/builder/headers/"+builtinName, nil)
		dreq.SetPathValue("name", builtinName)
		drec := httptest.NewRecorder()
		h.DeleteHeader(drec, dreq)
		if drec.Code != http.StatusConflict {
			t.Fatalf("delete builtin %q = %d want 409 (%s)", builtinName, drec.Code, drec.Body.String())
		}
	}

	// 3) Invalid filenames are rejected with 422.
	for _, badName := range []string{"../escape.h", "bad.cpp", "sub/foo.h", ""} {
		body, _ := json.Marshal(map[string]any{"name": badName, "content": "#pragma once\n"})
		creq := httptest.NewRequest(http.MethodPost, "/api/builder/headers", bytes.NewReader(body))
		crec := httptest.NewRecorder()
		h.CreateHeader(crec, creq)
		if crec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("invalid name %q = %d want 422 (%s)", badName, crec.Code, crec.Body.String())
		}
	}

	// 4) Create, duplicate-check (case-insensitive), update, list, and delete custom header.
	createBody, _ := json.Marshal(map[string]any{
		"name":        "my_helpers.h",
		"description": "Shared helpers",
		"content":     "#pragma once\nnamespace custom { inline int magic() { return 7; } }\n",
	})
	creq := httptest.NewRequest(http.MethodPost, "/api/builder/headers", bytes.NewReader(createBody))
	crec := httptest.NewRecorder()
	h.CreateHeader(crec, creq)
	if crec.Code != http.StatusCreated {
		t.Fatalf("create custom header = %d (%s)", crec.Code, crec.Body.String())
	}

	dupBody, _ := json.Marshal(map[string]any{"name": "MY_HELPERS.H", "content": "#pragma once\n"})
	dupReq := httptest.NewRequest(http.MethodPost, "/api/builder/headers", bytes.NewReader(dupBody))
	dupRec := httptest.NewRecorder()
	h.CreateHeader(dupRec, dupReq)
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("duplicate custom header = %d want 409 (%s)", dupRec.Code, dupRec.Body.String())
	}

	updBody, _ := json.Marshal(map[string]any{
		"description": "Shared helpers v2",
		"content":     "#pragma once\nnamespace custom { inline int magic() { return 42; } }\n",
	})
	ureq := httptest.NewRequest(http.MethodPut, "/api/builder/headers/my_helpers.h", bytes.NewReader(updBody))
	ureq.SetPathValue("name", "my_helpers.h")
	urec := httptest.NewRecorder()
	h.UpdateHeader(urec, ureq)
	if urec.Code != http.StatusOK {
		t.Fatalf("update custom header = %d (%s)", urec.Code, urec.Body.String())
	}
	var updated model.RuntimeHeader
	_ = json.Unmarshal(urec.Body.Bytes(), &updated)
	if updated.Description != "Shared helpers v2" || !strings.Contains(updated.Content, "return 42;") {
		t.Fatalf("unexpected updated header: %+v", updated)
	}

	dreq := httptest.NewRequest(http.MethodDelete, "/api/builder/headers/my_helpers.h", nil)
	dreq.SetPathValue("name", "my_helpers.h")
	drec := httptest.NewRecorder()
	h.DeleteHeader(drec, dreq)
	if drec.Code != http.StatusNoContent {
		t.Fatalf("delete custom header = %d (%s)", drec.Code, drec.Body.String())
	}
}
