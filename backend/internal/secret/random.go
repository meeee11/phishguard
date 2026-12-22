package secret

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math/big"
)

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

const base62Alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// Code returns a fixed-length base62 string drawn uniformly from crypto/rand.
// It is used for URL-visible click codes (20 chars ≈ 119 bits) where a shorter,
// non-hex token looks less like an internal tracking identifier.
func Code(chars int) (string, error) {
	if chars < 8 || chars > 128 {
		return "", errors.New("code length must be between 8 and 128")
	}
	limit := new(big.Int).Exp(big.NewInt(62), big.NewInt(int64(chars)), nil)
	n, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return "", err
	}
	out := make([]byte, chars)
	base := big.NewInt(62)
	digit := new(big.Int)
	for i := chars - 1; i >= 0; i-- {
		n.QuoRem(n, base, digit)
		out[i] = base62Alphabet[digit.Int64()]
	}
	return string(out), nil
}
