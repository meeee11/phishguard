package util

import (
	"slices"
	"strings"
)

type UARule struct {
	Label  string
	Tokens []string
}

var (
	UAOSRules = []UARule{
		{"iOS", []string{"iphone", "ipad", "ipod", "cpu os"}},
		{"Android", []string{"android"}},
		{"Windows", []string{"windows"}},
		{"macOS", []string{"mac os x", "macintosh"}},
		{"Linux", []string{"linux"}},
	}
	UABrowserRules = []UARule{
		{"Edge", []string{"edg/", "edge/"}},
		{"Firefox", []string{"firefox/", "fxios/"}},
		{"Chrome", []string{"chrome/", "crios/"}},
		{"Safari", []string{"safari/"}},
	}
	UAExtendedBrowserRules = append(
		[]UARule{
			{"WeCom", []string{"wxwork"}},
			{"WeChat", []string{"micromessenger"}},
			{"DingTalk", []string{"dingtalk"}},
			{"Feishu", []string{"lark", "feishu"}},
		},
		append(slices.Clone(UABrowserRules), UARule{"Outlook", []string{"outlook", "msoffice"}})...,
	)
)

func MatchUARule(lowerUA string, rules []UARule, fallback string) string {
	for _, r := range rules {
		if slices.ContainsFunc(r.Tokens, func(tok string) bool { return strings.Contains(lowerUA, tok) }) {
			return r.Label
		}
	}
	return fallback
}
