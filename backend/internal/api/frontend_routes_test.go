package api

import (
	"net/http"
	"os"
	"regexp"
	"testing"
)

var (
	endpointEntryRE = regexp.MustCompile(`(\w+)\s*:\s*\{\s*method:\s*'([A-Z]+)'\s*,\s*path:\s*'([^']+)'\s*\}`)
	pathParamRE     = regexp.MustCompile(`\{[^}]+\}`)
)

// TestFrontendEndpointsMatchRoutes parses frontend/src/api/endpoints.ts
// and probes every declared (method, path) against the real Go ServeMux.
// Any renamed path, removed route, or wrong HTTP method fails CI immediately
// instead of surfacing as a runtime 404/405 in the browser.
func TestFrontendEndpointsMatchRoutes(t *testing.T) {
	const manifestPath = "../../../frontend/src/api/endpoints.ts"
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read %s: %v", manifestPath, err)
	}

	matches := endpointEntryRE.FindAllStringSubmatch(string(raw), -1)
	if len(matches) < 100 {
		t.Fatalf("parsed only %d endpoints from %s (regex drift?)", len(matches), manifestPath)
	}

	st, db := newTestStore(t)
	defer db.Close()
	srv := NewServerWithStore("/manage-test", st, nil, t.TempDir())
	defer srv.Close()

	catchAlls := map[string]bool{
		srv.adminPath + "/api/": true,
		srv.adminPath + "/":     true,
	}

	for _, m := range matches {
		name, method, pathTmpl := m[1], m[2], m[3]
		probedPath := pathParamRE.ReplaceAllString(pathTmpl, "probe-id")
		req, err := http.NewRequest(method, "http://probe.invalid"+srv.adminPath+"/api"+probedPath, nil)
		if err != nil {
			t.Errorf("endpoint %s (%s %s): build request: %v", name, method, pathTmpl, err)
			continue
		}
		_, pattern := srv.mux.Handler(req)
		if pattern == "" || catchAlls[pattern] {
			t.Errorf("endpoint %s: %s /api%s matches no registered backend route (pattern %q)",
				name, method, pathTmpl, pattern)
		}
	}
	t.Logf("verified %d frontend API endpoints against real Go ServeMux", len(matches))
}
