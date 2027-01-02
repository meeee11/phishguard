package build

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"phishguard/internal/payload/model"
	"phishguard/internal/peutil"
)

func TestAgentPdfBuiltinHeaderExtractAndOpenPaths(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("agent_pdf.h runtime test requires Windows")
	}
	if testing.Short() {
		t.Skip("skipping C++ compile + execution in -short mode")
	}
	comp := NewCompiler()
	if _, err := comp.resolve(model.ArchX64); err != nil {
		t.Skipf("MinGW x64 unavailable: %v", err)
	}

	pdfBytes := []byte{0x25, 0x50, 0x44, 0x46, 0x00, 0xff}
	// Only reference agent_pdf.h; it is staged automatically from builtin assets.
	files := []model.WorkspaceFile{
		{Path: "resources/sample.pdf", ContentBase64: base64.StdEncoding.EncodeToString(pdfBytes)},
	}
	source := `#include "agent_pdf.h"
#include <cstdio>
int main() {
    agentpdf::PdfOpenResult r1 = agentpdf::open_workspace("resources/sample.pdf", false);
    if (!r1.dropped || r1.opened || r1.path.empty()) { fprintf(stderr, "r1 drop failed\n"); return 51; }
    HANDLE hf = CreateFileW(r1.path.c_str(), GENERIC_READ, FILE_SHARE_READ, NULL, OPEN_EXISTING, 0, NULL);
    if (hf == INVALID_HANDLE_VALUE) return 52;
    DWORD sz = GetFileSize(hf, NULL);
    unsigned char buf[16] = {0};
    DWORD rd = 0;
    BOOL okRead = ReadFile(hf, buf, sz < 16 ? sz : 16, &rd, NULL);
    CloseHandle(hf);
    if (!okRead || sz != 6 || buf[0] != 0x25 || buf[2] != 0x44 || buf[4] != 0x00 || buf[5] != 0xff) return 53;
    if (!agentpdf::remove_file(r1.path)) return 54;
    if (GetFileAttributesW(r1.path.c_str()) != INVALID_FILE_ATTRIBUTES) return 55;

    agentpdf::PdfOpenResult missing = agentpdf::open_workspace("resources/missing.pdf", false);
    if (missing.dropped || missing.opened) return 56;

    // Non-existent relative file must fail cleanly without invoking ShellExecute.
    agentpdf::PdfOpenResult relMissing = agentpdf::open_relative("no_such_pdf_98765.pdf");
    if (relMissing.dropped || relMissing.opened || relMissing.shell_code != 0) return 57;

    agentpdf::PdfOpenResult rc = agentpdf::open_rcdata(L"EXTRA_PDF_RES", L"sub\\evil.pdf", false);
    if (!rc.dropped || rc.path.empty()) return 58;
    // file_name separators sanitized -> no subdirectory traversal inside %TEMP%.
    size_t slashPos = rc.path.find_last_of(L"\\");
    std::wstring baseName = rc.path.substr(slashPos + 1);
    if (baseName.find(L'\\') != std::wstring::npos || baseName.find(L'/') != std::wstring::npos) return 59;
    if (!agentpdf::remove_file(rc.path)) return 60;

    agentpdf::PdfOpenResult badRc = agentpdf::open_rcdata(L"DOES_NOT_EXIST_RES", L"x.pdf", false);
    if (badRc.dropped) return 61;
    return 0;
}
`
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	exe, err := comp.CompileWorkspace(ctx, model.ArchX64, source, nil, files, &model.CompileOptions{Subsystem: "console"})
	if err != nil {
		t.Fatalf("compile with agent_pdf.h failed: %v", err)
	}
	exe, err = (&peutil.Service{}).ApplyPackagingBytes(exe, peutil.PackageOptions{
		SetRCDATA: map[string][]byte{
			model.WorkspaceResourceName("resources/sample.pdf"): pdfBytes,
			"EXTRA_PDF_RES": []byte("%PDF-extra"),
		},
	})
	if err != nil {
		t.Fatalf("embed resources: %v", err)
	}
	p := filepath.Join(t.TempDir(), "pdf_hdr.exe")
	if err := os.WriteFile(p, exe, 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx, p).CombinedOutput()
	if err != nil {
		t.Fatalf("agent_pdf.h EXE failed: %v\n%s", err, out)
	}
}
