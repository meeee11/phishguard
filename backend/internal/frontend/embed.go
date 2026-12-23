package frontend

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/json"
	"html"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed frontend_dist
var dist embed.FS

var (
	spaFS                  fs.FS
	shellCache             sync.Map
	assetMetaCache         sync.Map // assetPath -> *assetMeta (metadata only; zero raw-asset heap copy)
	copyBufPool            = sync.Pool{New: func() any { b := make([]byte, 32<<10); return &b }}
	inlineScriptRe         = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script>`)
	staticScriptHashesOnce sync.Once
	staticScriptHashes     []string
)

func init() {
	if sub, err := fs.Sub(dist, "frontend_dist"); err == nil {
		spaFS = sub
	}
}

type cachedResp struct {
	raw, gz                   []byte
	contentType, etag, etagGz string
	rawLenStr, gzLenStr       string
}

// assetMeta caches static response headers and sidecar pointers for an embedded
// asset without pinning the raw/precompressed bytes on the Go heap (embed.FS
// serves directly from read-only binary .rodata pages).
type assetMeta struct {
	rawPath, brPath, gzPath       string
	rawLenStr, brLenStr, gzLenStr string
	contentType                   string
	etag, etagBr, etagGz          string
	fallbackGz                    []byte // populated only when .gz sidecar is absent (e.g. unit-test MapFS)
}

func makeCachedResp(raw []byte, contentType string, tryCompress bool) cachedResp {
	var gz []byte
	if tryCompress {
		var buf bytes.Buffer
		if w, err := gzip.NewWriterLevel(&buf, gzip.BestCompression); err == nil {
			if _, werr := w.Write(raw); werr == nil && w.Close() == nil && buf.Len() > 0 && buf.Len() < len(raw) {
				gz = buf.Bytes()
			}
		}
	}
	sum := sha256.Sum256(raw)
	digest := base64.RawURLEncoding.EncodeToString(sum[:16])
	etagGz := ""
	if len(gz) > 0 {
		etagGz = `"` + digest + `-gz"`
	}
	return cachedResp{raw, gz, contentType, `"` + digest + `"`, etagGz, strconv.Itoa(len(raw)), strconv.Itoa(len(gz))}
}

func isForbiddenAssetPath(p string) bool {
	lower := strings.ToLower(p)
	return strings.HasSuffix(lower, ".map") ||
		strings.HasSuffix(lower, ".br") ||
		strings.HasSuffix(lower, ".gz") ||
		strings.Contains(p, "..") ||
		!strings.HasPrefix(p, "assets/") ||
		len(p) == len("assets/")
}

func loadAssetMeta(assetPath string) (*assetMeta, bool) {
	if spaFS == nil || isForbiddenAssetPath(assetPath) {
		return nil, false
	}
	if v, ok := assetMetaCache.Load(assetPath); ok {
		if m, _ := v.(*assetMeta); m != nil {
			return m, true
		}
		return nil, false
	}
	st, err := fs.Stat(spaFS, assetPath)
	if err != nil || st.IsDir() {
		return nil, false
	}
	f, err := spaFS.Open(assetPath)
	if err != nil {
		return nil, false
	}
	h := sha256.New()
	var sniff [512]byte
	sniffN := 0
	bp := copyBufPool.Get().(*[]byte)
	buf := *bp
	for {
		n, rerr := f.Read(buf)
		if n > 0 {
			if sniffN < len(sniff) {
				copied := copy(sniff[sniffN:], buf[:n])
				sniffN += copied
			}
			_, _ = h.Write(buf[:n])
		}
		if rerr != nil {
			break
		}
	}
	copyBufPool.Put(bp)
	_ = f.Close()

	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	digest := base64.RawURLEncoding.EncodeToString(sum[:16])

	ext := strings.ToLower(path.Ext(assetPath))
	ct := mime.TypeByExtension(ext)
	if ct == "" {
		ct = http.DetectContentType(sniff[:sniffN])
	}
	rawSize := st.Size()
	meta := &assetMeta{
		rawPath:     assetPath,
		rawLenStr:   strconv.FormatInt(rawSize, 10),
		contentType: ct,
		etag:        `"` + digest + `"`,
	}
	if brSt, berr := fs.Stat(spaFS, assetPath+".br"); berr == nil && !brSt.IsDir() && brSt.Size() > 0 && brSt.Size() < rawSize {
		meta.brPath = assetPath + ".br"
		meta.brLenStr = strconv.FormatInt(brSt.Size(), 10)
		meta.etagBr = `"` + digest + `-br"`
	}
	if gzSt, gerr := fs.Stat(spaFS, assetPath+".gz"); gerr == nil && !gzSt.IsDir() && gzSt.Size() > 0 && gzSt.Size() < rawSize {
		meta.gzPath = assetPath + ".gz"
		meta.gzLenStr = strconv.FormatInt(gzSt.Size(), 10)
		meta.etagGz = `"` + digest + `-gz"`
	} else if compressibleExts[ext] && rawSize >= 256 {
		// Fallback when serving an uncompressed test/dev FS without build-time .gz sidecars.
		if raw, rerr := fs.ReadFile(spaFS, assetPath); rerr == nil {
			var gbuf bytes.Buffer
			if gw, gerr := gzip.NewWriterLevel(&gbuf, gzip.DefaultCompression); gerr == nil {
				if _, werr := gw.Write(raw); werr == nil && gw.Close() == nil && gbuf.Len() > 0 && gbuf.Len() < len(raw) {
					meta.fallbackGz = gbuf.Bytes()
					meta.gzLenStr = strconv.Itoa(len(meta.fallbackGz))
					meta.etagGz = `"` + digest + `-gz"`
				}
			}
		}
	}
	actual, _ := assetMetaCache.LoadOrStore(assetPath, meta)
	return actual.(*assetMeta), true
}

var compressibleExts = map[string]bool{
	".js": true, ".mjs": true, ".css": true, ".svg": true, ".json": true,
	".html": true, ".txt": true, ".xml": true, ".wasm": true, ".ico": true,
}

func acceptsEncoding(header, encoding string) bool {
	for rest := header; rest != ""; {
		part, next, _ := strings.Cut(rest, ",")
		rest = next
		enc, params, hasParams := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(enc), encoding) {
			continue
		}
		for hasParams && params != "" {
			p, pnext, _ := strings.Cut(params, ";")
			params = pnext
			p = strings.TrimSpace(p)
			if len(p) >= 2 && (p[0] == 'q' || p[0] == 'Q') && p[1] == '=' {
				if v, err := strconv.ParseFloat(strings.TrimSpace(p[2:]), 64); err == nil && v <= 0 {
					return false
				}
			}
		}
		return true
	}
	return false
}

func acceptsGzipEncoding(header string) bool {
	return acceptsEncoding(header, "gzip")
}

func buildIndexShell(adminPath string) (cachedResp, bool) {
	if spaFS == nil {
		return cachedResp{}, false
	}
	if v, ok := shellCache.Load(adminPath); ok {
		return v.(cachedResp), true
	}
	data, err := fs.ReadFile(spaFS, "index.html")
	if err != nil {
		return cachedResp{}, false
	}
	attrPath := html.EscapeString(adminPath)
	data = bytes.ReplaceAll(data, []byte(`href="/assets/`), []byte(`href="`+attrPath+`/assets/`))
	data = bytes.ReplaceAll(data, []byte(`src="/assets/`), []byte(`src="`+attrPath+`/assets/`))
	injected := bytes.Replace(data, []byte(`<script type="module"`), []byte(`<script>`+adminPathScriptBody(adminPath)+`</script><script type="module"`), 1)
	cs := makeCachedResp(injected, "text/html; charset=utf-8", true)
	shellCache.Store(adminPath, cs)
	return cs, true
}

func serveCached(w http.ResponseWriter, r *http.Request, resp *cachedResp, cacheControl, rangeName string) {
	hdr := w.Header()
	hdr.Set("Cache-Control", cacheControl)
	if len(resp.gz) > 0 {
		hdr.Set("Vary", "Accept-Encoding")
	}
	isRange := rangeName != "" && r.Header.Get("Range") != ""
	useGzip := !isRange && len(resp.gz) > 0 && acceptsGzipEncoding(r.Header.Get("Accept-Encoding"))
	repETag := resp.etag
	if useGzip && resp.etagGz != "" {
		repETag = resp.etagGz
	}
	hdr.Set("ETag", repETag)
	if etagMatches(r.Header.Get("If-None-Match"), repETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	hdr.Set("Content-Type", resp.contentType)
	if isRange {
		http.ServeContent(w, r, rangeName, time.Time{}, bytes.NewReader(resp.raw))
		return
	}
	body, length := resp.raw, resp.rawLenStr
	if useGzip {
		hdr.Set("Content-Encoding", "gzip")
		body, length = resp.gz, resp.gzLenStr
	}
	hdr.Set("Content-Length", length)
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func serveAsset(w http.ResponseWriter, r *http.Request, meta *assetMeta) {
	hdr := w.Header()
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Cache-Control", "public, max-age=31536000, immutable")
	hasCompressed := meta.brPath != "" || meta.gzPath != "" || len(meta.fallbackGz) > 0
	if hasCompressed {
		hdr.Set("Vary", "Accept-Encoding")
	}
	isRange := r.Header.Get("Range") != ""
	acceptEnc := r.Header.Get("Accept-Encoding")

	encoding, repETag, targetPath, length := "", meta.etag, meta.rawPath, meta.rawLenStr
	useFallbackGz := false
	if !isRange {
		if meta.brPath != "" && acceptsEncoding(acceptEnc, "br") {
			encoding, repETag, targetPath, length = "br", meta.etagBr, meta.brPath, meta.brLenStr
		} else if (meta.gzPath != "" || len(meta.fallbackGz) > 0) && acceptsEncoding(acceptEnc, "gzip") {
			encoding, repETag, length = "gzip", meta.etagGz, meta.gzLenStr
			if meta.gzPath != "" {
				targetPath = meta.gzPath
			} else {
				useFallbackGz = true
			}
		}
	}
	hdr.Set("ETag", repETag)
	if etagMatches(r.Header.Get("If-None-Match"), repETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	hdr.Set("Content-Type", meta.contentType)
	if isRange {
		f, err := spaFS.Open(meta.rawPath)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		if rs, ok := f.(io.ReadSeeker); ok {
			http.ServeContent(w, r, meta.rawPath, time.Time{}, rs)
			return
		}
		if raw, err := io.ReadAll(f); err == nil {
			http.ServeContent(w, r, meta.rawPath, time.Time{}, bytes.NewReader(raw))
		}
		return
	}
	if encoding != "" {
		hdr.Set("Content-Encoding", encoding)
	}
	hdr.Set("Content-Length", length)
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	if useFallbackGz {
		_, _ = w.Write(meta.fallbackGz)
		return
	}
	f, err := spaFS.Open(targetPath)
	if err != nil {
		return
	}
	defer f.Close()
	bp := copyBufPool.Get().(*[]byte)
	_, _ = io.CopyBuffer(w, f, *bp)
	copyBufPool.Put(bp)
}

func Handler(adminPath string, dev bool) http.HandlerFunc {
	ap := strings.TrimRight(adminPath, "/")
	apPrefix := ap + "/"
	var (
		shellOnce sync.Once
		shell     cachedResp
		shellOK   bool
	)
	return func(w http.ResponseWriter, r *http.Request) {
		if dev || spaFS == nil || !strings.HasPrefix(r.URL.Path, apPrefix) {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if assetPath := r.URL.Path[len(apPrefix):]; strings.HasPrefix(assetPath, "assets/") {
			meta, ok := loadAssetMeta(assetPath)
			if !ok {
				http.NotFound(w, r)
				return
			}
			serveAsset(w, r, meta)
			return
		}
		shellOnce.Do(func() { shell, shellOK = buildIndexShell(ap) })
		if !shellOK {
			http.Error(w, "frontend bundle not embedded: run `npm run build:embed` in frontend/ (or deploy/scripts/build.sh), then rebuild the binary", http.StatusServiceUnavailable)
			return
		}
		serveCached(w, r, &shell, "no-cache", "")
	}
}

func etagMatches(header, etag string) bool {
	if header == "" {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		if p := strings.TrimPrefix(strings.TrimSpace(part), "W/"); p == "*" || p == etag {
			return true
		}
	}
	return false
}

func adminPathScriptBody(adminPath string) string {
	script, _ := json.Marshal(adminPath)
	return `window.__FISHTOOL_ADMIN_PATH__=` + string(script)
}

func CSPScriptSources(adminPath string) []string {
	staticScriptHashesOnce.Do(func() {
		if spaFS != nil {
			if data, err := fs.ReadFile(spaFS, "index.html"); err == nil {
				staticScriptHashes = inlineScriptHashes(data)
			}
		}
	})
	return append(append([]string(nil), staticScriptHashes...), scriptSource(adminPathScriptBody(adminPath)))
}

func inlineScriptHashes(doc []byte) []string {
	var sources []string
	for _, m := range inlineScriptRe.FindAllSubmatch(doc, -1) {
		if !strings.Contains(strings.ToLower(string(m[1])), " src=") {
			sources = append(sources, scriptSource(string(m[2])))
		}
	}
	return sources
}

func scriptSource(body string) string {
	sum := sha256.Sum256([]byte(body))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}
