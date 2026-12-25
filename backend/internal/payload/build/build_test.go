package build

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"fishtool/internal/crypto"
	"fishtool/internal/payload/model"
	"fishtool/internal/peutil"
	"fishtool/internal/store/sqlite"
)

func dummyServerPub() string {
	return base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("k", 65)))
}

func TestConfigBlockRoundTripAndTamper(t *testing.T) {
	prog, err := CompileProgram(model.NewCatalog(), model.BehaviorProfile{
		SchemaVersion: 4,
		Modules: []model.ModuleInstance{
			{ID: "id", Type: "system.identity", Fields: []string{"hostname", "machine_id"}},
		},
		Actions: []model.ActionStep{
			{Type: "collect", Params: json.RawMessage(`{"instances":["id"]}`)},
			{Type: "send", Params: json.RawMessage(`{"what":"events"}`)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	payload := ConfigPayload{
		PayloadID: "0123456789abcdef0123456789abcdef", TargetLabel: "t@example.test",
		Endpoint:  EndpointConfig{Host: "127.0.0.1", Port: 443, KeyID: "key", ServerPubB64: dummyServerPub()},
		Transport: TransportConfig{Method: "POST", Path: "/x", Codec: "raw"},
		Program:   prog,
	}
	block, err := EncodeConfigBlock(payload)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeConfigBlock(block)
	if err != nil {
		t.Fatal(err)
	}
	if got.PayloadID != payload.PayloadID || got.Transport.Codec != "raw" || len(got.Program.Modules) != 1 {
		t.Fatalf("roundtrip mismatch: %+v", got)
	}
	bad := append([]byte(nil), block...)
	bad[len(bad)-1] ^= 1
	if _, err := DecodeConfigBlock(bad); err == nil {
		t.Fatal("tampered config block should fail CRC")
	}
	// Deterministic encoding across calls.
	block2, _ := EncodeConfigBlock(payload)
	if string(block) != string(block2) {
		t.Fatal("config block encoding is not deterministic")
	}
}

func TestGenericRuntimeCompilesAndInjectsAGCF(t *testing.T) {
	comp := NewCompiler()
	if _, err := comp.resolve(model.ArchX64); err != nil {
		t.Skipf("MinGW x64 unavailable: %v", err)
	}
	exe, err := comp.Compile(context.Background(), model.ArchX64, genericAgentSource)
	if err != nil {
		t.Fatalf("compile generic runtime: %v", err)
	}
	placeholder := make([]byte, ConfigCapacity)
	copy(placeholder, []byte("AGCF"))
	placeholder[4] = 0
	placeholder[5] = 4
	exe, err = peutil.AddRCDATAResource(exe, "AGENTCFG", placeholder)
	if err != nil {
		t.Fatalf("add AGCF resource: %v", err)
	}
	off, size, ok := peutil.FindResourceData(exe, "AGENTCFG")
	if !ok || size != ConfigCapacity || off <= 0 {
		t.Fatalf("AGENTCFG resource not found or wrong size: ok=%v size=%d off=%d", ok, size, off)
	}
	block, err := EncodeConfigBlock(ConfigPayload{
		PayloadID: "0123456789abcdef0123456789abcdef", TargetLabel: "t",
		Endpoint:  EndpointConfig{Host: "127.0.0.1", Port: 8443, KeyID: "k", ServerPubB64: dummyServerPub()},
		Transport: TransportConfig{Method: "POST", Path: "/p", Codec: "json_b64"},
		Program:   Program{Version: ProgramVersion},
	})
	if err != nil {
		t.Fatal(err)
	}
	padded := make([]byte, ConfigCapacity)
	copy(padded, block)
	patched, err := peutil.PatchRCDATAResource(exe, "AGENTCFG", padded)
	if err != nil {
		t.Fatalf("patch AGCF: %v", err)
	}
	off2, size2, ok := peutil.FindResourceData(patched, "AGENTCFG")
	if !ok || size2 != ConfigCapacity {
		t.Fatalf("patched resource lost: %v %d", ok, size2)
	}
	readBack, err := DecodeConfigBlock(patched[off2 : off2+size2])
	if err != nil || readBack.Transport.Codec != "json_b64" {
		t.Fatalf("patched block decode: %v %+v", err, readBack)
	}
}

func TestBuildCompileArgsPrefixMapAndFingerprintCache(t *testing.T) {
	tmpDir := filepath.Join("C:", "temp", "fishtool-agentbuild-123")
	args := buildCompileArgs(tmpDir, filepath.Join(tmpDir, "agent.cpp"), filepath.Join(tmpDir, "rsrc_stub.s"), filepath.Join(tmpDir, "agent.exe"))
	foundPrefix := false
	for _, a := range args {
		if a == "-ffile-prefix-map="+tmpDir+"=." {
			foundPrefix = true
		}
	}
	if !foundPrefix {
		t.Fatalf("expected -ffile-prefix-map in compile args: %v", args)
	}

	comp := NewCompiler()
	fp1 := comp.Fingerprint(model.ArchX64)
	fp2 := comp.Fingerprint(model.ArchX64)
	if fp1 == "" || fp1 != fp2 {
		t.Fatalf("fingerprint unstable: %q vs %q", fp1, fp2)
	}
	comp.Configure("", "")
	if len(comp.fingerprints) != 0 {
		t.Fatalf("Configure must clear cached fingerprints, got %v", comp.fingerprints)
	}
}

func TestL0CompileFailureRecordedInBuildRecords(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "l0-fail.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := sqlite.New(db)
	kr, err := crypto.EnsureBeaconKeyring(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bJSON, _ := json.Marshal(model.BehaviorProfile{
		SchemaVersion: 4,
		Modules:       []model.ModuleInstance{{ID: "id", Type: "system.identity", Fields: []string{"hostname"}}},
		Actions:       []model.ActionStep{{Type: "collect", Params: json.RawMessage(`{"instances":["id"]}`)}, {Type: "send", Params: json.RawMessage(`{"what":"events"}`)}},
	})
	ap, err := st.CreateProfile(ctx, model.KindBehavior, model.ProfileRecord{Name: "beh", ConfigJSON: string(bJSON), SchemaVersion: 4}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	pJSON, _ := json.Marshal(model.PackagingProfile{
		SchemaVersion: 4,
		Delivery:      model.DeliveryProfileConfig{SchemaVersion: 4, Entry: "exe", Nodes: []model.DeliveryNode{{ID: "exe", Type: "executable", Filename: "a.exe"}}},
	})
	dp, err := st.CreateProfile(ctx, model.KindPackaging, model.ProfileRecord{Name: "pkg", ConfigJSON: string(pJSON), SchemaVersion: 4}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	recipe, err := st.CreateRecipe(ctx, model.BuildRecipe{
		Name: "l0-fail-rec", Arch: model.ArchX64,
		Refs: model.RecipeRefs{
			Behavior:  model.ResourceRef{ID: ap.ID, Revision: 1, Pin: "pinned"},
			Packaging: model.ResourceRef{ID: dp.ID, Revision: 1, Pin: "pinned"},
		},
		Endpoint:   model.EndpointBinding{CallbackHost: "127.0.0.1", CallbackPort: 443},
		OutputName: "a.exe",
	}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	comp := NewCompiler()
	// Force compiler resolution failure by pointing at a non-existent MinGW binary
	// and cancelling context so even PATH fallback cannot succeed.
	comp.Configure(filepath.Join(t.TempDir(), "x86_64-w64-mingw32-g++.exe"), "")
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	svc := New(st, kr, comp, nil)
	if _, err := svc.Build(cancelCtx, BuildRequest{RecipeID: recipe.ID, TargetLabel: "fail@example.test"}); err == nil {
		t.Fatal("expected L0 build failure under cancelled context")
	}
	// Query with fresh background ctx (recordFailure uses caller ctx, so verify non-cancelled failure path).
	badComp := NewCompiler()
	badComp.resolved[model.ArchX64] = filepath.Join(t.TempDir(), "missing-mingw-g++.exe")
	svc2 := New(st, kr, badComp, nil)
	if _, err := svc2.Build(ctx, BuildRequest{RecipeID: recipe.ID, TargetLabel: "fail@example.test"}); err == nil {
		t.Fatal("expected L0 compile failure with missing compiler")
	}
	recs, total, err := st.ListBuildRecords(ctx, recipe.ID, "failure", "", 1, 10)
	if err != nil || total < 1 || len(recs) < 1 {
		t.Fatalf("expected L0 failure recorded in build_records: total=%d recs=%+v err=%v", total, recs, err)
	}
}

func TestCustomSourceL0CacheKeyIsolationAndPeek(t *testing.T) {
	svc := New(nil, nil, NewCompiler(), nil)
	rbA := &ResolvedBuild{
		Arch: model.ArchX64,
		Behavior: model.BehaviorProfile{
			SchemaVersion: 4,
			SourceMode:    "custom",
			CustomSource:  "int main() { return 0; }\n",
		},
	}
	rbB := &ResolvedBuild{
		Arch: model.ArchX64,
		Behavior: model.BehaviorProfile{
			SchemaVersion: 4,
			SourceMode:    "custom",
			CustomSource:  "int main() { return 1; }\n",
		},
	}
	rbDecl := &ResolvedBuild{
		Arch:     model.ArchX64,
		Behavior: model.BehaviorProfile{SchemaVersion: 4, SourceMode: "declarative"},
	}

	keyA := svc.l0CacheKey(rbA)
	keyB := svc.l0CacheKey(rbB)
	keyDecl := svc.l0CacheKey(rbDecl)
	if keyA == keyB || keyA == keyDecl || keyB == keyDecl {
		t.Fatalf("expected distinct L0 cache keys, got A=%s B=%s decl=%s", keyA, keyB, keyDecl)
	}
	if got := svc.PeekCache(rbA); got != "none" {
		t.Fatalf("expected cold cache, got %q", got)
	}
	svc.cacheMu.Lock()
	svc.putLocked(keyA, []byte("stub-l0"))
	svc.cacheMu.Unlock()
	if got := svc.PeekCache(rbA); got != "L0" {
		t.Fatalf("expected L0 hit for custom source, got %q", got)
	}
	l1Key, err := svc.l1CacheKey(keyA, rbA)
	if err != nil {
		t.Fatal(err)
	}
	svc.cacheMu.Lock()
	svc.putLocked(l1Key, []byte("stub-l1"))
	svc.cacheMu.Unlock()
	if got := svc.PeekCache(rbA); got != "L1" {
		t.Fatalf("expected L1 hit for custom source, got %q", got)
	}
	if got := svc.PeekCache(rbB); got != "none" {
		t.Fatalf("expected different custom source to miss cache, got %q", got)
	}
}
