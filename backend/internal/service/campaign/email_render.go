package campaign

import (
	"fmt"
	"html"
	"net"
	"strconv"
	"strings"
	"unicode"

	domainsite "fishtool/internal/domain/site"
	"fishtool/internal/secret"
	"fishtool/internal/service/docgen"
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

func (ct compiledText) renderWithSuffix(vars map[string]string, suffix string) string {
	if !ct.hasPlaceholders {
		return ct.raw + suffix
	}
	var b strings.Builder
	b.Grow(len(ct.raw) + len(ct.raw)/4 + len(suffix))
	for _, seg := range ct.segments {
		if seg.varKey == "" {
			b.WriteString(seg.literal)
		} else if val, ok := vars[seg.varKey]; ok {
			b.WriteString(val)
		} else {
			b.WriteString("{{." + seg.varKey + "}}")
		}
	}
	b.WriteString(suffix)
	return b.String()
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

func dynamicAttachmentLabel(ca *docgen.CompiledAttachment) string {
	if id := strings.TrimSpace(ca.Attachment.ID); id != "" {
		return "att:" + id
	}
	return "att:" + ca.Attachment.Name
}

func dynamicAttachmentQRSuffix(ca *docgen.CompiledAttachment) string {
	return "_att_" + ca.Attachment.ID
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

func renderDynamicAttachments(
	campaign store.Campaign, ac accountCache,
	email, displayName, targetKey string, target trackingTarget,
	dynAtts []*docgen.CompiledAttachment,
	clickRaw string,
	labelRawFor func(string) string,
	qrRawFor func(label, suffix string) string,
) ([]mailer.AttachmentData, string, error) {
	if len(dynAtts) == 0 {
		return nil, "", nil
	}
	out := make([]mailer.AttachmentData, 0, len(dynAtts))
	var calendarBody string
	for _, ca := range dynAtts {
		if ca == nil {
			continue
		}
		tok := clickRaw
		if ca.Needs.NeedsClick {
			if lt := labelRawFor(dynamicAttachmentLabel(ca)); lt != "" {
				tok = lt
			}
		}
		qrURL := ""
		if ca.Needs.NeedsQR {
			qrTok := qrRawFor(dynamicAttachmentLabel(ca), dynamicAttachmentQRSuffix(ca))
			qrURL = qrURLForToken(target.base, target.prefixes, qrTok)
		}
		vars := docgen.RenderVars{
			Email:           email,
			DisplayName:     displayName,
			OrgName:         campaign.OrgName,
			CampaignName:    campaign.Name,
			ClickURL:        clickURLForToken(target.base, target.prefixes, tok),
			ClickToken:      tok,
			TrackingBaseURL: target.base,
			QRURL:           qrURL,
			OrganizerName:   ac.account.FromName,
			OrganizerEmail:  ac.account.FromAddress,
			TargetKey:       targetKey,
		}
		rr, err := ca.Render(vars)
		if err != nil {
			return nil, "", fmt.Errorf("渲染动态附件 %s 失败: %w", ca.Attachment.Name, err)
		}
		out = append(out, mailer.AttachmentData{Name: rr.Filename, ContentType: rr.ContentType, Data: rr.Data})
		if rr.CalendarBody != "" && calendarBody == "" {
			calendarBody = rr.CalendarBody
		}
	}
	return out, calendarBody, nil
}

func renderEmailContent(
	campaign store.Campaign, tmpl store.EmailTemplate, ct *compiledEmailTemplate, useReplaceVars bool,
	email, displayName string, target trackingTarget, openRaw, clickRaw string,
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
	put("ClickURL", clickURLForToken(target.base, target.prefixes, clickRaw), true, true)
	put("TrackingBaseURL", target.base, true, false)
	for _, spec := range ct.linkSpecs {
		lraw := labelRawFor(spec.label)
		put(spec.tokenKey, lraw, false, false)
		put(spec.urlKey, clickURLForToken(target.base, target.prefixes, lraw), true, true)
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
		p.inlineImages = make([]mailer.InlineImage, 0, 1+len(ct.qrSpecs))
		addQR := func(label, suffix string) error {
			qrRaw := qrRawFor(label, suffix)
			png, err := qrcode.EncodePNG(qrURLForToken(target.base, target.prefixes, qrRaw), qrcode.LevelM, qrModulePixels)
			if err != nil {
				return fmt.Errorf("生成二维码图片失败: %w", err)
			}
			cid := "qr-" + secret.SHA256Hex(qrRaw)[:16] + "@fishtool"
			p.inlineImages = append(p.inlineImages, mailer.InlineImage{ContentID: cid, ContentType: "image/png", Name: "qr" + suffix + ".png", Data: png})
			htmlVars["QRCode"+suffix] = fmt.Sprintf(`<img src="cid:%s" width="%d" height="%d" alt="二维码" />`, cid, qrDisplayPixels, qrDisplayPixels)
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
	if useReplaceVars {
		p.subject = mailer.ReplaceVars(tmpl.Subject, cleanVars)
		p.htmlBody = mailer.ReplaceVars(tmpl.HTMLBody, htmlVars) + htmlSuffix
		p.textBody = mailer.ReplaceVars(tmpl.TextBody, vars)
	} else {
		p.subject = ct.subject.renderWithSuffix(cleanVars, "")
		p.htmlBody = ct.htmlBody.renderWithSuffix(htmlVars, htmlSuffix)
		p.textBody = ct.textBody.renderWithSuffix(vars, "")
	}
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
	out, used := make(map[string]string, len(labels)), make(map[string]bool, len(labels))
	for _, label := range labels {
		if s := sanitizeLinkLabel(label); s != "" {
			varKey := "ClickToken_" + s
			for n := 2; used[varKey]; n++ {
				varKey = fmt.Sprintf("ClickToken_%s_%d", s, n)
			}
			used[varKey], out[label] = true, varKey
		}
	}
	return out
}

func sanitizeLinkLabel(label string) string {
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

type trackingTarget struct {
	base     string
	prefixes domainsite.RoutePrefixes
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
	return len(qrURLForToken(base, p, "")) + qrTokenHexLen
}
