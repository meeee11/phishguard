package version

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var semverRE = regexp.MustCompile(`^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)

func TestNormalizeAndInfoFormatting(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", "dev"}, {"  ", "dev"}, {"dev", "dev"},
		{"2.12.0", "v2.12.0"}, {"v2.12.0", "v2.12.0"}, {"3.0.0-rc.1", "v3.0.0-rc.1"},
	} {
		if got := Normalize(tc.in); got != tc.want {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	clean := Info{
		Version: "v2.12.0", Commit: "abcdef1234567890", ShortCommit: "abcdef1",
		BuildTime: "2026-11-20T01:55:00Z", GoVersion: "go1.25.0", OS: "linux", Arch: "amd64",
	}
	if clean.BannerLabel() != "v2.12.0 (abcdef1)" ||
		clean.CLIString() != "phishguard v2.12.0 (commit abcdef1, built 2026-11-20T01:55:00Z, go1.25.0 linux/amd64)" {
		t.Fatalf("clean format mismatch: %q / %q", clean.BannerLabel(), clean.CLIString())
	}
	dirty := clean
	dirty.Dirty = true
	if dirty.BannerLabel() != "v2.12.0 (abcdef1-dirty)" || !strings.Contains(dirty.CLIString(), "commit abcdef1-dirty") {
		t.Fatalf("dirty format mismatch: %q / %q", dirty.BannerLabel(), dirty.CLIString())
	}
	minimal := Info{Version: "v2.12.0", GoVersion: "go1.25.0", OS: "windows", Arch: "amd64"}
	if minimal.BannerLabel() != "v2.12.0" || minimal.CLIString() != "phishguard v2.12.0 (go1.25.0 windows/amd64)" {
		t.Fatalf("minimal format mismatch: %q / %q", minimal.BannerLabel(), minimal.CLIString())
	}
}

func TestVersionConsistency(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	rawVersion, err := os.ReadFile(filepath.Join(repoRoot, "VERSION"))
	if os.IsNotExist(err) {
		t.Skip("repo-root VERSION not present in isolated build context")
	}
	if err != nil {
		t.Fatalf("read VERSION: %v", err)
	}
	bare := strings.TrimSpace(string(rawVersion))
	if !semverRE.MatchString(bare) {
		t.Fatalf("root VERSION %q is not valid bare SemVer", bare)
	}
	vTag := "v" + bare
	if Version != vTag {
		t.Errorf("backend/internal/version.Version = %q, want %q", Version, vTag)
	}

	appVerRE := regexp.MustCompile(`APP_VERSION\s*=\s*['"]([^'"]+)['"]`)
	if b, err := os.ReadFile(filepath.Join(repoRoot, "frontend", "src", "version.ts")); err != nil {
		t.Errorf("read frontend/src/version.ts: %v", err)
	} else if m := appVerRE.FindSubmatch(b); len(m) < 2 || string(m[1]) != vTag {
		t.Errorf("frontend/src/version.ts mismatch: want %q", vTag)
	}

	var pkg struct {
		Version string `json:"version"`
	}
	if b, err := os.ReadFile(filepath.Join(repoRoot, "frontend", "package.json")); err != nil || json.Unmarshal(b, &pkg) != nil || pkg.Version != bare {
		t.Errorf("frontend/package.json version = %q, want %q (err=%v)", pkg.Version, bare, err)
	}
	if b, err := os.ReadFile(filepath.Join(repoRoot, "frontend", "package-lock.json")); err == nil {
		var lock struct {
			Version  string `json:"version"`
			Packages map[string]struct {
				Version string `json:"version"`
			} `json:"packages"`
		}
		if err := json.Unmarshal(b, &lock); err != nil || lock.Version != bare || (lock.Packages[""].Version != "" && lock.Packages[""].Version != bare) {
			t.Errorf("frontend/package-lock.json mismatch: version=%q root=%q want=%q err=%v", lock.Version, lock.Packages[""].Version, bare, err)
		}
	} else if !os.IsNotExist(err) {
		t.Errorf("read package-lock.json: %v", err)
	}

	badge := "img.shields.io/badge/Version-" + strings.ReplaceAll(vTag, "-", "--") + "-"
	for _, name := range []string{"README.md", "README_EN.md"} {
		if b, err := os.ReadFile(filepath.Join(repoRoot, name)); err != nil {
			t.Fatalf("read %s: %v", name, err)
		} else if !strings.Contains(string(b), badge) {
			t.Errorf("%s missing expected version badge %q", name, badge)
		}
	}
}
