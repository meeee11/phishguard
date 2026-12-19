package crypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fishtool/internal/secret"
)

const (
	ciphertextVersion     = "v1"
	masterKeyFileName     = "master.key"
	beaconKeyFileName     = "beacon_rsa.pem"
	beaconTLSCertFileName = "beacon_tls.pem"
)

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("key must be 32 bytes for AES-256")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func Encrypt(plaintext string, key, aad []byte) (string, error) {
	aesgcm, err := newGCM(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aesgcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return ciphertextVersion + "|" + base64.StdEncoding.EncodeToString(aesgcm.Seal(nonce, nonce, []byte(plaintext), aad)), nil
}

func Decrypt(encoded string, key, aad []byte) (string, error) {
	aesgcm, err := newGCM(key)
	if err != nil {
		return "", err
	}
	version, body, ok := strings.Cut(encoded, "|")
	if !ok || version != ciphertextVersion {
		return "", fmt.Errorf("unrecognized ciphertext format")
	}
	ct, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		return "", fmt.Errorf("decode ciphertext: %w", err)
	}
	ns := aesgcm.NonceSize()
	if len(ct) < ns {
		return "", fmt.Errorf("ciphertext too short")
	}
	pt, err := aesgcm.Open(nil, ct[:ns], ct[ns:], aad)
	if err != nil {
		return "", fmt.Errorf("decrypt: %w", err)
	}
	return string(pt), nil
}

func DeriveKeyFromToken(token string) []byte {
	derived := sha256.Sum256([]byte(token))
	return derived[:]
}

func LoadMasterKey(dataDir string) ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join(dataDir, masterKeyFileName))
	if err != nil {
		return nil, fmt.Errorf("read master key: %w", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("read master key: file is empty")
	}
	return DeriveKeyFromToken(string(raw)), nil
}

func EnsureMasterKey(dataDir string) ([]byte, error) {
	if key, err := LoadMasterKey(dataDir); err == nil {
		return key, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	token, err := secret.Token(256)
	if err != nil {
		return nil, fmt.Errorf("generate master key: %w", err)
	}
	existed, err := writeExclusiveFile(filepath.Join(dataDir, masterKeyFileName), []byte(token), "master key")
	if err != nil {
		return nil, err
	}
	if existed {
		return LoadMasterKey(dataDir)
	}
	return DeriveKeyFromToken(token), nil
}

func EnsureBeaconKeyPair(dataDir string) (*rsa.PrivateKey, error) {
	path := filepath.Join(dataDir, beaconKeyFileName)
	parse := func(raw []byte) (*rsa.PrivateKey, error) {
		block, _ := pem.Decode(raw)
		if block == nil || block.Type != "RSA PRIVATE KEY" {
			return nil, fmt.Errorf("parse beacon key: invalid PEM")
		}
		priv, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse beacon key: %w", err)
		}
		if priv.N.BitLen() != 2048 {
			return nil, fmt.Errorf("parse beacon key: unexpected modulus size %d", priv.N.BitLen())
		}
		return priv, nil
	}
	if raw, err := os.ReadFile(path); err == nil {
		return parse(raw)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read beacon key: %w", err)
	}
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("generate beacon key pair: %w", err)
	}
	existed, err := writeExclusiveFile(path, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)}), "beacon key")
	if err != nil {
		return nil, err
	}
	if existed {
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil, fmt.Errorf("read beacon key after create race: %w", rerr)
		}
		return parse(raw)
	}
	return priv, nil
}

func BeaconPublicKeyHex(pub *rsa.PublicKey) (string, string) {
	if pub == nil {
		return "", ""
	}
	e := uint32(pub.E)
	return hex.EncodeToString(pub.N.Bytes()), hex.EncodeToString([]byte{byte(e >> 16), byte(e >> 8), byte(e)})
}

func generateSelfSignedPEM(years int) ([]byte, []byte, error) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, nil, fmt.Errorf("generate TLS key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, fmt.Errorf("generate serial: %w", err)
	}
	cn := "localhost.localdomain"
	var b [6]byte
	if _, err := rand.Read(b[:]); err == nil {
		cn = "node-" + hex.EncodeToString(b[:]) + ".local"
	}
	now := time.Now()
	tmpl := x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: cn},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(years, 0, 0),
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		return nil, nil, fmt.Errorf("create self-signed cert: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)}), nil
}

func newSelfSignedCert(years int) (tls.Certificate, error) {
	certPEM, keyPEM, err := generateSelfSignedPEM(years)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.X509KeyPair(certPEM, keyPEM)
}

func NewEphemeralBeaconTLSCert() (tls.Certificate, error) { return newSelfSignedCert(10) }
func NewVhostFallbackCert() (tls.Certificate, error)      { return newSelfSignedCert(1) }

func EnsureBeaconTLSCert(dataDir string) (tls.Certificate, error) {
	path := filepath.Join(dataDir, beaconTLSCertFileName)
	load := func() (tls.Certificate, error) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return tls.Certificate{}, err
		}
		return tls.X509KeyPair(raw, raw)
	}
	if cert, err := load(); err == nil {
		return cert, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return tls.Certificate{}, fmt.Errorf("read beacon TLS cert: %w", err)
	}
	certPEM, keyPEM, err := generateSelfSignedPEM(10)
	if err != nil {
		return tls.Certificate{}, err
	}
	combined := append(certPEM, keyPEM...)
	existed, err := writeExclusiveFile(path, combined, "beacon TLS cert")
	if err != nil {
		return tls.Certificate{}, err
	}
	if existed {
		return load()
	}
	return tls.X509KeyPair(combined, combined)
}

func writeExclusiveFile(path string, data []byte, label string) (bool, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("create %s: %w", label, err)
	}
	writeErr := func() error {
		if _, err := f.Write(data); err != nil {
			return fmt.Errorf("persist %s: %w", label, err)
		}
		if err := f.Sync(); err != nil {
			return fmt.Errorf("sync %s: %w", label, err)
		}
		return f.Close()
	}()
	if writeErr != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return false, writeErr
	}
	return false, nil
}
