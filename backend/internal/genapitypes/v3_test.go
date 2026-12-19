package genapitypes

import (
	"os"
	"strings"
	"testing"
)

const committedPath = "../../../frontend/src/api/generated.ts"

// TestGeneratedFileIsFresh ensures frontend/src/api/generated.ts stays
// byte-for-byte in sync with the Go wire contract (enums + DTOs + domain types).
func TestGeneratedFileIsFresh(t *testing.T) {
	generated, err := GenerateV3()
	if err != nil {
		t.Fatalf("GenerateV3: %v", err)
	}
	committed, err := os.ReadFile(committedPath)
	if err != nil {
		t.Fatalf("read %s: %v\nRun: go run ./cmd/genapitypes -out ../frontend/src/api/generated.ts", committedPath, err)
	}
	got := strings.ReplaceAll(string(committed), "\r\n", "\n")
	if generated != got {
		genLines := strings.Split(generated, "\n")
		comLines := strings.Split(got, "\n")
		line := 1
		for line <= len(genLines) && line <= len(comLines) && genLines[line-1] == comLines[line-1] {
			line++
		}
		t.Fatalf("frontend/src/api/generated.ts is stale: first difference at line %d.\n"+
			"  generated: %q\n  committed: %q\n"+
			"Run: go run ./cmd/genapitypes -out ../frontend/src/api/generated.ts (from backend/)",
			line, firstNonEmpty(genLines, line), firstNonEmpty(comLines, line))
	}
}

func firstNonEmpty(lines []string, idx int) string {
	if idx-1 < len(lines) {
		return lines[idx-1]
	}
	return "<end of file>"
}
