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
	domainagent "fishtool/internal/domain/agent"
	"fishtool/internal/peutil"
	"fishtool/internal/service/artifactbuild"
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
	buildSvc := artifactbuild.New(st, kr, artifactbuild.NewCompiler(), nil)
	h := New(Options{Store: st, BuildSvc: buildSvc, PE: &peutil.Service{}, ArtifactDir: t.TempDir()})
	h.SetKeyring(kr)
	return h, st
}

func TestCatalogSerializesActionsCleanly(t *testing.T) {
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
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}
	if len(payload.Modules) == 0 || len(payload.Actions) == 0 {
		t.Fatalf("expected non-empty modules/actions, got %d/%d", len(payload.Modules), len(payload.Actions))
	}
	for _, act := range payload.Actions {
		if _, ok := act["type"].(string); !ok {
			t.Fatalf("action missing snake_case type field: %+v", act)
		}
		if _, leaked := act["Validate"]; leaked {
			t.Fatalf("action leaked Validate field: %+v", act)
		}
	}
}

func TestAgentProfileOptimisticLockAndInUseConflict(t *testing.T) {
	h, st := newTestBuilderHandler(t)
	ctx := context.Background()
	cfg := domainagent.AgentProfileConfig{
		SchemaVersion: 1, Arch: domainagent.ArchX64,
		Modules: []domainagent.ModuleInstance{{ID: "id", Type: "system.identity", Fields: []string{"hostname"}}},
		Actions: []domainagent.Action{
			{Type: "collect", Params: json.RawMessage(`{"instances":["id"]}`)},
			{Type: "send", Params: json.RawMessage(`{"what":"events"}`)},
		},
		Wire: domainagent.WireProfile{
			Transport: "https_post", BodyFormat: "json",
			Layout: json.RawMessage(`{"host":"$field(id.hostname)"}`),
		},
	}
	rawCfg, _ := json.Marshal(cfg)
	ap, err := st.CreateAgentProfile(ctx, domainagent.AgentProfile{Name: "p1", SchemaVersion: 1, Arch: "x64", ConfigJSON: string(rawCfg)})
	if err != nil {
		t.Fatal(err)
	}
	// First update advances revision 1 -> 2.
	if _, err := st.UpdateAgentProfile(ctx, ap); err != nil {
		t.Fatalf("first update: %v", err)
	}
	// Stale update at revision 1 must fail with ErrRevisionConflict (not a PK 500).
	if _, err := st.UpdateAgentProfile(ctx, ap); err == nil {
		t.Fatal("expected stale revision update to fail")
	}
	// HTTP handler maps expected_revision conflict to 409.
	body, _ := json.Marshal(map[string]any{"name": "p1-v2", "config": cfg, "expected_revision": 1})
	req := httptest.NewRequest(http.MethodPut, "/api/builder/agent-profiles/"+ap.ID, bytes.NewReader(body))
	req.SetPathValue("id", ap.ID)
	rec := httptest.NewRecorder()
	h.UpdateAgentProfile(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale revision status = %d want 409 (%s)", rec.Code, rec.Body.String())
	}

	// Bind profile to a recipe and verify delete returns 409.
	delCfg := domainagent.DeliveryProfileConfig{
		SchemaVersion: 1, Entry: "exe",
		Nodes: []domainagent.DeliveryNode{{ID: "exe", Type: "executable", Filename: "a.exe"}},
	}
	rawDel, _ := json.Marshal(delCfg)
	dp, err := st.CreateDeliveryProfile(ctx, domainagent.DeliveryProfile{Name: "d1", SchemaVersion: 1, ConfigJSON: string(rawDel)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateBuildRecipe(ctx, domainagent.BuildRecipe{
		Name: "r1", Arch: "x64", CallbackHost: "127.0.0.1", CallbackPort: 443,
		AgentProfileID: ap.ID, AgentProfileRevision: 2,
		DeliveryProfileID: dp.ID, DeliveryProfileRevision: dp.Revision, OutputName: "a.exe",
	}); err != nil {
		t.Fatal(err)
	}
	delReq := httptest.NewRequest(http.MethodDelete, "/api/builder/agent-profiles/"+ap.ID, nil)
	delReq.SetPathValue("id", ap.ID)
	delRec := httptest.NewRecorder()
	h.DeleteAgentProfile(delRec, delReq)
	if delRec.Code != http.StatusConflict {
		t.Fatalf("delete in-use status = %d want 409 (%s)", delRec.Code, delRec.Body.String())
	}
}
