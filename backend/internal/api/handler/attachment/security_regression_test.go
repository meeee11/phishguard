package attachment

import "testing"

// R3-17: sanitizeFilename must reject path-separator-only names like "/", "\\", and "///".
func TestSanitizeFilenameRejectsSlashOnlyNames(t *testing.T) {
	for _, bad := range []string{"", ".", "..", "/", `\`, "///", `\\\`, " / "} {
		if got := sanitizeFilename(bad); got != "" {
			t.Errorf("sanitizeFilename(%q) = %q, want empty string", bad, got)
		}
	}
	if got := sanitizeFilename(`C:\fakepath\report.pdf`); got != "report.pdf" {
		t.Errorf("sanitizeFilename valid path = %q, want report.pdf", got)
	}
}
