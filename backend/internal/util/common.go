package util

import "strings"

// Pick returns a when cond is true, otherwise b.
func Pick[T any](cond bool, a, b T) T {
	if cond {
		return a
	}
	return b
}

// FirstNonEmpty returns the first trimmed non-empty string in vals, or "".
func FirstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// DedupeStrings preserves order and removes duplicate strings.
func DedupeStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if _, dup := seen[v]; !dup {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out
}

// DedupeStringsBy normalizes each entry with norm (if non-nil), drops empty
// results, and deduplicates by keyFn(s) (or s itself if keyFn is nil).
func DedupeStringsBy(in []string, norm, keyFn func(string) string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		s := raw
		if norm != nil {
			s = norm(s)
		}
		if s == "" {
			continue
		}
		key := s
		if keyFn != nil {
			key = keyFn(s)
		}
		if _, dup := seen[key]; !dup {
			seen[key] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}
