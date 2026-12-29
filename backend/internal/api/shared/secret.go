package shared

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
)

const (
	secretCiphertextVersion  = "v1"
	LabelSMTPPassword        = "smtp.password"
	LabelSMTPDKIMKey         = "smtp.dkim_private_key"
	LabelLLMAPIKey           = "llm.api_key"
	LabelTrackingToken       = "campaign.tracking_token"
	LabelNotificationWebhook = "notification.webhook_secret"
	LabelSiteCFTunnelToken   = "site.cf_tunnel_token"
)

type SecretColumn struct{ Table, Column, Label string }

var (
	secretColumns = []SecretColumn{
		{"smtp_accounts", "password_encrypted", LabelSMTPPassword},
		{"smtp_accounts", "dkim_private_key_enc", LabelSMTPDKIMKey},
		{"llm_configs", "api_key_encrypted", LabelLLMAPIKey},
		{"campaign_tracking_tokens", "secret_enc", LabelTrackingToken},
		{"site_services", "cf_tunnel_token_enc", LabelSiteCFTunnelToken},
	}
	secretAADMap = map[string][]byte{
		LabelSMTPPassword: []byte("phishguard:" + LabelSMTPPassword), LabelSMTPDKIMKey: []byte("phishguard:" + LabelSMTPDKIMKey),
		LabelLLMAPIKey: []byte("phishguard:" + LabelLLMAPIKey), LabelTrackingToken: []byte("phishguard:" + LabelTrackingToken),
		LabelNotificationWebhook: []byte("phishguard:" + LabelNotificationWebhook), LabelSiteCFTunnelToken: []byte("phishguard:" + LabelSiteCFTunnelToken),
	}
	secretScratchPool      = sync.Pool{New: func() any { return new(secretScratch) }}
	errInvalidAESKeyLength = errors.New("key must be 32 bytes for AES-256")
)

func SecretColumns() []SecretColumn { return append([]SecretColumn(nil), secretColumns...) }

func secretAAD(label string) []byte {
	if b, ok := secretAADMap[label]; ok {
		return b
	}
	return []byte("phishguard:" + label)
}

type secretScratch struct {
	raw [12 + 256 + 16]byte
	pt  [256]byte
	out [3 + 384]byte
	src [768]byte
	dec [512]byte
}

type SecretCipher interface {
	Encrypt(value, label string) (string, error)
	Decrypt(value, label string) (string, error)
}

type SecretService struct {
	aead    cipher.AEAD
	initErr error
}

func NewSecretService(masterKey []byte) *SecretService {
	if len(masterKey) != 32 {
		return &SecretService{initErr: errInvalidAESKeyLength}
	}
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return &SecretService{initErr: err}
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return &SecretService{initErr: err}
	}
	return &SecretService{aead: aead}
}

func (s *SecretService) keyErr() error {
	if s != nil && s.initErr != nil {
		return s.initErr
	}
	return errInvalidAESKeyLength
}

func (s *SecretService) Encrypt(value, label string) (string, error) {
	if s == nil || s.aead == nil {
		return "", fmt.Errorf("encrypt failed: %w", s.keyErr())
	}
	aad, nonceSize := secretAAD(label), s.aead.NonceSize()
	rawLen := nonceSize + len(value) + s.aead.Overhead()
	encLen := base64.StdEncoding.EncodedLen(rawLen)
	if len(value) <= 256 && nonceSize == 12 && s.aead.Overhead() == 16 {
		sc := secretScratchPool.Get().(*secretScratch)
		defer secretScratchPool.Put(sc)
		nonce := sc.raw[:nonceSize]
		if _, err := rand.Read(nonce); err != nil {
			return "", fmt.Errorf("encrypt failed: %w", err)
		}
		pt := sc.pt[:len(value)]
		copy(pt, value)
		sealed := s.aead.Seal(nonce, nonce, pt, aad)
		clear(pt)
		copy(sc.out[:3], "v1|")
		base64.StdEncoding.Encode(sc.out[3:], sealed)
		return string(sc.out[:3+encLen]), nil
	}
	raw := make([]byte, nonceSize, rawLen)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("encrypt failed: %w", err)
	}
	out := make([]byte, 3+encLen)
	copy(out[:3], "v1|")
	base64.StdEncoding.Encode(out[3:], s.aead.Seal(raw, raw, []byte(value), aad))
	return string(out), nil
}

func (s *SecretService) Decrypt(ciphertext, label string) (string, error) {
	if ciphertext == "" {
		return "", nil
	}
	if s == nil || s.aead == nil {
		return "", fmt.Errorf("decrypt failed: %w", s.keyErr())
	}
	version, body, ok := strings.Cut(ciphertext, "|")
	if !ok || version != secretCiphertextVersion {
		return "", fmt.Errorf("decrypt failed: unrecognized ciphertext format")
	}
	aad, nonceSize := secretAAD(label), s.aead.NonceSize()
	var buf []byte
	if base64.StdEncoding.DecodedLen(len(body)) <= 512 && len(body) <= 768 {
		sc := secretScratchPool.Get().(*secretScratch)
		defer secretScratchPool.Put(sc)
		n, err := base64.StdEncoding.Decode(sc.dec[:], sc.src[:copy(sc.src[:], body)])
		if err != nil {
			return "", fmt.Errorf("decrypt failed: decode ciphertext: %w", err)
		}
		buf = sc.dec[:n]
		defer clear(buf)
	} else {
		var err error
		if buf, err = base64.StdEncoding.DecodeString(body); err != nil {
			return "", fmt.Errorf("decrypt failed: decode ciphertext: %w", err)
		}
	}
	if len(buf) < nonceSize {
		return "", fmt.Errorf("decrypt failed: ciphertext too short")
	}
	plain, err := s.aead.Open(nil, buf[:nonceSize], buf[nonceSize:], aad)
	if err != nil {
		// Backward compatibility for ciphertexts encrypted before the PHISHGUARD rename.
		plain, err = s.aead.Open(nil, buf[:nonceSize], buf[nonceSize:], []byte("fishtool:"+label))
		if err != nil {
			return "", fmt.Errorf("decrypt failed: decrypt: %w", err)
		}
	}
	return string(plain), nil
}
