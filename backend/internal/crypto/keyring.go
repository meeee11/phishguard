package crypto

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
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

// KeyID derives a stable short identifier from an RSA public key.
func KeyID(pub *rsa.PublicKey) string {
	if pub == nil || pub.N == nil {
		return ""
	}
	sum := sha256.Sum256(pub.N.Bytes())
	return hex.EncodeToString(sum[:8])
}

// BeaconKeyring holds versioned RSA-2048 callback keys. Each issued payload
// is bound to the key_id active at build time; retired keys remain available
// for decryption until an operator explicitly removes them.
type BeaconKeyring struct {
	mu     sync.RWMutex
	dir    string
	active string
	keys   map[string]*rsa.PrivateKey
}

func EnsureBeaconKeyring(dataDir string) (*BeaconKeyring, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("beacon keyring: dataDir is required")
	}
	dir := filepath.Join(dataDir, beaconKeyringDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("beacon keyring: create dir: %w", err)
	}
	kr := &BeaconKeyring{dir: dir, keys: map[string]*rsa.PrivateKey{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("beacon keyring: read dir: %w", err)
	}
	type keyFile struct {
		id   string
		name string
		mod  int64
		info os.FileInfo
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
		priv, err := readRSAPrivateKey(filepath.Join(dir, ent.Name()))
		if err != nil {
			continue
		}
		id := KeyID(&priv.PublicKey)
		kr.keys[id] = priv
		files = append(files, keyFile{id: id, name: ent.Name(), mod: info.ModTime().UnixNano(), info: info})
	}
	if len(kr.keys) == 0 {
		// Import the legacy single-key file if present, otherwise generate a
		// fresh key. The legacy file is only read, never modified.
		legacyPath := filepath.Join(dataDir, beaconKeyFileName)
		if priv, err := readRSAPrivateKey(legacyPath); err == nil {
			id := KeyID(&priv.PublicKey)
			if err := writeKeyringFile(dir, id, priv); err != nil {
				return nil, err
			}
			kr.keys[id] = priv
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("beacon keyring: import legacy key: %w", err)
		} else {
			priv, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				return nil, fmt.Errorf("beacon keyring: generate key: %w", err)
			}
			id := KeyID(&priv.PublicKey)
			if err := writeKeyringFile(dir, id, priv); err != nil {
				return nil, err
			}
			kr.keys[id] = priv
		}
	}
	// Active key: marker file if valid, otherwise most recently modified key.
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
		if err := os.WriteFile(filepath.Join(dir, beaconKeyringActive), []byte(active), 0o600); err != nil {
			return nil, fmt.Errorf("beacon keyring: write active marker: %w", err)
		}
	}
	kr.active = active
	return kr, nil
}

func readRSAPrivateKey(path string) (*rsa.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, fmt.Errorf("invalid PEM in %s", filepath.Base(path))
	}
	var priv *rsa.PrivateKey
	switch block.Type {
	case "RSA PRIVATE KEY":
		priv, err = x509.ParsePKCS1PrivateKey(block.Bytes)
	case "PRIVATE KEY":
		var key any
		key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
		if err == nil {
			var ok bool
			priv, ok = key.(*rsa.PrivateKey)
			if !ok {
				err = errors.New("not an RSA private key")
			}
		}
	default:
		err = fmt.Errorf("unsupported PEM block %q", block.Type)
	}
	if err != nil {
		return nil, err
	}
	if priv.N.BitLen() != 2048 {
		return nil, fmt.Errorf("unexpected RSA modulus size %d", priv.N.BitLen())
	}
	return priv, nil
}

func writeKeyringFile(dir, keyID string, priv *rsa.PrivateKey) error {
	path := filepath.Join(dir, keyID+".pem")
	data := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)})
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

func (k *BeaconKeyring) ActiveKey() (string, *rsa.PrivateKey) {
	if k == nil {
		return "", nil
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.active, k.keys[k.active]
}

func (k *BeaconKeyring) GetPrivate(keyID string) *rsa.PrivateKey {
	if k == nil {
		return nil
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.keys[keyID]
}

func (k *BeaconKeyring) PublicKeyHex(keyID string) (string, string, bool) {
	priv := k.GetPrivate(keyID)
	if priv == nil {
		return "", "", false
	}
	n, e := BeaconPublicKeyHex(&priv.PublicKey)
	return n, e, true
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
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		// Best-effort on platforms that ignore POSIX perms.
	}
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
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", err
	}
	id := KeyID(&priv.PublicKey)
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
