package build

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"

	"phishguard/internal/payload/model"
)

const RuntimeVersion = "agent-runtime-v1.0"

const (
	ConfigMagic      = "AGCF"
	ConfigVersion    = uint16(1)
	ConfigHeaderLen  = 16     // magic(4) + version(2) + flags(2) + length(4) + crc32(4)
	ConfigMaxPayload = 262144 // 256 KiB payload ceiling per config block contract
	ConfigCapacity   = ConfigHeaderLen + ConfigMaxPayload
)

type EndpointConfig struct {
	Host         string `json:"host"`
	Port         int    `json:"port"`
	KeyID        string `json:"key_id"`
	ServerPubB64 string `json:"server_pub_b64"`
}

type TransportConfig struct {
	Method    string               `json:"method"`
	Path      string               `json:"path"`
	Headers   map[string]string    `json:"headers,omitempty"`
	UserAgent string               `json:"user_agent,omitempty"`
	Codec     string               `json:"codec"`
	Response  model.ResponsePolicy `json:"response"`
}

// ConfigPayload is the plaintext carried inside the AGCF PE resource. Behavior
// logic lives entirely in the compiled C++ source, so only endpoint, transport
// and identity metadata are injected.
type ConfigPayload struct {
	PayloadID   string          `json:"payload_id"`
	TargetLabel string          `json:"target_label"`
	ExpiresAt   int64           `json:"expires_at,omitempty"`
	Endpoint    EndpointConfig  `json:"endpoint"`
	Transport   TransportConfig `json:"transport"`
}

// EncodeConfigBlock renders the AGCF resource bytes: 16-byte header + deterministic TLV payload.
func EncodeConfigBlock(payload ConfigPayload) ([]byte, error) {
	body, err := EncodeConfigTLV(payload)
	if err != nil {
		return nil, err
	}
	if len(body) > ConfigMaxPayload {
		return nil, fmt.Errorf("config payload exceeds %d-byte capacity (%d)", ConfigMaxPayload, len(body))
	}
	out := make([]byte, ConfigHeaderLen+len(body))
	copy(out[0:4], ConfigMagic)
	binary.BigEndian.PutUint16(out[4:6], ConfigVersion)
	binary.BigEndian.PutUint16(out[6:8], 0)
	binary.BigEndian.PutUint32(out[8:12], uint32(len(body)))
	binary.BigEndian.PutUint32(out[12:16], crc32.ChecksumIEEE(body))
	copy(out[ConfigHeaderLen:], body)
	return out, nil
}

// DecodeConfigBlock parses and validates an AGCF resource block.
func DecodeConfigBlock(data []byte) (ConfigPayload, error) {
	var payload ConfigPayload
	if len(data) < ConfigHeaderLen {
		return payload, fmt.Errorf("config block too short")
	}
	if string(data[0:4]) != ConfigMagic {
		return payload, fmt.Errorf("config block bad magic")
	}
	if v := binary.BigEndian.Uint16(data[4:6]); v != ConfigVersion {
		return payload, fmt.Errorf("unsupported config block version %d", v)
	}
	length := binary.BigEndian.Uint32(data[8:12])
	wantCRC := binary.BigEndian.Uint32(data[12:16])
	if int(length) > ConfigMaxPayload {
		return payload, fmt.Errorf("config block length %d exceeds %d-byte capacity", length, ConfigMaxPayload)
	}
	if int(length) > len(data)-ConfigHeaderLen {
		return payload, fmt.Errorf("config block length %d exceeds resource size", length)
	}
	body := data[ConfigHeaderLen : ConfigHeaderLen+int(length)]
	if crc32.ChecksumIEEE(body) != wantCRC {
		return payload, fmt.Errorf("config block crc mismatch")
	}
	payload, err := DecodeConfigTLV(body)
	if err != nil {
		return ConfigPayload{}, fmt.Errorf("decode config payload: %w", err)
	}
	return payload, nil
}
