package sitehost

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"fishtool/internal/api/shared"
	domainsite "fishtool/internal/domain/site"
	"fishtool/internal/logutil"
	"fishtool/internal/redact"
	"fishtool/internal/service/events"
	"fishtool/internal/store"
	"fishtool/pkg/safeweb"
)

type callbackCaptureStore interface {
	CreateSiteCallbackCapture(ctx context.Context, item store.SiteCallbackCapture) (store.SiteCallbackCapture, error)
}

type callbackRateWindow struct {
	windowStart time.Time
	count       int
}

type compiledCallbackRule struct {
	path                string
	basePathLower       string
	slashPrefixLower    string
	wildcard            bool
	methods             map[string]bool
	methodsList         []string
	captureBody         bool
	maxBodyBytes        int
	captureHeaders      []string
	tokenParam          string
	corsAllowOrigin     string
	responseStatus      int
	responseContentType string
	responseBody        []byte
	redirectURL         string
	note                string
}

type compiledCallbackCapture struct {
	enabled     bool
	maxPerMin   int
	extraRedact []string
	rules       []compiledCallbackRule
}

var corsHeaderNameSafeRE = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

func compileCallbackCapture(raw domainsite.CallbackCaptureConfig) compiledCallbackCapture {
	out := compiledCallbackCapture{
		enabled:     raw.Enabled,
		maxPerMin:   cmp.Or(raw.MaxPerMinute, domainsite.DefaultCallbackRatePerMin),
		extraRedact: slices.Clone(raw.RedactKeys),
	}
	if !raw.Enabled || len(raw.Rules) == 0 {
		return out
	}
	for _, r := range raw.Rules {
		if r.Path == "" || r.Path == "/" || r.Path == "/*" {
			continue
		}
		wildcard := strings.HasSuffix(r.Path, "/*")
		basePath := strings.TrimSuffix(r.Path, "/*")
		baseLower := strings.ToLower(basePath)
		methodsList := r.Methods
		if len(methodsList) == 0 {
			methodsList = []string{http.MethodGet, http.MethodPost}
		}
		mset := make(map[string]bool, len(methodsList))
		for _, m := range methodsList {
			mset[m] = true
		}
		maxBody := r.MaxBodyBytes
		if maxBody <= 0 {
			maxBody = domainsite.DefaultCallbackBodyBytes
		}
		if maxBody > domainsite.MaxCallbackBodyBytes {
			maxBody = domainsite.MaxCallbackBodyBytes
		}
		tokenParam := cmp.Or(strings.TrimSpace(r.TokenParam), "t")
		var redir string
		if r.RedirectURL != "" && safeweb.ValidRedirectTarget(r.RedirectURL) {
			redir = r.RedirectURL
		}
		status := r.ResponseStatus
		if redir != "" {
			status = clampStatus(status, 300, 399, http.StatusFound)
		} else {
			status = clampStatus(status, 200, 599, http.StatusOK)
		}
		ct := cmp.Or(r.ResponseContentType, "application/json; charset=utf-8")
		body := []byte(r.ResponseBody)
		if len(body) == 0 && redir == "" && status != http.StatusNoContent {
			body = []byte(`{"ok":true}`)
		}
		hdrs := make([]string, 0, len(r.CaptureHeaders))
		for _, h := range r.CaptureHeaders {
			if c := textproto.CanonicalMIMEHeaderKey(strings.TrimSpace(h)); c != "" {
				hdrs = append(hdrs, c)
			}
		}
		out.rules = append(out.rules, compiledCallbackRule{
			path:                r.Path,
			basePathLower:       baseLower,
			slashPrefixLower:    baseLower + "/",
			wildcard:            wildcard,
			methods:             mset,
			methodsList:         slices.Clone(methodsList),
			captureBody:         r.CaptureBody,
			maxBodyBytes:        maxBody,
			captureHeaders:      hdrs,
			tokenParam:          tokenParam,
			corsAllowOrigin:     r.CORSAllowOrigin,
			responseStatus:      status,
			responseContentType: ct,
			responseBody:        body,
			redirectURL:         redir,
			note:                r.Note,
		})
	}
	slices.SortFunc(out.rules, func(a, b compiledCallbackRule) int {
		if a.wildcard != b.wildcard {
			if !a.wildcard {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(len(b.basePathLower), len(a.basePathLower)), cmp.Compare(a.path, b.path))
	})
	return out
}

func (c *compiledSiteConfig) matchCallback(urlPath string) (*compiledCallbackRule, bool) {
	if c == nil || !c.callbacks.enabled || len(c.callbacks.rules) == 0 {
		return nil, false
	}
	lower := strings.ToLower(urlPath)
	for i := range c.callbacks.rules {
		r := &c.callbacks.rules[i]
		if !r.wildcard {
			if lower == r.basePathLower {
				return r, true
			}
			continue
		}
		if lower == r.basePathLower || strings.HasPrefix(lower, r.slashPrefixLower) {
			return r, true
		}
	}
	return nil, false
}

func (sr *Runner) allowCallbackRate(siteID, clientIPKey string, limit int) bool {
	if limit <= 0 {
		limit = domainsite.DefaultCallbackRatePerMin
	}
	perIPLimit := max(limit/2, 15)
	if perIPLimit > limit {
		perIPLimit = limit
	}
	now := time.Now()
	sr.callbackRateMu.Lock()
	defer sr.callbackRateMu.Unlock()
	if sr.callbackRates == nil {
		sr.callbackRates = make(map[string]callbackRateWindow, 16)
	}
	if len(sr.callbackRates) > 2048 && now.Sub(sr.lastCallbackPrune) >= 5*time.Second {
		sr.lastCallbackPrune = now
		for k, w := range sr.callbackRates {
			if now.Sub(w.windowStart) >= time.Minute {
				delete(sr.callbackRates, k)
			}
		}
		if len(sr.callbackRates) > 4096 {
			drop := len(sr.callbackRates) - 3072
			for k := range sr.callbackRates {
				if strings.HasPrefix(k, "ip:") {
					delete(sr.callbackRates, k)
					drop--
					if drop <= 0 {
						break
					}
				}
			}
		}
	}
	checkKey := func(key string, capLimit int) bool {
		w := sr.callbackRates[key]
		if w.windowStart.IsZero() || now.Sub(w.windowStart) >= time.Minute {
			sr.callbackRates[key] = callbackRateWindow{windowStart: now, count: 1}
			return true
		}
		if w.count >= capLimit {
			return false
		}
		w.count++
		sr.callbackRates[key] = w
		return true
	}
	if clientIPKey != "" && !checkKey("ip:"+siteID+":"+clientIPKey, perIPLimit) {
		return false
	}
	return checkKey("site:"+siteID, limit)
}

func (sr *Runner) clearCallbackRate(siteID string) {
	if sr == nil || siteID == "" {
		return
	}
	sr.callbackRateMu.Lock()
	for k := range sr.callbackRates {
		if k == "site:"+siteID || strings.HasPrefix(k, "ip:"+siteID+":") {
			delete(sr.callbackRates, k)
		}
	}
	sr.callbackRateMu.Unlock()
}

func validCORSOrigin(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	sc := strings.ToLower(u.Scheme)
	return sc == "http" || sc == "https"
}

func sanitizeCORSReqHeaders(raw string) string {
	var safe []string
	for _, part := range strings.Split(raw, ",") {
		h := strings.TrimSpace(part)
		if h != "" && len(h) <= 64 && corsHeaderNameSafeRE.MatchString(h) {
			safe = append(safe, h)
			if len(safe) >= 24 {
				break
			}
		}
	}
	if len(safe) == 0 {
		return "Content-Type, Authorization, X-Requested-With, X-PhishGuard-Token"
	}
	return strings.Join(safe, ", ")
}

func applyCallbackCORS(w http.ResponseWriter, r *http.Request, rule *compiledCallbackRule) {
	if rule == nil || rule.corsAllowOrigin == "" {
		return
	}
	hdr := w.Header()
	switch {
	case rule.corsAllowOrigin == "*":
		hdr.Set("Access-Control-Allow-Origin", "*")
	case strings.EqualFold(rule.corsAllowOrigin, "reflect"):
		hdr.Add("Vary", "Origin")
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && validCORSOrigin(origin) {
			hdr.Set("Access-Control-Allow-Origin", origin)
			hdr.Set("Access-Control-Allow-Credentials", "true")
		} else if origin == "" {
			hdr.Set("Access-Control-Allow-Origin", "*")
		}
	default:
		hdr.Set("Access-Control-Allow-Origin", rule.corsAllowOrigin)
		hdr.Set("Access-Control-Allow-Credentials", "true")
		hdr.Add("Vary", "Origin")
	}
}

func (sc siteCtx) handleCallbackCapture(w http.ResponseWriter, r *http.Request, rule *compiledCallbackRule, start time.Time) {
	sr, siteID, cfg := sc.sr, sc.siteID, sc.cfg
	applyCallbackCORS(w, r, rule)
	if r.Method == http.MethodOptions && rule.corsAllowOrigin != "" {
		hdr := w.Header()
		hdr.Add("Vary", "Access-Control-Request-Method")
		hdr.Add("Vary", "Access-Control-Request-Headers")
		hdr.Set("Access-Control-Allow-Methods", strings.Join(rule.methodsList, ", ")+", OPTIONS")
		hdr.Set("Access-Control-Allow-Headers", sanitizeCORSReqHeaders(r.Header.Get("Access-Control-Request-Headers")))
		hdr.Set("Access-Control-Max-Age", "600")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !rule.methods[r.Method] {
		w.Header().Set("Allow", strings.Join(rule.methodsList, ", "))
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !sr.allowCallbackRate(siteID, shared.ClientIPKey(r), cfg.callbacks.maxPerMin) {
		http.Error(w, "too many callback requests", http.StatusTooManyRequests)
		return
	}

	bgCtx := context.WithoutCancel(r.Context())
	query := r.URL.Query()
	rawToken := strings.TrimSpace(query.Get(rule.tokenParam))
	if rawToken == "" {
		rawToken = strings.TrimSpace(r.Header.Get("X-PhishGuard-Token"))
	}

	var campaignID, targetID, tokenID, targetEmail, personID string
	var canaryTok store.TrackingToken
	attributed := false
	isCanary := false
	strictRedact := false
	if rawToken != "" {
		if tok, _, ok := sr.lookupTokenDigest(r, bgCtx, rawToken); ok && tok.CampaignID != "" && tok.TargetID != "" {
			// Prevent cross-site attribution & canary spoofing and respect afterCampaignEnd fallback policy.
			if sid, _, hasSite := sr.campaignSiteInfo(bgCtx, tok.CampaignID); hasSite && sid == siteID {
				strictRedact = sr.campaignRedactsPasswords(bgCtx, tok.CampaignID)
				if tok.IsCanary {
					isCanary, canaryTok = true, tok
				}
				if cfg.fallback.afterCampaignEnd && sr.campaignEnded(bgCtx, tok.CampaignID) {
					if !isCanary {
						sc.serveFallbackAndLog(w, r, start)
						return
					}
				} else {
					campaignID, targetID, tokenID, attributed = tok.CampaignID, tok.TargetID, tok.ID, true
					if !isCanary {
						if target, err := sr.store.GetTarget(bgCtx, tok.CampaignID, tok.TargetID); err == nil {
							targetEmail, personID = target.Email, target.PersonID
						}
					}
				}
			}
		}
	}

	redactedSet := make(map[string]bool)
	redactOpts := redact.Options{
		ExactKey:  strings.ToLower(rule.tokenParam),
		ExtraKeys: cfg.callbacks.extraRedact,
		Strict:    strictRedact,
	}

	// Redact & encode query params (also scrub inline Bearer/JWT/KV tokens inside non-sensitive values).
	queryOut := redact.RedactQueryValues(query, redactOpts, redactedSet)
	queryBytes, _ := json.Marshal(queryOut)

	// Capture & redact allowlisted headers.
	headersOut := make(map[string]string, len(rule.captureHeaders))
	for _, h := range rule.captureHeaders {
		if v := strings.TrimSpace(r.Header.Get(h)); v != "" {
			if redact.IsCallbackSensitiveKey(h, "", redactOpts.ExtraKeys) {
				headersOut[h] = redact.MaskSecret(h, v, strictRedact)
				redactedSet["header:"+strings.ToLower(h)] = true
			} else {
				scrubbed := redact.ScrubInline(v, "header", redactOpts, redactedSet)
				headersOut[h] = truncateUTF8(scrubbed, 512)
			}
		}
	}
	headersBytes, _ := json.Marshal(headersOut)

	// Optional bounded & redacted body capture: read up to a larger parse window so JSON/form/multipart
	// structures can be parsed and redacted BEFORE truncating to rule.maxBodyBytes.
	var bodyPreview string
	var bodyBytes int
	var bodyTruncated bool
	ct := strings.TrimSpace(r.Header.Get("Content-Type"))
	if rule.captureBody && r.Body != nil {
		parseCap := max(rule.maxBodyBytes*4, 64<<10)
		limited := http.MaxBytesReader(w, r.Body, int64(parseCap)+1)
		rawBody, readErr := io.ReadAll(limited)
		if readErr != nil {
			var maxErr *http.MaxBytesError
			if !strings.Contains(readErr.Error(), "request body too large") && !isMaxBytesErr(readErr, &maxErr) {
				http.Error(w, "failed to read request body", http.StatusBadRequest)
				return
			}
			bodyTruncated = true
		}
		bodyBytes = len(rawBody)
		if len(rawBody) > rule.maxBodyBytes {
			bodyTruncated = true
		}
		if len(rawBody) > parseCap {
			rawBody = rawBody[:parseCap]
			for len(rawBody) > 0 && !utf8.Valid(rawBody) {
				rawBody = rawBody[:len(rawBody)-1]
			}
		}
		if len(rawBody) > 0 {
			redacted := redact.RedactBody(string(rawBody), ct, redactOpts, redactedSet)
			if len(redacted) > rule.maxBodyBytes {
				bodyTruncated = true
				redacted = truncateUTF8(redacted, rule.maxBodyBytes)
			}
			bodyPreview = redacted
		}
	}

	refOpts := cfg.refererRedactOptions(redactOpts)
	refOpts.Strict = true
	safeReferer := redact.ScrubReferer(r.Referer(), refOpts, redactedSet)
	pathOpts := cfg.refererRedactOptions(redactOpts)
	safePath := redact.ScrubPath(r.URL.Path, "path", pathOpts, redactedSet)

	var redactedKeys []string
	for k := range redactedSet {
		redactedKeys = append(redactedKeys, k)
	}
	slices.Sort(redactedKeys)

	clientIP := shared.ClientIP(r)
	if isCanary {
		cbMeta, _ := json.Marshal(map[string]any{
			"rule_path":    rule.path,
			"method":       r.Method,
			"request_path": safePath,
			"body_bytes":   bodyBytes,
		})
		sr.recordCanaryEvent(bgCtx, canaryTok, "callback_captured", clientIP, truncateUTF8(r.UserAgent(), 512), "", string(cbMeta))
	} else {
		capItem := store.SiteCallbackCapture{
			SiteServiceID: siteID,
			RulePath:      rule.path,
			Method:        r.Method,
			RequestPath:   safePath,
			QueryJSON:     string(queryBytes),
			HeadersJSON:   string(headersBytes),
			BodyPreview:   bodyPreview,
			BodyBytes:     bodyBytes,
			BodyTruncated: bodyTruncated,
			ContentType:   truncateUTF8(ct, 128),
			RedactedKeys:  redactedKeys,
			SourceIP:      clientIP,
			UserAgent:     truncateUTF8(r.UserAgent(), 512),
			Referer:       truncateUTF8(safeReferer, 1024),
			Origin:        truncateUTF8(strings.TrimSpace(r.Header.Get("Origin")), 256),
			CampaignID:    campaignID,
			TargetID:      targetID,
			TokenID:       tokenID,
			TargetEmail:   targetEmail,
			Attributed:    attributed,
		}
		if cs, ok := sr.store.(callbackCaptureStore); ok {
			if _, err := cs.CreateSiteCallbackCapture(bgCtx, capItem); err != nil {
				logutil.Errorf("sitehost: create callback capture site=%s path=%s: %v", siteID, safePath, err)
			}
		}
	}

	var status, written int
	if rule.redirectURL != "" {
		http.Redirect(w, r, rule.redirectURL, rule.responseStatus)
		status = rule.responseStatus
	} else {
		w.Header().Set("Cache-Control", "no-store, max-age=0")
		if rule.responseStatus != http.StatusNoContent {
			w.Header().Set("Content-Type", rule.responseContentType)
		}
		w.WriteHeader(rule.responseStatus)
		if rule.responseStatus != http.StatusNoContent && len(rule.responseBody) > 0 {
			written, _ = w.Write(rule.responseBody)
		}
		status = rule.responseStatus
	}

	if !isCanary {
		sr.writeVisitLogRowWithReferer(r, siteID, safePath, clientIP, targetEmail, personID, truncateUTF8(safeReferer, 1024), attributed, status, written, start)
		if sr.broker != nil {
			sr.broker.Publish(events.Event{Topic: events.SiteTopic(siteID), Type: events.TypeSiteVisit, SiteID: siteID})
			if attributed && campaignID != "" {
				sr.PublishCampaignActivity(bgCtx, campaignID)
			}
		}
	}
}

func isMaxBytesErr(err error, target **http.MaxBytesError) bool {
	if err == nil {
		return false
	}
	if mbe, ok := err.(*http.MaxBytesError); ok {
		*target = mbe
		return true
	}
	return false
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	s = s[:maxBytes]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
