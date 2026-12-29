package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"phishguard/internal/version"
)

func genTestKeys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv, base64.StdEncoding.EncodeToString(pub)
}

func makeTestService(t *testing.T, pubB64 string) (*Service, string, string) {
	t.Helper()
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	exePath := filepath.Join(root, "phishguard-test.bin")
	if err := os.WriteFile(exePath, []byte("OLD-BINARY-v2.16.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	svc := NewService(dataDir)
	svc.setExecutablePath(exePath)
	svc.setVersionFunc(func() version.Info {
		return version.Info{Version: "v2.16.0", OS: runtime.GOOS, Arch: runtime.GOARCH, GoVersion: runtime.Version()}
	})
	svc.setBinaryProbe(func(_ context.Context, binPath string) (string, error) {
		b, err := os.ReadFile(binPath)
		if err != nil {
			return "", err
		}
		return "probed:" + string(b), nil
	})
	svc.SetRuntimeProbe(func(context.Context) (int, int, int) { return 1, 2, 0 })
	svc.Configure(pubB64, "")
	return svc, dataDir, exePath
}

func TestPackStageVerifyAndApplyLifecycle(t *testing.T) {
	pub, priv, pubB64 := genTestKeys(t)
	svc, dataDir, exePath := makeTestService(t, pubB64)

	newBinSrc := filepath.Join(t.TempDir(), "phishguard-new.bin")
	if err := os.WriteFile(newBinSrc, []byte("NEW-BINARY-v2.17.0-PAYLOAD"), 0o755); err != nil {
		t.Fatal(err)
	}
	pkgPath := filepath.Join(t.TempDir(), "phishguard-v2.17.0.pgupdate")
	packed, err := PackPackage(newBinSrc, Manifest{
		Version: "v2.17.0",
		OS:      runtime.GOOS,
		Arch:    runtime.GOARCH,
		Notes:   "Release v2.17.0 notes",
	}, priv, pkgPath)
	if err != nil {
		t.Fatalf("PackPackage: %v", err)
	}
	if _, err := VerifyPackageFile(pkgPath, pub); err != nil {
		t.Fatalf("VerifyPackageFile: %v", err)
	}

	var backupCalled atomic.Bool
	svc.SetBackupDB(func(_ context.Context, destPath string) error {
		backupCalled.Store(true)
		return os.WriteFile(destPath, []byte("SQLITE-SNAPSHOT"), 0o600)
	})
	restartCh := make(chan string, 1)
	svc.SetRestartCallback(func(p string) { restartCh <- p })

	f, err := os.Open(pkgPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	staged, err := svc.StagePackage(context.Background(), "phishguard-v2.17.0.pgupdate", f)
	if err != nil {
		t.Fatalf("StagePackage: %v", err)
	}
	if staged.VersionRelation != "upgrade" || !staged.SignatureValid || !staged.ChecksumValid {
		t.Fatalf("unexpected staged summary: %+v", staged)
	}
	if staged.Manifest.BinarySHA256 != packed.BinarySHA256 || staged.Preflight.RunningCampaigns != 1 || staged.Preflight.RunningSites != 2 {
		t.Fatalf("unexpected preflight/manifest: %+v", staged)
	}

	res, err := svc.Apply(context.Background(), staged.StageID, false, "admin")
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !res.Accepted || !backupCalled.Load() || !strings.HasPrefix(res.BackupFile, "pre-update-v2.16.0-") {
		t.Fatalf("unexpected apply result: %+v", res)
	}

	gotBin, err := os.ReadFile(exePath)
	if err != nil || string(gotBin) != "NEW-BINARY-v2.17.0-PAYLOAD" {
		t.Fatalf("executable not replaced: got=%q err=%v", string(gotBin), err)
	}
	if oldBin, err := os.ReadFile(exePath + ".old"); err != nil || string(oldBin) != "OLD-BINARY-v2.16.0" {
		t.Fatalf("expected .old rollback copy: got=%q err=%v", string(oldBin), err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "backups", res.BackupFile)); err != nil {
		t.Fatalf("backup file missing: %v", err)
	}

	st := svc.Status()
	if st.Staged != nil || st.LastUpdate == nil || st.LastUpdate.ToVersion != "v2.17.0" || len(st.Backups) != 1 {
		t.Fatalf("unexpected post-apply status: %+v", st)
	}

	select {
	case gotExe := <-restartCh:
		if gotExe != exePath {
			t.Fatalf("restart callback path=%q, want %q", gotExe, exePath)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected restart callback to fire")
	}
}

func TestStageRejectsTamperedWrongKeyPlatformAndDowngrade(t *testing.T) {
	_, priv, pubB64 := genTestKeys(t)
	_, otherPriv, _ := genTestKeys(t)
	svc, _, _ := makeTestService(t, pubB64)

	binFile := filepath.Join(t.TempDir(), "b.bin")
	_ = os.WriteFile(binFile, []byte("BIN-DATA"), 0o755)

	// 1. Signed with wrong key -> ErrCodeInvalidSignature
	wrongKeyPkg := filepath.Join(t.TempDir(), "wrong.pgupdate")
	if _, err := PackPackage(binFile, Manifest{Version: "v2.17.0", OS: runtime.GOOS, Arch: runtime.GOARCH}, otherPriv, wrongKeyPkg); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(wrongKeyPkg)
	var ue *Error
	if _, err := svc.StagePackage(context.Background(), "wrong.pgupdate", bytes.NewReader(raw)); !errors.As(err, &ue) || ue.Code != ErrCodeInvalidSignature {
		t.Fatalf("want invalid_signature, got %v", err)
	}

	// 2. Wrong OS/Arch -> ErrCodePlatformMismatch
	otherOS := "linux"
	if runtime.GOOS == "linux" {
		otherOS = "windows"
	}
	wrongOSPkg := filepath.Join(t.TempDir(), "wrong-os.pgupdate")
	if _, err := PackPackage(binFile, Manifest{Version: "v2.17.0", OS: otherOS, Arch: runtime.GOARCH}, priv, wrongOSPkg); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(wrongOSPkg)
	if _, err := svc.StagePackage(context.Background(), "wrong-os.pgupdate", bytes.NewReader(raw)); !errors.As(err, &ue) || ue.Code != ErrCodePlatformMismatch {
		t.Fatalf("want platform_mismatch, got %v", err)
	}

	// 3. Extra unexpected file in ZIP -> ErrCodeInvalidArchive
	var badZip bytes.Buffer
	zw := zip.NewWriter(&badZip)
	w, _ := zw.Create("../evil.txt")
	_, _ = w.Write([]byte("nope"))
	_ = zw.Close()
	if _, err := svc.StagePackage(context.Background(), "bad.pgupdate", bytes.NewReader(badZip.Bytes())); !errors.As(err, &ue) || ue.Code != ErrCodeInvalidArchive {
		t.Fatalf("want invalid_archive, got %v", err)
	}

	// 4. Downgrade blocked unless allowDowngrade=true
	downPkg := filepath.Join(t.TempDir(), "down.pgupdate")
	if _, err := PackPackage(binFile, Manifest{Version: "v2.15.0", OS: runtime.GOOS, Arch: runtime.GOARCH}, priv, downPkg); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(downPkg)
	staged, err := svc.StagePackage(context.Background(), "down.pgupdate", bytes.NewReader(raw))
	if err != nil || staged.VersionRelation != "downgrade" {
		t.Fatalf("stage downgrade failed: staged=%+v err=%v", staged, err)
	}
	if _, err := svc.Apply(context.Background(), staged.StageID, false, "admin"); !errors.As(err, &ue) || ue.Code != ErrCodeDowngradeBlocked {
		t.Fatalf("want downgrade_blocked, got %v", err)
	}
}

func TestCheckOnlineSignedManifest(t *testing.T) {
	_, priv, pubB64 := genTestKeys(t)
	svc, _, _ := makeTestService(t, pubB64)

	manifestBytes, _ := json.Marshal(map[string]any{
		"schema":       1,
		"version":      "v2.18.0",
		"os":           runtime.GOOS,
		"arch":         runtime.GOARCH,
		"binary_size":  1024,
		"binary_sha256": strings.Repeat("a", 64),
		"download_url": "https://mirror.internal/phishguard-v2.18.0.pgupdate",
		"notes":        "New release",
	})
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, manifestBytes))

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".sig") {
			_, _ = w.Write([]byte(sig))
			return
		}
		_, _ = w.Write(manifestBytes)
	}))
	defer ts.Close()
	svc.setHTTPClient(ts.Client())

	res, err := svc.CheckOnline(context.Background(), ts.URL+"/manifest.json")
	if err != nil {
		t.Fatalf("CheckOnline: %v", err)
	}
	if !res.UpdateAvailable || !res.SignatureValid || res.LatestVersion != "v2.18.0" || res.DownloadURL == "" {
		t.Fatalf("unexpected online check result: %+v", res)
	}
}

func TestStageDoesNotExecuteBinaryProbeDeferredToApply(t *testing.T) {
	_, priv, pubB64 := genTestKeys(t)
	svc, _, exePath := makeTestService(t, pubB64)

	var probeCalls atomic.Int32
	var probeErr atomic.Bool
	svc.setBinaryProbe(func(_ context.Context, binPath string) (string, error) {
		probeCalls.Add(1)
		if probeErr.Load() {
			return "", errors.New("probe failed")
		}
		return "ok:" + filepath.Base(binPath), nil
	})
	svc.SetBackupDB(func(_ context.Context, destPath string) error {
		return os.WriteFile(destPath, []byte("SNAP"), 0o600)
	})
	svc.SetRestartCallback(func(string) {})

	newBin := filepath.Join(t.TempDir(), "phishguard-next.bin")
	if err := os.WriteFile(newBin, []byte("NEW-BINARY-DEFERRED-PROBE"), 0o755); err != nil {
		t.Fatal(err)
	}
	pkgPath := filepath.Join(t.TempDir(), "next.pgupdate")
	if _, err := PackPackage(newBin, Manifest{Version: "v2.19.0", OS: runtime.GOOS, Arch: runtime.GOARCH}, priv, pkgPath); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(pkgPath)

	staged, err := svc.StagePackage(context.Background(), "next.pgupdate", bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("StagePackage: %v", err)
	}
	if probeCalls.Load() != 0 {
		t.Fatalf("StagePackage executed binary probe (%d times), want 0 (must defer to Apply)", probeCalls.Load())
	}

	// Probe failure inside Apply must abort BEFORE replacing executable.
	probeErr.Store(true)
	if _, err := svc.Apply(context.Background(), staged.StageID, false, "admin"); err == nil {
		t.Fatal("expected Apply to fail when binary probe fails")
	}
	if probeCalls.Load() != 1 {
		t.Fatalf("Apply probe calls = %d, want 1", probeCalls.Load())
	}
	gotBin, _ := os.ReadFile(exePath)
	if string(gotBin) != "OLD-BINARY-v2.16.0" {
		t.Fatalf("executable modified despite failed probe: %q", string(gotBin))
	}

	// Re-stage and run Apply with succeeding probe to verify replacement completes.
	probeErr.Store(false)
	staged2, err := svc.StagePackage(context.Background(), "next.pgupdate", bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("re-stage: %v", err)
	}
	if _, err := svc.Apply(context.Background(), staged2.StageID, false, "admin"); err != nil {
		t.Fatalf("Apply after fixing probe: %v", err)
	}
	if probeCalls.Load() != 2 {
		t.Fatalf("Apply probe calls = %d, want 2", probeCalls.Load())
	}
}

func TestProductionServiceRunsVerifyBinaryHeader(t *testing.T) {
	_, priv, pubB64 := genTestKeys(t)
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	exePath := filepath.Join(root, "phishguard-prod.bin")
	if err := os.WriteFile(exePath, []byte("OLD-BINARY"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Production NewService (no setBinaryProbe override) MUST run verifyBinaryHeader during StagePackage.
	svc := NewService(dataDir)
	svc.setExecutablePath(exePath)
	svc.setVersionFunc(func() version.Info {
		return version.Info{Version: "v2.16.0", OS: runtime.GOOS, Arch: runtime.GOARCH, GoVersion: runtime.Version()}
	})
	svc.Configure(pubB64, "")

	bogusBin := filepath.Join(t.TempDir(), "not-a-real-binary")
	if err := os.WriteFile(bogusBin, []byte("NOT-ELF-OR-MZ-HEADER"), 0o755); err != nil {
		t.Fatal(err)
	}
	pkgPath := filepath.Join(t.TempDir(), "bogus.pgupdate")
	if _, err := PackPackage(bogusBin, Manifest{Version: "v2.20.0", OS: runtime.GOOS, Arch: runtime.GOARCH}, priv, pkgPath); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(pkgPath)
	if _, err := svc.StagePackage(context.Background(), "bogus.pgupdate", bytes.NewReader(raw)); err == nil {
		t.Fatal("expected StagePackage with default production probe to reject bogus binary header")
	} else if !strings.Contains(err.Error(), "header") {
		t.Fatalf("expected binary header error, got: %v", err)
	}
}
