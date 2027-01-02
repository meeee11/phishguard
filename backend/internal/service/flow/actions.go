package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"phishguard/internal/doctime"
	domainflow "phishguard/internal/domain/flow"
	"phishguard/internal/logutil"
	"phishguard/internal/redact"
	"phishguard/internal/store"
	"phishguard/internal/util"
	"phishguard/pkg/contract"
	"phishguard/pkg/msg"
	"phishguard/pkg/safeweb"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

func clampDelayMs(ms int) int { return min(max(ms, 0), domainflow.MaxFeedbackDelayMs) }

func buildFeedbackResult(actionType string, st domainflow.PipelineStep) *TransitionResult {
	if actionType == "" {
		actionType = string(domainflow.ActionFeedback)
	}
	res := &TransitionResult{
		Action: actionType, FeedbackMode: string(st.FeedbackMode), ErrorSelector: st.ErrorSelector,
		ClearFields: st.ClearFields, FocusField: st.FocusField, DelayMs: clampDelayMs(st.DelayMs),
		CustomEvent: st.CustomEvent, LockPage: st.LockPage != nil && *st.LockPage,
	}
	if st.Message == "" {
		res.Message = msg.M(contract.FlowAlertActionFailed, nil)
	} else {
		res.Message = msg.TextOf(st.Message)
	}
	return res
}

func (e *FlowEngine) executeStepAction(ctx context.Context, session *store.FlowSession, st domainflow.PipelineStep) (*TransitionResult, string, error) {
	switch st.Type {
	case string(domainflow.ActionNavigate):
		nextPage, err := e.resolveTargetPage(ctx, session.ScenarioID, st.TargetPageID, st.Path)
		if err != nil {
			return nil, "", fmt.Errorf("target page %s: %w", st.Path, err)
		}
		hop := canonicalClickPath(nextPage.Path)
		if plChain := pageLoadChainFromCtx(ctx); len(plChain) > 0 && hop != "" && slices.Contains(plChain, hop) {
			return nil, "", errPageLoadCycleBlocked
		}
		session.CurrentPageID = nextPage.ID
		if err := e.persistSession(ctx, session); err != nil {
			return nil, "", err
		}
		target := "/" + strings.Trim(nextPage.Path, "/")
		return &TransitionResult{Redirect: target, DelayMs: clampDelayMs(st.DelayMs), LockPage: true}, target, nil
	case string(domainflow.ActionRedirect):
		if st.URL == "" || !safeweb.ValidRedirectTarget(st.URL) {
			return alertResult(contract.FlowAlertConfigError), "", nil
		}
		if err := e.finishSession(ctx, session, "completed"); err != nil {
			return nil, "", err
		}
		e.writeFlowEvent(ctx, session, "flow_completed", map[string]string{"outcome": "redirect", "url": st.URL})
		return &TransitionResult{Redirect: st.URL, DelayMs: clampDelayMs(st.DelayMs), LockPage: true}, st.URL, nil
	case string(domainflow.ActionLanding), string(domainflow.ActionEndFlow):
		target := ""
		if nextPage, err := e.resolveTargetPage(ctx, session.ScenarioID, st.TargetPageID, st.Path); err == nil {
			target = "/" + strings.Trim(nextPage.Path, "/")
		} else if st.Path != "" {
			target = "/" + canonicalClickPath(st.Path)
		}
		if hop := canonicalClickPath(target); len(pageLoadChainFromCtx(ctx)) > 0 && hop != "" && slices.Contains(pageLoadChainFromCtx(ctx), hop) {
			return nil, "", errPageLoadCycleBlocked
		}
		if err := e.finishSession(ctx, session, "completed"); err != nil {
			return nil, "", err
		}
		if st.Type == string(domainflow.ActionLanding) {
			e.writeFlowEvent(ctx, session, "education_opened", nil)
		} else {
			e.writeFlowEvent(ctx, session, "flow_completed", map[string]string{"outcome": "end_flow"})
		}
		if target != "/" && target != "" {
			return &TransitionResult{Redirect: target, DelayMs: clampDelayMs(st.DelayMs), LockPage: true}, target, nil
		}
		return &TransitionResult{LockPage: true}, target, nil
	case string(domainflow.ActionFeedback):
		return buildFeedbackResult(st.Type, st), st.Message, nil
	default:
		return alertResult(contract.FlowAlertUnknownAction), "", nil
	}
}

func (e *FlowEngine) executePipeline(ctx context.Context, sc store.Scenario, session *store.FlowSession, steps []compiledPipelineStep, vl *varLookup) (*TransitionResult, error) {
	if len(steps) == 0 {
		return alertResult(contract.FlowAlertConfigError), nil
	}
	varsDirty := false
	persistVars := func() error {
		if !varsDirty {
			return nil
		}
		varsDirty = false
		return e.persistSession(ctx, session)
	}
	for idx, cs := range steps {
		st, stepID := cs.step, strconv.Itoa(idx)
		traceStep := func(matched bool, reason, detail string) {
			addTraceStep(ctx, EvalTraceStep{Kind: "pipeline_step", ID: stepID, Action: st.Type, Matched: matched, Reason: reason, Detail: detail})
		}
		if cs.when == invalidExpr {
			traceStep(false, "invalid_condition", "")
			continue
		}
		if cs.when != nil && !cs.when.eval(vl) {
			traceStep(false, "condition_false", "")
			continue
		}
		switch st.Type {
		case "set_var":
			if strings.HasPrefix(strings.TrimSpace(st.Value), "$") && redact.IsSensitiveField(st.Value) {
				traceStep(false, "sensitive_field_blocked", st.Key)
				continue
			}
			val := resolveStepValue(st.Value, vl)
			if !emailBlockedMode(ctx) {
				session.SetFlowVar(st.Key, val)
				varsDirty = true
			}
			if vl != nil {
				if vl.maps[nsVar] == nil {
					vl.maps[nsVar] = make(map[string]string)
				}
				vl.maps[nsVar][st.Key] = val
			}
			traceStep(true, "", st.Key+"="+val)
		case string(domainflow.ActionWebhook):
			if st.URL != "" && !webhookSuppressed(ctx) {
				e.enqueueWebhookCtx(ctx, st.URL, *session)
			}
			traceStep(true, "", st.URL)
		case "decision_http":
			var resMap map[string]string
			switch {
			case sandboxMode(ctx):
				resMap = map[string]string{"ok": "false", "status": "0", "error": "suppressed_in_sandbox"}
			case emailBlockedMode(ctx) || webhookSuppressed(ctx):
				resMap = map[string]string{"ok": "false", "status": "0", "error": "suppressed_email_blocked"}
			default:
				resMap = e.executeDecisionHTTP(ctx, sc.Config, st, vl)
			}
			if vl != nil {
				vl.maps[nsCheck] = resMap
			}
			traceStep(true, "", fmt.Sprintf("ok=%s status=%s err=%s", resMap["ok"], resMap["status"], resMap["error"]))
			if st.OnError == "fail" && resMap["ok"] != "true" {
				_ = persistVars()
				return buildFeedbackResult(string(domainflow.ActionFeedback), st), nil
			}
		case "navigate", "redirect", "landing", "end_flow", "feedback":
			if err := persistVars(); err != nil {
				return nil, err
			}
			res, detail, err := e.executeStepAction(ctx, session, st)
			if err != nil {
				return nil, err
			}
			if detail != "" || st.Type != string(domainflow.ActionRedirect) {
				traceStep(true, "", detail)
			}
			return res, nil
		default:
			logutil.Warnf("flow pipeline unknown step type=%s scenario=%s", st.Type, session.ScenarioID)
		}
	}
	if err := persistVars(); err != nil {
		return nil, err
	}
	return alertResult(contract.FlowAlertSubmitted), nil
}

func (e *FlowEngine) executeCompiledAction(ctx context.Context, sc store.Scenario, session *store.FlowSession, ct *compiledTransition, vl *varLookup) (*TransitionResult, error) {
	tr, cfg := ct.raw, ct.action
	if cfg.err != nil {
		logutil.Errorf("flow action config invalid JSON: scenario=%s transition=%s type=%s err=%v", session.ScenarioID, tr.ID, tr.ActionType, cfg.err)
	}
	switch tr.ActionType {
	case "navigate", "redirect", "landing", "end_flow", "feedback":
		if tr.ActionType == "navigate" && cfg.TargetPageID == "" && cfg.Path == "" {
			return alertResult(contract.FlowAlertConfigError), nil
		}
		res, _, err := e.executeStepAction(ctx, session, cfg.asStep(tr.ActionType))
		return res, err
	case "webhook":
		if cfg.URL != "" && !webhookSuppressed(ctx) {
			e.enqueueWebhookCtx(ctx, cfg.URL, *session)
		}
		if fb := strings.TrimSpace(cfg.Fallback); fb != "" {
			st := cfg.asStep(string(domainflow.ActionNavigate))
			st.Path = fb
			res, _, err := e.executeStepAction(ctx, session, st)
			return res, err
		}
		return alertResult(contract.FlowAlertSubmitted), nil
	case "pipeline":
		return e.executePipeline(ctx, sc, session, cfg.steps, vl)
	default:
		return alertResult(contract.FlowAlertUnknownAction), nil
	}
}

func (e *FlowEngine) finishSession(ctx context.Context, session *store.FlowSession, status string) error {
	if err := e.Store.FinishFlowSession(ctx, session.ID, status); err != nil {
		return fmt.Errorf("finish flow session: %w", err)
	}
	now := doctime.Now()
	session.Status, session.FinishedAt, session.LastActiveAt = status, now, now
	if hooks := deferredTxHooksFromCtx(ctx); hooks != nil {
		hooks.cacheDeleted = true
		hooks.cacheUpdated = false
		return nil
	}
	e.Cache.Delete(session.PageTokenHash)
	return nil
}

// ── Decision HTTP & Request Forensics ──

func containsAny(s string, subs ...string) bool {
	return slices.ContainsFunc(subs, func(sub string) bool { return strings.Contains(s, sub) })
}

func envAttrsFromMeta(meta SubmitMeta, now time.Time) map[string]string {
	ua := strings.ToLower(meta.UserAgent)
	dev := strings.ToLower(strings.TrimSpace(meta.DeviceTypeOverride))
	if dev == "" {
		switch {
		case ua == "":
			dev = "desktop"
		case containsAny(ua, "ipad", "tablet") || (strings.Contains(ua, "android") && !strings.Contains(ua, "mobile")):
			dev = "tablet"
		case containsAny(ua, "mobile", "iphone", "ipod", "android", "windows phone"):
			dev = "mobile"
		default:
			dev = "desktop"
		}
	}
	lang := strings.TrimSpace(meta.AcceptLanguage)
	if idx := strings.IndexAny(lang, ",;"); idx >= 0 {
		lang = strings.TrimSpace(lang[:idx])
	}
	return map[string]string{
		"ip": meta.IP, "user_agent": meta.UserAgent, "referer": meta.Referer,
		"device_type": dev, "os": strings.ToLower(util.MatchUARule(ua, util.UAOSRules, "other")), "browser": strings.ToLower(util.MatchUARule(ua, util.UABrowserRules, "other")),
		"lang": strings.ToLower(lang), "hour": fmt.Sprintf("%02d", now.Hour()),
	}
}

type breakerEntry struct {
	failures  int
	openUntil time.Time
}

type decisionBreaker struct {
	mu      sync.Mutex
	entries map[string]breakerEntry
}

func (b *decisionBreaker) allow(host string, now time.Time) bool {
	b.mu.Lock()
	ent, ok := b.entries[host]
	b.mu.Unlock()
	return !ok || ent.openUntil.IsZero() || !now.Before(ent.openUntil)
}

func (b *decisionBreaker) record(host string, ok bool, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ok {
		delete(b.entries, host)
		return
	}
	if b.entries == nil {
		b.entries = make(map[string]breakerEntry, 8)
	} else if len(b.entries) >= decisionBreakerCap {
		clear(b.entries)
	}
	ent := b.entries[host]
	if ent.failures++; ent.failures >= decisionBreakerThreshold {
		ent.openUntil, ent.failures = now.Add(decisionBreakerCooldown), 0
	}
	b.entries[host] = ent
}

func (e *FlowEngine) executeDecisionHTTP(ctx context.Context, scCfg domainflow.ScenarioConfig, step domainflow.PipelineStep, vl *varLookup) map[string]string {
	out := map[string]string{"ok": "false", "status": "0"}
	fail := func(code string) map[string]string { out["error"] = code; return out }

	rawURL := strings.TrimSpace(step.URL)
	parsedURL, parseErr := url.Parse(rawURL)
	if rawURL == "" || parseErr != nil || parsedURL.Host == "" || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") {
		return fail("invalid_url")
	}
	if !scCfg.DecisionHostAllowed(rawURL) {
		logutil.Warnf("flow decision_http denied: url=%s not in scenario decision_hosts", rawURL)
		return fail("host_not_allowlisted")
	}
	hostKey := strings.ToLower(parsedURL.Host)
	if !e.decisionBreaker.allow(hostKey, time.Now()) {
		return fail("circuit_open")
	}
	payloadMap := make(map[string]string, len(step.FieldMap))
	for outKey, srcExpr := range step.FieldMap {
		if redact.IsSensitiveField(outKey) || (strings.HasPrefix(strings.TrimSpace(srcExpr), "$") && redact.IsSensitiveField(srcExpr)) {
			return fail("sensitive_field_blocked")
		}
		payloadMap[outKey] = resolveStepValue(srcExpr, vl)
	}
	timeoutMs := step.TimeoutMs
	if timeoutMs <= 0 {
		timeoutMs = domainflow.DefaultDecisionMs
	}
	timeout := time.Duration(min(max(timeoutMs, 100), domainflow.MaxDecisionTimeout)) * time.Millisecond
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if e.ValidateURL != nil {
		if err := e.ValidateURL(rawURL); err != nil {
			logutil.Warnf("flow decision_http blocked url=%s: %v", rawURL, err)
			if !errors.Is(err, safeweb.ErrBlockedURL) {
				e.decisionBreaker.record(hostKey, false, time.Now())
			}
			return fail("ssrf_blocked")
		}
	} else {
		if parsedURL.User != nil || strings.ContainsAny(rawURL, "\r\n\x00") {
			return fail("ssrf_blocked")
		}
		if _, err := safeweb.ResolveHost(reqCtx, parsedURL.Hostname(), false); err != nil {
			logutil.Warnf("flow decision_http blocked/resolve failed url=%s: %v", rawURL, err)
			if errors.Is(err, safeweb.ErrBlockedURL) {
				return fail("ssrf_blocked")
			}
			e.decisionBreaker.record(hostKey, false, time.Now())
			return fail("network_error")
		}
	}

	method, reqURL := http.MethodPost, rawURL
	var reqBody io.Reader
	if strings.EqualFold(strings.TrimSpace(step.Method), http.MethodGet) {
		q := parsedURL.Query()
		for k, v := range payloadMap {
			q.Set(k, v)
		}
		parsedURL.RawQuery = q.Encode()
		method, reqURL = http.MethodGet, parsedURL.String()
	} else {
		reqBody = strings.NewReader(marshalJSONStr(payloadMap))
	}
	req, err := http.NewRequestWithContext(reqCtx, method, reqURL, reqBody)
	if err != nil {
		return fail("request_error")
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")

	client := *e.HTTPClient
	client.Timeout = timeout
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		e.decisionBreaker.record(hostKey, false, time.Now())
		return fail("network_error")
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, decisionMaxRespBytes))
	out["status"] = strconv.Itoa(resp.StatusCode)
	e.decisionBreaker.record(hostKey, resp.StatusCode < 500, time.Now())
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		out["ok"] = "true"
	case resp.StatusCode >= 500:
		out["error"] = "upstream_5xx"
	default:
		out["error"] = "upstream_4xx"
	}

	var parsed any
	if resp.StatusCode >= 200 && resp.StatusCode < 300 && len(body) > 0 && json.Unmarshal(body, &parsed) == nil {
		setScalar := func(k string, v any) {
			if k == "ok" || k == "status" || k == "error" {
				return
			}
			if s, ok := scalarToString(v); ok {
				out[k] = s
			}
		}
		if len(step.Extract) == 0 {
			if obj, ok := parsed.(map[string]any); ok {
				for k, v := range obj {
					setScalar(k, v)
				}
			}
		} else {
			for dstKey, jsonPath := range step.Extract {
				if v, ok := lookupJSONDotPath(parsed, jsonPath); ok {
					setScalar(dstKey, v)
				}
			}
		}
	}
	return out
}

func resolveStepValue(expr string, vl *varLookup) string {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "$") && vl != nil {
		if ref, _ := compileFieldRef(trimmed); ref.ns != nsRaw {
			return vl.get(ref)
		}
	}
	return expr
}

func lookupJSONDotPath(root any, dotPath string) (any, bool) {
	cur := root
	for _, p := range strings.Split(strings.TrimSpace(dotPath), ".") {
		if p == "" {
			continue
		}
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[p]; !ok {
			return nil, false
		}
	}
	return cur, true
}

func scalarToString(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", true
	case bool:
		return strconv.FormatBool(x), true
	case string, float64:
		return toString(v), true
	}
	return "", false
}

func (e *FlowEngine) fireWebhook(url string, session *store.FlowSession) {
	baseCtx := e.webhookCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	valCtx, valCancel := context.WithTimeout(baseCtx, 5*time.Second)
	err := e.validateURL(valCtx, url)
	valCancel()
	if err != nil {
		logutil.Errorf("flow webhook blocked url=%s: %v", url, err)
		return
	}
	body, _ := json.Marshal(map[string]any{
		"event_type": "form_submitted", "scenario_id": session.ScenarioID,
		"campaign_id": session.CampaignID, "target_id": session.TargetID, "fields": session.GetPublicVariables(),
	})
	for attempt := 0; attempt < 3 && baseCtx.Err() == nil; attempt++ {
		reqCtx, cancel := context.WithTimeout(baseCtx, 10*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			cancel()
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := e.HTTPClient.Do(req)
		if resp != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
		}
		cancel()
		if err == nil && resp != nil && resp.StatusCode < 500 {
			return
		}
		if attempt < 2 {
			timer := time.NewTimer(time.Duration(1<<attempt) * time.Second)
			select {
			case <-timer.C:
			case <-baseCtx.Done():
				timer.Stop()
				return
			}
		}
	}
}
