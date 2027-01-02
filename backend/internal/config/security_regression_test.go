package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// R3-27: ValidateAdminPath must reject dot-segment paths /. and /.. alongside /.
func TestValidateAdminPathRejectsDotSegments(t *testing.T) {
	for _, bad := range []string{"/", "/.", "/.."} {
		if err := ValidateAdminPath(bad); err == nil {
			t.Errorf("ValidateAdminPath(%q) = nil, want error", bad)
		}
	}
	if err := ValidateAdminPath("/manage-a1b2"); err != nil {
		t.Errorf("ValidateAdminPath valid path failed: %v", err)
	}
}

func TestConfigTOMLRoundTripAndEscapes(t *testing.T) {
	dir := t.TempDir()
	cfg, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatalf("LoadOrCreate create: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, configFileName))
	if err != nil {
		t.Fatalf("read config.toml: %v", err)
	}
	if !strings.Contains(string(raw), "guard_max_buckets = 4096") {
		t.Fatalf("expected unquoted integer guard_max_buckets in config.toml, got:\n%s", raw)
	}
	parsed := parseTOML("admin_path = \"/manage-1\" # inline comment\ntimezone = \"UTC\"\nguard_max_buckets = 8192 # max\n")
	if parsed.AdminPath != "/manage-1" || parsed.Timezone != "UTC" || parsed.GuardMaxBuckets != 8192 {
		t.Fatalf("parseTOML mismatch: %+v", parsed)
	}
	if got := parseTOMLValue(`"a\\b\"c"`); got != `a\b"c` {
		t.Fatalf("parseTOMLValue escapes = %q, want %q", got, `a\b"c`)
	}
	reloaded, err := LoadOrCreate(dir)
	if err != nil || reloaded.AdminPath != cfg.AdminPath {
		t.Fatalf("reload mismatch: %+v err=%v", reloaded, err)
	}
}
