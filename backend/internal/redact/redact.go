// Package redact is the single source of truth for classifying and redacting
// passwords, credentials, tokens, and sensitive callback payloads across the
// backend (flow submissions, behavior events, callback capture, and reports).
package redact

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const RedactedPrefix = "[REDACTED:len="

var (
	knownExprNamespaces = []string{"$input.", "$var.", "$flow.", "$target.", "$campaign.", "$env.", "$check."}

	// SensitiveFieldTokens defines the canonical vocabulary for sensitive form
	// and flow variable fields (never persisted into public $flow variables).
	// Short ambiguous tokens live in SensitiveWordTokens and match whole
	// delimited segments so normal fields like "shipping_address" or "opinion"
	// are not false-positived.
	SensitiveFieldTokens = []string{
		"password", "passwd", "pwd", "passphrase", "passcode", "passkey", "secret",
		"totp", "credential", "private_key", "access_key", "session_id", "cookie",
		"token", "mima",
		"密码", "口令", "验证码", "动态码", "银行卡", "身份证", "密钥", "令牌",
	}

	SensitiveWordTokens = []string{
		"otp", "mfa", "pin", "cvv", "cvc", "ssn",
	}

	// PasswordFieldTokens defines field tokens specifically representing passwords
	// or login passcodes (used when server-side password redaction is enabled).
	PasswordFieldTokens = []string{
		"password", "passwd", "pwd", "passphrase", "passcode", "passkey",
		"userpass", "user_pass", "user-pass", "loginpass", "login_pass", "login-pass",
		"newpass", "new_pass", "new-pass", "oldpass", "old_pass", "old-pass",
		"confirmpass", "confirm_pass", "confirm-pass", "repass", "upass",
		"pass1", "pass2", "login_pw", "login-pw", "user_pw", "user-pw", "upw",
		"pin_code", "pincode", "mima", "密码", "口令",
	}

	// CallbackSensitiveTokens extends SensitiveFieldTokens for HTTP callback capture
	// (OAuth codes, auth headers, cookies, signatures, CSRF tokens, API keys).
	CallbackSensitiveTokens = []string{
		"password", "passwd", "pwd", "passphrase", "passcode", "passkey", "secret",
		"token", "access_token", "refresh_token", "id_token", "auth", "authorization",
		"cookie", "set-cookie", "session", "sessionid", "sid", "jwt", "code",
		"api_key", "apikey", "credential", "private_key", "sig", "signature",
		"csrf", "xsrf", "bearer", "otp", "totp", "mfa", "pin", "mima", "pass", "pw",
		"密码", "口令", "验证码", "动态码", "密钥", "令牌",
	}
)

func fieldNameSegments(name string) (string, []string) {
	s := strings.ToLower(strings.TrimSpace(name))
	for _, ns := range knownExprNamespaces {
		if strings.HasPrefix(s, ns) {
			s = strings.TrimPrefix(s, ns)
			break
		}
	}
	if s == "" {
		return "", nil
	}
	if !strings.ContainsRune(s, '.') {
		return s, []string{s}
	}
	parts := strings.Split(s, ".")
	out := make([]string, 0, len(parts)+1)
	out = append(out, s)
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return s, out
}

func hasDelimitedWord(seg string, words []string) bool {
	parts := strings.FieldsFunc(seg, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
	for _, p := range parts {
		if slices.Contains(words, p) {
			return true
		}
	}
	return false
}

// IsSensitiveField reports whether name (optionally namespaced like "$input.pwd")
// denotes a sensitive credential or PII field (strict superset of IsPasswordField).
func IsSensitiveField(name string) bool {
	if IsPasswordField(name) {
		return true
	}
	_, segs := fieldNameSegments(name)
	for _, seg := range segs {
		if slices.ContainsFunc(SensitiveFieldTokens, func(tok string) bool { return strings.Contains(seg, tok) }) {
			return true
		}
		if hasDelimitedWord(seg, SensitiveWordTokens) {
			return true
		}
	}
	return false
}

// IsPasswordField reports whether name denotes a password or login passcode field.
func IsPasswordField(name string) bool {
	_, segs := fieldNameSegments(name)
	for _, seg := range segs {
		if seg == "pass" || seg == "pw" || seg == "pin" {
			return true
		}
		if slices.ContainsFunc(PasswordFieldTokens, func(tok string) bool { return strings.Contains(seg, tok) }) {
			return true
		}
	}
	return false
}

// IsCallbackSensitiveKey reports whether an HTTP query/header/body key captured
// by a site callback rule should be redacted.
func IsCallbackSensitiveKey(key, exactKey string, extra []string) bool {
	s := strings.ToLower(strings.TrimSpace(key))
	if s == "" {
		return false
	}
	if exactKey != "" && s == strings.ToLower(strings.TrimSpace(exactKey)) {
		return true
	}
	if IsPasswordField(s) {
		return true
	}
	if slices.ContainsFunc(extra, func(e string) bool {
		e = strings.ToLower(strings.TrimSpace(e))
		return e != "" && (s == e || (len(e) >= 3 && strings.Contains(s, e)))
	}) {
		return true
	}
	return slices.ContainsFunc(CallbackSensitiveTokens, func(tok string) bool {
		if len(tok) <= 2 {
			return s == tok
		}
		return strings.Contains(s, tok)
	})
}

// IsRedactedPlaceholder reports whether val is already formatted as "[REDACTED:len=N]".
func IsRedactedPlaceholder(val string) bool {
	_, ok := ParsePlaceholderLen(val)
	return ok
}

// ParsePlaceholderLen parses the original rune length from "[REDACTED:len=N]".
func ParsePlaceholderLen(val string) (int, bool) {
	s := strings.TrimSpace(val)
	if !strings.HasPrefix(s, RedactedPrefix) || !strings.HasSuffix(s, "]") {
		return 0, false
	}
	numStr := s[len(RedactedPrefix) : len(s)-1]
	if numStr == "" {
		return 0, false
	}
	n, err := strconv.Atoi(numStr)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// Placeholder replaces a raw secret with "[REDACTED:len=N]", preserving rune count
// while remaining idempotent on already-redacted values.
func Placeholder(raw string) string {
	if raw == "" || IsRedactedPlaceholder(raw) {
		return raw
	}
	return fmt.Sprintf("%s%d]", RedactedPrefix, utf8.RuneCountInString(raw))
}

// MaskValue returns a compact masked preview ("ab…yz (len:12)" or "***") suitable
// for non-strict callback previews (tokens, session IDs, OAuth codes).
func MaskValue(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if IsRedactedPlaceholder(v) {
		return v
	}
	runes := []rune(v)
	if len(runes) <= 6 {
		return "***"
	}
	return fmt.Sprintf("%s…%s (len:%d)", string(runes[:2]), string(runes[len(runes)-2:]), len(runes))
}

// MaskSecret chooses between full length-only Placeholder redaction (when strict
// or when key is a password field) and compact MaskValue masking.
func MaskSecret(key, v string, strict bool) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if strict || IsPasswordField(key) {
		return Placeholder(v)
	}
	return MaskValue(v)
}

// RedactPasswordFields returns a copy of fields with password entries replaced by
// Placeholder values plus the sorted list of redacted field names.
func RedactPasswordFields(fields map[string]string, hintFields []string) (map[string]string, []string) {
	if len(fields) == 0 {
		return fields, nil
	}
	hintSet := make(map[string]bool, len(hintFields))
	for _, h := range hintFields {
		if k := strings.ToLower(strings.TrimSpace(h)); k != "" {
			hintSet[k] = true
		}
	}
	out := make(map[string]string, len(fields))
	var redacted []string
	for k, v := range fields {
		if v != "" && (IsPasswordField(k) || hintSet[strings.ToLower(strings.TrimSpace(k))]) {
			out[k] = Placeholder(v)
			redacted = append(redacted, k)
		} else {
			out[k] = v
		}
	}
	slices.Sort(redacted)
	return out, redacted
}
