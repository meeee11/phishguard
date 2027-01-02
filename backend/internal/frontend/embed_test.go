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

	"phishguard/internal/util"
)

func ensureTestBundle(t *testing.T) string {
	t.Helper()
	if spaFS != nil {
		if _, err := fs.Stat(spaFS, "index.html"); err == nil {
			if entries, err := fs.ReadDir(spaFS, "assets"); err == nil {
				for _, e := range entries {
					if e.IsDir() {
						continue
					}
					if strings.HasSuffix(e.Name(), ".js") {
						return e.Name()
					}
					if strings.HasSuffix(e.Name(), ".js.gz") {
						return strings.TrimSuffix(e.Name(), ".gz")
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
	h := Handler(adminPath)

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

	// Wrong prefix returns 404
	wrongRec := httptest.NewRecorder()
	h(wrongRec, httptest.NewRequest(http.MethodGet, "/other/", nil))
	if wrongRec.Code != http.StatusNotFound {
		t.Fatalf("wrongPrefix=%d, want 404", wrongRec.Code)
	}
}

func TestPrecompressedAssetsGzipETagAndRefusals(t *testing.T) {
	jsName := ensureTestBundle(t)
	const adminPath = "/manage-test123"
	h := Handler(adminPath)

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
	if condRec.Code != http.StatusNotModified || util.AcceptsEncoding("gzip;q=0", "gzip") || !util.AcceptsEncoding("br, gzip;q=0.5", "gzip") {
		t.Fatalf("cond=%d or AcceptsEncoding failed", condRec.Code)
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

func TestCompressedOnlyAssetServing(t *testing.T) {
	origFS, origHashes := spaFS, staticScriptHashes
	payload := []byte(strings.Repeat("export const v = 'phishguard-compressed-only';\n", 40))
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, _ = gw.Write(payload)
	_ = gw.Close()
	spaFS = fstest.MapFS{
		"index.html":          {Data: []byte(`<!doctype html><html><head><script type="module" src="/assets/only.js"></script></head><body></body></html>`)},
		"assets/only.js.gz":   {Data: gzBuf.Bytes()},
		"assets/only.js.br":   {Data: []byte("fake-br-smaller")},
	}
	shellCache, assetMetaCache = sync.Map{}, sync.Map{}
	staticScriptHashesOnce, staticScriptHashes = sync.Once{}, nil
	t.Cleanup(func() {
		spaFS, shellCache, assetMetaCache = origFS, sync.Map{}, sync.Map{}
		staticScriptHashesOnce, staticScriptHashes = sync.Once{}, origHashes
	})

	h := Handler("/adm")
	// 1. Uncompressed client receives streamed gunzipped payload with exact length.
	rawRec := httptest.NewRecorder()
	h(rawRec, httptest.NewRequest(http.MethodGet, "/adm/assets/only.js", nil))
	if rawRec.Code != http.StatusOK || rawRec.Header().Get("Content-Encoding") != "" || !bytes.Equal(rawRec.Body.Bytes(), payload) {
		t.Fatalf("uncompressed status=%d ce=%q len=%d/%d", rawRec.Code, rawRec.Header().Get("Content-Encoding"), rawRec.Body.Len(), len(payload))
	}
	// 2. Gzip client receives .gz sidecar directly.
	gzReq := httptest.NewRequest(http.MethodGet, "/adm/assets/only.js", nil)
	gzReq.Header.Set("Accept-Encoding", "gzip")
	gzRec := httptest.NewRecorder()
	h(gzRec, gzReq)
	if gzRec.Code != http.StatusOK || gzRec.Header().Get("Content-Encoding") != "gzip" || !bytes.Equal(gzRec.Body.Bytes(), gzBuf.Bytes()) {
		t.Fatalf("gzip status=%d ce=%q len=%d", gzRec.Code, gzRec.Header().Get("Content-Encoding"), gzRec.Body.Len())
	}
	// 3. Brotli client receives .br sidecar directly.
	brReq := httptest.NewRequest(http.MethodGet, "/adm/assets/only.js", nil)
	brReq.Header.Set("Accept-Encoding", "br, gzip")
	brRec := httptest.NewRecorder()
	h(brRec, brReq)
	if brRec.Code != http.StatusOK || brRec.Header().Get("Content-Encoding") != "br" || brRec.Body.String() != "fake-br-smaller" {
		t.Fatalf("br status=%d ce=%q body=%q", brRec.Code, brRec.Header().Get("Content-Encoding"), brRec.Body.String())
	}
	// 4. Range request works seamlessly by decompressing on demand.
	rangeReq := httptest.NewRequest(http.MethodGet, "/adm/assets/only.js", nil)
	rangeReq.Header.Set("Range", "bytes=0-15")
	rangeRec := httptest.NewRecorder()
	h(rangeRec, rangeReq)
	if rangeRec.Code != http.StatusPartialContent || !bytes.Equal(rangeRec.Body.Bytes(), payload[:16]) {
		t.Fatalf("range status=%d body=%q", rangeRec.Code, rangeRec.Body.String())
	}
}
