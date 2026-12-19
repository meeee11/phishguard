package frontend

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

func ensureTestBundle(t *testing.T) string {
	t.Helper()
	if spaFS != nil {
		if _, err := fs.Stat(spaFS, "index.html"); err == nil {
			if entries, err := fs.ReadDir(spaFS, "assets"); err == nil {
				for _, e := range entries {
					if !e.IsDir() && strings.HasSuffix(e.Name(), ".js") {
						return e.Name()
					}
				}
			}
		}
	}
	origFS, origHashes := spaFS, staticScriptHashes
	spaFS = fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><html><head><script>window.__THEME__="dark";</script>` +
			`<link rel="stylesheet" href="/assets/app.css"><script type="module" crossorigin src="/assets/app.js"></script></head><body></body></html>`)},
		"assets/app.js":     {Data: []byte(strings.Repeat("console.log('phishguard-admin-bundle');\n", 32))},
		"assets/app.js.br":  {Data: []byte("fake-br-payload")},
		"assets/app.js.map": {Data: []byte(`{"version":3}`)},
	}
	shellCache, assetMetaCache = sync.Map{}, sync.Map{}
	staticScriptHashesOnce, staticScriptHashes = sync.Once{}, nil
	t.Cleanup(func() {
		spaFS, shellCache, assetMetaCache = origFS, sync.Map{}, sync.Map{}
		staticScriptHashesOnce, staticScriptHashes = sync.Once{}, origHashes
	})
	return "app.js"
}

func TestShellCSPEscapingFallbackAndETag(t *testing.T) {
	ensureTestBundle(t)
	const adminPath = `/manage-"odd"&x`
	sources := CSPScriptSources(adminPath)
	if len(sources) < 2 {
		t.Fatalf("want >= 2 CSP script sources, got %v", sources)
	}
	h := Handler(adminPath, false)

	// SPA deep route -> index shell with no-cache, escaped adminPath, CSP-covered inline scripts, ETag + 304
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, adminPath+"/campaigns/42", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("shell status=%d cc=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	served := rec.Body.Bytes()
	if strings.Contains(string(served), adminPath) || !strings.Contains(string(served), "/manage-&#34;odd&#34;&amp;x/assets/") {
		t.Fatalf("admin path not HTML-escaped in shell:\n%s", served)
	}
	for i, m := range inlineScriptRe.FindAllSubmatch(served, -1) {
		if !strings.Contains(strings.ToLower(string(m[1])), " src=") && !slices.Contains(sources, scriptSource(string(m[2]))) {
			t.Fatalf("served inline script #%d missing from CSP sources", i)
		}
	}
	etag := rec.Header().Get("ETag")
	req304 := httptest.NewRequest(http.MethodGet, adminPath+"/campaigns/42", nil)
	req304.Header.Set("If-None-Match", "W/"+etag)
	rec304 := httptest.NewRecorder()
	h(rec304, req304)
	if etag == "" || rec304.Code != http.StatusNotModified {
		t.Fatalf("shell etag=%q revalidation=%d, want 304", etag, rec304.Code)
	}

	// Dev mode and wrong prefix return 404
	devRec, wrongRec := httptest.NewRecorder(), httptest.NewRecorder()
	Handler(adminPath, true)(devRec, httptest.NewRequest(http.MethodGet, adminPath+"/", nil))
	h(wrongRec, httptest.NewRequest(http.MethodGet, "/other/", nil))
	if devRec.Code != http.StatusNotFound || wrongRec.Code != http.StatusNotFound {
		t.Fatalf("dev=%d wrongPrefix=%d, want 404", devRec.Code, wrongRec.Code)
	}
}

func TestPrecompressedAssetsGzipETagAndRefusals(t *testing.T) {
	jsName := ensureTestBundle(t)
	const adminPath = "/manage-test123"
	h := Handler(adminPath, false)

	for _, p := range []string{"/assets/missing.js", "/assets/", "/assets/app.js.map", "/assets/app.js.br", "/assets/app.js.gz"} {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodGet, adminPath+p, nil))
		if rec.Code != http.StatusNotFound || rec.Header().Get("Cache-Control") != "" {
			t.Fatalf("%s -> status=%d cc=%q, want 404 without Cache-Control", p, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}

	rawRec := httptest.NewRecorder()
	h(rawRec, httptest.NewRequest(http.MethodGet, adminPath+"/assets/"+jsName, nil))
	if rawRec.Code != http.StatusOK || rawRec.Header().Get("Content-Encoding") != "" || !strings.Contains(rawRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("raw asset status=%d ce=%q cc=%q", rawRec.Code, rawRec.Header().Get("Content-Encoding"), rawRec.Header().Get("Cache-Control"))
	}

	gzReq := httptest.NewRequest(http.MethodGet, adminPath+"/assets/"+jsName, nil)
	gzReq.Header.Set("Accept-Encoding", "gzip, deflate")
	gzRec := httptest.NewRecorder()
	h(gzRec, gzReq)
	if gzRec.Code != http.StatusOK || gzRec.Header().Get("Content-Encoding") != "gzip" || gzRec.Header().Get("Vary") != "Accept-Encoding" || gzRec.Body.Len() >= rawRec.Body.Len() {
		t.Fatalf("gz asset status=%d ce=%q vary=%q len=%d/%d", gzRec.Code, gzRec.Header().Get("Content-Encoding"), gzRec.Header().Get("Vary"), gzRec.Body.Len(), rawRec.Body.Len())
	}
	gr, err := gzip.NewReader(gzRec.Body)
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	decoded, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil || !bytes.Equal(decoded, rawRec.Body.Bytes()) {
		t.Fatalf("gunzip mismatch (err=%v)", err)
	}

	condReq := httptest.NewRequest(http.MethodGet, adminPath+"/assets/"+jsName, nil)
	condReq.Header.Set("Accept-Encoding", "gzip")
	condReq.Header.Set("If-None-Match", gzRec.Header().Get("ETag"))
	condRec := httptest.NewRecorder()
	h(condRec, condReq)
	if condRec.Code != http.StatusNotModified || acceptsGzipEncoding("gzip;q=0") || !acceptsGzipEncoding("br, gzip;q=0.5") {
		t.Fatalf("cond=%d or acceptsGzipEncoding failed", condRec.Code)
	}

	// If a precompressed .br sidecar exists alongside jsName, br is preferred over gzip.
	if _, err := fs.Stat(spaFS, "assets/"+jsName+".br"); err == nil {
		brReq := httptest.NewRequest(http.MethodGet, adminPath+"/assets/"+jsName, nil)
		brReq.Header.Set("Accept-Encoding", "gzip, deflate, br")
		brRec := httptest.NewRecorder()
		h(brRec, brReq)
		if brRec.Code != http.StatusOK || brRec.Header().Get("Content-Encoding") != "br" || !strings.HasSuffix(brRec.Header().Get("ETag"), `-br"`) {
			t.Fatalf("br asset status=%d ce=%q etag=%q", brRec.Code, brRec.Header().Get("Content-Encoding"), brRec.Header().Get("ETag"))
		}
	}

	// Non-GET/HEAD on SPA fallback is rejected with 405.
	postRec := httptest.NewRecorder()
	h(postRec, httptest.NewRequest(http.MethodPost, adminPath+"/dashboard", nil))
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST spa fallback -> %d, want 405", postRec.Code)
	}
}
