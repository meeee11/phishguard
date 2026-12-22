package template

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"fishtool/internal/doctime"
)

type EmailTemplate struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Type           string          `json:"type"`
	Subject        string          `json:"subject"`
	HTMLBody       string          `json:"html_body"`
	TextBody       string          `json:"text_body"`
	Notes          string          `json:"notes"`
	Status         string          `json:"status"`
	AttachmentIDs  []string        `json:"attachment_ids"`
	CodeTemplateID string          `json:"code_template_id"`
	LinkLabels     string          `json:"link_labels"`
	CreatedAt      doctime.Instant `json:"created_at"`
	UpdatedAt      doctime.Instant `json:"updated_at"`
	UsageCount     int             `json:"usage_count"`
}

var (
	StaticVars = []string{
		"Email", "DisplayName", "OrgName", "CampaignName", "OpenToken",
		"ClickToken", "ClickURL", "TrackingPixel", "TrackingBaseURL", "QRCode", "QRCodeURL",
	}
	LabeledVarPrefixes = []string{"ClickToken_", "ClickURL_", "QRCode_", "QRCodeURL_"}
	placeholderToken   = regexp.MustCompile(`\{\{\s*\.?\s*([A-Za-z0-9_.\-\x{4e00}-\x{9fff}:]+)\s*\}\}`)
)

// ClickURLFormatPrefix introduces named entry-link format variables such as
// {{.ClickURL:path}}. The concrete format list lives in the site config, so
// template-only validation accepts any non-empty suffix and precheck verifies
// the referenced names against the linked site.
const ClickURLFormatPrefix = "ClickURL:"

func SplitLinkLabels(raw string) (out []string) {
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func SanitizeLinkLabel(label string) string {
	var b strings.Builder
	for _, r := range label {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return strings.TrimRight(b.String(), "_")
}

func AssignLinkVarKeys(labels []string) map[string]string {
	out, used := make(map[string]string, len(labels)), make(map[string]bool, len(labels))
	for _, label := range labels {
		if s := SanitizeLinkLabel(label); s != "" {
			varKey := "ClickToken_" + s
			for n := 2; used[varKey]; n++ {
				varKey = fmt.Sprintf("ClickToken_%s_%d", s, n)
			}
			used[varKey], out[label] = true, varKey
		}
	}
	return out
}

func UnknownPlaceholders(linkLabels string, texts []string) []string {
	labels := SplitLinkLabels(linkLabels)
	keyMap := AssignLinkVarKeys(labels)
	known := make(map[string]bool, len(StaticVars)+len(LabeledVarPrefixes)*len(labels))
	for _, v := range StaticVars {
		known[v] = true
	}
	for _, tokenKey := range keyMap {
		suffix := strings.TrimPrefix(tokenKey, "ClickToken_")
		for _, p := range LabeledVarPrefixes {
			known[p+suffix] = true
		}
	}
	var unknown []string
	for _, text := range texts {
		for _, m := range placeholderToken.FindAllStringSubmatch(text, -1) {
			name := m[1]
			if strings.HasPrefix(name, ClickURLFormatPrefix) && len(name) > len(ClickURLFormatPrefix) {
				continue
			}
			if !known[name] {
				known[name] = true
				unknown = append(unknown, name)
			}
		}
	}
	slices.Sort(unknown)
	return unknown
}

// ReferencedClickURLFormats returns the distinct named formats referenced by
// {{.ClickURL:<name>}} placeholders in the supplied template texts.
func ReferencedClickURLFormats(texts []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, text := range texts {
		for _, m := range placeholderToken.FindAllStringSubmatch(text, -1) {
			name := strings.TrimPrefix(m[1], ClickURLFormatPrefix)
			if name == m[1] || name == "" || seen[name] {
				continue
			}
			seen[name] = true
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}
