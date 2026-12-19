package secret

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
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
