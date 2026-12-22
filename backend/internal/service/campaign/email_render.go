package campaign

import (
	"context"
	"fmt"
	"html"
	"net"
	"strconv"
	"strings"

	domainsite "fishtool/internal/domain/site"
	domaintpl "fishtool/internal/domain/template"
	"fishtool/internal/secret"
	"fishtool/internal/service/mailer"
	"fishtool/internal/store"
	"fishtool/pkg/qrcode"
)

type tmplSegment struct{ literal, varKey string }

type compiledText struct {
	raw             string
	segments        []tmplSegment
	hasPlaceholders bool
}

func compileText(s string) compiledText {
	if !strings.Contains(s, "{{.") {
		return compiledText{raw: s}
	}
	var segs []tmplSegment
	last, pos := 0, 0
	for {
		rel := strings.Index(s[pos:], "{{.")
		if rel < 0 {
			break
		}
		start := pos + rel
		endRel := strings.Index(s[start+3:], "}}")
		if endRel < 0 {
			break
		}
		end := start + 3 + endRel
		key := s[start+3 : end]
		if inner := strings.Index(key, "{{."); inner >= 0 {
			pos = start + 3 + inner
			continue
		}
		if start > last {
			segs = append(segs, tmplSegment{literal: s[last:start]})
		}
		segs = append(segs, tmplSegment{varKey: key})
		last, pos = end+2, end+2
	}
	if len(segs) == 0 {
		return compiledText{raw: s}
	}
	if last < len(s) {
		segs = append(segs, tmplSegment{literal: s[last:]})
	}
	return compiledText{raw: s, segments: segs, hasPlaceholders: true}
}

func (ct compiledText) render(vars map[string]string) string {
	if !ct.hasPlaceholders {
		return ct.raw
	}
	var b strings.Builder
	b.Grow(len(ct.raw) + len(ct.raw)/4)
	for _, seg := range ct.segments {
		if seg.varKey == "" {
			b.WriteString(seg.literal)
		} else if val, ok := vars[seg.varKey]; ok {
			b.WriteString(val)
		} else {
			b.WriteString("{{." + seg.varKey + "}}")
		}
	}
	return b.String()
}

func lastIndexASCIIFold(s, lowerNeedle string) int {
	n := len(lowerNeedle)
	if n == 0 {
		return len(s)
	}
	if n > len(s) {
		return -1
	}
	firstLo := lowerNeedle[0]
	firstHi := firstLo
	if firstLo >= 'a' && firstLo <= 'z' {
		firstHi = firstLo - ('a' - 'A')
	}
	for i := len(s) - n; i >= 0; i-- {
		c := s[i]
		if c != firstLo && c != firstHi {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			b := s[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func insertBeforeHTMLBodyEnd(doc, snippet string) string {
	if snippet == "" {
		return doc
	}
	idx := lastIndexASCIIFold(doc, "</body>")
	if idx == -1 {
		idx = lastIndexASCIIFold(doc, "</html>")
	}
	if idx == -1 {
		return doc + snippet
	}
	return doc[:idx] + snippet + doc[idx:]
}

type linkLabelSpec struct{ label, tokenKey, urlKey, suffix string }

type compiledEmailTemplate struct {
	subject, htmlBody, textBody            compiledText
	linkSpecs, qrSpecs                     []linkLabelSpec
	hasAnyQR, hasPlainQR, hasExplicitPixel bool
}

func compileEmailTemplate(tmpl store.EmailTemplate) *compiledEmailTemplate {
	c := &compiledEmailTemplate{
		subject: compileText(tmpl.Subject), htmlBody: compileText(tmpl.HTMLBody), textBody: compileText(tmpl.TextBody),
		hasAnyQR: strings.Contains(tmpl.HTMLBody, "{{.QRCode"), hasExplicitPixel: strings.Contains(tmpl.HTMLBody, "{{.TrackingPixel}}"),
	}
	if strings.TrimSpace(tmpl.LinkLabels) != "" {
		labels := splitLinkLabels(tmpl.LinkLabels)
		varKeys := assignLinkVarKeys(labels)
		c.linkSpecs = make([]linkLabelSpec, 0, len(labels))
		for _, label := range labels {
			if tk := varKeys[label]; tk != "" {
				suf := strings.TrimPrefix(tk, "ClickToken")
				c.linkSpecs = append(c.linkSpecs, linkLabelSpec{label, tk, "ClickURL" + suf, suf})
			}
		}
	}
	if c.hasAnyQR {
		c.hasPlainQR = strings.Contains(tmpl.HTMLBody, "{{.QRCode}}") || strings.Contains(tmpl.HTMLBody, "{{.QRCodeURL}}")
		for _, spec := range c.linkSpecs {
			if strings.Contains(tmpl.HTMLBody, "{{.QRCode"+spec.suffix+"}}") || strings.Contains(tmpl.HTMLBody, "{{.QRCodeURL"+spec.suffix+"}}") {
				c.qrSpecs = append(c.qrSpecs, spec)
			}
		}
	}
	return c
}

func mergeStringMap(dst *map[string]string, src map[string]string) {
	if len(src) == 0 {
		return
	}
	if *dst == nil {
		*dst = src
		return
	}
	for k, v := range src {
		(*dst)[k] = v
	}
}

func renderEmailContent(
	campaign store.Campaign, tmpl store.EmailTemplate, ct *compiledEmailTemplate, useReplaceVars bool,
	fromAddress, email, displayName string, target trackingTarget, openRaw, clickRaw string,
	labelRawFor func(string) string, qrRawFor func(label, suffix string) string,
) (*personalizedEmail, error) {
	p, mapCap := &personalizedEmail{}, 11+len(ct.linkSpecs)*2+len(ct.qrSpecs)*2
	var vars, htmlVars, cleanVars map[string]string
	if ct.textBody.hasPlaceholders {
		vars = make(map[string]string, mapCap)
	}
	if ct.htmlBody.hasPlaceholders || ct.hasAnyQR {
		htmlVars = make(map[string]string, mapCap)
	}
	if ct.subject.hasPlaceholders {
		cleanVars = make(map[string]string, mapCap)
	}
	put := func(k, raw string, escHTML, clean bool) {
		if vars != nil {
			vars[k] = raw
		}
		if htmlVars != nil {
			if escHTML {
				htmlVars[k] = html.EscapeString(raw)
			} else {
				htmlVars[k] = raw
			}
		}
		if cleanVars != nil {
			if clean {
				cleanVars[k] = mailer.SanitizeHeader(raw)
			} else {
				cleanVars[k] = raw
			}
		}
	}

	put("Email", email, true, true)
	put("DisplayName", displayName, true, true)
	put("OrgName", campaign.OrgName, true, true)
	put("CampaignName", campaign.Name, true, true)
	put("OpenToken", openRaw, false, false)
	put("ClickToken", clickRaw, false, false)
	put("ClickURL", entryLinkURLForToken(target, clickRaw), true, true)
	for name, tpl := range target.entryFormats {
		if name == "" || tpl == "" {
			continue
		}
		put("ClickURL:"+name, target.base+domainsite.RenderEntryLinkFormat(tpl, target.entryPath, clickRaw), true, true)
	}
	put("TrackingBaseURL", target.base, true, false)
	for _, spec := range ct.linkSpecs {
		lraw := labelRawFor(spec.label)
		put(spec.tokenKey, lraw, false, false)
		put(spec.urlKey, entryLinkURLForToken(target, lraw), true, true)
	}

	openURL, pixelVar := "", ""
	if campaign.TrackPixel != 0 {
		openURL = openURLForToken(target.base, target.prefixes, openRaw)
		if ct.hasExplicitPixel {
			pixelVar = `<img src="` + html.EscapeString(openURL) + `" width="1" height="1" />`
		} else if vars != nil || cleanVars != nil {
			pixelVar = `<img src="` + openURL + `" width="1" height="1" />`
		}
	}
	put("TrackingPixel", pixelVar, false, false)

	if ct.hasAnyQR {
		cidDomain := mailer.AddressDomain(fromAddress)
		p.inlineImages = make([]mailer.InlineImage, 0, 1+len(ct.qrSpecs))
		addQR := func(label, suffix string) error {
			qrRaw := qrRawFor(label, suffix)
			png, err := qrcode.EncodePNG(qrURLForToken(target.base, target.prefixes, qrRaw), qrcode.LevelM, qrModulePixels)
			if err != nil {
				return fmt.Errorf("生成二维码图片失败: %w", err)
			}
			cid := "img-" + secret.SHA256Hex(qrRaw)[:16] + "@" + cidDomain
			p.inlineImages = append(p.inlineImages, mailer.InlineImage{ContentID: cid, ContentType: "image/png", Name: "qr" + suffix + ".png", Data: png})
			htmlVars["QRCode"+suffix] = fmt.Sprintf(`<img src="cid:%s" width="%d" height="%d" alt="" />`, cid, qrDisplayPixels, qrDisplayPixels)
			htmlVars["QRCodeURL"+suffix] = "cid:" + cid
			return nil
		}
		if ct.hasPlainQR {
			if err := addQR("", ""); err != nil {
				return nil, err
			}
		}
		for _, spec := range ct.qrSpecs {
			if err := addQR(spec.label, spec.suffix); err != nil {
				return nil, err
			}
		}
	}

	htmlSuffix := ""
	if tmpl.HTMLBody != "" && !ct.hasExplicitPixel && campaign.TrackPixel != 0 {
		htmlSuffix = `<img src="` + html.EscapeString(openURL) + `" width="1" height="1" style="display:none" />`
	}
	var htmlBody string
	if useReplaceVars {
		p.subject = mailer.ReplaceVars(tmpl.Subject, cleanVars)
		htmlBody = mailer.ReplaceVars(tmpl.HTMLBody, htmlVars)
		p.textBody = mailer.ReplaceVars(tmpl.TextBody, vars)
	} else {
		p.subject = ct.subject.render(cleanVars)
		htmlBody = ct.htmlBody.render(htmlVars)
		p.textBody = ct.textBody.render(vars)
	}
	if htmlSuffix != "" {
		htmlBody = insertBeforeHTMLBodyEnd(htmlBody, htmlSuffix)
	}
	p.htmlBody = htmlBody
	return p, nil
}

func splitLinkLabels(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func assignLinkVarKeys(labels []string) map[string]string {
	return domaintpl.AssignLinkVarKeys(labels)
}

type trackingTarget struct {
	base         string
	prefixes     domainsite.RoutePrefixes
	entryPath    string
	entryFormats map[string]string
}

func trackingBaseURL(site store.SiteService) string {
	if publicURL := strings.TrimSpace(site.PublicURL); publicURL != "" {
		return strings.TrimRight(publicURL, "/")
	}
	if site.ServingMode == string(domainsite.ServingModeDomain) && len(site.Hostnames) > 0 {
		if host := strings.TrimSpace(site.Hostnames[0]); host != "" {
			return defaultString(site.Scheme, string(domainsite.SchemeHTTP)) + "://" + host
		}
	}
	host := defaultString(site.BindAddr, "127.0.0.1")
	if trimmed := strings.Trim(host, "[]"); trimmed == "" || trimmed == "*" || (net.ParseIP(trimmed) != nil && net.ParseIP(trimmed).IsUnspecified()) {
		return ""
	}
	scheme := string(domainsite.SchemeHTTP)
	if strings.TrimSpace(site.Scheme) == string(domainsite.SchemeHTTPS) {
		scheme = string(domainsite.SchemeHTTPS)
	}
	return scheme + "://" + net.JoinHostPort(host, strconv.Itoa(site.Port))
}

func trackingTargetForSite(site store.SiteService) trackingTarget {
	return trackingTarget{base: trackingBaseURL(site), prefixes: site.Config.EffectivePrefixes()}
}

type entryLinkScenarioStore interface {
	GetScenario(ctx context.Context, id string) (store.Scenario, error)
	GetScenarioPage(ctx context.Context, id string) (store.ScenarioPage, error)
}

// trackingTargetWithEntry adds the site's configured entry-link formats to a
// send-time tracking target. When entry links are disabled (or the scenario
// entry page cannot be resolved) the legacy /{prefix}/{token} shape is kept.
func (s *Service) trackingTargetWithEntry(ctx context.Context, site store.SiteService) trackingTarget {
	target := trackingTargetForSite(site)
	el := site.Config.EntryLink
	if !el.Enabled || len(el.Formats) == 0 || strings.TrimSpace(site.ScenarioID) == "" {
		return target
	}
	scStore, ok := s.store.(entryLinkScenarioStore)
	if !ok {
		return target
	}
	sc, err := scStore.GetScenario(ctx, site.ScenarioID)
	if err != nil || strings.TrimSpace(sc.EntryPageID) == "" {
		return target
	}
	page, err := scStore.GetScenarioPage(ctx, sc.EntryPageID)
	if err != nil || strings.TrimSpace(page.Path) == "" {
		return target
	}
	formats := make(map[string]string, len(el.Formats))
	for name, tpl := range el.Formats {
		if domainsite.ValidateEntryLinkFormat(tpl) == nil {
			formats[name] = tpl
		}
	}
	if len(formats) == 0 {
		return target
	}
	target.entryPath = "/" + strings.Trim(page.Path, "/")
	target.entryFormats = formats
	return target
}

func entryLinkURLForToken(target trackingTarget, token string) string {
	if target.entryPath != "" && len(target.entryFormats) > 0 {
		if tpl := target.entryFormats["default"]; tpl != "" {
			return target.base + domainsite.RenderEntryLinkFormat(tpl, target.entryPath, token)
		}
	}
	return clickURLForToken(target.base, target.prefixes, token)
}

func tokenURL(base, prefix, fallback, token string) string {
	return base + "/" + defaultString(prefix, fallback) + "/" + token
}
func openURLForToken(base string, p domainsite.RoutePrefixes, token string) string {
	return tokenURL(base, p.Open, domainsite.DefaultPrefixOpen, token)
}
func clickURLForToken(base string, p domainsite.RoutePrefixes, token string) string {
	return tokenURL(base, p.Click, domainsite.DefaultPrefixClick, token)
}
func qrURLForToken(base string, p domainsite.RoutePrefixes, token string) string {
	return tokenURL(base, p.QR, domainsite.DefaultPrefixQR, token)
}
func qrPayloadBytes(base string, p domainsite.RoutePrefixes) int {
	return len(qrURLForToken(base, p, "")) + entryTokenChars
}
