package build

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"fishtool/internal/payload/model"
)

// TestCppClientSharedVectorConformance compiles the real Windows client
// crypto/TLV/runtime headers into a small harness and checks both shared
// vector files entry-by-entry: envelope ECDH+HKDF+AES-GCM, all three transport
// codecs, the exact AGCF ConfigBlock bytes/CRC, TLV Program decode and the
// complete ConditionNode truth table.
func TestCppClientSharedVectorConformance(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("C++ vector harness requires Windows CNG (BCrypt)")
	}
	comp := NewCompiler()
	compilerPath, err := comp.resolve(model.ArchX64)
	if err != nil {
		t.Skipf("MinGW x64 unavailable: %v", err)
	}
	tmp := t.TempDir()
	entries, err := fs.ReadDir(assetsFS, "assets")
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		data, rerr := assetsFS.ReadFile("assets/" + ent.Name())
		if rerr != nil {
			t.Fatal(rerr)
		}
		if werr := os.WriteFile(filepath.Join(tmp, ent.Name()), data, 0o644); werr != nil {
			t.Fatal(werr)
		}
	}
	harnessSrc, err := os.ReadFile(filepath.Join("testdata", "vector_harness.cpp"))
	if err != nil {
		t.Fatalf("read harness source: %v", err)
	}
	harnessPath := filepath.Join(tmp, "vector_harness.cpp")
	if err := os.WriteFile(harnessPath, harnessSrc, 0o644); err != nil {
		t.Fatal(err)
	}
	exePath := filepath.Join(tmp, "vector_harness.exe")
	args := []string{
		harnessPath, "-o", exePath, "-I", tmp,
		"-std=c++17", "-static", "-O2", "-s",
		"-lws2_32", "-liphlpapi", "-lgdiplus", "-lbcrypt", "-lole32", "-lwinhttp",
		"-lshell32", "-ladvapi32", "-luser32", "-lgdi32",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	buildOut, err := exec.CommandContext(ctx, compilerPath, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("compile C++ vector harness: %v\n%s", err, buildOut)
	}
	vectorsPath, err := filepath.Abs(filepath.Join("..", "proto", "testdata", "vectors_v4.json"))
	if err != nil {
		t.Fatal(err)
	}
	programPath, err := filepath.Abs(filepath.Join("..", "proto", "testdata", "program_vectors_v4.json"))
	if err != nil {
		t.Fatal(err)
	}
	runCtx, runCancel := context.WithTimeout(context.Background(), time.Minute)
	defer runCancel()
	out, err := exec.CommandContext(runCtx, exePath, vectorsPath, programPath).CombinedOutput()
	if err != nil {
		t.Fatalf("run C++ vector harness: %v\n%s", err, out)
	}
	text := strings.TrimSpace(string(out))
	if !strings.Contains(text, "CPP_VECTOR_CONFORMANCE_OK") ||
		!strings.Contains(text, "envelopes=2") ||
		!strings.Contains(text, "codecs=3") ||
		!strings.Contains(text, "conditions=27") {
		t.Fatalf("unexpected C++ vector harness output: %q", text)
	}
	t.Logf("C++ client shared vectors: %s", text)
}
