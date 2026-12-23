package redact

import (
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"regexp"
	"strings"
)

var (
	bearerRE   = regexp.MustCompile(`(?i)(Bearer\s+)([A-Za-z0-9._~+/=-]{6,})`)
	jwtRE      = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\b`)
	kvRE       = regexp.MustCompile(`(?i)\b([A-Za-z0-9_.\-]{1,64})(\s*[=:]\s*)([^&\r\n;,"'<>\[\]/]+)`)
	jsonPairRE = regexp.MustCompile(`(?i)"([^"\\\r\n]{1,64})"\s*:\s*"((?:\\.|[^"\\\r\n])+)"`)
	xmlTagRE   = regexp.MustCompile(`(?is)<([A-Za-z0-9_:-]{1,64})(?:\s[^>]*)?>([^<]+)</([A-Za-z0-9_:-]{1,64})>`)
)

// Options controls structured payload and inline secret redaction.
type Options struct {
	ExactKey          string   // Additional exact key to treat as sensitive (e.g. callback token param)
	ExactKeys         []string // Additional exact-only keys (e.g. entry-link query params like state/ref/id)
	ExtraKeys         []string // Operator-configured extra sensitive key names/substrings
	PathTokenPrefixes []string // Path prefixes whose immediately following segment is a token (e.g. "/sso/", "/c/")
	Strict            bool     // When true, all secrets use Placeholder ("[REDACTED:len=N]") instead of MaskValue
}

func isSensitiveOptionKey(key string, opts Options) bool {
	if IsCallbackSensitiveKey(key, opts.ExactKey, opts.ExtraKeys) {
		return true
	}
	if len(opts.ExactKeys) == 0 {
		return false
	}
	s := strings.ToLower(strings.TrimSpace(key))
	if s == "" {
		return false
	}
	for _, k := range opts.ExactKeys {
		if s == strings.ToLower(strings.TrimSpace(k)) {
			return true
		}
	}
	return false
}

func replaceAllSubmatchIndex(re *regexp.Regexp, s string, fn func(idx []int) (string, bool)) string {
	matches := re.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var sb strings.Builder
	wrote, last := false, 0
	for _, idx := range matches {
		rep, ok := fn(idx)
		if !ok {
			continue
		}
		if !wrote {
			sb.Grow(len(s))
			wrote = true
		}
		sb.WriteString(s[last:idx[0]])
		sb.WriteString(rep)
		last = idx[1]
	}
	if !wrote {
		return s
	}
	sb.WriteString(s[last:])
	return sb.String()
}

func containsBearerPrefix(s string) bool {
	for i := 0; i+6 <= len(s); i++ {
		if (s[i] == 'b' || s[i] == 'B') &&
			(s[i+1] == 'e' || s[i+1] == 'E') &&
			(s[i+2] == 'a' || s[i+2] == 'A') &&
			(s[i+3] == 'r' || s[i+3] == 'R') &&
			(s[i+4] == 'e' || s[i+4] == 'E') &&
			(s[i+5] == 'r' || s[i+5] == 'R') {
			return true
		}
	}
	return false
}

// ScrubInline redacts Bearer tokens, JWTs, sensitive JSON string pairs, XML tags,
// and plain key=value / key:value pairs inside unstructured text.
func ScrubInline(raw, scope string, opts Options, redactedSet map[string]bool) string {
	if raw == "" {
		return raw
	}
	mark := func(key string) {
		if redactedSet != nil {
			redactedSet[key] = true
		}
	}
	out := raw
	if containsBearerPrefix(out) {
		out = replaceAllSubmatchIndex(bearerRE, out, func(idx []int) (string, bool) {
			if len(idx) >= 6 && idx[2] >= 0 && idx[4] >= 0 {
				mark(scope + ":bearer")
				return out[idx[2]:idx[3]] + MaskSecret("bearer", out[idx[4]:idx[5]], opts.Strict), true
			}
			return "", false
		})
	}
	if strings.Contains(out, "eyJ") {
		out = jwtRE.ReplaceAllStringFunc(out, func(m string) string {
			mark(scope + ":jwt")
			return MaskSecret("jwt", m, opts.Strict)
		})
	}
	if strings.IndexByte(out, '"') >= 0 && strings.IndexByte(out, ':') >= 0 {
		cur := out
		out = replaceAllSubmatchIndex(jsonPairRE, cur, func(idx []int) (string, bool) {
			if len(idx) >= 6 && idx[2] >= 0 && idx[4] >= 0 {
				k := cur[idx[2]:idx[3]]
				if isSensitiveOptionKey(k, opts) {
					mark(scope + ":" + strings.ToLower(k))
					return fmt.Sprintf("%q:%q", k, MaskSecret(k, cur[idx[4]:idx[5]], opts.Strict)), true
				}
			}
			return "", false
		})
	}
	if strings.IndexByte(out, '<') >= 0 && strings.IndexByte(out, '>') >= 0 {
		cur := out
		out = replaceAllSubmatchIndex(xmlTagRE, cur, func(idx []int) (string, bool) {
			if len(idx) >= 8 && idx[2] >= 0 && idx[4] >= 0 && idx[6] >= 0 {
				openTag, val, closeTag := cur[idx[2]:idx[3]], cur[idx[4]:idx[5]], cur[idx[6]:idx[7]]
				if strings.EqualFold(openTag, closeTag) && isSensitiveOptionKey(openTag, opts) {
					mark(scope + ":" + strings.ToLower(openTag))
					return "<" + openTag + ">" + MaskSecret(openTag, val, opts.Strict) + "</" + closeTag + ">", true
				}
			}
			return "", false
		})
	}
	if strings.IndexByte(out, '=') >= 0 || strings.IndexByte(out, ':') >= 0 {
		cur := out
		out = replaceAllSubmatchIndex(kvRE, cur, func(idx []int) (string, bool) {
			if len(idx) >= 8 && idx[2] >= 0 && idx[4] >= 0 && idx[6] >= 0 {
				k, sep, v := cur[idx[2]:idx[3]], cur[idx[4]:idx[5]], cur[idx[6]:idx[7]]
				if isSensitiveOptionKey(k, opts) {
					mark(scope + ":" + strings.ToLower(k))
					return k + sep + MaskSecret(k, v, opts.Strict), true
				}
			}
			return "", false
		})
	}
	return out
}

// ScrubReferer removes credentials from URL userinfo, redacts sensitive query
// parameters, and scrubs inline Bearer/JWT/KV tokens from an HTTP Referer value.
func ScrubReferer(raw string, opts Options, redactedSet map[string]bool) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ScrubInline(raw, "referer", opts, redactedSet)
	}
	if u.User != nil {
		u.User = url.User("REDACTED")
		if redactedSet != nil {
			redactedSet["referer:userinfo"] = true
		}
	}
	if u.Path != "" {
		u.Path = ScrubPath(u.Path, "referer", opts, redactedSet)
		u.RawPath = ""
	}
	if u.Fragment != "" {
		u.Fragment = ScrubInline(u.Fragment, "referer", opts, redactedSet)
		u.RawFragment = ""
	}
	if u.RawQuery != "" {
		q, qerr := url.ParseQuery(u.RawQuery)
		if qerr == nil {
			for k, vals := range q {
				sens := isSensitiveOptionKey(k, opts)
				for i, v := range vals {
					if v == "" {
						continue
					}
					if sens {
						vals[i] = MaskSecret(k, v, opts.Strict)
						if redactedSet != nil {
							redactedSet["referer:"+k] = true
						}
					} else {
						vals[i] = ScrubInline(v, "referer", opts, redactedSet)
					}
				}
				q[k] = vals
			}
			u.RawQuery = q.Encode()
		} else {
			u.RawQuery = scrubLooseFormPairs(u.RawQuery, "referer", opts, redactedSet)
		}
	}
	return u.String()
}

// ScrubPath scrubs inline secrets (Bearer/JWT/KV pairs) and token path segments
// (configured PathTokenPrefixes and high-entropy token segments) from a URL path.
func ScrubPath(path, scope string, opts Options, redactedSet map[string]bool) string {
	if path == "" || path == "/" {
		return path
	}
	if scope == "" {
		scope = "path"
	}
	return scrubPathTokens(ScrubInline(path, scope, opts, redactedSet), scope, opts, redactedSet)
}

func isTokenLikePathSeg(seg string) bool {
	if len(seg) < 16 || len(seg) > 64 {
		return false
	}
	hasAlpha, hasDigit := false, false
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		switch {
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
			hasAlpha = true
		case c >= '0' && c <= '9':
			hasDigit = true
		default:
			return false
		}
	}
	return hasAlpha && hasDigit
}

func scrubPathTokens(path, scope string, opts Options, redactedSet map[string]bool) string {
	if path == "" || path == "/" {
		return path
	}
	segs := strings.Split(path, "/")
	changed := false
	markRedacted := func(idx int) {
		seg := segs[idx]
		if seg == "" || IsRedactedPlaceholder(seg) {
			return
		}
		segs[idx] = MaskSecret("token", seg, opts.Strict)
		changed = true
		if redactedSet != nil {
			redactedSet[scope+":path_token"] = true
		}
	}
	if len(opts.PathTokenPrefixes) > 0 && len(segs) >= 3 && segs[0] == "" {
		for _, rawPfx := range opts.PathTokenPrefixes {
			trimmed := strings.Trim(strings.TrimSpace(rawPfx), "/")
			if trimmed == "" {
				continue
			}
			pfxSegs := strings.Split(trimmed, "/")
			tokIdx := 1 + len(pfxSegs)
			if tokIdx >= len(segs) {
				continue
			}
			match := true
			for j, ps := range pfxSegs {
				if !strings.EqualFold(segs[1+j], ps) {
					match = false
					break
				}
			}
			if match && segs[tokIdx] != "" {
				markRedacted(tokIdx)
			}
		}
	}
	for i, seg := range segs {
		if isTokenLikePathSeg(seg) {
			markRedacted(i)
		}
	}
	if !changed {
		return path
	}
	return strings.Join(segs, "/")
}

func scrubLooseFormPairs(raw, scope string, opts Options, redactedSet map[string]bool) string {
	parts := strings.Split(raw, "&")
	for i, part := range parts {
		k, v, hasEq := strings.Cut(part, "=")
		if !hasEq || v == "" {
			parts[i] = ScrubInline(part, scope, opts, redactedSet)
			continue
		}
		decodedKey := k
		if dk, err := url.QueryUnescape(k); err == nil {
			decodedKey = dk
		}
		if isSensitiveOptionKey(decodedKey, opts) {
			decodedVal := v
			if dv, err := url.QueryUnescape(v); err == nil {
				decodedVal = dv
			}
			if redactedSet != nil {
				redactedSet[scope+":"+decodedKey] = true
			}
			parts[i] = k + "=" + MaskSecret(decodedKey, decodedVal, opts.Strict)
		} else {
			parts[i] = k + "=" + ScrubInline(v, scope, opts, redactedSet)
		}
	}
	return strings.Join(parts, "&")
}

func redactURLValues(values url.Values, scope, keyPrefix string, opts Options, redactedSet map[string]bool) map[string]any {
	out := make(map[string]any, len(values))
	for k, vals := range values {
		sens := isSensitiveOptionKey(k, opts)
		maskFn := func(v string) string {
			if sens && v != "" {
				if redactedSet != nil {
					redactedSet[keyPrefix+k] = true
				}
				return MaskSecret(k, v, opts.Strict)
			}
			return ScrubInline(v, scope, opts, redactedSet)
		}
		if len(vals) == 1 {
			out[k] = maskFn(vals[0])
		} else {
			arr := make([]string, len(vals))
			for i, v := range vals {
				arr[i] = maskFn(v)
			}
			out[k] = arr
		}
	}
	return out
}

// RedactQueryValues redacts sensitive query parameters and scrubs inline secrets
// inside non-sensitive values, returning a JSON-ready map.
func RedactQueryValues(query url.Values, opts Options, redactedSet map[string]bool) map[string]any {
	return redactURLValues(query, "query", "", opts, redactedSet)
}

// RedactJSONValue recursively walks parsed JSON objects, arrays, and string leaves
// to redact sensitive keys and inline secrets.
func RedactJSONValue(v any, opts Options, redactedSet map[string]bool) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if isSensitiveOptionKey(k, opts) {
				switch sv := val.(type) {
				case string:
					if sv != "" {
						out[k] = MaskSecret(k, sv, opts.Strict)
						if redactedSet != nil {
							redactedSet["body:"+k] = true
						}
					} else {
						out[k] = ""
					}
				case nil:
					out[k] = nil
				default:
					b, _ := json.Marshal(sv)
					out[k] = MaskSecret(k, string(b), opts.Strict)
					if redactedSet != nil {
						redactedSet["body:"+k] = true
					}
				}
			} else {
				out[k] = RedactJSONValue(val, opts, redactedSet)
			}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = RedactJSONValue(elem, opts, redactedSet)
		}
		return out
	case string:
		return ScrubInline(x, "body", opts, redactedSet)
	default:
		return v
	}
}

// RedactBody parses and redacts JSON, x-www-form-urlencoded, multipart/form-data,
// XML, and plain-text request bodies.
func RedactBody(raw, contentType string, opts Options, redactedSet map[string]bool) string {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	trimmed := strings.TrimSpace(raw)
	if strings.Contains(ct, "json") || strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		var parsed any
		if json.Unmarshal([]byte(trimmed), &parsed) == nil {
			redacted := RedactJSONValue(parsed, opts, redactedSet)
			if b, err := json.Marshal(redacted); err == nil {
				return string(b)
			}
		}
	}
	if strings.Contains(ct, "application/x-www-form-urlencoded") {
		if vals, err := url.ParseQuery(trimmed); err == nil && len(vals) > 0 {
			out := redactURLValues(vals, "body", "body:", opts, redactedSet)
			if b, err := json.Marshal(out); err == nil {
				return string(b)
			}
		} else if trimmed != "" {
			return scrubLooseFormPairs(trimmed, "body", opts, redactedSet)
		}
	}
	if strings.Contains(ct, "multipart/form-data") {
		if _, params, err := mime.ParseMediaType(contentType); err == nil && params["boundary"] != "" {
			mr := multipart.NewReader(strings.NewReader(raw), params["boundary"])
			out := make(map[string]any)
			for i := 0; i < 64; i++ {
				part, perr := mr.NextPart()
				if perr != nil {
					break
				}
				name := strings.TrimSpace(part.FormName())
				valBytes, _ := io.ReadAll(io.LimitReader(part, 8192))
				_ = part.Close()
				if name == "" {
					continue
				}
				if fn := part.FileName(); fn != "" {
					out[name] = fmt.Sprintf("[file:%s (%d bytes)]", fn, len(valBytes))
					continue
				}
				v := string(valBytes)
				if isSensitiveOptionKey(name, opts) && v != "" {
					if redactedSet != nil {
						redactedSet["body:"+name] = true
					}
					out[name] = MaskSecret(name, v, opts.Strict)
				} else {
					out[name] = ScrubInline(v, "body", opts, redactedSet)
				}
			}
			if len(out) > 0 {
				if b, err := json.Marshal(out); err == nil {
					return string(b)
				}
			}
		}
	}
	return ScrubInline(raw, "body", opts, redactedSet)
}
