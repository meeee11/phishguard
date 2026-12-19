package crypto

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testKey(b byte) []byte {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i) + b
	}
	return key
}

func TestEncryptDecryptSecurityProperties(t *testing.T) {
	key, aad := testKey(1), []byte("fishtool:smtp.password")
	encoded, err := Encrypt("smtp-password-12345", key, aad)
	if err != nil || !strings.HasPrefix(encoded, ciphertextVersion+"|") {
		t.Fatalf("Encrypt failed: %q err=%v", encoded, err)
	}
	if got, err := Decrypt(encoded, key, aad); err != nil || got != "smtp-password-12345" {
		t.Fatalf("Decrypt round-trip failed: %q err=%v", got, err)
	}
	if _, err := Decrypt(encoded, testKey(2), aad); err == nil {
		t.Fatal("wrong key must fail")
	}
	if _, err := Decrypt(encoded, key, []byte("other-aad")); err == nil {
		t.Fatal("wrong AAD must fail")
	}
	_, body, _ := strings.Cut(encoded, "|")
	raw, _ := base64.StdEncoding.DecodeString(body)
	raw[len(raw)-1] ^= 0xFF
	if _, err := Decrypt(ciphertextVersion+"|"+base64.StdEncoding.EncodeToString(raw), key, aad); err == nil {
		t.Fatal("tampered ciphertext must fail")
	}
	if _, err := Decrypt(base64.StdEncoding.EncodeToString([]byte("legacy")), key, nil); err == nil {
		t.Fatal("unversioned ciphertext must fail")
	}
	if _, err := Encrypt("x", make([]byte, 16), nil); err == nil {
		t.Fatal("short key must fail")
	}
	if _, err := Decrypt(ciphertextVersion+"|"+base64.StdEncoding.EncodeToString([]byte("ab")), key, nil); err == nil {
		t.Fatal("short ciphertext must fail")
	}
	seen := map[string]bool{}
	for i := 0; i < 32; i++ {
		ct, _ := Encrypt("same", key, nil)
		if seen[ct] {
			t.Fatal("duplicate nonce detected")
		}
		seen[ct] = true
	}
}

func TestMasterAndBeaconKeysAndCerts(t *testing.T) {
	dir := t.TempDir()
	k1, err := EnsureMasterKey(dir)
	if err != nil || len(k1) != 32 {
		t.Fatalf("EnsureMasterKey: %v", err)
	}
	if k2, err := EnsureMasterKey(dir); err != nil || !bytes.Equal(k1, k2) {
		t.Fatalf("EnsureMasterKey not persisted: %v", err)
	}
	if k3, err := LoadMasterKey(dir); err != nil || !bytes.Equal(k1, k3) {
		t.Fatalf("LoadMasterKey mismatch: %v", err)
	}
	emptyDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(emptyDir, masterKeyFileName), nil, 0600)
	if _, err := EnsureMasterKey(emptyDir); err == nil {
		t.Fatal("empty existing master.key must fail")
	}

	priv, err := EnsureBeaconKeyPair(dir)
	if err != nil || priv.N.BitLen() != 2048 {
		t.Fatalf("EnsureBeaconKeyPair: %v", err)
	}
	if nHex, eHex := BeaconPublicKeyHex(&priv.PublicKey); len(nHex) != 512 || len(eHex) != 6 {
		t.Fatalf("unexpected BeaconPublicKeyHex lengths: %d %d", len(nHex), len(eHex))
	}
	if _, err := EnsureBeaconTLSCert(dir); err != nil {
		t.Fatalf("EnsureBeaconTLSCert: %v", err)
	}
	if _, err := NewVhostFallbackCert(); err != nil {
		t.Fatalf("NewVhostFallbackCert: %v", err)
	}
}
