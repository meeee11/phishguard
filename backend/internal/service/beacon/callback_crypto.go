package beacon

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"encoding/binary"
	"errors"
)

const (
	callbackMagic        byte = 0x02
	prefixLen                 = 16
	callbackPayloadIDLen      = 32
	callbackKeyWrapLen        = 256
	callbackNonceLen          = 12
	callbackLenFieldLen       = 4
	callbackTypeLen           = 1
	callbackHeaderLen         = 1 + callbackPayloadIDLen + callbackTypeLen
	callbackEnvelopeLen       = callbackKeyWrapLen + callbackNonceLen + callbackLenFieldLen
	callbackSessionBytes      = 32

	CallbackTypeJSON byte = 0x01
	CallbackTypeFile byte = 0x02
)

var ErrInvalidCallbackFrame = errors.New("invalid callback frame")

func ParseCallbackHeader(data []byte) (nonce string, typ byte, ok bool) {
	if len(data) < callbackHeaderLen || data[0] != callbackMagic {
		return "", 0, false
	}
	id := string(data[1 : 1+callbackPayloadIDLen])
	if !validPayloadID(id) || len(id) != callbackPayloadIDLen {
		return "", 0, false
	}
	return id, data[1+callbackPayloadIDLen], true
}

func SplitSessionPrefix(plaintext []byte) (session []byte, seq int64, rest []byte, ok bool) {
	if len(plaintext) < prefixLen {
		return nil, 0, nil, false
	}
	return plaintext[:8], int64(binary.BigEndian.Uint64(plaintext[8:16])), plaintext[prefixLen:], true
}

func DecryptFrameBody(body []byte, priv *rsa.PrivateKey) ([]byte, error) {
	if priv == nil || len(body) < callbackEnvelopeLen+16 {
		return nil, ErrInvalidCallbackFrame
	}
	sessionKey := make([]byte, callbackSessionBytes)
	if _, err := rand.Read(sessionKey); err != nil {
		return nil, ErrInvalidCallbackFrame
	}
	if err := rsa.DecryptPKCS1v15SessionKey(rand.Reader, priv, body[:callbackKeyWrapLen], sessionKey); err != nil {
		return nil, ErrInvalidCallbackFrame
	}
	block, err := aes.NewCipher(sessionKey)
	if err != nil {
		return nil, ErrInvalidCallbackFrame
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrInvalidCallbackFrame
	}
	nonce := body[callbackKeyWrapLen : callbackKeyWrapLen+callbackNonceLen]
	aad := body[callbackKeyWrapLen+callbackNonceLen : callbackEnvelopeLen]
	bodyLen := binary.BigEndian.Uint32(aad)
	if uint64(bodyLen) > uint64(len(body)-callbackEnvelopeLen-16) {
		return nil, ErrInvalidCallbackFrame
	}
	plaintext, err := gcm.Open(nil, nonce, body[callbackEnvelopeLen:callbackEnvelopeLen+int(bodyLen)+16], aad)
	if err != nil {
		return nil, ErrInvalidCallbackFrame
	}
	return plaintext, nil
}
