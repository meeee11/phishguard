package model

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
)

func ContentSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// JSONChange is a field-level structured difference entry.
type JSONChange struct {
	Op   string `json:"op"`   // add | remove | replace
	Path string `json:"path"` // JSON Pointer
	From any    `json:"from,omitempty"`
	To   any    `json:"to,omitempty"`
}

// DiffJSON produces a deterministic, field-level JSON Patch-style diff.
func DiffJSON(from, to []byte) ([]JSONChange, error) {
	var a, b any
	if len(bytes.TrimSpace(from)) > 0 {
		if err := json.Unmarshal(from, &a); err != nil {
			return nil, fmt.Errorf("parse left side: %w", err)
		}
	}
	if len(bytes.TrimSpace(to)) > 0 {
		if err := json.Unmarshal(to, &b); err != nil {
			return nil, fmt.Errorf("parse right side: %w", err)
		}
	}
	var changes []JSONChange
	diffValue("", a, b, &changes)
	return changes, nil
}

func escapePointer(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '~':
			out = append(out, '~', '0')
		case '/':
			out = append(out, '~', '1')
		default:
			out = append(out, s[i])
		}
	}
	return string(out)
}

func diffValue(path string, a, b any, out *[]JSONChange) {
	if a == nil && b != nil {
		*out = append(*out, JSONChange{Op: "add", Path: path, To: b})
		return
	}
	if a != nil && b == nil {
		*out = append(*out, JSONChange{Op: "remove", Path: path, From: a})
		return
	}
	if a == nil && b == nil {
		return
	}
	am, aIsMap := a.(map[string]any)
	bm, bIsMap := b.(map[string]any)
	if aIsMap && bIsMap {
		keys := make([]string, 0, len(am)+len(bm))
		seen := map[string]bool{}
		for k := range am {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
		for k := range bm {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			av, aok := am[k]
			bv, bok := bm[k]
			child := path + "/" + escapePointer(k)
			if !aok {
				*out = append(*out, JSONChange{Op: "add", Path: child, To: bv})
				continue
			}
			if !bok {
				*out = append(*out, JSONChange{Op: "remove", Path: child, From: av})
				continue
			}
			diffValue(child, av, bv, out)
		}
		return
	}
	as, aIsArr := a.([]any)
	bs, bIsArr := b.([]any)
	if aIsArr && bIsArr {
		n := len(as)
		if len(bs) > n {
			n = len(bs)
		}
		for i := 0; i < n; i++ {
			child := path + "/" + strconv.Itoa(i)
			if i >= len(as) {
				*out = append(*out, JSONChange{Op: "add", Path: child, To: bs[i]})
				continue
			}
			if i >= len(bs) {
				*out = append(*out, JSONChange{Op: "remove", Path: child, From: as[i]})
				continue
			}
			diffValue(child, as[i], bs[i], out)
		}
		return
	}
	ab, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	if !bytes.Equal(ab, bb) {
		*out = append(*out, JSONChange{Op: "replace", Path: path, From: a, To: b})
	}
}
