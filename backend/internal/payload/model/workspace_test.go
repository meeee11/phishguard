package model

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestWorkspacePathValidation(t *testing.T) {
	valid := []string{
		"include/common/util.h",
		"src/helper.cpp",
		"resources/decoy.pdf",
		"libs/libfoo.a",
		"assets/v1.0/data.json",
	}
	for _, p := range valid {
		if err := ValidateWorkspacePath(p); err != nil {
			t.Errorf("expected valid path %q, got %v", p, err)
		}
	}
	invalid := []string{
		"", "/abs.h", "a//b.h", "../a.h", "./a.h", "a/../b.h", "a/./b.h",
		`a\b.h`, "C:/evil.h", "a/b.txt:stream", "trailing./a.h", "dotend./a.h",
		"trail.h.", "trail.h ", " lead.h", "CON", "nul.txt", "COM1.h", "lpt3",
		"agent.cpp", "sub/Agent.exe", "agent_runtime.h", "sub/agent_runtime.h",
		"agent_workspace.h", "rsrc_stub.s", ".pgbuild/out.o", "quote\"x.h",
		"star*.h", "pipe|x.h", "a/b/c/d/e/f/g/h/i.h", "a\nb.h",
	}
	for _, p := range invalid {
		if err := ValidateWorkspacePath(p); err == nil {
			t.Errorf("expected invalid path %q to fail validation", p)
		}
	}
}

func TestWorkspaceFilesValidationAndRoles(t *testing.T) {
	files := []WorkspaceFile{
		{Path: `include\sub\a.h`, Content: "#pragma once\n"},
		{Path: "src/b.cpp", Content: "int f() { return 1; }\n"},
		{Path: "resources/decoy.pdf", ContentBase64: base64.StdEncoding.EncodeToString([]byte{0x25, 0, 0xff, 0x50})},
		{Path: "libs/x.a", Content: "!<arch>\n"},
		{Path: "rc/icon.rc", Content: "1 RCDATA \"x\"\n"},
	}
	norm := NormalizeWorkspaceFiles(files)
	if err := ValidateWorkspaceFiles(norm); err != nil {
		t.Fatalf("valid workspace rejected: %v", err)
	}
	roles := map[string]string{}
	for _, f := range norm {
		roles[f.Path] = WorkspaceFileRole(f.Path)
	}
	if roles["include/sub/a.h"] != "header" || roles["src/b.cpp"] != "source" ||
		roles["resources/decoy.pdf"] != "resource" || roles["libs/x.a"] != "archive" || roles["rc/icon.rc"] != "rc" {
		t.Fatalf("unexpected roles: %v", roles)
	}

	badCases := []struct {
		name  string
		files []WorkspaceFile
	}{
		{"case-insensitive duplicate", []WorkspaceFile{{Path: "A.h", Content: "1"}, {Path: "a.h", Content: "2"}}},
		{"file directory prefix conflict", []WorkspaceFile{{Path: "inc", Content: "1"}, {Path: "inc/a.h", Content: "2"}}},
		{"parent after child conflict", []WorkspaceFile{{Path: "inc/a.h", Content: "2"}, {Path: "inc", Content: "1"}}},
		{"both content forms", []WorkspaceFile{{Path: "a.bin", Content: "x", ContentBase64: "eA=="}}},
		{"bad base64", []WorkspaceFile{{Path: "a.bin", ContentBase64: "!!not-base64!!"}}},
		{"nul in text content", []WorkspaceFile{{Path: "a.h", Content: "int x;\x00"}}},
	}
	for _, tc := range badCases {
		if err := ValidateWorkspaceFiles(tc.files); err == nil {
			t.Errorf("case %s: expected error", tc.name)
		}
	}

	tooMany := make([]WorkspaceFile, MaxWorkspaceFiles+1)
	for i := range tooMany {
		tooMany[i] = WorkspaceFile{Path: "dir/file_" + string(rune('a'+i/10)) + string(rune('a'+i%10)) + ".h", Content: ""}
	}
	if err := ValidateWorkspaceFiles(tooMany); err == nil {
		t.Fatal("expected too many files error")
	}
}

func TestCompileOptionsValidationAndNormalization(t *testing.T) {
	bp := BehaviorProfile{
		SchemaVersion: 4,
		CustomSource:  "int main() { return 0; }",
		Compile:       &CompileOptions{Std: "c++20", Defines: []string{"FOO=1"}, IncludeDirs: []string{"include/", `inc\sub\`}, FlagsPreset: []string{"fno-rtti", "fno-rtti"}},
		Files: []WorkspaceFile{
			{Path: "include/a.h", Content: "#pragma once"},
			{Path: `inc\sub\b.h`, Content: "#pragma once"},
			{Path: "resources/a.pdf", ContentBase64: base64.StdEncoding.EncodeToString([]byte("pdf"))},
		},
	}
	NormalizeBehaviorProfile(&bp)
	if err := ValidateBehaviorProfile(&bp); err != nil {
		t.Fatalf("valid behavior with workspace rejected: %v", err)
	}
	if bp.Compile.Std != "c++20" || bp.Compile.Optimization != "O2" || bp.Compile.Subsystem != "windows" {
		t.Fatalf("compile defaults not filled: %+v", bp.Compile)
	}
	if len(bp.Compile.FlagsPreset) != 1 || bp.Files[2].Path != "resources/a.pdf" {
		t.Fatalf("normalization mismatch: %+v", bp)
	}
	if err := ValidateAgainstSchema(KindBehavior, mustJSON(t, bp)); err != nil {
		t.Fatalf("schema rejected valid behavior with workspace: %v", err)
	}

	emptyCompile := BehaviorProfile{SchemaVersion: 4, CustomSource: "int main(){return 0;}", Compile: &CompileOptions{}}
	NormalizeBehaviorProfile(&emptyCompile)
	if emptyCompile.Compile != nil {
		t.Fatal("empty compile options should normalize to nil")
	}

	badCompile := []*CompileOptions{
		{Std: "c++98"},
		{Optimization: "O9"},
		{Subsystem: "posix"},
		{Defines: []string{"FOO=1 -fplugin=/tmp/x.so"}},
		{Defines: []string{"-specs=/tmp/x"}},
		{Defines: []string{"FOO=1", "FOO=2"}},
		{Libraries: []string{"-lcrypt32"}},
		{Libraries: []string{"foo; rm -rf /"}},
		{IncludeDirs: []string{"../outside"}},
		{IncludeDirs: []string{"/etc"}},
		{IncludeDirs: []string{"resources"}},
		{IncludeDirs: []string{"include/a.h"}}, // points to a file in Files
		{FlagsPreset: []string{"-fplugin=/tmp/x.so"}},
		{FlagsPreset: []string{"custom-command"}},
	}
	for i, co := range badCompile {
		b := BehaviorProfile{
			SchemaVersion: 4, CustomSource: "int main(){return 0;}",
			Compile: co, Files: []WorkspaceFile{{Path: "include/a.h", Content: "#pragma once"}},
		}
		if err := ValidateBehaviorProfile(&b); err == nil {
			t.Errorf("bad compile option #%d (%+v) accepted", i, co)
		}
	}

	badFileConfigs := []BehaviorProfile{
		{SchemaVersion: 4, CustomSource: "int main(){return 0;}", Files: []WorkspaceFile{{Path: "../escape.h", Content: "x"}}},
		{SchemaVersion: 4, CustomSource: "int main(){return 0;}", Files: []WorkspaceFile{{Path: "agent_runtime.h", Content: "x"}}},
	}
	for i, b := range badFileConfigs {
		if err := ValidateBehaviorProfile(&b); err == nil {
			t.Errorf("bad file config #%d accepted", i)
		}
	}
}

func TestWorkspaceGeneratedHeaderNameReserved(t *testing.T) {
	for _, n := range []string{"agent_workspace.h", "AGENT_WORKSPACE.H", " Agent_Workspace.H "} {
		if err := ValidateCustomHeaderName(n); err == nil {
			t.Fatalf("expected custom header name %q to be rejected as reserved", n)
		}
	}
}

func TestWorkspaceDigestsAndAuditSnapshots(t *testing.T) {
	f1 := []WorkspaceFile{
		{Path: "include/a.h", Content: "header-v1"},
		{Path: "resources/decoy.pdf", Content: "pdf-v1"},
	}
	f2 := []WorkspaceFile{
		{Path: "resources/decoy.pdf", Content: "pdf-v2"},
		{Path: "include/a.h", Content: "header-v1"},
	}
	if WorkspaceBuildInputDigest(f1) != WorkspaceBuildInputDigest(f2) {
		t.Fatal("build input digest must be independent of order and ignore resources/ bytes")
	}
	if WorkspaceResourceDigest(f1) == WorkspaceResourceDigest(f2) {
		t.Fatal("resource digest must change when resources/ content changes")
	}

	b := BehaviorProfile{SchemaVersion: 4, CustomSource: "int main(){return 0;}", Files: f1}
	snap := BehaviorSnapshotForAudit(b)
	var m map[string]any
	if err := json.Unmarshal(snap, &m); err != nil {
		t.Fatal(err)
	}
	arr, ok := m["files"].([]any)
	if !ok || len(arr) != 2 {
		t.Fatalf("audit snapshot missing file summaries: %s", snap)
	}
	for _, item := range arr {
		obj := item.(map[string]any)
		if _, has := obj["content"]; has {
			t.Fatalf("audit snapshot leaked content: %v", obj)
		}
		if _, has := obj["content_base64"]; has {
			t.Fatalf("audit snapshot leaked content_base64: %v", obj)
		}
		if obj["sha256"] == nil || obj["size"] == nil {
			t.Fatalf("summary missing size/sha256: %v", obj)
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
