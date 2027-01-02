package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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

func TestCheckOnlineClearsDownloadURLWhenUnsignedOrUnsafe(t *testing.T) {
	_, priv, pubB64 := genTestKeys(t)

	// Case 1: Unsigned manifest with https download_url -> DownloadURL must be cleared.
	manifestUnsigned := []byte(`{"schema":1,"version":"v9.9.9","os":"` + runtime.GOOS + `","arch":"` + runtime.GOARCH + `","download_url":"https://releases.example.com/phishguard.pgupdate"}`)
	srv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/manifest.json" {
			_, _ = w.Write(manifestUnsigned)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv1.Close()

	svc1, _, _ := makeTestService(t, pubB64)
	svc1.setHTTPClient(srv1.Client())
	res1, err := svc1.CheckOnline(context.Background(), srv1.URL+"/manifest.json")
	if err != nil {
		t.Fatalf("CheckOnline unsigned: %v", err)
	}
	if res1.SignatureValid {
		t.Fatal("expected SignatureValid=false for unsigned manifest")
	}
	if res1.DownloadURL != "" {
		t.Fatalf("expected DownloadURL to be cleared when unsigned, got %q", res1.DownloadURL)
	}

	// Case 2: Signed manifest with unsafe javascript: download_url -> DownloadURL must be cleared.
	manifestUnsafe := []byte(`{"schema":1,"version":"v9.9.9","os":"` + runtime.GOOS + `","arch":"` + runtime.GOARCH + `","download_url":"javascript:alert(1)"}`)
	sig := ed25519.Sign(priv, manifestUnsafe)
	sigB64 := base64.StdEncoding.EncodeToString(sig)
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			_, _ = w.Write(manifestUnsafe)
		case "/manifest.json.sig":
			_, _ = w.Write([]byte(sigB64))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv2.Close()

	svc2, _, _ := makeTestService(t, pubB64)
	svc2.setHTTPClient(srv2.Client())
	res2, err := svc2.CheckOnline(context.Background(), srv2.URL+"/manifest.json")
	if err != nil {
		t.Fatalf("CheckOnline signed unsafe: %v", err)
	}
	if !res2.SignatureValid {
		t.Fatal("expected SignatureValid=true for signed manifest")
	}
	if res2.DownloadURL != "" {
		t.Fatalf("expected unsafe javascript: DownloadURL to be cleared, got %q", res2.DownloadURL)
	}
}

func TestOpenVerifiedUpdateArchiveRejectsDuplicateZIPEntries(t *testing.T) {
	pub, priv, _ := genTestKeys(t)
	bin := []byte("real-binary-content")
	sum := sha256.Sum256(bin)
	man := Manifest{
		Schema:       1,
		Version:      "v2.19.0",
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		BinarySize:   int64(len(bin)),
		BinarySHA256: hex.EncodeToString(sum[:]),
	}
	manBytes, err := json.Marshal(man)
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, manBytes)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, entry := range []struct {
		name string
		data []byte
	}{
		{ManifestFilename, manBytes},
		{SignatureFilename, []byte(base64.StdEncoding.EncodeToString(sig))},
		{BinaryFilename, bin},
		{BinaryFilename, []byte("shadow-duplicate-binary")},
	} {
		fw, err := zw.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	pkgPath := filepath.Join(t.TempDir(), "dup.pgupdate")
	if err := os.WriteFile(pkgPath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	zr, _, _, err := openVerifiedUpdateArchive(pkgPath, pub)
	if zr != nil {
		_ = zr.Close()
	}
	if err == nil {
		t.Fatal("expected openVerifiedUpdateArchive to reject ZIP with duplicate entry names")
	}
}
