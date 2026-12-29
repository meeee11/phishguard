package updater

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// R3-04: Apply must reject staged binary if public key rotated or staged file was tampered on disk.
func TestUpdaterApplyRejectsKeyRotationAndTamperedStagedFile(t *testing.T) {
	_, priv1, pub1B64 := genTestKeys(t)
	_, _, pub2B64 := genTestKeys(t)

	binSrc := filepath.Join(t.TempDir(), "phishguard-new.bin")
	if err := os.WriteFile(binSrc, []byte("NEW-BINARY-v2.17.0-PAYLOAD"), 0o755); err != nil {
		t.Fatal(err)
	}
	pkgPath := filepath.Join(t.TempDir(), "upd.pgupdate")
	if _, err := PackPackage(binSrc, Manifest{
		Version: "v2.17.0",
		OS:      runtime.GOOS,
		Arch:    runtime.GOARCH,
	}, priv1, pkgPath); err != nil {
		t.Fatalf("PackPackage: %v", err)
	}
	pkg, err := os.ReadFile(pkgPath)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Key rotation after staging invalidates Apply.
	svc, _, _ := makeTestService(t, pub1B64)
	st, err := svc.StagePackage(context.Background(), "upd.pgupdate", bytes.NewReader(pkg))
	if err != nil {
		t.Fatalf("StagePackage: %v", err)
	}
	svc.Configure(pub2B64, "")
	if _, err := svc.Apply(context.Background(), st.StageID, false, "admin"); err == nil {
		t.Fatal("expected Apply to fail after public key rotation")
	} else {
		var uerr *Error
		if !errors.As(err, &uerr) || uerr.Code != ErrCodeInvalidSignature {
			t.Fatalf("Apply err after key rotation = %v, want ErrCodeInvalidSignature", err)
		}
	}

	// 2. Tampering with staged binary on disk is detected before probe/replace.
	svc2, _, _ := makeTestService(t, pub1B64)
	st2, err := svc2.StagePackage(context.Background(), "upd.pgupdate", bytes.NewReader(pkg))
	if err != nil {
		t.Fatalf("StagePackage 2: %v", err)
	}
	svc2.mu.Lock()
	stagedPath := svc2.staged.stagedPath
	svc2.mu.Unlock()
	if err := os.WriteFile(stagedPath, []byte("TAMPERED-v2.17.0-PAYLOAD!!"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := svc2.Apply(context.Background(), st2.StageID, false, "admin"); err == nil {
		t.Fatal("expected Apply to reject tampered staged binary")
	} else {
		var uerr *Error
		if !errors.As(err, &uerr) || uerr.Code != ErrCodeChecksumMismatch {
			t.Fatalf("Apply err on tampered file = %v, want ErrCodeChecksumMismatch", err)
		}
	}
}
