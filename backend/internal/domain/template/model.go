package template

import (
	"regexp"
	"slices"
	"strings"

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
	placeholderToken   = regexp.MustCompile(`\{\{\s*\.?\s*([A-Za-z0-9_.\x{4e00}-\x{9fff}]+)\s*\}\}`)
)

func SplitLinkLabels(raw string) (out []string) {
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func UnknownPlaceholders(linkLabels string, texts []string) []string {
	labels := SplitLinkLabels(linkLabels)
	known := make(map[string]bool, len(StaticVars)+len(LabeledVarPrefixes)*len(labels))
	for _, v := range StaticVars {
		known[v] = true
	}
	for _, p := range LabeledVarPrefixes {
		for _, l := range labels {
			known[p+l] = true
		}
	}
	var unknown []string
	for _, text := range texts {
		for _, m := range placeholderToken.FindAllStringSubmatch(text, -1) {
			if name := m[1]; !known[name] {
				known[name] = true
				unknown = append(unknown, name)
			}
		}
	}
	slices.Sort(unknown)
	return unknown
}
