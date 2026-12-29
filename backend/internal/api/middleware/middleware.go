package middleware

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	"phishguard/internal/logutil"
	"phishguard/internal/secret"
	"phishguard/internal/util"
	"phishguard/pkg/i18n"
)

type Middleware func(http.Handler) http.Handler

func Chain(handler http.Handler, middlewares ...Middleware) http.Handler {
	for i := len(middlewares) - 1; i >= 0; i-- {
		handler = middlewares[i](handler)
	}
	return handler
}

type contextKey string

const (
	requestIDKey    contextKey = "request_id"
	maxRequestIDLen            = 64
	apiTimeout                 = 90 * time.Second
	minGzipBytes               = 1024
	cspTemplate                = "default-src 'self'; script-src 'self'%s; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; worker-src 'self' blob:; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"
)

func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if !validRequestID(id) {
			if raw, err := secret.Token(128); err == nil {
				id = raw
			} else {
				id = strconv.FormatInt(time.Now().UnixNano(), 16)
			}
		}
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey, id)))
	})
}

func validRequestID(id string) bool {
	if id == "" || len(id) > maxRequestIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

func GetRequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

func Recovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rw, ww := wrapResponseWriter(w)
		defer func() {
			if rv := recover(); rv != nil {
				logutil.Errorf("PANIC %s %s: %v\n%s", r.Method, r.URL.Path, rv, string(debug.Stack()))
				if rw.wroteHeader {
					logutil.Errorf("PANIC %s %s: response already started (%d bytes); not writing error envelope", r.Method, r.URL.Path, rw.bytes)
					return
				}
				response.WriteInternalError(ww, r)
			}
		}()
		next.ServeHTTP(ww, r)
	})
}

func LimitRequestBody(maxBytes int64, skip ...func(*http.Request) bool) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, exempt := range skip {
				if exempt != nil && exempt(r) {
					_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(15 * time.Minute))
					next.ServeHTTP(w, r)
					return
				}
			}
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
			}
			next.ServeHTTP(w, r)
		})
	}
}

func SecurityHeadersScoped(adminPrefix, adminScriptSources string) Middleware {
	adminScriptSources = strings.TrimSpace(adminScriptSources)
	if adminScriptSources != "" {
		adminScriptSources = " " + adminScriptSources
	}
	publicCSP := fmt.Sprintf(cspTemplate, "")
	adminCSP := fmt.Sprintf(cspTemplate, adminScriptSources)
	prefixSlash := strings.TrimRight(adminPrefix, "/") + "/"
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hdr := w.Header()
			hdr.Set("X-Content-Type-Options", "nosniff")
			hdr.Set("X-Frame-Options", "DENY")
			hdr.Set("Referrer-Policy", "same-origin")
			if adminPrefix == "" || r.URL.Path == adminPrefix || strings.HasPrefix(r.URL.Path, prefixSlash) {
				hdr.Set("Content-Security-Policy", adminCSP)
			} else {
				hdr.Set("Content-Security-Policy", publicCSP)
			}
			if shared.RequestIsTLS(r) {
				hdr.Set("Strict-Transport-Security", "max-age=31536000")
			}
			next.ServeHTTP(w, r)
		})
	}
}

func APIContextTimeoutFunc(predicate func(*http.Request) bool, exempt ...string) Middleware {
	exempted := make(map[string]bool, len(exempt))
	for _, p := range exempt {
		exempted[p] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if exempted[r.URL.Path] || (predicate != nil && predicate(r)) {
				_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
				next.ServeHTTP(w, r)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func Lang(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(i18n.WithLang(r.Context(), i18n.RequestLang(r))))
	})
}

func trimSpaceASCII(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[0] == '\r' || s[0] == '\n') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t' || s[len(s)-1] == '\r' || s[len(s)-1] == '\n') {
		s = s[:len(s)-1]
	}
	return s
}

func hasASCIIPrefixFold(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		a := s[i]
		if a >= 'A' && a <= 'Z' {
			a += 'a' - 'A'
		}
		if a != prefix[i] {
			return false
		}
	}
	return true
}

// ── Pooled Gzip Compression ────────────────────────────────────────────

var (
	gzipWriterPool = sync.Pool{New: func() any { w, _ := gzip.NewWriterLevel(io.Discard, 4); return w }}
	gzipRWPool     = sync.Pool{New: func() any { return &gzipResponseWriter{} }}
)

type gzipResponseWriter struct {
	*responseWriter
	statusCode, bufLen              int
	hasStatus, decided, compressing bool
	gz                              *gzip.Writer
	inlineBuf                       [minGzipBytes]byte
}

type gzipFlushResponseWriter struct{ *gzipResponseWriter }

func (g *gzipResponseWriter) reset(w http.ResponseWriter) {
	if g.responseWriter == nil {
		g.responseWriter = &responseWriter{}
	}
	*g.responseWriter = responseWriter{ResponseWriter: w, status: http.StatusOK}
	g.statusCode, g.hasStatus, g.decided, g.compressing, g.gz, g.bufLen = http.StatusOK, false, false, false, nil, 0
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.decided || g.hasStatus {
		return
	}
	g.statusCode, g.hasStatus = code, true
	hdr := g.Header()
	if code < 200 || code == http.StatusNoContent || code == http.StatusNotModified || code == http.StatusPartialContent ||
		hdr.Get("Content-Range") != "" || hdr.Get("Content-Encoding") != "" || !isCompressibleContentType(hdr.Get("Content-Type")) {
		g.commitPassthrough()
	}
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if !g.hasStatus {
		g.WriteHeader(http.StatusOK)
	}
	if g.decided {
		if g.compressing {
			return g.gz.Write(p)
		}
		return g.ResponseWriter.Write(p)
	}
	hdr := g.Header()
	if hdr.Get("Content-Encoding") != "" {
		g.commitPassthrough()
		return g.ResponseWriter.Write(p)
	}
	ct := hdr.Get("Content-Type")
	if ct == "" && len(p) > 0 {
		ct = http.DetectContentType(p)
		hdr.Set("Content-Type", ct)
	}
	if ct != "" && !isCompressibleContentType(ct) {
		g.commitPassthrough()
		return g.ResponseWriter.Write(p)
	}
	if g.bufLen+len(p) < minGzipBytes {
		g.bufLen += copy(g.inlineBuf[g.bufLen:], p)
		return len(p), nil
	}
	g.decided, g.compressing = true, true
	hdr.Del("Content-Length")
	hdr.Set("Content-Encoding", "gzip")
	hasVary := false
	for _, v := range hdr.Values("Vary") {
		if strings.Contains(strings.ToLower(v), "accept-encoding") {
			hasVary = true
			break
		}
	}
	if !hasVary {
		hdr.Add("Vary", "Accept-Encoding")
	}
	g.ResponseWriter.WriteHeader(g.statusCode)
	gz := gzipWriterPool.Get().(*gzip.Writer)
	gz.Reset(g.ResponseWriter)
	g.gz = gz
	if g.bufLen > 0 {
		if _, err := gz.Write(g.inlineBuf[:g.bufLen]); err != nil {
			return 0, err
		}
		g.bufLen = 0
	}
	return gz.Write(p)
}

func (g *gzipResponseWriter) commitPassthrough() {
	if g.decided {
		return
	}
	g.decided, g.compressing = true, false
	if g.hasStatus {
		g.ResponseWriter.WriteHeader(g.statusCode)
	}
	if g.bufLen > 0 {
		_, _ = g.ResponseWriter.Write(g.inlineBuf[:g.bufLen])
		g.bufLen = 0
	}
}

func (g *gzipResponseWriter) finish(aborted bool) {
	if g.compressing && g.gz != nil {
		if !aborted {
			_ = g.gz.Close()
		}
		g.gz.Reset(io.Discard)
		gzipWriterPool.Put(g.gz)
		g.gz = nil
	} else if !aborted && !g.decided && (g.hasStatus || g.bufLen > 0) {
		g.commitPassthrough()
	}
	g.responseWriter.ResponseWriter = nil
	gzipRWPool.Put(g)
}

func (g *gzipFlushResponseWriter) Flush() {
	if !g.decided {
		g.commitPassthrough()
	} else if g.compressing && g.gz != nil {
		_ = g.gz.Flush()
	}
	g.ResponseWriter.(http.Flusher).Flush()
}

func Compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || r.Header.Get("Upgrade") != "" || r.Header.Get("Range") != "" ||
			!util.RequestAcceptsGzip(r) || strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			next.ServeHTTP(w, r)
			return
		}
		gzw := gzipRWPool.Get().(*gzipResponseWriter)
		gzw.reset(w)
		aborted := true
		defer func() { gzw.finish(aborted) }()
		var ww http.ResponseWriter = gzw
		if _, ok := w.(http.Flusher); ok {
			ww = &gzipFlushResponseWriter{gzipResponseWriter: gzw}
		}
		next.ServeHTTP(ww, r)
		aborted = false
	})
}

func isCompressibleContentType(ct string) bool {
	if ct == "" {
		return true
	}
	if semi := strings.IndexByte(ct, ';'); semi >= 0 {
		ct = ct[:semi]
	}
	ct = trimSpaceASCII(ct)
	return !strings.EqualFold(ct, "text/event-stream") &&
		(hasASCIIPrefixFold(ct, "application/json") || hasASCIIPrefixFold(ct, "application/problem+json") ||
			hasASCIIPrefixFold(ct, "application/javascript") || hasASCIIPrefixFold(ct, "application/xml") ||
			hasASCIIPrefixFold(ct, "text/") || strings.EqualFold(ct, "image/svg+xml"))
}
