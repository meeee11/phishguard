package beacon

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	OuterMagic           byte = 0x03
	OuterVersion         byte = 1
	InnerVersion         byte = 1
	RSAKeyWrapLen             = 256
	GCMNonceLen               = 12
	GCMTagLen                 = 16
	ConnNonceLen              = 16
	PayloadIDRawLen           = 16
	InnerHeaderLen            = 1 + PayloadIDRawLen + 8 + 8 + 1 + 1 + 4 // 39
	OuterFixedAfterKeyID      = ConnNonceLen + RSAKeyWrapLen + GCMNonceLen + 4
	MaxKeyIDLen               = 64
	MaxFramePlainBytes        = 12 << 20
)

var ErrInvalidEnvelope = errors.New("invalid envelope")

type Envelope struct {
	Version    byte
	KeyID      string
	ConnNonce  [ConnNonceLen]byte
	RSACipher  [RSAKeyWrapLen]byte
	GCMNonce   [GCMNonceLen]byte
	PlainLen   uint32
	Ciphertext []byte // includes 16-byte GCM tag
}

func DecryptEnvelope(env *Envelope, priv *rsa.PrivateKey) ([]byte, error) {
	if priv == nil || env == nil {
		return nil, ErrInvalidEnvelope
	}
	if int(env.PlainLen) < InnerHeaderLen || env.PlainLen > MaxFramePlainBytes {
		return nil, ErrInvalidEnvelope
	}
	if len(env.Ciphertext) != int(env.PlainLen)+GCMTagLen {
		return nil, ErrInvalidEnvelope
	}
	sessionKey := make([]byte, 32)
	if _, err := rand.Read(sessionKey); err != nil {
		return nil, ErrInvalidEnvelope
	}
	if err := rsa.DecryptPKCS1v15SessionKey(rand.Reader, priv, env.RSACipher[:], sessionKey); err != nil {
		return nil, ErrInvalidEnvelope
	}
	block, err := aes.NewCipher(sessionKey)
	if err != nil {
		return nil, ErrInvalidEnvelope
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrInvalidEnvelope
	}
	var aad [4]byte
	binary.BigEndian.PutUint32(aad[:], env.PlainLen)
	plain, err := gcm.Open(nil, env.GCMNonce[:], env.Ciphertext, aad[:])
	if err != nil {
		return nil, ErrInvalidEnvelope
	}
	if len(plain) != int(env.PlainLen) {
		return nil, ErrInvalidEnvelope
	}
	return plain, nil
}

type InnerFrame struct {
	Version   byte
	PayloadID string // 32-char lowercase hex
	Session   [8]byte
	Seq       uint64
	MsgType   byte
	Flags     byte
	Body      []byte
}

const (
	MsgTypeEvents   byte = 1
	MsgTypeArtifact byte = 2
)

func ParseInnerFrame(plain []byte) (*InnerFrame, error) {
	if len(plain) < InnerHeaderLen {
		return nil, ErrInvalidEnvelope
	}
	f := &InnerFrame{}
	off := 0
	f.Version = plain[off]
	off++
	if f.Version != InnerVersion {
		return nil, ErrInvalidEnvelope
	}
	pid := plain[off : off+PayloadIDRawLen]
	off += PayloadIDRawLen
	const hexdigits = "0123456789abcdef"
	out := make([]byte, PayloadIDRawLen*2)
	for i, b := range pid {
		out[i*2] = hexdigits[b>>4]
		out[i*2+1] = hexdigits[b&0x0f]
	}
	f.PayloadID = string(out)
	copy(f.Session[:], plain[off:off+8])
	off += 8
	f.Seq = binary.BigEndian.Uint64(plain[off : off+8])
	off += 8
	f.MsgType = plain[off]
	off++
	f.Flags = plain[off]
	off++
	bodyLen := binary.BigEndian.Uint32(plain[off : off+4])
	off += 4
	if uint64(off)+uint64(bodyLen) != uint64(len(plain)) {
		return nil, ErrInvalidEnvelope
	}
	f.Body = plain[off:]
	if f.Seq == 0 {
		return nil, ErrInvalidEnvelope
	}
	if f.MsgType != MsgTypeEvents && f.MsgType != MsgTypeArtifact {
		return nil, ErrInvalidEnvelope
	}
	return f, nil
}

type ArtifactBody struct {
	Category string
	Name     string
	Data     []byte
}

func ParseArtifactBody(body []byte) (*ArtifactBody, error) {
	if len(body) < 4 {
		return nil, fmt.Errorf("artifact body too short")
	}
	off := 0
	catLen := int(binary.BigEndian.Uint16(body[off : off+2]))
	off += 2
	if catLen <= 0 || catLen > 256 || off+catLen > len(body) {
		return nil, fmt.Errorf("invalid artifact category length")
	}
	cat := string(body[off : off+catLen])
	off += catLen
	if off+2 > len(body) {
		return nil, fmt.Errorf("artifact name length missing")
	}
	nameLen := int(binary.BigEndian.Uint16(body[off : off+2]))
	off += 2
	if nameLen <= 0 || nameLen > 512 || off+nameLen > len(body) {
		return nil, fmt.Errorf("invalid artifact name length")
	}
	name := string(body[off : off+nameLen])
	off += nameLen
	return &ArtifactBody{Category: cat, Name: name, Data: body[off:]}, nil
}
