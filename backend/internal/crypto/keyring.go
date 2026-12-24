package crypto

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

const (
	beaconKeyringDirName = "beacon_keys"
	beaconKeyringActive  = "active"
)

// KeyID derives a stable identifier from the uncompressed P-256 public key.
// 16 bytes (128 bits) avoids birthday collisions while staying well below the
// 64-byte protocol limit.
func KeyID(pub *ecdh.PublicKey) string {
	if pub == nil {
		return ""
	}
	sum := sha256.Sum256(pub.Bytes())
	return hex.EncodeToString(sum[:16])
}

// BeaconKeyring holds versioned ECDH P-256 callback keys. Each issued payload
// is bound to the key_id active at build time; retired keys remain available
// for decryption until explicitly removed.
type BeaconKeyring struct {
	mu     sync.RWMutex
	dir    string
	active string
	keys   map[string]*ecdh.PrivateKey
}

func EnsureBeaconKeyring(dataDir string) (*BeaconKeyring, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("beacon keyring: dataDir is required")
	}
	dir := filepath.Join(dataDir, beaconKeyringDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("beacon keyring: create dir: %w", err)
	}
	kr := &BeaconKeyring{dir: dir, keys: map[string]*ecdh.PrivateKey{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("beacon keyring: read dir: %w", err)
	}
	type keyFile struct {
		id  string
		mod int64
	}
	var files []keyFile
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(strings.ToLower(ent.Name()), ".pem") {
			continue
		}
		info, err := ent.Info()
		if err != nil {
			continue
		}
		priv, err := readECPrivateKey(filepath.Join(dir, ent.Name()))
		if err != nil {
			// Legacy RSA key files are intentionally ignored; v4 uses P-256.
			continue
		}
		id := KeyID(priv.PublicKey())
		kr.keys[id] = priv
		files = append(files, keyFile{id: id, mod: info.ModTime().UnixNano()})
	}
	if len(kr.keys) == 0 {
		priv, err := generateECPrivateKey()
		if err != nil {
			return nil, fmt.Errorf("beacon keyring: generate key: %w", err)
		}
		id := KeyID(priv.PublicKey())
		if err := writeKeyringFile(dir, id, priv); err != nil {
			return nil, err
		}
		kr.keys[id] = priv
		kr.active = id
		if err := writeActiveMarkerAtomic(dir, id); err != nil {
			return nil, err
		}
		return kr, nil
	}
	active := ""
	if raw, err := os.ReadFile(filepath.Join(dir, beaconKeyringActive)); err == nil {
		candidate := strings.TrimSpace(string(raw))
		if _, ok := kr.keys[candidate]; ok {
			active = candidate
		}
	}
	if active == "" {
		sort.Slice(files, func(i, j int) bool { return files[i].mod > files[j].mod })
		if len(files) > 0 {
			active = files[0].id
		} else {
			for id := range kr.keys {
				active = id
				break
			}
		}
		if err := writeActiveMarkerAtomic(dir, active); err != nil {
			return nil, fmt.Errorf("beacon keyring: write active marker: %w", err)
		}
	}
	kr.active = active
	return kr, nil
}

func generateECPrivateKey() (*ecdh.PrivateKey, error) {
	ecdsaKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return ecdsaKey.ECDH()
}

func readECPrivateKey(path string) (*ecdh.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, fmt.Errorf("invalid PEM in %s", filepath.Base(path))
	}
	var key any
	switch block.Type {
	case "PRIVATE KEY":
		key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
	case "EC PRIVATE KEY":
		key, err = x509.ParseECPrivateKey(block.Bytes)
	default:
		return nil, fmt.Errorf("unsupported PEM block %q", block.Type)
	}
	if err != nil {
		return nil, err
	}
	ecdsaKey, ok := key.(*ecdsa.PrivateKey)
	if !ok || ecdsaKey.Curve != elliptic.P256() {
		return nil, errors.New("not a P-256 private key")
	}
	return ecdsaKey.ECDH()
}

func writeKeyringFile(dir, keyID string, priv *ecdh.PrivateKey) error {
	ecdsaKey, err := ecdsaKeyFromECDH(priv)
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(ecdsaKey)
	if err != nil {
		return fmt.Errorf("marshal private key: %w", err)
	}
	path := filepath.Join(dir, keyID+".pem")
	data := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("beacon keyring: create %s: %w", filepath.Base(path), err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	return f.Close()
}

func ecdsaKeyFromECDH(priv *ecdh.PrivateKey) (*ecdsa.PrivateKey, error) {
	raw := priv.Bytes()
	if len(raw) != 32 {
		return nil, errors.New("unexpected P-256 private key length")
	}
	x, y := elliptic.Unmarshal(elliptic.P256(), priv.PublicKey().Bytes())
	if x == nil {
		return nil, errors.New("invalid P-256 public key")
	}
	d := new(big.Int).SetBytes(raw)
	return &ecdsa.PrivateKey{PublicKey: ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}, D: d}, nil
}

func (k *BeaconKeyring) ActiveKey() (string, *ecdh.PrivateKey) {
	if k == nil {
		return "", nil
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.active, k.keys[k.active]
}

func (k *BeaconKeyring) GetPrivate(keyID string) *ecdh.PrivateKey {
	if k == nil {
		return nil
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.keys[keyID]
}

func (k *BeaconKeyring) KeyIDs() []string {
	if k == nil {
		return nil
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	out := make([]string, 0, len(k.keys))
	for id := range k.keys {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func writeActiveMarkerAtomic(dir, keyID string) error {
	tmp, err := os.CreateTemp(dir, ".active-*")
	if err != nil {
		return fmt.Errorf("beacon keyring: create active temp: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }
	_ = os.Chmod(tmpPath, 0o600)
	if _, err := tmp.WriteString(keyID); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpPath, filepath.Join(dir, beaconKeyringActive)); err != nil {
		cleanup()
		return err
	}
	return nil
}

// RotateKey generates a new active key while keeping prior private keys for
// decrypting already-delivered payloads.
func (k *BeaconKeyring) RotateKey() (string, error) {
	if k == nil {
		return "", errors.New("nil keyring")
	}
	priv, err := generateECPrivateKey()
	if err != nil {
		return "", err
	}
	id := KeyID(priv.PublicKey())
	if err := writeKeyringFile(k.dir, id, priv); err != nil {
		return "", err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := writeActiveMarkerAtomic(k.dir, id); err != nil {
		_ = os.Remove(filepath.Join(k.dir, id+".pem"))
		return "", err
	}
	k.keys[id] = priv
	k.active = id
	return id, nil
}

// DeleteKey removes a retired key. The active key cannot be removed.
func (k *BeaconKeyring) DeleteKey(keyID string) error {
	if k == nil {
		return errors.New("nil keyring")
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if keyID == k.active {
		return errors.New("cannot delete active beacon key")
	}
	if _, ok := k.keys[keyID]; !ok {
		return os.ErrNotExist
	}
	if err := os.Remove(filepath.Join(k.dir, keyID+".pem")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	delete(k.keys, keyID)
	return nil
}
