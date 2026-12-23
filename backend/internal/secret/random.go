package secret

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"time"
)

// OrderedToken returns a 32-char lowercase hex ID with a 48-bit Unix millisecond
// big-endian prefix followed by 80 bits of CSPRNG entropy (UUIDv7-style).
// Ideal for high-volume append-only SQLite tables (campaign_events, site_visit_logs,
// audit_logs, notifications) to achieve right-edge B-tree append locality instead of
// random page splits while remaining drop-in compatible with 128-bit hex IDs.
func OrderedToken() (string, error) {
	var raw [16]byte
	ms := uint64(time.Now().UnixMilli())
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], ms)
	copy(raw[0:6], ts[2:8])
	if _, err := rand.Read(raw[6:16]); err != nil {
		return "", err
	}
	var dst [32]byte
	hex.Encode(dst[:], raw[:])
	return string(dst[:]), nil
}

func Token(bits int) (string, error) {
	if bits < 128 {
		return "", errors.New("token must be at least 128 bits")
	}
	n := (bits + 7) / 8
	if n <= 64 {
		var raw [64]byte
		if _, err := rand.Read(raw[:n]); err != nil {
			return "", err
		}
		var dst [128]byte
		hex.Encode(dst[:n*2], raw[:n])
		return string(dst[:n*2]), nil
	}
	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func SHA256Hex(value string) string {
	var sum [sha256.Size]byte
	if len(value) <= 256 {
		var in [256]byte
		n := copy(in[:], value)
		sum = sha256.Sum256(in[:n])
	} else {
		h := sha256.New()
		_, _ = io.WriteString(h, value)
		h.Sum(sum[:0])
	}
	var dst [sha256.Size * 2]byte
	hex.Encode(dst[:], sum[:])
	return string(dst[:])
}

const (
	base62Alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	// 62 * 4 = 248: largest multiple of 62 <= 256 so (b % 62) is exact-uniform.
	base62UnbiasedCap = 248
)

// Code returns a fixed-length base62 string drawn uniformly from crypto/rand
// using unbiased byte rejection sampling (zero big.Int heap allocations).
func Code(chars int) (string, error) {
	if chars < 8 || chars > 128 {
		return "", errors.New("code length must be between 8 and 128")
	}
	var out [128]byte
	var raw [160]byte
	pos := 0
	for pos < chars {
		need := chars - pos
		chunk := min(len(raw), max(need+need/4+4, 32))
		if _, err := rand.Read(raw[:chunk]); err != nil {
			return "", err
		}
		for _, b := range raw[:chunk] {
			if b >= base62UnbiasedCap {
				continue
			}
			out[pos] = base62Alphabet[b%62]
			pos++
			if pos == chars {
				break
			}
		}
	}
	return string(out[:chars]), nil
}
