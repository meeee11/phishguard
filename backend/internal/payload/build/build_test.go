package build

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"fishtool/internal/payload/model"
	"fishtool/internal/peutil"
)

func dummyServerPub() string {
	return base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("k", 65)))
}

func TestConfigBlockRoundTripAndTamper(t *testing.T) {
	prog, err := CompileProgram(model.NewCatalog(), model.BehaviorProfile{
		SchemaVersion: 4,
		Modules: []model.ModuleInstance{
			{ID: "id", Type: "system.identity", Fields: []string{"hostname", "machine_id"}},
		},
		Actions: []model.ActionStep{
			{Type: "collect", Params: json.RawMessage(`{"instances":["id"]}`)},
			{Type: "send", Params: json.RawMessage(`{"what":"events"}`)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	payload := ConfigPayload{
		PayloadID: "0123456789abcdef0123456789abcdef", TargetLabel: "t@example.test",
		Endpoint:  EndpointConfig{Host: "127.0.0.1", Port: 443, KeyID: "key", ServerPubB64: dummyServerPub()},
		Transport: TransportConfig{Method: "POST", Path: "/x", Codec: "raw"},
		Program:   prog,
	}
	block, err := EncodeConfigBlock(payload)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeConfigBlock(block)
	if err != nil {
		t.Fatal(err)
	}
	if got.PayloadID != payload.PayloadID || got.Transport.Codec != "raw" || len(got.Program.Modules) != 1 {
		t.Fatalf("roundtrip mismatch: %+v", got)
	}
	bad := append([]byte(nil), block...)
	bad[len(bad)-1] ^= 1
	if _, err := DecodeConfigBlock(bad); err == nil {
		t.Fatal("tampered config block should fail CRC")
	}
	// Deterministic encoding across calls.
	block2, _ := EncodeConfigBlock(payload)
	if string(block) != string(block2) {
		t.Fatal("config block encoding is not deterministic")
	}
}

func TestGenericRuntimeCompilesAndInjectsAGCF(t *testing.T) {
	comp := NewCompiler()
	if _, err := comp.resolve(model.ArchX64); err != nil {
		t.Skipf("MinGW x64 unavailable: %v", err)
	}
	exe, err := comp.Compile(context.Background(), model.ArchX64, genericAgentSource)
	if err != nil {
		t.Fatalf("compile generic runtime: %v", err)
	}
	placeholder := make([]byte, ConfigCapacity)
	copy(placeholder, []byte("AGCF"))
	placeholder[4] = 0
	placeholder[5] = 4
	exe, err = peutil.AddRCDATAResource(exe, "AGENTCFG", placeholder)
	if err != nil {
		t.Fatalf("add AGCF resource: %v", err)
	}
	off, size, ok := peutil.FindResourceData(exe, "AGENTCFG")
	if !ok || size != ConfigCapacity || off <= 0 {
		t.Fatalf("AGENTCFG resource not found or wrong size: ok=%v size=%d off=%d", ok, size, off)
	}
	block, err := EncodeConfigBlock(ConfigPayload{
		PayloadID: "0123456789abcdef0123456789abcdef", TargetLabel: "t",
		Endpoint:  EndpointConfig{Host: "127.0.0.1", Port: 8443, KeyID: "k", ServerPubB64: dummyServerPub()},
		Transport: TransportConfig{Method: "POST", Path: "/p", Codec: "json_b64"},
		Program:   Program{Version: ProgramVersion},
	})
	if err != nil {
		t.Fatal(err)
	}
	padded := make([]byte, ConfigCapacity)
	copy(padded, block)
	patched, err := peutil.PatchRCDATAResource(exe, "AGENTCFG", padded)
	if err != nil {
		t.Fatalf("patch AGCF: %v", err)
	}
	off2, size2, ok := peutil.FindResourceData(patched, "AGENTCFG")
	if !ok || size2 != ConfigCapacity {
		t.Fatalf("patched resource lost: %v %d", ok, size2)
	}
	readBack, err := DecodeConfigBlock(patched[off2 : off2+size2])
	if err != nil || readBack.Transport.Codec != "json_b64" {
		t.Fatalf("patched block decode: %v %+v", err, readBack)
	}
}
