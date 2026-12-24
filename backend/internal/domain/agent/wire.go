package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

var fieldRefRE = regexp.MustCompile(`^\$field\(\s*([A-Za-z_][A-Za-z0-9_-]*)\.([A-Za-z_][A-Za-z0-9_-]*)\s*\)$`)

// FieldRef identifies an instance field referenced from a wire layout.
type FieldRef struct {
	Instance string
	Field    string
}

// ParseFieldRef parses "$field(instance.field)".
func ParseFieldRef(s string) (FieldRef, bool) {
	m := fieldRefRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return FieldRef{}, false
	}
	return FieldRef{Instance: m[1], Field: m[2]}, true
}

func isSpecialRef(s string) bool {
	switch strings.TrimSpace(s) {
	case "$records", "$now", "$target_label", "$payload_id", "$run_id":
		return true
	}
	return false
}

type fieldTypeLookup func(instance, field string) (FieldSpec, bool)

// ValidateWireLayout validates a declarative layout against the selected
// module instances and selected fields.
func ValidateWireLayout(w WireProfile, modules []ModuleInstance, lookup fieldTypeLookup) error {
	switch w.Transport {
	case "", "https_post":
	default:
		return fmt.Errorf("unsupported wire transport %q", w.Transport)
	}
	switch w.BodyFormat {
	case "json", "form", "ndjson", "multipart":
	default:
		return fmt.Errorf("unsupported wire body_format %q", w.BodyFormat)
	}
	if strings.ContainsAny(w.UserAgent, "\r\n") {
		return fmt.Errorf("wire user_agent contains invalid characters")
	}
	if strings.ContainsAny(w.ContentType, "\r\n") {
		return fmt.Errorf("wire content_type contains invalid characters")
	}
	for k, v := range w.Headers {
		if strings.TrimSpace(k) == "" || strings.ContainsAny(k, ":\r\n \t") {
			return fmt.Errorf("wire header name %q is invalid", k)
		}
		if strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("wire header %q contains invalid characters", k)
		}
	}
	if w.BodyFormat == "multipart" {
		if w.ContentType == "" {
			return fmt.Errorf("multipart body requires content_type with boundary")
		}
		mt, params, err := mime.ParseMediaType(w.ContentType)
		if err != nil || !strings.HasPrefix(mt, "multipart/") || strings.TrimSpace(params["boundary"]) == "" {
			return fmt.Errorf("multipart content_type must include a valid boundary")
		}
	}
	if w.Artifacts.Mode != "" && w.Artifacts.Mode != "separate" && w.Artifacts.Mode != "multipart" {
		return fmt.Errorf("unsupported wire artifacts mode %q", w.Artifacts.Mode)
	}
	if w.BodyFormat != "multipart" && w.Artifacts.Mode == "multipart" {
		return fmt.Errorf("artifacts.mode=multipart requires body_format=multipart")
	}
	if w.Method != "" && !strings.EqualFold(w.Method, "POST") && !strings.EqualFold(w.Method, "PUT") {
		return fmt.Errorf("wire method must be POST or PUT")
	}
	if strings.ContainsAny(w.Path, "\r\n") {
		return fmt.Errorf("wire path contains invalid characters")
	}
	layout := bytes.TrimSpace(w.Layout)
	if len(layout) == 0 || string(layout) == "null" {
		return fmt.Errorf("wire layout is required")
	}
	var root any
	dec := json.NewDecoder(bytes.NewReader(layout))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return fmt.Errorf("parse wire layout: %w", err)
	}
	if w.BodyFormat == "form" || w.BodyFormat == "multipart" {
		m, ok := root.(map[string]any)
		if !ok {
			return fmt.Errorf("wire body_format %s requires an object layout", w.BodyFormat)
		}
		for k, v := range m {
			if _, ok := v.(string); !ok {
				return fmt.Errorf("wire layout %s value must be a string for body_format %s", k, w.BodyFormat)
			}
		}
	}
	instances := make(map[string]ModuleInstance, len(modules))
	for _, m := range modules {
		instances[m.ID] = m
	}
	refs := 0
	var walk func(node any, path string) error
	walk = func(node any, path string) error {
		switch v := node.(type) {
		case string:
			if ref, ok := ParseFieldRef(v); ok {
				refs++
				if _, exists := instances[ref.Instance]; !exists {
					return fmt.Errorf("wire layout %s references unknown module instance %q", path, ref.Instance)
				}
				if _, ok := lookup(ref.Instance, ref.Field); !ok {
					return fmt.Errorf("wire layout %s references unknown field %s.%s", path, ref.Instance, ref.Field)
				}
				return nil
			}
			if strings.HasPrefix(strings.TrimSpace(v), "$field(") {
				return fmt.Errorf("wire layout %s has malformed field reference %q", path, v)
			}
			if strings.HasPrefix(strings.TrimSpace(v), "$") && !isSpecialRef(v) {
				return fmt.Errorf("wire layout %s uses unknown directive %q", path, v)
			}
		case map[string]any:
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if err := walk(v[k], path+"."+k); err != nil {
					return err
				}
			}
		case []any:
			if w.BodyFormat == "ndjson" {
				return fmt.Errorf("wire layout arrays are not supported for ndjson")
			}
			for i, item := range v {
				if err := walk(item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
		case nil, bool, json.Number:
		default:
			return fmt.Errorf("wire layout %s contains unsupported value", path)
		}
		return nil
	}
	if err := walk(root, "$"); err != nil {
		return err
	}
	if refs == 0 && len(modules) > 0 {
		if !layoutContainsDirective(layout, "$records") {
			return fmt.Errorf("wire layout must reference at least one $field(...) or $records")
		}
	}
	return nil
}

func layoutContainsDirective(raw []byte, directive string) bool {
	var root any
	if json.Unmarshal(raw, &root) != nil {
		return false
	}
	var found bool
	var walk func(any)
	walk = func(n any) {
		if found {
			return
		}
		switch v := n.(type) {
		case string:
			if strings.TrimSpace(v) == directive {
				found = true
			}
		case map[string]any:
			for _, x := range v {
				walk(x)
			}
		case []any:
			for _, x := range v {
				walk(x)
			}
		}
	}
	walk(root)
	return found
}

// WireRecord is the framework-neutral record shape emitted by $records.
type WireRecord struct {
	Module string         `json:"module"`
	Type   string         `json:"type"`
	Fields map[string]any `json:"fields"`
}

type WireArtifact struct {
	Category string
	Name     string
	Data     []byte
}

type DecodedWire struct {
	Fields    map[string]any // "instance.field" -> value
	Records   []WireRecord
	Artifacts []WireArtifact
}

// DecodeWireBody decodes a custom business body according to the wire profile
// snapshot. contentType is used to obtain the multipart boundary.
func DecodeWireBody(w WireProfile, contentType string, body []byte) (*DecodedWire, error) {
	out := &DecodedWire{Fields: map[string]any{}}
	layout, err := parseLayout(w.Layout)
	if err != nil {
		return nil, err
	}
	switch w.BodyFormat {
	case "json":
		var root any
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		if err := dec.Decode(&root); err != nil {
			return nil, fmt.Errorf("decode json body: %w", err)
		}
		if err := walkWireJSON(layout, root, out); err != nil {
			return nil, err
		}
	case "form":
		values, err := url.ParseQuery(string(body))
		if err != nil {
			return nil, fmt.Errorf("decode form body: %w", err)
		}
		if err := walkWireForm(layout, values, out); err != nil {
			return nil, err
		}
	case "ndjson":
		lines := bytes.Split(bytes.TrimSpace(body), []byte("\n"))
		for i, line := range lines {
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				continue
			}
			var root any
			dec := json.NewDecoder(bytes.NewReader(line))
			dec.UseNumber()
			if err := dec.Decode(&root); err != nil {
				return nil, fmt.Errorf("decode ndjson line %d: %w", i+1, err)
			}
			if err := walkWireJSON(layout, root, out); err != nil {
				return nil, fmt.Errorf("decode ndjson line %d: %w", i+1, err)
			}
		}
	case "multipart":
		mediaType, params, err := mime.ParseMediaType(contentType)
		if err != nil || !strings.HasPrefix(mediaType, "multipart/") || params["boundary"] == "" {
			return nil, fmt.Errorf("invalid multipart content type %q", contentType)
		}
		mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		values := url.Values{}
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("read multipart part: %w", err)
			}
			data, rerr := io.ReadAll(io.LimitReader(part, 32<<20))
			_ = part.Close()
			if rerr != nil {
				return nil, rerr
			}
			name := part.FormName()
			filename := part.FileName()
			if filename != "" || strings.HasPrefix(name, "artifact:") {
				cat := "evidence"
				if strings.HasPrefix(name, "artifact:") {
					cat = strings.TrimPrefix(name, "artifact:")
				}
				if filename == "" {
					filename = "artifact.bin"
				}
				out.Artifacts = append(out.Artifacts, WireArtifact{Category: cat, Name: filename, Data: data})
				continue
			}
			values.Add(name, string(data))
		}
		if err := walkWireForm(layout, values, out); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unsupported wire body format %q", w.BodyFormat)
	}
	return out, nil
}

func parseLayout(raw json.RawMessage) (any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("wire layout is empty")
	}
	var root any
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("parse wire layout: %w", err)
	}
	return root, nil
}

func walkWireJSON(layout, body any, out *DecodedWire) error {
	switch l := layout.(type) {
	case string:
		return applyDirective(l, body, out)
	case map[string]any:
		bm, ok := body.(map[string]any)
		if !ok {
			return fmt.Errorf("wire body is not an object")
		}
		keys := make([]string, 0, len(l))
		for k := range l {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			val, exists := bm[k]
			if !exists {
				// Optional fields may be omitted by custom clients. Directives
				// that are absent simply produce no observation value.
				if _, isMap := l[k].(map[string]any); isMap {
					// Nested object mismatch is still tolerated if absent.
				}
				continue
			}
			if err := walkWireJSON(l[k], val, out); err != nil {
				return fmt.Errorf("wire path %s: %w", k, err)
			}
		}
		return nil
	case []any:
		ba, ok := body.([]any)
		if !ok {
			return fmt.Errorf("wire layout expects array")
		}
		if len(l) == 1 {
			for i, item := range ba {
				if err := walkWireJSON(l[0], item, out); err != nil {
					return fmt.Errorf("wire array[%d]: %w", i, err)
				}
			}
			return nil
		}
		for i := 0; i < len(l) && i < len(ba); i++ {
			if err := walkWireJSON(l[i], ba[i], out); err != nil {
				return fmt.Errorf("wire array[%d]: %w", i, err)
			}
		}
		return nil
	case nil:
		return nil
	default:
		return nil
	}
}

func applyDirective(directive string, value any, out *DecodedWire) error {
	s := strings.TrimSpace(directive)
	if ref, ok := ParseFieldRef(s); ok {
		out.Fields[ref.Instance+"."+ref.Field] = value
		return nil
	}
	switch s {
	case "$records":
		records, err := parseWireRecords(value)
		if err != nil {
			return err
		}
		out.Records = append(out.Records, records...)
	case "$now", "$target_label", "$payload_id", "$run_id":
		return nil
	default:
		// Literal constants in the layout are not decoded.
	}
	return nil
}

func parseWireRecords(value any) ([]WireRecord, error) {
	arr, ok := value.([]any)
	if !ok {
		// A single record object is accepted too.
		rec, err := parseWireRecord(value)
		if err != nil {
			return nil, err
		}
		return []WireRecord{rec}, nil
	}
	out := make([]WireRecord, 0, len(arr))
	for i, item := range arr {
		rec, err := parseWireRecord(item)
		if err != nil {
			return nil, fmt.Errorf("$records[%d]: %w", i, err)
		}
		out = append(out, rec)
	}
	return out, nil
}

func parseWireRecord(value any) (WireRecord, error) {
	m, ok := value.(map[string]any)
	if !ok {
		return WireRecord{}, fmt.Errorf("$records item is not an object")
	}
	rec := WireRecord{}
	if v, ok := m["module"].(string); ok {
		rec.Module = v
	}
	if v, ok := m["type"].(string); ok {
		rec.Type = v
	}
	fields := map[string]any{}
	if fm, ok := m["fields"].(map[string]any); ok {
		for k, v := range fm {
			fields[k] = v
		}
	} else {
		// Accept flat record objects: all keys except module/type are fields.
		for k, v := range m {
			if k == "module" || k == "type" || k == "kind" {
				continue
			}
			fields[k] = v
		}
		if rec.Module == "" {
			if kind, ok := m["kind"].(string); ok {
				rec.Module = kind
			}
		}
	}
	rec.Fields = fields
	if rec.Module == "" && rec.Type != "" {
		rec.Module = rec.Type
	}
	return rec, nil
}

func walkWireForm(layout any, values url.Values, out *DecodedWire) error {
	switch l := layout.(type) {
	case string:
		if _, ok := ParseFieldRef(l); !ok {
			if strings.TrimSpace(l) == "$records" {
				if raw := values.Get("$records"); raw != "" {
					var v any
					dec := json.NewDecoder(strings.NewReader(raw))
					dec.UseNumber()
					if err := dec.Decode(&v); err != nil {
						return fmt.Errorf("decode $records form value: %w", err)
					}
					return applyDirective(l, v, out)
				}
			}
			return nil
		}
		return nil
	case map[string]any:
		keys := make([]string, 0, len(l))
		for k := range l {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			switch v := l[key].(type) {
			case string:
				if ref, ok := ParseFieldRef(v); ok {
					if vals, exists := values[key]; exists && len(vals) > 0 {
						out.Fields[ref.Instance+"."+ref.Field] = vals[0]
					}
					continue
				}
				if strings.TrimSpace(v) == "$records" {
					if raw := values.Get(key); raw != "" {
						var parsed any
						dec := json.NewDecoder(strings.NewReader(raw))
						dec.UseNumber()
						if err := dec.Decode(&parsed); err != nil {
							return fmt.Errorf("decode %s records: %w", key, err)
						}
						if err := applyDirective(v, parsed, out); err != nil {
							return err
						}
					}
				}
			case map[string]any, []any:
				return fmt.Errorf("nested wire layout is not supported for form/multipart at %s", key)
			}
		}
		return nil
	default:
		return fmt.Errorf("form wire layout must be an object")
	}
}

// EncodeWireBody encodes events according to a wire profile. It is used by
// contract tests and by simulated clients; the real C++ runtime mirrors this
// encoding.
func EncodeWireBody(w WireProfile, fields map[string]any, records []WireRecord, meta map[string]string) (body []byte, contentType string, err error) {
	layout, err := parseLayout(w.Layout)
	if err != nil {
		return nil, "", err
	}
	contentType = w.ContentType
	switch w.BodyFormat {
	case "json":
		built := buildJSONLayout(layout, fields, records, meta)
		b, err := json.Marshal(built)
		if err != nil {
			return nil, "", err
		}
		if contentType == "" {
			contentType = "application/json"
		}
		return b, contentType, nil
	case "form":
		vals := url.Values{}
		if err := buildFormLayout(layout, fields, records, meta, vals); err != nil {
			return nil, "", err
		}
		if contentType == "" {
			contentType = "application/x-www-form-urlencoded"
		}
		return []byte(vals.Encode()), contentType, nil
	case "ndjson":
		var buf bytes.Buffer
		if len(records) == 0 {
			records = []WireRecord{{Module: "_", Fields: recordsFields(fields)}}
		}
		for i, rec := range records {
			line := buildNDJSONLine(layout, fields, rec, meta)
			b, err := json.Marshal(line)
			if err != nil {
				return nil, "", err
			}
			if i > 0 {
				buf.WriteByte('\n')
			}
			buf.Write(b)
		}
		if contentType == "" {
			contentType = "application/x-ndjson"
		}
		return buf.Bytes(), contentType, nil
	case "multipart":
		return nil, "", fmt.Errorf("multipart encoding is runtime-only; use DecodeWireBody to read")
	default:
		return nil, "", fmt.Errorf("unsupported wire body format %q", w.BodyFormat)
	}
}

func recordsFields(fields map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range fields {
		if idx := strings.IndexByte(k, '.'); idx >= 0 {
			out[k[idx+1:]] = v
		}
	}
	return out
}

func buildJSONLayout(layout any, fields map[string]any, records []WireRecord, meta map[string]string) any {
	switch l := layout.(type) {
	case string:
		s := strings.TrimSpace(l)
		if ref, ok := ParseFieldRef(s); ok {
			if v, exists := fields[ref.Instance+"."+ref.Field]; exists {
				return v
			}
			return nil
		}
		switch s {
		case "$records":
			return encodeRecords(records)
		case "$now":
			return meta["now"]
		case "$target_label":
			return meta["target_label"]
		case "$payload_id":
			return meta["payload_id"]
		case "$run_id":
			return meta["run_id"]
		default:
			return l
		}
	case map[string]any:
		out := make(map[string]any, len(l))
		for k, v := range l {
			out[k] = buildJSONLayout(v, fields, records, meta)
		}
		return out
	case []any:
		out := make([]any, len(l))
		for i, v := range l {
			out[i] = buildJSONLayout(v, fields, records, meta)
		}
		return out
	default:
		return l
	}
}

func encodeRecords(records []WireRecord) []any {
	out := make([]any, 0, len(records))
	for _, rec := range records {
		fields := rec.Fields
		if fields == nil {
			fields = map[string]any{}
		}
		out = append(out, map[string]any{"module": rec.Module, "type": rec.Type, "fields": fields})
	}
	return out
}

func buildFormLayout(layout any, fields map[string]any, records []WireRecord, meta map[string]string, vals url.Values) error {
	m, ok := layout.(map[string]any)
	if !ok {
		return fmt.Errorf("form wire layout must be an object")
	}
	for k, v := range m {
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("form wire layout value for %s must be a string", k)
		}
		if ref, ok := ParseFieldRef(s); ok {
			if fv, exists := fields[ref.Instance+"."+ref.Field]; exists {
				vals.Set(k, fmt.Sprint(fv))
			}
			continue
		}
		switch strings.TrimSpace(s) {
		case "$records":
			b, _ := json.Marshal(encodeRecords(records))
			vals.Set(k, string(b))
		case "$now":
			vals.Set(k, meta["now"])
		case "$target_label":
			vals.Set(k, meta["target_label"])
		case "$payload_id":
			vals.Set(k, meta["payload_id"])
		case "$run_id":
			vals.Set(k, meta["run_id"])
		default:
			vals.Set(k, s)
		}
	}
	return nil
}

func buildNDJSONLine(layout any, fields map[string]any, rec WireRecord, meta map[string]string) any {
	if m, ok := layout.(map[string]any); ok {
		out := make(map[string]any, len(m))
		for k, v := range m {
			if s, ok := v.(string); ok {
				if ref, ok := ParseFieldRef(s); ok {
					if ref.Instance == rec.Module {
						if fv, exists := rec.Fields[ref.Field]; exists {
							out[k] = fv
							continue
						}
					}
					if fv, exists := fields[ref.Instance+"."+ref.Field]; exists {
						out[k] = fv
						continue
					}
					out[k] = nil
					continue
				}
			}
			out[k] = buildJSONLayout(v, fields, []WireRecord{rec}, meta)
		}
		return out
	}
	return buildJSONLayout(layout, fields, []WireRecord{rec}, meta)
}
