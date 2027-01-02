package updater

import (
	"archive/zip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"phishguard/internal/version"
)

// ParsePrivateKey decodes a base64 or hex Ed25519 private key (64 bytes, or 32-byte seed).
func ParsePrivateKey(raw string) (ed25519.PrivateKey, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, errors.New("private key is empty")
	}
	b, ok := decodeKeyBytes(s, ed25519.PrivateKeySize, ed25519.SeedSize)
	if !ok {
		return nil, errors.New("expected 64-byte private key or 32-byte seed in base64/hex")
	}
	if len(b) == ed25519.SeedSize {
		return ed25519.NewKeyFromSeed(b), nil
	}
	return ed25519.PrivateKey(b), nil
}

// PackPackage creates a signed .pgupdate archive from a compiled binary.
func PackPackage(binaryPath string, manifest Manifest, privKey ed25519.PrivateKey, outPath string) (Manifest, error) {
	if len(privKey) != ed25519.PrivateKeySize {
		return Manifest{}, errors.New("invalid Ed25519 private key length")
	}
	bf, err := os.Open(binaryPath)
	if err != nil {
		return Manifest{}, fmt.Errorf("open binary: %w", err)
	}
	defer bf.Close()
	st, err := bf.Stat()
	if err != nil {
		return Manifest{}, fmt.Errorf("stat binary: %w", err)
	}
	if st.Size() <= 0 || st.Size() > MaxBinaryBytes {
		return Manifest{}, fmt.Errorf("binary size %d out of range", st.Size())
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return Manifest{}, err
	}
	outFile, err := os.Create(outPath)
	if err != nil {
		return Manifest{}, err
	}
	var zw *zip.Writer
	committed := false
	defer func() {
		if !committed {
			if zw != nil {
				_ = zw.Close()
			}
			_ = outFile.Close()
			_ = os.Remove(outPath)
		}
	}()
	zw = zip.NewWriter(outFile)

	// Stream the binary into the archive while computing its SHA-256 in a single read pass.
	bfh := &zip.FileHeader{Name: BinaryFilename, Method: zip.Deflate, Modified: time.Now().UTC()}
	bfh.SetMode(0o755)
	bw, err := zw.CreateHeader(bfh)
	if err != nil {
		return Manifest{}, err
	}
	h := sha256.New()
	written, err := io.Copy(io.MultiWriter(bw, h), bf)
	if err != nil {
		return Manifest{}, fmt.Errorf("pack binary: %w", err)
	}
	manifest.Schema = 1
	manifest.Version = version.Normalize(manifest.Version)
	if manifest.BinaryName == "" {
		manifest.BinaryName = filepath.Base(binaryPath)
	}
	manifest.BinarySize = written
	manifest.BinarySHA256 = hex.EncodeToString(h.Sum(nil))
	if manifest.BuiltAt == "" {
		manifest.BuiltAt = time.Now().UTC().Format(time.RFC3339)
	}
	if err := validateManifest(&manifest); err != nil {
		return Manifest{}, err
	}

	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Manifest{}, err
	}
	sig := ed25519.Sign(privKey, manifestBytes)
	sigText := base64.StdEncoding.EncodeToString(sig) + "\n"

	writeEntry := func(name string, data []byte, method uint16) error {
		fh := &zip.FileHeader{Name: name, Method: method, Modified: time.Now().UTC()}
		w, err := zw.CreateHeader(fh)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	if err := writeEntry(ManifestFilename, manifestBytes, zip.Deflate); err != nil {
		return Manifest{}, err
	}
	if err := writeEntry(SignatureFilename, []byte(sigText), zip.Store); err != nil {
		return Manifest{}, err
	}
	if err := zw.Close(); err != nil {
		zw = nil
		return Manifest{}, err
	}
	zw = nil
	if err := outFile.Close(); err != nil {
		return Manifest{}, err
	}
	committed = true
	return manifest, nil
}

// VerifyPackageFile verifies an offline .pgupdate archive against a public key without staging.
func VerifyPackageFile(pkgPath string, pubKey ed25519.PublicKey) (Manifest, error) {
	zr, m, bZF, err := openVerifiedUpdateArchive(pkgPath, pubKey)
	if err != nil {
		return Manifest{}, err
	}
	defer zr.Close()
	rc, err := bZF.Open()
	if err != nil {
		return Manifest{}, err
	}
	defer rc.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(rc, MaxBinaryBytes+1))
	if err != nil {
		return Manifest{}, err
	}
	if n != m.BinarySize || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), m.BinarySHA256) {
		return Manifest{}, newErr(ErrCodeChecksumMismatch, "binary size/sha256 mismatch")
	}
	return m, nil
}
