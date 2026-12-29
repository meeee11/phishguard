package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
)

const (
	passwordAlgorithm  = "pbkdf2-sha256"
	passwordIterations = 210000
	passwordSaltBytes  = 16
	passwordKeyBytes   = 32
)

func HashPassword(password string) (string, error) {
	salt := make([]byte, passwordSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := pbkdf2SHA256(password, salt, passwordIterations, passwordKeyBytes)
	return fmt.Sprintf("%s$%d$%s$%s", passwordAlgorithm, passwordIterations,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != passwordAlgorithm {
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations <= 0 || iterations > 5_000_000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) == 0 {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(expected) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare(pbkdf2SHA256(password, salt, iterations, len(expected)), expected) == 1
}

// dummyHash ensures unknown-user login attempts burn the same PBKDF2 cost as wrong passwords.
var dummyHash = func() string {
	hash, err := HashPassword("phishguard-dummy-login-burn\x5a\xd4\x9f\x11\xc3\x6e\x8b\x02")
	if err != nil {
		panic("auth: generate dummy login hash: " + err.Error())
	}
	return hash
}()

func VerifyDummyPassword(password string) bool { return VerifyPassword(password, dummyHash) }

func pbkdf2SHA256(password string, salt []byte, iterations, keyLen int) []byte {
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, keyLen)
	if err != nil {
		panic("auth: pbkdf2: " + err.Error())
	}
	return key
}
