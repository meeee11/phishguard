// Package validator provides a lightweight, chainable localized input validation API.
package validator

import (
	"context"
	"net/mail"
	"regexp"
	"strings"
	"sync"

	"fishtool/pkg/contract"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

type Validator struct {
	errors map[string][]string
	lang   i18n.Language
}

func New() *Validator { return NewCtx(context.Background()) }

func NewCtx(ctx context.Context) *Validator {
	if ctx == nil {
		return New()
	}
	return &Validator{errors: make(map[string][]string), lang: i18n.Lang(ctx)}
}

func (v *Validator) Valid() bool { return len(v.errors) == 0 }
func (v *Validator) Has(field string) bool {
	return v != nil && v.errors != nil && len(v.errors[field]) > 0
}
func (v *Validator) Errors() map[string][]string {
	if v == nil || v.errors == nil {
		return nil
	}
	return v.errors
}

func (v *Validator) add(field, m string) {
	if v.errors == nil {
		v.errors = make(map[string][]string)
	}
	v.errors[field] = append(v.errors[field], m)
}

func (v *Validator) addKey(field, key string, params msg.Params) *Validator {
	if params == nil {
		v.add(field, i18n.TL(v.lang, key))
	} else {
		v.add(field, i18n.Render(v.lang, msg.Message{Key: msg.Key(key), Params: params}))
	}
	return v
}

func notBlank(s string) bool { return strings.TrimSpace(s) != "" }

func (v *Validator) Required(field, value string) *Validator {
	if !notBlank(value) {
		v.addKey(field, "validator.required", nil)
	}
	return v
}

func (v *Validator) RequiredSlice(field string, n int) *Validator {
	if n == 0 {
		v.addKey(field, "validator.required_slice", nil)
	}
	return v
}

func (v *Validator) MinLength(field, value string, n int) *Validator {
	if notBlank(value) && len([]rune(value)) < n {
		v.addKey(field, string(contract.ValidatorMinLength), msg.Params{"min": n})
	}
	return v
}

func (v *Validator) MaxLength(field, value string, n int) *Validator {
	if len([]rune(value)) > n {
		v.addKey(field, string(contract.ValidatorMaxLength), msg.Params{"max": n})
	}
	return v
}

func (v *Validator) Range(field string, val, min, max int) *Validator {
	if val < min || val > max {
		v.addKey(field, string(contract.ValidatorRange), msg.Params{"min": min, "max": max})
	}
	return v
}

func (v *Validator) NonNegative(field string, val int) *Validator {
	if val < 0 {
		v.addKey(field, "validator.non_negative", nil)
	}
	return v
}

func (v *Validator) MaxValue(field string, val, max int) *Validator {
	if val > max {
		v.addKey(field, string(contract.ValidatorMaxValue), msg.Params{"max": max})
	}
	return v
}

func (v *Validator) NoSeparatorInItem(field string, values []string) *Validator {
	for _, s := range values {
		if strings.Contains(s, ",") {
			return v.addKey(field, "validator.no_separator_in_item", nil)
		}
	}
	return v
}

func (v *Validator) Email(field, value string) *Validator {
	if notBlank(value) {
		if _, err := mail.ParseAddress(value); err != nil {
			v.addKey(field, "validator.email", nil)
		}
	}
	return v
}

func (v *Validator) OneOf(field, value string, allowed ...string) *Validator {
	display := make([]string, 0, len(allowed))
	for _, a := range allowed {
		if value == a {
			return v
		}
		if a != "" {
			display = append(display, a)
		}
	}
	return v.addKey(field, string(contract.ValidatorOneOf), msg.Params{"allowed": strings.Join(display, ", ")})
}

var patternCache sync.Map

func compilePattern(pattern string) (*regexp.Regexp, error) {
	if cached, ok := patternCache.Load(pattern); ok {
		return cached.(*regexp.Regexp), nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	actual, _ := patternCache.LoadOrStore(pattern, re)
	return actual.(*regexp.Regexp), nil
}

func (v *Validator) Pattern(field, value, pattern string) *Validator {
	if !notBlank(value) {
		return v
	}
	re, err := compilePattern(pattern)
	if err != nil {
		return v.addKey(field, string(contract.ValidatorPatternInvalid), msg.Params{"error": err.Error()})
	}
	if !re.MatchString(value) {
		v.addKey(field, "validator.pattern_mismatch", nil)
	}
	return v
}

func (v *Validator) Custom(field string, fn func() string) *Validator {
	if m := fn(); m != "" {
		v.add(field, m)
	}
	return v
}

func (v *Validator) CustomKey(field, key string, params msg.Params) *Validator {
	if key == "" {
		return v
	}
	if rendered := i18n.Render(v.lang, msg.Message{Key: msg.Key(key), Params: params}); rendered != "" {
		v.add(field, rendered)
	} else {
		v.add(field, key)
	}
	return v
}

func (v *Validator) NoGarbledText(field, value string) *Validator {
	if strings.ContainsRune(value, '\uFFFD') {
		v.addKey(field, "validator.garbled_text", nil)
	}
	return v
}
