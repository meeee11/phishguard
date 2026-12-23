package crypto

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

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
