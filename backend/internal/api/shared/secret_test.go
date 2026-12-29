package shared

import (
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func TestSecretServiceRoundTripAndLegacyAADFallback(t *testing.T) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	svc := NewSecretService(key)

	enc, err := svc.Encrypt("s3cr3t-value", LabelSMTPPassword)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	dec, err := svc.Decrypt(enc, LabelSMTPPassword)
	if err != nil || dec != "s3cr3t-value" {
		t.Fatalf("Decrypt new AAD = (%q, %v)", dec, err)
	}

	// Simulate ciphertext sealed with pre-rename "fishtool:" AAD.
	nonce := make([]byte, svc.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	sealed := svc.aead.Seal(nonce, nonce, []byte("legacy-secret"), []byte("fishtool:"+LabelSMTPPassword))
	legacyCT := "v1|" + base64.StdEncoding.EncodeToString(sealed)
	got, err := svc.Decrypt(legacyCT, LabelSMTPPassword)
	if err != nil || got != "legacy-secret" {
		t.Fatalf("Decrypt legacy AAD = (%q, %v)", got, err)
	}
}
