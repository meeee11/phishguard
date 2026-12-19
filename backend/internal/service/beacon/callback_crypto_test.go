package beacon

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"encoding/binary"
	"errors"
	"testing"
)

func encryptTestBody(t *testing.T, priv *rsa.PrivateKey, plaintext []byte) []byte {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	wrapped, err := rsa.EncryptPKCS1v15(rand.Reader, &priv.PublicKey, key)
	if err != nil {
		t.Fatalf("wrap key: %v", err)
	}
	blk, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(blk)
	nonce := make([]byte, 12)
	_, _ = rand.Read(nonce)
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(plaintext)))
	ct := gcm.Seal(nil, nonce, plaintext, lenBuf[:])
	out := make([]byte, 0, len(wrapped)+len(nonce)+4+len(ct))
	out = append(out, wrapped...)
	out = append(out, nonce...)
	out = append(out, lenBuf[:]...)
	return append(out, ct...)
}

func TestCallbackCryptoRoundtripAndLimits(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	validID := "abcdef0123456789abcdef0123456789"
	session := []byte("sess1234")
	var seqBuf [8]byte
	binary.BigEndian.PutUint64(seqBuf[:], 42)
	msg := []byte(`{"载荷ID":"` + validID + `","主机名":"host1"}`)
	prefixed := append(append(bytes.Clone(session), seqBuf[:]...), msg...)

	body := encryptTestBody(t, priv, prefixed)
	// Appending random padding (anti-fingerprinting) must still decrypt cleanly via AAD len.
	padded := append(bytes.Clone(body), make([]byte, 512)...)
	got, err := DecryptFrameBody(padded, priv)
	if err != nil || !bytes.Equal(got, prefixed) {
		t.Fatalf("DecryptFrameBody roundtrip failed: err=%v eq=%v", err, bytes.Equal(got, prefixed))
	}

	gotSess, gotSeq, rest, ok := SplitSessionPrefix(got)
	if !ok || !bytes.Equal(gotSess, session) || gotSeq != 42 || !bytes.Equal(rest, msg) {
		t.Fatalf("SplitSessionPrefix = (%x, %d, %s, %v)", gotSess, gotSeq, rest, ok)
	}
	if _, _, _, ok := SplitSessionPrefix([]byte("short")); ok {
		t.Fatal("short prefix accepted")
	}

	// Tampered ciphertext, tampered AAD len, wrong key, nil key, truncated body all fail.
	tampered := bytes.Clone(body)
	tampered[len(tampered)-1] ^= 0xFF
	if _, err := DecryptFrameBody(tampered, priv); !errors.Is(err, ErrInvalidCallbackFrame) {
		t.Fatalf("tampered tag accepted: %v", err)
	}
	badLen := bytes.Clone(body)
	binary.BigEndian.PutUint32(badLen[callbackKeyWrapLen+callbackNonceLen:], uint32(len(body)+100))
	if _, err := DecryptFrameBody(badLen, priv); !errors.Is(err, ErrInvalidCallbackFrame) {
		t.Fatalf("oversized AAD len accepted: %v", err)
	}
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	if _, err := DecryptFrameBody(body, other); !errors.Is(err, ErrInvalidCallbackFrame) {
		t.Fatalf("wrong RSA key accepted: %v", err)
	}
	if _, err := DecryptFrameBody(body, nil); !errors.Is(err, ErrInvalidCallbackFrame) {
		t.Fatalf("nil key accepted: %v", err)
	}
	if _, err := DecryptFrameBody(body[:callbackEnvelopeLen], priv); !errors.Is(err, ErrInvalidCallbackFrame) {
		t.Fatalf("truncated body accepted: %v", err)
	}

	// Header parsing + frame size limit invariants.
	frame := append(append([]byte{callbackMagic}, validID...), CallbackTypeJSON)
	frame = append(frame, body...)
	if id, typ, ok := ParseCallbackHeader(frame); !ok || typ != CallbackTypeJSON || !ValidPayloadID(id) {
		t.Fatalf("ParseCallbackHeader = (%q, %d, %v)", id, typ, ok)
	}
	for _, bad := range [][]byte{nil, []byte("{json}"), frame[:20], append([]byte{0x03}, frame[1:]...)} {
		if _, _, ok := ParseCallbackHeader(bad); ok {
			t.Fatalf("malformed header accepted: %x", bad)
		}
	}
	if ValidPayloadID("00000000000000000000000000000000") || ValidPayloadID("short") {
		t.Fatal("invalid payload ID accepted")
	}
	if frameSizeLimit(CallbackTypeFile) != maxBeaconFileBytes || frameSizeLimit(CallbackTypeJSON) != maxBeaconPayloadBytes || frameSizeLimit(0x99) != maxBeaconPayloadBytes {
		t.Fatal("frameSizeLimit mismatch")
	}
	maxPlain := frameSizeLimit(CallbackTypeJSON)
	if wantLen := callbackHeaderLen + callbackEnvelopeLen + maxPlain + 16; wantLen <= callbackHeaderLen+callbackEnvelopeLen {
		t.Fatalf("invalid frame budget %d", wantLen)
	}
}
