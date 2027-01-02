package build

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phishguard/internal/payload/model"
)

func TestArchX86RuntimeCompilesWithStdcallCallback(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping x86 C++ compile regression test in -short mode")
	}
	hdr, err := assetsFS.ReadFile("assets/agent_runtime.h")
	if err != nil {
		t.Fatalf("read embedded agent_runtime.h: %v", err)
	}
	if strings.Contains(string(hdr), "(ENUMRESLANGPROCW)") {
		t.Fatal("agent_runtime.h must not C-cast a lambda to ENUMRESLANGPROCW (breaks x86 __stdcall CALLBACK)")
	}

	c := NewCompiler()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	tc := c.CheckToolchain()
	if st := tc[string(model.ArchX86)]; st.OK {
		bin, err := c.CompileWorkspace(ctx, model.ArchX86, model.DefaultCustomSource, nil, nil, nil)
		if err != nil {
			t.Fatalf("ArchX86 Compile failed: %v", err)
		}
		if len(bin) < 1024 || bin[0] != 'M' || bin[1] != 'Z' {
			t.Fatalf("ArchX86 Compile produced invalid PE binary (len=%d)", len(bin))
		}
		return
	}

	// Fallback when only x86_64-w64-mingw32-g++ is installed: compile the full
	// embedded runtime + DefaultCustomSource with -m32 -fsyntax-only to enforce
	// strict 32-bit x86 __stdcall / CALLBACK type checking.
	st64 := tc[string(model.ArchX64)]
	if !st64.OK {
		t.Skipf("no MinGW-w64 compiler available (x64=%s)", st64.Error)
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
		if werr := os.WriteFile(filepath.Join(tmp, ent.Name()), data, 0o600); werr != nil {
			t.Fatal(werr)
		}
	}
	mainPath := filepath.Join(tmp, "main.cpp")
	src := "#include \"agent_runtime.h\"\n" + model.DefaultCustomSource
	if err := os.WriteFile(mainPath, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, st64.Compiler, "-m32", "-std=c++17", "-fsyntax-only", "-I"+tmp, mainPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("x86 (-m32) syntax compile of agent_runtime.h failed: %v\n%s", err, string(out))
	}
}
