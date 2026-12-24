package proto

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
)

// TransportCodec maps the encrypted envelope byte stream onto a legitimate
// HTTP content type and back.
type TransportCodec interface {
	ID() string
	ContentType() string
	Encode(envelope []byte) (contentType string, body []byte, err error)
	Decode(headers http.Header, body []byte) (envelope []byte, err error)
}

type rawCodec struct{}

func (rawCodec) ID() string          { return "raw" }
func (rawCodec) ContentType() string { return "application/octet-stream" }
func (rawCodec) Encode(env []byte) (string, []byte, error) {
	return "application/octet-stream", env, nil
}
func (rawCodec) Decode(_ http.Header, body []byte) ([]byte, error) {
	if len(body) == 0 {
		return nil, fmt.Errorf("empty body")
	}
	return body, nil
}

type jsonB64Codec struct{}

const codecDataField = "data"

func (jsonB64Codec) ID() string          { return "json_b64" }
func (jsonB64Codec) ContentType() string { return "application/json" }

func (jsonB64Codec) Encode(env []byte) (string, []byte, error) {
	payload := map[string]string{codecDataField: base64.RawURLEncoding.EncodeToString(env)}
	b, err := json.Marshal(payload)
	if err != nil {
		return "", nil, err
	}
	return "application/json", b, nil
}

func (jsonB64Codec) Decode(_ http.Header, body []byte) ([]byte, error) {
	var payload struct {
		Data string `json:"data"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode json_b64: %w", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("decode json_b64: trailing JSON content")
	}
	if payload.Data == "" {
		return nil, fmt.Errorf("decode json_b64: missing data field")
	}
	return decodeBase64URL(payload.Data)
}

type formB64Codec struct{}

func (formB64Codec) ID() string          { return "form_b64" }
func (formB64Codec) ContentType() string { return "application/x-www-form-urlencoded" }

func (formB64Codec) Encode(env []byte) (string, []byte, error) {
	vals := url.Values{}
	vals.Set(codecDataField, base64.RawURLEncoding.EncodeToString(env))
	return "application/x-www-form-urlencoded", []byte(vals.Encode()), nil
}

func (formB64Codec) Decode(_ http.Header, body []byte) ([]byte, error) {
	vals, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, fmt.Errorf("decode form_b64: %w", err)
	}
	if len(vals) != 1 || len(vals[codecDataField]) != 1 {
		return nil, fmt.Errorf("decode form_b64: body must contain exactly one %s field", codecDataField)
	}
	raw := vals.Get(codecDataField)
	if raw == "" {
		return nil, fmt.Errorf("decode form_b64: missing data field")
	}
	return decodeBase64URL(raw)
}

func decodeBase64URL(s string) ([]byte, error) {
	if s == "" {
		return nil, fmt.Errorf("empty base64url payload")
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("decode base64url (unpadded RFC 4648 §5): %w", err)
	}
	return b, nil
}

var codecRegistry = map[string]TransportCodec{
	"raw":      rawCodec{},
	"json_b64": jsonB64Codec{},
	"form_b64": formB64Codec{},
}

func CodecByID(id string) (TransportCodec, bool) {
	c, ok := codecRegistry[strings.TrimSpace(id)]
	return c, ok
}

func CodecIDs() []string { return []string{"raw", "json_b64", "form_b64"} }

func CodecForContentType(contentType string) (TransportCodec, error) {
	mt, _, err := mime.ParseMediaType(strings.TrimSpace(contentType))
	if err != nil {
		return nil, fmt.Errorf("invalid content type %q", contentType)
	}
	switch strings.ToLower(mt) {
	case "application/octet-stream":
		return rawCodec{}, nil
	case "application/json":
		return jsonB64Codec{}, nil
	case "application/x-www-form-urlencoded":
		return formB64Codec{}, nil
	default:
		return nil, fmt.Errorf("unsupported content type %q", mt)
	}
}

// SelectCodec resolves the codec for an incoming request given an optional
// listener lock. A locked codec requires a matching Content-Type.
func SelectCodec(lock string, headers http.Header) (TransportCodec, error) {
	if lock != "" && lock != "auto" {
		c, ok := CodecByID(lock)
		if !ok {
			return nil, fmt.Errorf("listener codec mode %q is invalid", lock)
		}
		ct := headers.Get("Content-Type")
		if ct != "" {
			matched, err := CodecForContentType(ct)
			if err != nil || matched.ID() != c.ID() {
				return nil, fmt.Errorf("request content type does not match locked codec %s", c.ID())
			}
		}
		return c, nil
	}
	return CodecForContentType(headers.Get("Content-Type"))
}

func ValidCodecMode(lock string) bool {
	if lock == "" || lock == "auto" {
		return true
	}
	_, ok := codecRegistry[lock]
	return ok
}
