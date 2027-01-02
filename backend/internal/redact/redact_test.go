package redact

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestPasswordAndSensitiveFieldDetection(t *testing.T) {
	pwTrue := []string{"password", "user_pwd", "mima", "密码", "口令", "login-pw", "pin", "$input.password", "$env.password", "$check.pwd", "form.new_pass"}
	for _, k := range pwTrue {
		if !IsPasswordField(k) {
			t.Errorf("IsPasswordField(%q) = false, want true", k)
		}
		if !IsSensitiveField(k) {
			t.Errorf("IsSensitiveField(%q) = false, want true", k)
		}
	}
	if IsPasswordField("username") || IsPasswordField("email") || IsSensitiveField("display_name") {
		t.Error("non-sensitive field misclassified")
	}
}

func TestPlaceholderIdempotentAndParseable(t *testing.T) {
	p := Placeholder("MyS3cr3t!")
	if p != "[REDACTED:len=9]" {
		t.Fatalf("Placeholder = %q, want [REDACTED:len=9]", p)
	}
	if Placeholder(p) != p {
		t.Fatalf("Placeholder not idempotent: %q", Placeholder(p))
	}
	if n, ok := ParsePlaceholderLen(p); !ok || n != 9 {
		t.Fatalf("ParsePlaceholderLen(%q) = (%d, %v)", p, n, ok)
	}
}

func TestExtractHTMLPasswordInputNames(t *testing.T) {
	html := `<form><input type="text" name="user"><input name="x_secret_9" type="password"><input type=PASSWORD name='f2'><input data-name="hint" type="password" name="real_pw"></form>`
	got := ExtractHTMLPasswordInputNames(html)
	if len(got) != 3 || got[0] != "x_secret_9" || got[1] != "f2" || got[2] != "real_pw" {
		t.Fatalf("ExtractHTMLPasswordInputNames = %v", got)
	}
}

func TestStructuredRedactionAcrossFormats(t *testing.T) {
	opts := Options{ExactKeys: []string{"t"}, Strict: true}

	// JSON with nested key + inline JWT inside non-sensitive string leaf
	red := map[string]bool{}
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ1c2VyIn0.sig12345678"
	out := RedactBody(`{"password":"PlainPassword99","note":"Bearer mysecrettoken1234","raw":"`+jwt+`"}`, "application/json", opts, red)
	if strings.Contains(out, "PlainPassword99") || strings.Contains(out, "mysecrettoken1234") || strings.Contains(out, "sig12345678") {
		t.Fatalf("JSON redaction leaked secret: %s", out)
	}
	if !strings.Contains(out, "[REDACTED:len=15]") {
		t.Fatalf("expected length-only placeholder in strict mode: %s", out)
	}

	// XML & Referer redaction
	xmlOut := RedactBody(`<req><password>XmlPass123</password><user>alice</user></req>`, "application/xml", opts, map[string]bool{})
	if strings.Contains(xmlOut, "XmlPass123") || !strings.Contains(xmlOut, "alice") {
		t.Fatalf("XML redaction unexpected: %s", xmlOut)
	}
	ref := ScrubReferer("https://alice:topsecret@idp.example.com/cb?code=OAUTH99999&state=ok", opts, map[string]bool{})
	if strings.Contains(ref, "topsecret") || strings.Contains(ref, "OAUTH99999") {
		t.Fatalf("Referer leaked credential: %s", ref)
	}
	if !strings.Contains(ref, "code=%5BREDACTED%3Alen%3D10%5D") {
		t.Fatalf("Referer double-redacted or corrupted placeholder: %s", ref)
	}
	// Malformed x-www-form-urlencoded body (invalid % escape) still redacts password via fallback.
	badForm := RedactBody("user=alice&password=My%ZZSecret9&note=ok", "application/x-www-form-urlencoded", opts, map[string]bool{})
	if strings.Contains(badForm, "My%ZZSecret9") || !strings.Contains(badForm, "[REDACTED:len=12]") {
		t.Fatalf("malformed form body leaked secret: %s", badForm)
	}
	// Long secret (>512 bytes) in unstructured JSON still redacted.
	longPw := strings.Repeat("S", 700)
	longOut := RedactBody(`{"password":"`+longPw+`"`, "text/plain", opts, map[string]bool{})
	if strings.Contains(longOut, "SSSSSSSS") || !strings.Contains(longOut, "[REDACTED:len=700]") {
		t.Fatalf("long unstructured secret leaked: %s", longOut)
	}
}

// TestFrontendSensitiveFieldsParity guards against drift between backend redact
// wordlists/placeholders and frontend/src/modules/campaigns/sensitiveFields.ts.
func TestFrontendSensitiveFieldsParity(t *testing.T) {
	tsPath := filepath.Join("..", "..", "..", "frontend", "src", "modules", "campaigns", "sensitiveFields.ts")
	raw, err := os.ReadFile(tsPath)
	if err != nil {
		t.Fatalf("read %s: %v", tsPath, err)
	}
	src := string(raw)

	reSub := regexp.MustCompile(`(?s)SENSITIVE_SUBSTRING_TOKENS\s*=\s*\[(.*?)\]`)
	subMatch := reSub.FindStringSubmatch(src)
	if len(subMatch) != 2 {
		t.Fatalf("could not parse SENSITIVE_SUBSTRING_TOKENS from %s", tsPath)
	}
	reWord := regexp.MustCompile(`(?s)SENSITIVE_WORD_TOKENS\s*=\s*new Set\(\[(.*?)\]\)`)
	wordMatch := reWord.FindStringSubmatch(src)
	if len(wordMatch) != 2 {
		t.Fatalf("could not parse SENSITIVE_WORD_TOKENS from %s", tsPath)
	}
	reLit := regexp.MustCompile(`'([^']+)'`)
	var frontendSubTokens, frontendWordTokens []string
	for _, m := range reLit.FindAllStringSubmatch(subMatch[1], -1) {
		frontendSubTokens = append(frontendSubTokens, m[1])
	}
	for _, m := range reLit.FindAllStringSubmatch(wordMatch[1], -1) {
		frontendWordTokens = append(frontendWordTokens, m[1])
	}
	matchesFrontend := func(tok string) bool {
		s := strings.ToLower(tok)
		for _, sub := range frontendSubTokens {
			if strings.Contains(s, sub) {
				return true
			}
		}
		return hasDelimitedWord(s, frontendWordTokens)
	}

	// Every backend SensitiveFieldToken, PasswordFieldToken, and SensitiveWordToken
	// must be recognized as sensitive by frontend UI masking.
	for _, tok := range SensitiveFieldTokens {
		if !matchesFrontend(tok) {
			t.Errorf("frontend sensitiveFields.ts does not match backend SensitiveFieldToken %q", tok)
		}
	}
	for _, tok := range PasswordFieldTokens {
		if !matchesFrontend(tok) {
			t.Errorf("frontend sensitiveFields.ts does not match backend PasswordFieldToken %q", tok)
		}
	}
	for _, tok := range SensitiveWordTokens {
		if !matchesFrontend(tok) {
			t.Errorf("frontend sensitiveFields.ts does not match backend SensitiveWordToken %q", tok)
		}
	}

	// Placeholder format must match frontend REDACTED_PW_RE.
	rePh := regexp.MustCompile(`REDACTED_PW_RE\s*=\s*/([^/]+)/`)
	pm := rePh.FindStringSubmatch(src)
	if len(pm) != 2 {
		t.Fatalf("could not parse REDACTED_PW_RE from %s", tsPath)
	}
	frontendPhRE := regexp.MustCompile(pm[1])
	if sample := Placeholder("hunter2"); !frontendPhRE.MatchString(sample) {
		t.Errorf("frontend REDACTED_PW_RE %q does not match backend Placeholder %q", pm[1], sample)
	}
}
