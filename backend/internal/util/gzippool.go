package util

import (
	"compress/gzip"
	"io"
	"strings"
	"sync"
)

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, 4)
		return w
	},
}

// GetGzipWriter borrows a pooled level-4 gzip.Writer reset to w.
func GetGzipWriter(w io.Writer) *gzip.Writer {
	gz := gzipWriterPool.Get().(*gzip.Writer)
	gz.Reset(w)
	return gz
}

// PutGzipWriter detaches and returns a gzip.Writer to the shared pool.
func PutGzipWriter(gz *gzip.Writer) {
	if gz == nil {
		return
	}
	gz.Reset(io.Discard)
	gzipWriterPool.Put(gz)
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

func hasASCIISuffixFold(s, suffix string) bool {
	if len(s) < len(suffix) {
		return false
	}
	return hasASCIIPrefixFold(s[len(s)-len(suffix):], suffix)
}

// IsCompressibleContentType reports whether ct is a text/structured media type
// worth gzip-compressing. SSE streams (text/event-stream) are always excluded.
func IsCompressibleContentType(ct string) bool {
	if semi := strings.IndexByte(ct, ';'); semi >= 0 {
		ct = ct[:semi]
	}
	ct = trimSpaceASCII(ct)
	if ct == "" || strings.EqualFold(ct, "text/event-stream") {
		return false
	}
	return hasASCIIPrefixFold(ct, "text/") ||
		hasASCIIPrefixFold(ct, "application/json") ||
		hasASCIIPrefixFold(ct, "application/problem+json") ||
		hasASCIIPrefixFold(ct, "application/javascript") ||
		hasASCIIPrefixFold(ct, "application/x-javascript") ||
		hasASCIIPrefixFold(ct, "application/xml") ||
		hasASCIISuffixFold(ct, "+json") ||
		hasASCIISuffixFold(ct, "+xml")
}
