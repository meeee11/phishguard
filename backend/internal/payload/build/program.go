package build

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"

	"fishtool/internal/payload/model"
)

const RuntimeVersion = "agent-runtime-v4.0"

const (
	ConfigMagic      = "AGCF"
	ConfigVersion    = uint16(4)
	ConfigHeaderLen  = 16     // magic(4) + version(2) + flags(2) + length(4) + crc32(4)
	ConfigMaxPayload = 262144 // 256 KiB payload ceiling per v4 contract
	ConfigCapacity   = ConfigHeaderLen + ConfigMaxPayload
	ProgramVersion   = 1
)

// Program is the deterministic structured intermediate representation of a
// BehaviorProfile. The runtime interprets it directly; no per-profile C++
// code generation happens.
type Program struct {
	Version       int                  `json:"version"`
	ClientVersion string               `json:"client_version"`
	Modules       []ProgramModule      `json:"modules"`
	Actions       []ProgramAction      `json:"actions"`
	Runtime       model.RuntimeOptions `json:"runtime,omitempty"`
	SourceMode    string               `json:"source_mode,omitempty"`
}

type ProgramModule struct {
	ID     string          `json:"id"`
	Type   string          `json:"type"`
	Fields []string        `json:"fields"`
	Params json.RawMessage `json:"params,omitempty"`
}

type ProgramAction struct {
	Type    string               `json:"type"`
	Params  json.RawMessage      `json:"params,omitempty"`
	When    *model.ConditionNode `json:"when,omitempty"`
	OnError string               `json:"on_error,omitempty"`
}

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

// ConfigPayload is the plaintext carried inside the AGCF PE resource.
type ConfigPayload struct {
	PayloadID   string          `json:"payload_id"`
	TargetLabel string          `json:"target_label"`
	ExpiresAt   int64           `json:"expires_at,omitempty"`
	Endpoint    EndpointConfig  `json:"endpoint"`
	Transport   TransportConfig `json:"transport"`
	Program     Program         `json:"program"`
}

// CompileProgram validates and lowers a BehaviorProfile into a Program IR.
func CompileProgram(c *model.Catalog, behavior model.BehaviorProfile) (Program, error) {
	if c == nil {
		c = model.NewCatalog()
	}
	if err := model.ValidateBehaviorProfile(c, &behavior); err != nil {
		return Program{}, err
	}
	mode := behavior.SourceMode
	if mode == "" {
		mode = "declarative"
	}
	prog := Program{
		Version:       ProgramVersion,
		ClientVersion: RuntimeVersion,
		Runtime:       behavior.Runtime,
		SourceMode:    mode,
	}
	if mode == "custom" {
		return prog, nil
	}
	for _, mi := range behavior.Modules {
		fields, err := c.ResolveFields(mi)
		if err != nil {
			return Program{}, fmt.Errorf("module %s: %w", mi.ID, err)
		}
		keys := make([]string, 0, len(fields))
		for _, f := range fields {
			keys = append(keys, f.Key)
		}
		params, err := canonicalRaw(mi.Params)
		if err != nil {
			return Program{}, fmt.Errorf("module %s params: %w", mi.ID, err)
		}
		prog.Modules = append(prog.Modules, ProgramModule{ID: mi.ID, Type: mi.Type, Fields: keys, Params: params})
	}
	for _, act := range behavior.Actions {
		params, err := canonicalRaw(act.Params)
		if err != nil {
			return Program{}, fmt.Errorf("action %s params: %w", act.Type, err)
		}
		onError := act.OnError
		if onError == "" {
			onError = "abort"
		}
		prog.Actions = append(prog.Actions, ProgramAction{Type: act.Type, Params: params, When: act.When, OnError: onError})
	}
	return prog, nil
}

func canonicalRaw(raw json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return json.RawMessage(`{}`), nil
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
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
