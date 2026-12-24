// Package proto implements the v4 encrypted callback protocol: the wire
// envelope (ECDH P-256 + HKDF-SHA256 + AES-256-GCM with full-header AAD), the
// inner logical frames, transport codecs and shared deterministic vectors.
package proto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/hkdf"
)

const (
	OuterMagic   byte = 0x04
	SuiteECDP256 byte = 0x01

	SaltLen       = 16
	EphPubLen     = 65
	GCMNonceLen   = 12
	GCMTagLen     = 16
	KeyIDMaxLen   = 64
	InnerVersion  = 1
	PayloadIDSize = 16

	InnerHeaderLen     = 1 + PayloadIDSize + 8 + 8 + 1 + 1 + 4
	MaxFramePlainBytes = 12 << 20
	KDFInfoPrefix      = "pg-env-v4"
)

var (
	ErrInvalidEnvelope = errors.New("invalid envelope")
	ErrInvalidFrame    = errors.New("invalid inner frame")
)

// Envelope is the parsed v4 wire envelope.
type Envelope struct {
	Version    byte
	Suite      byte
	KeyID      string
	Salt       [SaltLen]byte
	EphPub     [EphPubLen]byte
	Nonce      [GCMNonceLen]byte
	PlainLen   uint32
	Ciphertext []byte // includes trailing 16-byte tag
	Header     []byte // serialized header bytes (AAD)
}

// ParseEnvelope parses an envelope without touching key material.
func ParseEnvelope(data []byte) (*Envelope, error) {
	if len(data) < 3 {
		return nil, ErrInvalidEnvelope
	}
	if data[0] != OuterMagic {
		return nil, fmt.Errorf("%w: bad magic 0x%02x", ErrInvalidEnvelope, data[0])
	}
	if data[1] != SuiteECDP256 {
		return nil, fmt.Errorf("%w: unsupported suite 0x%02x", ErrInvalidEnvelope, data[1])
	}
	keyLen := int(data[2])
	if keyLen == 0 || keyLen > KeyIDMaxLen {
		return nil, fmt.Errorf("%w: bad key id length", ErrInvalidEnvelope)
	}
	headerLen := 3 + keyLen + SaltLen + EphPubLen + GCMNonceLen + 4
	if len(data) < headerLen {
		return nil, fmt.Errorf("%w: truncated header", ErrInvalidEnvelope)
	}
	off := 3
	env := &Envelope{Version: 1, Suite: data[1]}
	env.KeyID = string(data[off : off+keyLen])
	off += keyLen
	copy(env.Salt[:], data[off:off+SaltLen])
	off += SaltLen
	copy(env.EphPub[:], data[off:off+EphPubLen])
	off += EphPubLen
	copy(env.Nonce[:], data[off:off+GCMNonceLen])
	off += GCMNonceLen
	env.PlainLen = binary.BigEndian.Uint32(data[off : off+4])
	off += 4
	if int(env.PlainLen) < InnerHeaderLen || env.PlainLen > MaxFramePlainBytes {
		return nil, fmt.Errorf("%w: frame length out of range", ErrInvalidEnvelope)
	}
	want := int(env.PlainLen) + GCMTagLen
	if len(data)-off != want {
		return nil, fmt.Errorf("%w: body length mismatch (got %d want %d)", ErrInvalidEnvelope, len(data)-off, want)
	}
	env.Ciphertext = data[off:]
	env.Header = data[:headerLen]
	return env, nil
}

func deriveSessionKey(shared, salt, header []byte) ([]byte, error) {
	info := make([]byte, 0, len(KDFInfoPrefix)+len(header))
	info = append(info, KDFInfoPrefix...)
	info = append(info, header...)
	key := make([]byte, 32)
	if _, err := io.ReadFull(hkdf.New(sha256.New, shared, salt, info), key); err != nil {
		return nil, err
	}
	return key, nil
}

// Open decrypts an envelope using the server's static ECDH private key.
func Open(env *Envelope, priv *ecdh.PrivateKey) ([]byte, error) {
	if env == nil || priv == nil {
		return nil, ErrInvalidEnvelope
	}
	ephPub, err := ecdh.P256().NewPublicKey(env.EphPub[:])
	if err != nil {
		return nil, fmt.Errorf("%w: invalid ephemeral public key", ErrInvalidEnvelope)
	}
	shared, err := priv.ECDH(ephPub)
	if err != nil {
		return nil, fmt.Errorf("%w: ecdh failed", ErrInvalidEnvelope)
	}
	key, err := deriveSessionKey(shared, env.Salt[:], env.Header)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, env.Nonce[:], env.Ciphertext, env.Header)
	if err != nil {
		return nil, fmt.Errorf("%w: aead open failed", ErrInvalidEnvelope)
	}
	if len(plain) != int(env.PlainLen) {
		return nil, fmt.Errorf("%w: plaintext length mismatch", ErrInvalidEnvelope)
	}
	return plain, nil
}

// Seal encrypts plaintext with a caller-supplied ephemeral key and server
// public key. Deterministic when rng supplies salt/nonce (used by vectors).
func Seal(ephPriv *ecdh.PrivateKey, serverPub *ecdh.PublicKey, keyID string, salt, nonce []byte, plaintext []byte, rng io.Reader) ([]byte, error) {
	if ephPriv == nil || serverPub == nil {
		return nil, ErrInvalidEnvelope
	}
	if len(keyID) == 0 || len(keyID) > KeyIDMaxLen {
		return nil, fmt.Errorf("%w: invalid key id", ErrInvalidEnvelope)
	}
	if len(salt) != SaltLen || len(nonce) != GCMNonceLen {
		return nil, fmt.Errorf("%w: invalid salt/nonce length", ErrInvalidEnvelope)
	}
	if len(plaintext) > MaxFramePlainBytes {
		return nil, fmt.Errorf("%w: plaintext too large", ErrInvalidEnvelope)
	}
	ephPubRaw := ephPriv.PublicKey().Bytes()
	if len(ephPubRaw) != EphPubLen {
		return nil, fmt.Errorf("%w: unexpected ephemeral public key size", ErrInvalidEnvelope)
	}
	shared, err := ephPriv.ECDH(serverPub)
	if err != nil {
		return nil, err
	}
	header := make([]byte, 0, 3+len(keyID)+SaltLen+EphPubLen+GCMNonceLen+4)
	header = append(header, OuterMagic, SuiteECDP256, byte(len(keyID)))
	header = append(header, keyID...)
	header = append(header, salt...)
	header = append(header, ephPubRaw...)
	header = append(header, nonce...)
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(plaintext)))
	header = append(header, lenBuf[:]...)
	key, err := deriveSessionKey(shared, salt, header)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ciphertext := gcm.Seal(nil, nonce, plaintext, header)
	out := make([]byte, 0, len(header)+len(ciphertext))
	out = append(out, header...)
	out = append(out, ciphertext...)
	return out, nil
}

// SealRandom seals with a fresh ephemeral key, random salt/nonce.
func SealRandom(keyID string, serverPubRaw, plaintext []byte, rng io.Reader) ([]byte, error) {
	if rng == nil {
		rng = rand.Reader
	}
	pub, err := ecdh.P256().NewPublicKey(serverPubRaw)
	if err != nil {
		return nil, fmt.Errorf("invalid server public key: %w", err)
	}
	ephPriv, err := ecdh.P256().GenerateKey(rng)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, SaltLen)
	nonce := make([]byte, GCMNonceLen)
	if _, err := io.ReadFull(rng, salt); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(rng, nonce); err != nil {
		return nil, err
	}
	return Seal(ephPriv, pub, keyID, salt, nonce, plaintext, rng)
}

// EncodePublicKeyB64 encodes an uncompressed P-256 point using unpadded
// base64url (the encoding embedded in AGENTCFG).
func EncodePublicKeyB64(raw []byte) string {
	return base64.RawURLEncoding.EncodeToString(raw)
}

// Inner frame message types.
const (
	MsgTypeEvents   byte = 1
	MsgTypeArtifact byte = 2
)

type InnerFrame struct {
	Version   byte
	PayloadID string // 32 lowercase hex
	PayloadRaw [PayloadIDSize]byte
	Session   [8]byte
	Seq       uint64
	MsgType   byte
	Flags     byte
	Body      []byte
}

const hexDigits = "0123456789abcdef"

func ValidPayloadID(id string) bool {
	if len(id) != 32 {
		return false
	}
	allZero := true
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
		if c != '0' {
			allZero = false
		}
	}
	return !allZero
}

func EncodeInnerFrame(f *InnerFrame) ([]byte, error) {
	if f == nil {
		return nil, ErrInvalidFrame
	}
	if !ValidPayloadID(f.PayloadID) {
		return nil, fmt.Errorf("%w: invalid payload id", ErrInvalidFrame)
	}
	if f.Seq == 0 {
		return nil, fmt.Errorf("%w: seq must be > 0", ErrInvalidFrame)
	}
	if f.MsgType != MsgTypeEvents && f.MsgType != MsgTypeArtifact {
		return nil, fmt.Errorf("%w: unsupported msg type %d", ErrInvalidFrame, f.MsgType)
	}
	if len(f.Body) > MaxFramePlainBytes-InnerHeaderLen {
		return nil, fmt.Errorf("%w: body too large", ErrInvalidFrame)
	}
	pid, err := hex.DecodeString(f.PayloadID)
	if err != nil || len(pid) != PayloadIDSize {
		return nil, fmt.Errorf("%w: invalid payload id", ErrInvalidFrame)
	}
	out := make([]byte, 0, InnerHeaderLen+len(f.Body))
	out = append(out, InnerVersion)
	out = append(out, pid...)
	out = append(out, f.Session[:]...)
	var u64 [8]byte
	binary.BigEndian.PutUint64(u64[:], f.Seq)
	out = append(out, u64[:]...)
	out = append(out, f.MsgType, f.Flags)
	var u32 [4]byte
	binary.BigEndian.PutUint32(u32[:], uint32(len(f.Body)))
	out = append(out, u32[:]...)
	out = append(out, f.Body...)
	return out, nil
}

func ParseInnerFrame(plain []byte) (*InnerFrame, error) {
	if len(plain) < InnerHeaderLen {
		return nil, fmt.Errorf("%w: too short", ErrInvalidFrame)
	}
	f := &InnerFrame{Version: plain[0]}
	if f.Version != InnerVersion {
		return nil, fmt.Errorf("%w: unsupported inner version %d", ErrInvalidFrame, f.Version)
	}
	off := 1
	copy(f.PayloadRaw[:], plain[off:off+PayloadIDSize])
	off += PayloadIDSize
	pid := make([]byte, PayloadIDSize*2)
	for i, b := range f.PayloadRaw {
		pid[i*2] = hexDigits[b>>4]
		pid[i*2+1] = hexDigits[b&0x0f]
	}
	f.PayloadID = string(pid)
	if !ValidPayloadID(f.PayloadID) {
		return nil, fmt.Errorf("%w: invalid payload id", ErrInvalidFrame)
	}
	copy(f.Session[:], plain[off:off+8])
	off += 8
	f.Seq = binary.BigEndian.Uint64(plain[off : off+8])
	off += 8
	if f.Seq == 0 {
		return nil, fmt.Errorf("%w: seq must be > 0", ErrInvalidFrame)
	}
	f.MsgType = plain[off]
	off++
	f.Flags = plain[off]
	off++
	bodyLen := binary.BigEndian.Uint32(plain[off : off+4])
	off += 4
	if f.MsgType != MsgTypeEvents && f.MsgType != MsgTypeArtifact {
		return nil, fmt.Errorf("%w: unsupported msg type %d", ErrInvalidFrame, f.MsgType)
	}
	if uint64(off)+uint64(bodyLen) != uint64(len(plain)) {
		return nil, fmt.Errorf("%w: body length mismatch", ErrInvalidFrame)
	}
	f.Body = plain[off:]
	return f, nil
}

// ArtifactBody is the binary TLV payload of MsgTypeArtifact frames.
type ArtifactBody struct {
	Category string
	Name     string
	Data     []byte
}

func EncodeArtifactBody(category, name string, data []byte) ([]byte, error) {
	if len(category) == 0 || len(category) > 65535 || len(name) == 0 || len(name) > 65535 {
		return nil, fmt.Errorf("invalid artifact category/name length")
	}
	out := make([]byte, 0, 2+len(category)+2+len(name)+len(data))
	out = append(out, byte(len(category)>>8), byte(len(category)))
	out = append(out, category...)
	out = append(out, byte(len(name)>>8), byte(len(name)))
	out = append(out, name...)
	out = append(out, data...)
	return out, nil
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
