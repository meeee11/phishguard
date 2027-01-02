package shared

import (
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func TestSecretServiceRoundTripAndAADIsolation(t *testing.T) {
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
		t.Fatalf("Decrypt = (%q, %v)", dec, err)
	}
	if _, err := svc.Decrypt(enc, LabelLLMAPIKey); err == nil {
		t.Fatal("expected decryption under mismatched label AAD to fail")
	}

	// Ciphertext sealed under a foreign AAD must be rejected.
	nonce := make([]byte, svc.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	sealed := svc.aead.Seal(nonce, nonce, []byte("wrong-aad"), []byte("foreign:"+LabelSMTPPassword))
	foreignCT := "v1|" + base64.StdEncoding.EncodeToString(sealed)
	if _, err := svc.Decrypt(foreignCT, LabelSMTPPassword); err == nil {
		t.Fatal("expected foreign AAD ciphertext to be rejected")
	}
}
