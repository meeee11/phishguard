package dto

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"phishguard/pkg/i18n"
	"phishguard/pkg/validator"
)

type JSONText string

func (j *JSONText) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return errors.New("explicit null is not allowed")
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*j = JSONText(s)
		return nil
	}
	if trimmed[0] == '{' || trimmed[0] == '[' {
		var buf bytes.Buffer
		if err := json.Compact(&buf, trimmed); err != nil {
			return err
		}
		*j = JSONText(buf.String())
		return nil
	}
	return errors.New("expected JSON string, object, or array")
}

func setPtr[T any](dst, src *T) {
	if src != nil {
		*dst = *src
	}
}

func setTrim(dst, src *string) {
	if src != nil {
		*dst = strings.TrimSpace(*src)
	}
}

func setJSONText(dst *string, src *JSONText) {
	if src != nil {
		*dst = string(*src)
	}
}

func mapSlice[A, B any](in []A, fn func(A) B) []B {
	out := make([]B, 0, len(in))
	for _, item := range in {
		out = append(out, fn(item))
	}
	return out
}

func valErr(ctx context.Context, v *validator.Validator, field, key string) {
	v.Custom(field, func() string { return i18n.T(ctx, key) })
}

func valName(v *validator.Validator, name string, maxLen int) {
	v.Required("name", name)
	if maxLen > 0 {
		v.MaxLength("name", name, maxLen)
	}
	v.NoGarbledText("name", name)
}

func valOptName(v *validator.Validator, p *string, maxLen int) {
	if p != nil {
		valName(v, *p, maxLen)
	}
}

func valOptMax(v *validator.Validator, field string, p *string, maxLen int) {
	if p != nil {
		v.MaxLength(field, *p, maxLen)
	}
}

func valOptReq(v *validator.Validator, field string, p *string) {
	if p != nil {
		v.Required(field, *p)
	}
}

func valOptOneOf(v *validator.Validator, field string, p *string, vals ...string) {
	if p != nil {
		v.OneOf(field, *p, vals...)
	}
}

func valOptRange(v *validator.Validator, field string, p *int, lo, hi int) {
	if p != nil {
		v.Range(field, *p, lo, hi)
	}
}

func valOptNonNeg(v *validator.Validator, field string, p *int) {
	if p != nil {
		v.NonNegative(field, *p)
	}
}

func validateHTTPURL(v *validator.Validator, field, value string) {
	if value == "" {
		return
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme == "" || u.Host == "" {
		v.CustomKey(field, "validator.url_with_scheme_and_host", nil)
	} else if u.Scheme != "http" && u.Scheme != "https" {
		v.CustomKey(field, "validator.http_scheme_only", nil)
	}
}
