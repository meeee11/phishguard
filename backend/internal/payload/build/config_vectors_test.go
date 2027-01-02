package build

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"hash/crc32"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"phishguard/internal/payload/model"
)

type configVectors struct {
	Version    int           `json:"version"`
	Payload    ConfigPayload `json:"payload"`
	BlockHex   string        `json:"config_block_hex"`
	PayloadHex string        `json:"payload_tlv_hex"`
	PayloadLen int           `json:"payload_len"`
	CRC32      uint32        `json:"crc32_ieee"`
}

func vectorConfigPayload() ConfigPayload {
	pub := make([]byte, 65)
	pub[0] = 0x04
	for i := 1; i < len(pub); i++ {
		pub[i] = byte(i)
	}
	return ConfigPayload{
		PayloadID:   "0123456789abcdef0123456789abcdef",
		TargetLabel: "victim@example.test",
		ExpiresAt:   1893456000000,
		Endpoint: EndpointConfig{
			Host: "c2.example.test", Port: 443, KeyID: "0123456789abcdef0123456789abcdef",
			ServerPubB64: base64.RawURLEncoding.EncodeToString(pub),
		},
		Transport: TransportConfig{
			Method: "POST", Path: "/api/v1/telemetry", Codec: "json_b64",
			UserAgent: "PHISHGUARD-Runtime/1.0",
			Headers:   map[string]string{"X-Trace": "abc", "Accept": "application/json"},
			Response:  model.ResponsePolicy{MaxRetries: 3, BaseBackoffMs: 1000, MaxBackoffMs: 30000, Jitter: true},
		},
	}
}

func TestConfigVectors(t *testing.T) {
	if ConfigMaxPayload != 262144 {
		t.Fatalf("ConfigMaxPayload = %d, want 262144", ConfigMaxPayload)
	}
	payload := vectorConfigPayload()
	block, err := EncodeConfigBlock(payload)
	if err != nil {
		t.Fatal(err)
	}
	body, err := EncodeConfigTLV(payload)
	if err != nil {
		t.Fatal(err)
	}
	vf := configVectors{
		Version: 1, Payload: payload,
		BlockHex: hex.EncodeToString(block), PayloadHex: hex.EncodeToString(body),
		PayloadLen: len(body), CRC32: crc32.ChecksumIEEE(body),
	}
	path := filepath.Join("..", "proto", "testdata", "config_vectors_v1.json")
	if os.Getenv("UPDATE_VECTORS") == "1" {
		raw, merr := json.MarshalIndent(vf, "", "  ")
		if merr != nil {
			t.Fatal(merr)
		}
		if werr := os.WriteFile(path, append(raw, '\n'), 0o644); werr != nil {
			t.Fatal(werr)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	var disk configVectors
	if err := json.Unmarshal(raw, &disk); err != nil {
		t.Fatal(err)
	}
	if disk.Version != 1 || disk.BlockHex == "" {
		t.Fatalf("unexpected config vector file")
	}
	diskBlock, err := hex.DecodeString(disk.BlockHex)
	if err != nil {
		t.Fatal(err)
	}
	if string(diskBlock) != string(block) {
		t.Fatal("config block encoding drifted from vectors")
	}
	if len(diskBlock) < ConfigHeaderLen {
		t.Fatal("short block")
	}
	if got := crc32.ChecksumIEEE(diskBlock[ConfigHeaderLen:]); got != disk.CRC32 {
		t.Fatalf("crc vector mismatch: %d != %d", got, disk.CRC32)
	}
	decoded, err := DecodeConfigBlock(diskBlock)
	if err != nil {
		t.Fatalf("decode vector block: %v", err)
	}
	if !reflect.DeepEqual(decoded, payload) {
		t.Fatalf("decoded payload mismatch:\n got=%+v\nwant=%+v", decoded, payload)
	}
	if decoded.TargetLabel != payload.TargetLabel {
		t.Fatal("target label mismatch")
	}
}

func TestConfigTLVRejectsUnsupportedCodec(t *testing.T) {
	payload := vectorConfigPayload()
	payload.Transport.Codec = "bogus"
	if _, err := EncodeConfigBlock(payload); err == nil {
		t.Fatal("unsupported codec should be rejected")
	}
}
