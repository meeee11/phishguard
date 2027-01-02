package redact

import (
	"cmp"
	"regexp"
	"strings"

	"phishguard/internal/util"
)

var (
	htmlInputTagRE     = regexp.MustCompile(`(?is)<input\b[^>]*>`)
	htmlTypePasswordRE = regexp.MustCompile(`(?i)(?:^|[\s"'/])type\s*=\s*(?:"password"|'password'|password(?:\s|>|/))`)
	htmlAttrNameRE     = regexp.MustCompile(`(?i)(?:^|[\s"'/])name\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s"'=<>` + "`" + `/]+))`)
)

// ExtractHTMLPasswordInputNames statically extracts all <input type="password" name="...">
// field names from page HTML so server-side password redaction catches obfuscated names
// even when client JS hints are stripped or bypassed.
func ExtractHTMLPasswordInputNames(htmlContent string) []string {
	if util.LastIndexASCIIFold(htmlContent, "password") < 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, tag := range htmlInputTagRE.FindAllString(htmlContent, -1) {
		if !htmlTypePasswordRE.MatchString(tag) {
			continue
		}
		m := htmlAttrNameRE.FindStringSubmatch(tag)
		if len(m) == 0 {
			continue
		}
		name := strings.TrimSpace(cmp.Or(m[1], m[2], m[3]))
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}
