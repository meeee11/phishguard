package build

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"phishguard/internal/crypto"
	"phishguard/internal/payload/model"
	"phishguard/internal/peutil"
	"phishguard/internal/store/sqlite"
)

func TestWorkspaceCacheKeyBoundaries(t *testing.T) {
	svc := New(nil, nil, NewCompiler(), nil)
	base := func() *ResolvedBuild {
		return &ResolvedBuild{
			Arch: model.ArchX64,
			Behavior: model.BehaviorProfile{
				SchemaVersion: 1,
				CustomSource:  "int main() { return 0; }",
				Files: []model.WorkspaceFile{
					{Path: "include/a.h", Content: "#pragma once\n"},
					{Path: "resources/decoy.pdf", ContentBase64: base64.StdEncoding.EncodeToString([]byte("pdf-one"))},
				},
			},
		}
	}

	rb0 := base()
	l0Base := svc.l0CacheKey(rb0)
	l1Base, err := svc.l1CacheKey(l0Base, rb0)
	if err != nil {
		t.Fatal(err)
	}

	// Changing resource bytes at the same path must keep L0 but bust L1.
	rbRes := base()
	rbRes.Behavior.Files[1].ContentBase64 = base64.StdEncoding.EncodeToString([]byte("pdf-two-longer"))
	if got := svc.l0CacheKey(rbRes); got != l0Base {
		t.Fatal("changing resources/ content should not change L0 cache key")
	}
	l1Res, err := svc.l1CacheKey(l0Base, rbRes)
	if err != nil {
		t.Fatal(err)
	}
	if l1Res == l1Base {
		t.Fatal("changing resources/ content must change L1 cache key")
	}

	// Changing a code header must bust L0.
	rbHdr := base()
	rbHdr.Behavior.Files[0].Content = "#pragma once\n// changed\n"
	if got := svc.l0CacheKey(rbHdr); got == l0Base {
		t.Fatal("changing staged header must bust L0 cache key")
	}

	// Changing compile options must bust L0.
	rbOpt := base()
	rbOpt.Behavior.Compile = &model.CompileOptions{Std: "c++20"}
	if got := svc.l0CacheKey(rbOpt); got == l0Base {
		t.Fatal("changing compile.std must bust L0 cache key")
	}

	// Changing resource path changes generated agent_workspace.h table -> bust L0.
	rbPath := base()
	rbPath.Behavior.Files[1].Path = "resources/other.pdf"
	if got := svc.l0CacheKey(rbPath); got == l0Base {
		t.Fatal("changing resource path must bust L0 cache key (header mapping changes)")
	}
}

func TestCompileWorkspaceMultiUnitRCAndEmbeddedResources(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("workspace runtime execution test requires Windows")
	}
	if testing.Short() {
		t.Skip("skipping C++ compile + execution in -short mode")
	}
	comp := NewCompiler()
	if _, err := comp.resolve(model.ArchX64); err != nil {
		t.Skipf("MinGW x64 unavailable: %v", err)
	}

	pdfBytes := []byte{0x25, 0x50, 0x44, 0x46, 0x00, 0xff, 0x7f, 0x10}
	files := []model.WorkspaceFile{
		{Path: "include/calc.h", Content: "#pragma once\nint ws_add(int a, int b);\n"},
		{Path: "include/deep/const.h", Content: "#pragma once\n#define DEEP_BASE 40\n"},
		{Path: "src/calc.cpp", Content: `#include "include/calc.h"
#include "const.h"
#ifndef WS_TEST_MODE
#error "WS_TEST_MODE must be defined"
#endif
int ws_add(int a, int b) { return a + b + DEEP_BASE + WS_TEST_MODE; }
`},
		{Path: "res/brand.rc", Content: "\"BRAND_BANNER\" RCDATA BEGIN \"RCOK\" END\n"},
		{Path: "resources/decoy.pdf", ContentBase64: base64.StdEncoding.EncodeToString(pdfBytes)},
	}
	source := `#include "agent_runtime.h"
#include "agent_workspace.h"
#include "include/calc.h"
int main() {
    if (ws_add(2, 3) != 49) return 21;
    HRSRC hr = FindResourceW(NULL, L"BRAND_BANNER", MAKEINTRESOURCEW(10));
    if (!hr) return 31;
    DWORD sz = SizeofResource(NULL, hr);
    HGLOBAL hg = LoadResource(NULL, hr);
    const char* p = static_cast<const char*>(LockResource(hg));
    if (!p || sz < 4 || memcmp(p, "RCOK", 4) != 0) {
        fprintf(stderr, "RC resource size=%lu bytes=%02x %02x %02x %02x\n", (unsigned long)sz, (unsigned char)p[0], (unsigned char)p[1], (unsigned char)p[2], (unsigned char)p[3]);
        return 32;
    }

    if (!agentws::exists("resources/decoy.pdf")) return 41;
    std::vector<uint8_t> data;
    if (!agentws::read("resources/decoy.pdf", data)) return 42;
    if (data.size() != 8 || data[0] != 0x25 || data[4] != 0 || data[5] != 0xff) return 43;
    if (agentws::size("resources/decoy.pdf") != 8) return 44;
    std::wstring outPath;
    if (!agentws::drop_temp("resources/decoy.pdf", outPath)) return 45;
    if (GetFileAttributesW(outPath.c_str()) == INVALID_FILE_ATTRIBUTES) return 46;
    DeleteFileW(outPath.c_str());
    return 0;
}
`
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	exe, err := comp.CompileWorkspace(ctx, model.ArchX64, source, nil, files, &model.CompileOptions{
		Std: "c++20", Optimization: "Os", Subsystem: "console",
		Defines: []string{"WS_TEST_MODE=4"}, IncludeDirs: []string{"include/deep"},
		Libraries: []string{"crypt32"}, FlagsPreset: []string{"fno-rtti"},
	})
	if err != nil {
		t.Fatalf("CompileWorkspace failed: %v", err)
	}
	// Simulate L1 resource embedding (done by Service.applyPackaging in full builds).
	exe, err = (&peutil.Service{}).ApplyPackagingBytes(exe, peutil.PackageOptions{
		SetRCDATA: map[string][]byte{
			model.WorkspaceResourceName("resources/decoy.pdf"): pdfBytes,
		},
	})
	if err != nil {
		t.Fatalf("embed workspace resources: %v", err)
	}
	exePath := filepath.Join(t.TempDir(), "ws_test.exe")
	if err := os.WriteFile(exePath, exe, 0o700); err != nil {
		t.Fatal(err)
	}
	runCmd := exec.CommandContext(ctx, exePath)
	out, err := runCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("compiled workspace EXE failed (exit code test assertion): %v\n%s", err, out)
	}
}

func TestServiceBuildWorkspaceL1ReuseAndSnapshotSanitization(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping C++ compile in -short mode")
	}
	if _, err := NewCompiler().resolve(model.ArchX64); err != nil {
		t.Skipf("MinGW x64 unavailable: %v", err)
	}
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "ws_build.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := sqlite.New(db)
	kr, err := crypto.EnsureBeaconKeyring(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := New(st, kr, NewCompiler(), nil)
	svc.SetCacheDir(t.TempDir())

	pdfV1 := []byte("%PDF-1 fake payload one")
	pdfV2 := []byte("%PDF-1 fake payload two longer!")
	bpV1 := model.BehaviorProfile{
		SchemaVersion: 1,
		CustomSource: `#include "include/helper.h"
int main() {
    if (!agentrt::load_config()) return 11;
    if (WS_MAGIC != 7) return 14;
    std::vector<uint8_t> b;
    if (!agentws::read("resources/decoy.pdf", b)) return 12;
    return b.empty() ? 13 : 0;
}
`,
		Files: []model.WorkspaceFile{
			{Path: "include/helper.h", Content: "#pragma once\n#define WS_MAGIC 7\n"},
			{Path: "resources/decoy.pdf", ContentBase64: base64.StdEncoding.EncodeToString(pdfV1)},
		},
	}
	bJSON, _ := json.Marshal(bpV1)
	beh, err := st.CreateProfile(ctx, model.KindBehavior, model.ProfileRecord{Name: "ws-beh", ConfigJSON: string(bJSON), SchemaVersion: 1}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	pJSON, _ := json.Marshal(model.PackagingProfile{
		SchemaVersion: 1,
		Delivery:      model.DeliveryProfileConfig{SchemaVersion: 1, Entry: "exe", Nodes: []model.DeliveryNode{{ID: "exe", Type: "executable", Filename: "a.exe"}}},
	})
	pkg, err := st.CreateProfile(ctx, model.KindPackaging, model.ProfileRecord{Name: "ws-pkg", ConfigJSON: string(pJSON), SchemaVersion: 1}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	recipe, err := st.CreateRecipe(ctx, model.BuildRecipe{
		Name: "ws-rec", Arch: model.ArchX64,
		Refs:       model.RecipeRefs{Behavior: model.ResourceRef{ID: beh.ID, Revision: 1, Pin: "pinned"}, Packaging: model.ResourceRef{ID: pkg.ID, Revision: 1, Pin: "pinned"}},
		Endpoint:   model.EndpointBinding{CallbackHost: "127.0.0.1", CallbackPort: 443},
		OutputName: "a.exe",
	}, "", "")
	if err != nil {
		t.Fatal(err)
	}

	res1, err := svc.Build(ctx, BuildRequest{RecipeID: recipe.ID, TargetID: "t1", TargetLabel: "t1@example.test", ExpiresInSec: 3600})
	if err != nil {
		t.Fatalf("first build: %v", err)
	}
	res2, err := svc.Build(ctx, BuildRequest{RecipeID: recipe.ID, TargetID: "t2", TargetLabel: "t2@example.test", ExpiresInSec: 3600})
	if err != nil {
		t.Fatalf("second build: %v", err)
	}
	if res2.HitTier != "L1" {
		t.Fatalf("second identical build hit tier = %q, want L1", res2.HitTier)
	}

	// Assert embedded resource bytes survive into final L2 deliverable.
	rname := model.WorkspaceResourceName("resources/decoy.pdf")
	off, size, ok := peutil.FindResourceData(res2.Data, rname)
	if !ok || string(res2.Data[off:off+size]) != string(pdfV1) {
		t.Fatalf("embedded workspace resource mismatch in final EXE: ok=%v size=%d", ok, size)
	}

	// Verify issued payload & build record snapshots strip inline bytes.
	issued, err := st.GetIssuedPayload(ctx, res1.PayloadID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(issued.BehaviorSnapshotJSON, "content_base64") || strings.Contains(issued.RecipeSnapshotJSON, "content_base64") {
		t.Fatal("issued payload snapshots must not embed inline base64 bytes")
	}
	findRec := func(buildID string) model.BuildRecord {
		t.Helper()
		recs, _, err := st.ListBuildRecords(ctx, "", "", "", 1, 50)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range recs {
			if r.ID == buildID {
				return r
			}
		}
		t.Fatalf("build record %s not found", buildID)
		return model.BuildRecord{}
	}
	rec := findRec(res1.BuildID)
	if strings.Contains(rec.SnapshotJSON, "content_base64") {
		t.Fatal("build record snapshot must not embed inline base64 bytes")
	}

	// Update ONLY resources/decoy.pdf content and build against new revision.
	bpV2 := bpV1
	bpV2.Files = append([]model.WorkspaceFile(nil), bpV1.Files...)
	bpV2.Files[1] = model.WorkspaceFile{Path: "resources/decoy.pdf", ContentBase64: base64.StdEncoding.EncodeToString(pdfV2)}
	b2JSON, _ := json.Marshal(bpV2)
	upd, err := st.UpdateProfile(ctx, model.KindBehavior, model.ProfileRecord{ID: beh.ID, Name: beh.Name, ConfigJSON: string(b2JSON), SchemaVersion: 1}, 1, "", "")
	if err != nil {
		t.Fatal(err)
	}
	recipe.Refs.Behavior.Revision = upd.Revision
	if _, err := st.UpdateRecipe(ctx, recipe, recipe.Revision, "", ""); err != nil {
		t.Fatalf("update recipe behavior revision: %v", err)
	}

	res3, err := svc.Build(ctx, BuildRequest{RecipeID: recipe.ID, TargetID: "t3", TargetLabel: "t3@example.test", ExpiresInSec: 3600})
	if err != nil {
		t.Fatalf("build after resource-only change: %v", err)
	}
	if res3.HitTier != "L0" {
		t.Fatalf("resource-only change hit tier = %q, want L0 (L0 base reused, L1 repackaged)", res3.HitTier)
	}
	rec3 := findRec(res3.BuildID)
	var timings3 map[string]int64
	if err := json.Unmarshal([]byte(rec3.StageTimingsJSON), &timings3); err != nil {
		t.Fatal(err)
	}
	if got := timings3["compile_ms"]; got != 0 {
		t.Fatalf("resource-only change must not recompile C++: compile_ms = %d", got)
	}
	off3, size3, ok3 := peutil.FindResourceData(res3.Data, rname)
	if !ok3 || string(res3.Data[off3:off3+size3]) != string(pdfV2) {
		t.Fatal("updated resource bytes did not make it into L2 output")
	}
}
