package campaign

import (
	"context"
	"fmt"
	"html"
	"net"
	"strconv"
	"strings"

	domainflow "fishtool/internal/domain/flow"
	domainsite "fishtool/internal/domain/site"
	domaintpl "fishtool/internal/domain/template"
	"fishtool/internal/secret"
	"fishtool/internal/service/mailer"
	"fishtool/internal/store"
	"fishtool/pkg/qrcode"
)

type tmplSegment struct{ literal, rawToken, varKey string }

type compiledText struct {
	raw             string
	segments        []tmplSegment
	hasPlaceholders bool
}

func compileText(s string) compiledText {
	if !strings.Contains(s, "{{") {
		return compiledText{raw: s}
	}
	var segs []tmplSegment
	last, pos := 0, 0
	for {
		rel := strings.Index(s[pos:], "{{")
		if rel < 0 {
			break
		}
		start := pos + rel
		endRel := strings.Index(s[start+2:], "}}")
		if endRel < 0 {
			break
		}
		end := start + 2 + endRel
		innerRaw := s[start+2 : end]
		if inner := strings.Index(innerRaw, "{{"); inner >= 0 {
			pos = start + 2 + inner
			continue
		}
		key := strings.TrimSpace(innerRaw)
		key = strings.TrimSpace(strings.TrimPrefix(key, "."))
		if key == "" {
			pos = end + 2
			continue
		}
		if start > last {
			segs = append(segs, tmplSegment{literal: s[last:start]})
		}
		segs = append(segs, tmplSegment{rawToken: s[start : end+2], varKey: key})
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
		} else if seg.rawToken != "" {
			b.WriteString(seg.rawToken)
		} else {
			b.WriteString("{{." + seg.varKey + "}}")
		}
	}
	return b.String()
}

func (ct compiledText) hasVar(key string) bool {
	for _, seg := range ct.segments {
		if seg.varKey == key {
			return true
		}
	}
	return false
}

func (ct compiledText) hasVarPrefix(prefix string) bool {
	for _, seg := range ct.segments {
		if strings.HasPrefix(seg.varKey, prefix) {
			return true
		}
	}
	return false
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
	subj, htmlT, textT := compileText(tmpl.Subject), compileText(tmpl.HTMLBody), compileText(tmpl.TextBody)
	hasHTMLQR := htmlT.hasVarPrefix("QRCode")
	hasAnyQR := hasHTMLQR || textT.hasVarPrefix("QRCode") || subj.hasVarPrefix("QRCode")
	c := &compiledEmailTemplate{
		subject: subj, htmlBody: htmlT, textBody: textT,
		hasAnyQR:         hasAnyQR,
		hasExplicitPixel: htmlT.hasVar("TrackingPixel"),
	}
	if strings.TrimSpace(tmpl.LinkLabels) != "" {
		labels := domaintpl.SplitLinkLabels(tmpl.LinkLabels)
		varKeys := assignLinkVarKeys(labels)
		c.linkSpecs = make([]linkLabelSpec, 0, len(labels))
		for _, label := range labels {
			if tk := varKeys[label]; tk != "" {
				suf := strings.TrimPrefix(tk, "ClickToken")
				c.linkSpecs = append(c.linkSpecs, linkLabelSpec{label, tk, "ClickURL" + suf, suf})
			}
		}
	}
	hasVarAny := func(k string) bool {
		return htmlT.hasVar(k) || textT.hasVar(k) || subj.hasVar(k)
	}
	if c.hasAnyQR {
		c.hasPlainQR = hasVarAny("QRCode") || hasVarAny("QRCodeURL")
		for _, spec := range c.linkSpecs {
			if hasVarAny("QRCode"+spec.suffix) || hasVarAny("QRCodeURL"+spec.suffix) {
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

type emailRenderInput struct {
	campaign       store.Campaign
	tmpl           store.EmailTemplate
	compiled       *compiledEmailTemplate
	useReplaceVars bool
	fromAddress    string
	email          string
	displayName    string
	target         trackingTarget
	openRaw        string
	clickRaw       string
	labelRawFor    func(string) string
	qrRawFor       func(label, suffix string) string
}

func renderEmailContent(in emailRenderInput) (*personalizedEmail, error) {
	campaign, tmpl, ct := in.campaign, in.tmpl, in.compiled
	if ct == nil {
		ct = compileEmailTemplate(tmpl)
	}
	target := in.target
	p, mapCap := &personalizedEmail{}, 11+len(target.entryFormats)+len(ct.linkSpecs)*2+len(ct.qrSpecs)*2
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

	put("Email", in.email, true, true)
	put("DisplayName", in.displayName, true, true)
	put("OrgName", campaign.OrgName, true, true)
	put("CampaignName", campaign.Name, true, true)
	put("OpenToken", in.openRaw, false, false)
	put("ClickToken", in.clickRaw, false, false)
	put("ClickURL", entryLinkURLForToken(target, in.clickRaw), true, true)
	for name, tpl := range target.entryFormats {
		if name == "" || tpl == "" || (target.entryPath == "" && strings.Contains(tpl, "{entry}")) {
			continue
		}
		put("ClickURL:"+name, target.base+domainsite.RenderEntryLinkFormat(tpl, target.entryPath, in.clickRaw), true, true)
	}
	put("TrackingBaseURL", target.base, true, false)
	for _, spec := range ct.linkSpecs {
		lraw := in.labelRawFor(spec.label)
		put(spec.tokenKey, lraw, false, false)
		put(spec.urlKey, entryLinkURLForToken(target, lraw), true, true)
		for name, tpl := range target.entryFormats {
			if name == "" || tpl == "" || (target.entryPath == "" && strings.Contains(tpl, "{entry}")) {
				continue
			}
			put(spec.urlKey+":"+name, target.base+domainsite.RenderEntryLinkFormat(tpl, target.entryPath, lraw), true, true)
		}
	}

	openURL := ""
	if campaign.TrackPixel != 0 {
		openURL = openURLForToken(target.base, target.prefixes, in.openRaw)
	}
	if htmlVars != nil {
		if openURL != "" && ct.hasExplicitPixel {
			htmlVars["TrackingPixel"] = `<img src="` + html.EscapeString(openURL) + `" width="1" height="1" />`
		} else {
			htmlVars["TrackingPixel"] = ""
		}
	}
	if vars != nil {
		vars["TrackingPixel"] = ""
	}
	if cleanVars != nil {
		cleanVars["TrackingPixel"] = ""
	}

	if ct.hasAnyQR {
		cidDomain := mailer.AddressDomain(in.fromAddress)
		needInline := ct.htmlBody.hasVarPrefix("QRCode")
		if needInline {
			p.inlineImages = make([]mailer.InlineImage, 0, 1+len(ct.qrSpecs))
		}
		addQR := func(label, suffix string) error {
			qrRaw := in.qrRawFor(label, suffix)
			qrURL := qrURLForToken(target.base, target.prefixes, qrRaw)
			if vars != nil {
				vars["QRCode"+suffix] = qrURL
				vars["QRCodeURL"+suffix] = qrURL
			}
			if cleanVars != nil {
				cleanVars["QRCode"+suffix] = mailer.SanitizeHeader(qrURL)
				cleanVars["QRCodeURL"+suffix] = mailer.SanitizeHeader(qrURL)
			}
			if needInline && (ct.htmlBody.hasVar("QRCode"+suffix) || ct.htmlBody.hasVar("QRCodeURL"+suffix)) {
				png, err := qrcode.EncodePNG(qrURL, qrcode.LevelM, qrModulePixels)
				if err != nil {
					return fmt.Errorf("生成二维码图片失败: %w", err)
				}
				cid := "img-" + secret.SHA256Hex(qrRaw)[:16] + "@" + cidDomain
				p.inlineImages = append(p.inlineImages, mailer.InlineImage{ContentID: cid, ContentType: "image/png", Name: "qr" + suffix + ".png", Data: png})
				htmlVars["QRCode"+suffix] = fmt.Sprintf(`<img src="cid:%s" width="%d" height="%d" alt="" />`, cid, qrDisplayPixels, qrDisplayPixels)
				htmlVars["QRCodeURL"+suffix] = "cid:" + cid
			}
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
	if in.useReplaceVars {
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
	return domaintpl.SplitLinkLabels(raw)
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
	ListScenarioPages(ctx context.Context, scenarioID string) ([]store.ScenarioPage, int, error)
}

type entryLinkSnapshotStore interface {
	GetScenarioPublishedSnapshot(ctx context.Context, scenarioID string) (store.ScenarioPublishedSnapshot, error)
}

func (s *Service) resolveScenarioEntryPath(ctx context.Context, scenarioID string) string {
	if snapStore, ok := s.store.(entryLinkSnapshotStore); ok {
		if snap, err := snapStore.GetScenarioPublishedSnapshot(ctx, scenarioID); err == nil {
			if ep, found := domainflow.ResolveEntryPage(snap.Scenario, snap.Pages); found {
				if p := domainflow.NormalizeEntryPath(ep.Path); p != "" {
					return p
				}
			}
		}
	}
	scStore, ok := s.store.(entryLinkScenarioStore)
	if !ok {
		return ""
	}
	sc, err := scStore.GetScenario(ctx, scenarioID)
	if err != nil {
		return ""
	}
	if eid := strings.TrimSpace(sc.EntryPageID); eid != "" {
		if page, perr := scStore.GetScenarioPage(ctx, eid); perr == nil {
			if p := domainflow.NormalizeEntryPath(page.Path); p != "" {
				return p
			}
		}
	}
	if pages, _, lerr := scStore.ListScenarioPages(ctx, scenarioID); lerr == nil {
		if ep, found := domainflow.ResolveEntryPage(sc, pages); found {
			return domainflow.NormalizeEntryPath(ep.Path)
		}
	}
	return ""
}

// trackingTargetWithEntry adds the site's configured entry-link formats to a
// send-time tracking target. Entry path resolution mirrors FlowEngine's
// RuntimeFindEntryPage (published snapshot first, then explicit EntryPageID,
// then first page). Formats that do not reference {entry} remain usable even
// when no entry page path can be resolved.
func (s *Service) trackingTargetWithEntry(ctx context.Context, site store.SiteService) trackingTarget {
	target := trackingTargetForSite(site)
	el := site.Config.EntryLink
	if !el.Enabled || len(el.Formats) == 0 || strings.TrimSpace(site.ScenarioID) == "" {
		return target
	}
	entryPath := s.resolveScenarioEntryPath(ctx, site.ScenarioID)
	formats := make(map[string]string, len(el.Formats))
	for name, tpl := range el.Formats {
		if domainsite.ValidateEntryLinkFormat(tpl) != nil {
			continue
		}
		if entryPath == "" && strings.Contains(tpl, "{entry}") {
			continue
		}
		formats[name] = tpl
	}
	if len(formats) == 0 {
		return target
	}
	target.entryPath = entryPath
	target.entryFormats = formats
	return target
}

func entryLinkURLForToken(target trackingTarget, token string) string {
	if len(target.entryFormats) > 0 {
		if tpl := target.entryFormats["default"]; tpl != "" && (target.entryPath != "" || !strings.Contains(tpl, "{entry}")) {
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
