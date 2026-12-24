package builder

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"fishtool/internal/crypto"
	"fishtool/internal/payload/build"
	"fishtool/internal/payload/model"
	"fishtool/internal/peutil"
	"fishtool/internal/store/sqlite"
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
	h := New(Options{Store: st, BuildSvc: buildSvc, PE: &peutil.Service{}, ArtifactDir: t.TempDir()})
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
		Modules []map[string]any `json:"modules"`
		Actions []map[string]any `json:"actions"`
		Codecs  []string         `json:"codecs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}
	if len(payload.Modules) == 0 || len(payload.Actions) == 0 || len(payload.Codecs) != 3 {
		t.Fatalf("unexpected catalog: modules=%d actions=%d codecs=%v", len(payload.Modules), len(payload.Actions), payload.Codecs)
	}
	for _, act := range payload.Actions {
		if _, ok := act["type"].(string); !ok {
			t.Fatalf("action missing type field: %+v", act)
		}
		if _, leaked := act["Validate"]; leaked {
			t.Fatalf("action leaked Validate field: %+v", act)
		}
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
	behavior := model.BehaviorProfile{
		SchemaVersion: 4,
		Modules:       []model.ModuleInstance{{ID: "id", Type: "system.identity", Fields: []string{"hostname"}}},
		Actions: []model.ActionStep{
			{Type: "collect", Params: json.RawMessage(`{"instances":["id"]}`)},
			{Type: "send", Params: json.RawMessage(`{"what":"events"}`)},
		},
	}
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

	pkg := model.PackagingProfile{SchemaVersion: 4, Delivery: model.DeliveryProfileConfig{SchemaVersion: 4, Entry: "exe", Nodes: []model.DeliveryNode{{ID: "exe", Type: "executable", Filename: "a.exe"}}}}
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
	behaviorV3.Modules = []model.ModuleInstance{{ID: "id", Type: "system.identity", Fields: []string{"hostname", "username"}}}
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
