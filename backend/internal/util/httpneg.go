package util

import (
	"net/http"
	"strconv"
	"strings"
)

// AcceptsEncoding reports whether an HTTP Accept-Encoding header value permits
// the given content coding with a positive q-value (default q=1.0).
func AcceptsEncoding(header, encoding string) bool {
	if header == "" || encoding == "" {
		return false
	}
	if strings.EqualFold(encoding, "gzip") {
		switch header {
		case "gzip", "gzip, deflate", "gzip, deflate, br", "gzip, deflate, br, zstd":
			return true
		}
	}
	for part := range strings.SplitSeq(header, ",") {
		enc, params, hasParams := strings.Cut(strings.TrimSpace(part), ";")
		enc = strings.TrimSpace(enc)
		if !strings.EqualFold(enc, encoding) && !(strings.EqualFold(encoding, "gzip") && strings.EqualFold(enc, "x-gzip")) {
			continue
		}
		if hasParams {
			for p := range strings.SplitSeq(params, ";") {
				p = strings.TrimSpace(p)
				if len(p) >= 2 && (p[0] == 'q' || p[0] == 'Q') && p[1] == '=' {
					q, err := strconv.ParseFloat(strings.TrimSpace(p[2:]), 64)
					return err == nil && q > 0 && q <= 1
				}
			}
		}
		return true
	}
	return false
}

// RequestAcceptsGzip reports whether r accepts gzip responses across all Accept-Encoding header lines.
func RequestAcceptsGzip(r *http.Request) bool {
	if r == nil {
		return false
	}
	for _, ae := range r.Header["Accept-Encoding"] {
		if AcceptsEncoding(ae, "gzip") {
			return true
		}
	}
	return false
}

// ETagMatches reports whether an If-None-Match header matches etag (supporting weak W/ prefixes and "*").
func ETagMatches(ifNoneMatch, etag string) bool {
	if ifNoneMatch == "" || etag == "" {
		return false
	}
	for part := range strings.SplitSeq(ifNoneMatch, ",") {
		tag := strings.TrimPrefix(strings.TrimSpace(part), "W/")
		if tag == "*" || tag == etag {
			return true
		}
	}
	return false
}
