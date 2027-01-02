package middleware

import (
	"net/http"
	"time"

	"phishguard/internal/logutil"
)

type responseWriter struct {
	http.ResponseWriter
	status      int
	bytes       int64
	wroteHeader bool
}

type flushResponseWriter struct{ *responseWriter }

func (rw *responseWriter) Unwrap() http.ResponseWriter { return rw.ResponseWriter }

func (rw *responseWriter) WriteHeader(code int) {
	if rw.wroteHeader {
		return
	}
	rw.status, rw.wroteHeader = code, true
	rw.ResponseWriter.WriteHeader(code)
}

func (rw *responseWriter) Write(b []byte) (int, error) {
	rw.wroteHeader = true
	n, err := rw.ResponseWriter.Write(b)
	rw.bytes += int64(n)
	return n, err
}

func (rw *flushResponseWriter) Flush() { rw.ResponseWriter.(http.Flusher).Flush() }

func findResponseWriter(w http.ResponseWriter) *responseWriter {
	for cur := w; cur != nil; {
		switch rw := cur.(type) {
		case *responseWriter:
			return rw
		case *flushResponseWriter:
			return rw.responseWriter
		case interface{ Unwrap() http.ResponseWriter }:
			cur = rw.Unwrap()
		default:
			return nil
		}
	}
	return nil
}

func wrapResponseWriter(w http.ResponseWriter) (*responseWriter, http.ResponseWriter) {
	if existing := findResponseWriter(w); existing != nil {
		return existing, w
	}
	rw := &responseWriter{ResponseWriter: w, status: http.StatusOK}
	if _, ok := w.(http.Flusher); ok {
		return rw, &flushResponseWriter{responseWriter: rw}
	}
	return rw, rw
}

func Logger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw, ww := wrapResponseWriter(w)
		next.ServeHTTP(ww, r)
		logutil.Infof("%s %s %d %s %s %dB", r.Method, r.URL.Path, rw.status, time.Since(start).Round(time.Microsecond), GetRequestID(r.Context()), rw.bytes)
	})
}
