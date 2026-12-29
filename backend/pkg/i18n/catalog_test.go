package i18n

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"phishguard/pkg/msg"
)

var (
	keyLiteralPattern    = regexp.MustCompile(`"([a-z][a-z0-9_]*(?:\.[a-z0-9_]+)+)"`)
	dynamicPrefixPattern = regexp.MustCompile(`"([a-z][A-Za-z0-9_.]*[._])"\s*\+`)
	placeholderPattern   = regexp.MustCompile(`%(?:[sdvq]|\.\d+f)`)
)

func loadJSON(t *testing.T, name string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("translations", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	out := map[string]string{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return out
}

func loadCatalog(t *testing.T, lang string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, f := range []string{lang + ".json", "server." + lang + ".json"} {
		for k, v := range loadJSON(t, f) {
			if _, dup := out[k]; dup {
				t.Fatalf("key %q declared in both %s catalog halves", k, lang)
			}
			out[k] = v
		}
	}
	return out
}

func backendSources(t *testing.T) map[string]string {
	t.Helper()
	root, out := filepath.Join("..", ".."), map[string]string{}
	skipDir := filepath.ToSlash(filepath.Join(root, "pkg", "i18n"))
	for _, dir := range []string{"internal", "cmd", "pkg"} {
		err := filepath.Walk(filepath.Join(root, dir), func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.HasPrefix(filepath.ToSlash(path), skipDir) {
				return err
			}
			raw, rerr := os.ReadFile(path)
			if rerr == nil {
				out[path] = string(raw)
			}
			return rerr
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	if len(out) == 0 {
		t.Fatal("no backend sources found")
	}
	return out
}

func TestCatalogKeysAreAllReachable(t *testing.T) {
	zh, used, prefixes := loadCatalog(t, "zh"), map[string]bool{}, map[string]bool{}
	for _, text := range backendSources(t) {
		for _, m := range keyLiteralPattern.FindAllStringSubmatch(text, -1) {
			used[m[1]] = true
		}
		for _, m := range dynamicPrefixPattern.FindAllStringSubmatch(text, -1) {
			prefixes[m[1]] = true
		}
	}
	var dead []string
	for key := range zh {
		if used[key] {
			continue
		}
		reachable := false
		for p := range prefixes {
			if strings.HasPrefix(key, p) {
				reachable = true
				break
			}
		}
		if !reachable {
			dead = append(dead, key)
		}
	}
	sort.Strings(dead)
	if len(dead) > 0 {
		t.Fatalf("unreachable keys:\n  %s", strings.Join(dead, "\n  "))
	}
}

func TestCatalogPlaceholderRules(t *testing.T) {
	brace := regexp.MustCompile(`\{[a-zA-Z_]+\}`)
	var badServer, badContract []string
	for _, lang := range []string{"zh", "en"} {
		for k, v := range loadJSON(t, "server."+lang+".json") {
			if brace.MatchString(v) {
				badServer = append(badServer, lang+": "+k+" = "+v)
			}
			if !IsServerOnly(k) {
				t.Errorf("%s: %q in server half is not server-only", lang, k)
			}
		}
		for k, v := range loadJSON(t, lang+".json") {
			if placeholderPattern.MatchString(v) {
				badContract = append(badContract, lang+": "+k+" = "+v)
			}
			if IsServerOnly(k) {
				t.Errorf("%s: %q in contract half is server-only", lang, k)
			}
		}
	}
	if len(badServer) > 0 {
		t.Fatalf("server catalogs must use printf verbs:\n  %s", strings.Join(badServer, "\n  "))
	}
	if len(badContract) > 0 {
		t.Fatalf("contract catalogs must use {name} placeholders:\n  %s", strings.Join(badContract, "\n  "))
	}
}

func TestCatalogParityAndTemplates(t *testing.T) {
	zhAll, enAll := loadCatalog(t, "zh"), loadCatalog(t, "en")
	var onlyZH, onlyEN []string
	for k := range zhAll {
		if _, ok := enAll[k]; !ok {
			onlyZH = append(onlyZH, k)
		}
	}
	for k := range enAll {
		if _, ok := zhAll[k]; !ok {
			onlyEN = append(onlyEN, k)
		}
	}
	if len(onlyZH) > 0 || len(onlyEN) > 0 {
		t.Fatalf("catalog key drift: only zh=%v, only en=%v", onlyZH, onlyEN)
	}

	zhC, enC := loadJSON(t, "zh.json"), loadJSON(t, "en.json")
	for k, zv := range zhC {
		zp, err := msg.ParseTemplate(zv)
		if err != nil {
			t.Errorf("zh %s: %v", k, err)
			continue
		}
		ep, err := msg.ParseTemplate(enC[k])
		if err != nil {
			t.Errorf("en %s: %v", k, err)
			continue
		}
		if !sameNameSet(zp.Names, ep.Names) {
			t.Errorf("%s param mismatch: zh=%v en=%v", k, zp.Names, ep.Names)
		}
	}

	zhS, enS := loadJSON(t, "server.zh.json"), loadJSON(t, "server.en.json")
	for k, zv := range zhS {
		if len(placeholderPattern.FindAllString(zv, -1)) != len(placeholderPattern.FindAllString(enS[k], -1)) {
			t.Errorf("server placeholder count mismatch for %s", k)
		}
	}
}

func sameNameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]bool, len(a))
	for _, n := range a {
		seen[n] = true
	}
	for _, n := range b {
		if !seen[n] {
			return false
		}
	}
	return true
}

func TestCodeReferencedKeysExist(t *testing.T) {
	zh := loadCatalog(t, "zh")
	pats := []*regexp.Regexp{
		regexp.MustCompile(`i18n\.T[Lf]?\(\s*[^,]+,\s*"([a-z][a-z0-9_]*(?:\.[a-z0-9_]+)+)"`),
		regexp.MustCompile(`msg\.M\(\s*"([a-z][a-z0-9_]*(?:\.[a-z0-9_]+)+)"`),
		regexp.MustCompile(`WriteLookupError\([^,]+,[^,]+,[^,]+,\s*"([a-z][a-z0-9_]*(?:\.[a-z0-9_]+)+)"\s*,\s*"([a-z][a-z0-9_]*(?:\.[a-z0-9_]+)+)"`),
		regexp.MustCompile(`WriteListResponse\([^,]+,[^,]+,[^,]+,[^,]+,[^,]+,[^,]+,[^,]+,\s*"([a-z][a-z0-9_]*(?:\.[a-z0-9_]+)+)"`),
	}
	var missing []string
	seen := map[string]bool{}
	for path, text := range backendSources(t) {
		for _, pat := range pats {
			for _, m := range pat.FindAllStringSubmatch(text, -1) {
				for _, key := range m[1:] {
					if key != "" && zh[key] == "" {
						if _, ok := zh[key]; !ok {
							entry := fmt.Sprintf("%s: %s", path, key)
							if !seen[entry] {
								seen[entry] = true
								missing = append(missing, entry)
							}
						}
					}
				}
			}
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("undeclared keys referenced in code:\n  %s", strings.Join(missing, "\n  "))
	}
}
