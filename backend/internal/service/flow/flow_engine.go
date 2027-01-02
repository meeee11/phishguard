package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"maps"
	"net/http"
	"phishguard/internal/doctime"
	domainflow "phishguard/internal/domain/flow"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/dropevent"
	"phishguard/internal/logutil"
	"phishguard/internal/redact"
	"phishguard/internal/store"
	"phishguard/internal/ttlcache"
	"phishguard/internal/util"
	"phishguard/pkg/contract"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
	"phishguard/pkg/safeweb"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	scenarioCacheTTL, sessionNotFoundCacheTTL                                                                   = 30 * time.Second, 5 * time.Second
	sessionTTL, cleanupInterval                                                                                 = 30 * time.Minute, 60 * time.Second
	sessionCacheMaxPerShd                                                                                       = (100_000 + ttlcache.NumShards - 1) / ttlcache.NumShards
	webhookQueueDepth, webhookDrainTimeout                                                                      = 64, 5 * time.Second
	decisionBreakerThreshold, decisionBreakerCap                                                                = 5, 128
	decisionBreakerCooldown, decisionMaxRespBytes                                                               = 30 * time.Second, 16 << 10
	pageLoadChainKey                                                                                            = "_page_load_chain"
	ctxTrace, ctxNoWebhook, ctxPageLoadChain, ctxFlowReqMeta, ctxSandbox, ctxEmailBlocked, ctxDeferredTx ctxKey = 0, 1, 2, 3, 4, 5, 6
)

type deferredTxHooks struct {
	webhooks     []webhookTask
	cacheUpdated bool
	cacheDeleted bool
	finalSession store.FlowSession
}

func deferredTxHooksFromCtx(ctx context.Context) *deferredTxHooks {
	if ctx == nil {
		return nil
	}
	h, _ := ctx.Value(ctxDeferredTx).(*deferredTxHooks)
	return h
}

type ctxKey uint8

func pageLoadChainFromCtx(ctx context.Context) []string {
	if ctx == nil {
		return nil
	}
	chain, _ := ctx.Value(ctxPageLoadChain).([]string)
	return chain
}

var (
	ErrSessionInactive      = errors.New("flow session is not active")
	errPageLoadCycleBlocked = errors.New("page_load cycle blocked")
	unfilledVarMarker       = regexp.MustCompile(`\{\{\.[A-Za-z0-9_.]+\}\}`)
	emptyTransitionBundle   = &compiledTransitionBundle{}
)

type FlowStore interface {
	GetScenario(context.Context, string) (store.Scenario, error)
	GetScenarioPublishedSnapshot(context.Context, string) (domainflow.ScenarioPublishedSnapshot, error)
	ListScenarioPages(context.Context, string) ([]store.ScenarioPage, int, error)
	ListAllScenarioTransitions(context.Context, string) ([]store.ScenarioTransition, error)
	CreateFlowSession(context.Context, store.FlowSession) (store.FlowSession, error)
	GetFlowSessionByToken(context.Context, string) (store.FlowSession, error)
	UpdateFlowSession(context.Context, store.FlowSession) (store.FlowSession, error)
	FinishFlowSession(context.Context, string, string) error
	BatchExpireFlowSessions(context.Context, doctime.Instant, int) ([]string, error)
	GetTrackingTokenByHash(context.Context, string) (store.TrackingToken, error)
	GetCampaign(context.Context, string) (store.Campaign, error)
	GetTarget(context.Context, string, string) (store.CampaignTarget, error)
	WriteCampaignEvent(context.Context, store.CampaignEvent) error
	WriteDropEvent(context.Context, store.DropEvent) error
}

type EvalTraceStep struct {
	Kind     string `json:"kind"`
	ID       string `json:"id,omitempty"`
	Trigger  string `json:"trigger,omitempty"`
	Action   string `json:"action,omitempty"`
	Priority int    `json:"priority,omitempty"`
	Matched  bool   `json:"matched"`
	Reason   string `json:"reason,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

type TransitionResult struct {
	Redirect            string      `json:"redirect,omitempty"`
	Action              string      `json:"action,omitempty"`
	Message             msg.Message `json:"-"`
	FeedbackMode        string      `json:"feedback_mode,omitempty"`
	ErrorSelector       string      `json:"error_selector,omitempty"`
	ClearFields         []string    `json:"clear_fields,omitempty"`
	FocusField          string      `json:"focus_field,omitempty"`
	DelayMs             int         `json:"delay_ms,omitempty"`
	CustomEvent         string      `json:"custom_event,omitempty"`
	LockPage            bool        `json:"-"`
	MatchedTransitionID string      `json:"-"`
	MatchedActionType   string      `json:"-"`
}

type Rendering struct {
	Redirect      string   `json:"redirect,omitempty"`
	Action        string   `json:"action,omitempty"`
	Message       string   `json:"message,omitempty"`
	FeedbackMode  string   `json:"feedback_mode,omitempty"`
	ErrorSelector string   `json:"error_selector,omitempty"`
	ClearFields   []string `json:"clear_fields,omitempty"`
	FocusField    string   `json:"focus_field,omitempty"`
	DelayMs       int      `json:"delay_ms,omitempty"`
	CustomEvent   string   `json:"custom_event,omitempty"`
}

func (r *TransitionResult) Render(lang i18n.Language) Rendering {
	if r == nil {
		return Rendering{}
	}
	out := Rendering{
		Redirect: r.Redirect, Action: r.Action, FeedbackMode: r.FeedbackMode,
		ErrorSelector: r.ErrorSelector, ClearFields: r.ClearFields,
		FocusField: r.FocusField, DelayMs: r.DelayMs, CustomEvent: r.CustomEvent,
	}
	if r.Message.Key.Valid() || r.Message.Text != "" {
		out.Message = i18n.Render(lang, r.Message)
	}
	return out
}

type SubmitMeta struct {
	IP, UserAgent, Referer, AcceptLanguage, FormID, ButtonAction, DeviceTypeOverride, MountPrefix, TokenID string
	PasswordFields                                                                                         []string
	ScannerSuspected, InvalidTokenSuspected                                                                int
	RedactPasswords, RedactPasswordsResolved                                                               bool
}

type AccessDeniedError struct{ RedirectPath string }

func (e *AccessDeniedError) Error() string { return "access denied, redirect to " + e.RedirectPath }

type RedirectRequiredError struct{ URL string }

func (e *RedirectRequiredError) Error() string { return "redirect required: " + e.URL }

// ── Sharded Session Cache ──

type sessionEntry struct {
	session   *store.FlowSession
	notFound  bool
	expiresAt time.Time
}

type sessionCache struct {
	m        ttlcache.Sharded[string, sessionEntry]
	ttl      time.Duration
	stopFunc func()
}

func sessionShardHash(tokenHash string) uint32 {
	if len(tokenHash) > 8 {
		tokenHash = tokenHash[:8]
	}
	h := ttlcache.FNV32a(tokenHash)
	return h ^ (h >> 6)
}

func newSessionCache(ttl, interval time.Duration) *sessionCache {
	c := &sessionCache{ttl: ttl}
	c.stopFunc = ttlcache.StartSweep(interval, func() { c.m.Prune(nil) })
	return c
}

func (c *sessionCache) getState(tokenHash string) (*store.FlowSession, bool, bool) {
	entry, ok := c.m.Get(sessionShardHash(tokenHash), tokenHash)
	if !ok {
		return nil, false, false
	}
	if entry.notFound {
		return nil, true, true
	}
	cp := *entry.session
	return &cp, false, true
}

func (c *sessionCache) shardEpoch(tokenHash string) uint64 {
	return c.m.Epoch(sessionShardHash(tokenHash))
}

func (c *sessionCache) putEntryIfEpoch(tokenHash string, entry sessionEntry, forceEvict bool, expectedEpoch uint64) {
	c.putEntryMode(tokenHash, entry, forceEvict, expectedEpoch, true, false)
}

func (c *sessionCache) putEntryMode(tokenHash string, entry sessionEntry, forceEvict bool, expectedEpoch uint64, checkEpoch, bumpEpoch bool) {
	c.m.MutateEpoch(sessionShardHash(tokenHash), tokenHash, sessionCacheMaxPerShd, max(sessionCacheMaxPerShd/10, 1),
		expectedEpoch, checkEpoch, bumpEpoch, forceEvict,
		func(cur ttlcache.Entry[sessionEntry], ok bool, now time.Time) (ttlcache.Entry[sessionEntry], bool) {
			if entry.notFound && ok && !cur.Val.notFound && now.Before(cur.ExpiresAt) {
				return cur, false
			}
			return ttlcache.Entry[sessionEntry]{Val: entry, ExpiresAt: entry.expiresAt}, true
		})
}

func (c *sessionCache) Set(tokenHash string, fs *store.FlowSession) {
	if fs != nil {
		cp := *fs
		c.putEntryMode(tokenHash, sessionEntry{session: &cp, expiresAt: time.Now().Add(c.ttl)}, true, 0, false, true)
	}
}

func (c *sessionCache) Delete(tokenHash string) {
	c.m.Delete(sessionShardHash(tokenHash), tokenHash)
}

func (c *sessionCache) stop() {
	if c.stopFunc != nil {
		c.stopFunc()
	}
}

// ── Template Substitution ──

func isVarMarkerKey(key string) bool {
	if len(key) == 0 {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

// substituteTemplateVars performs single-pass {{.key}} substitution with HTML
// escaping. When stripUnknown is true, unknown markers matching {{.[A-Za-z0-9_.]+}}
// are removed in the same pass without touching substituted values or running a
// secondary regex. When preserveLayoutTokens is true, {{.content}} and
// {{.page.Title}} are left untouched for layout assembly.
func substituteTemplateVars(content string, vars map[string]string, stripUnknown, preserveLayoutTokens bool) string {
	if !strings.Contains(content, "{{.") {
		return content
	}
	if !stripUnknown && len(vars) == 0 {
		return content
	}
	var sb strings.Builder
	wrote, pos := false, 0
	ensureBuf := func(upto int) {
		if !wrote {
			sb.Grow(len(content) + 64)
			sb.WriteString(content[:upto])
			wrote = true
		} else {
			sb.WriteString(content[pos:upto])
		}
	}
	for pos < len(content) {
		rel := strings.Index(content[pos:], "{{.")
		if rel < 0 {
			break
		}
		start, afterOpen := pos+rel, pos+rel+3
		relClose := strings.Index(content[afterOpen:], "}}")
		if relClose < 0 {
			break
		}
		closeIdx := afterOpen + relClose
		if inner := strings.Index(content[afterOpen:closeIdx], "{{."); inner >= 0 {
			if wrote {
				sb.WriteString(content[pos : afterOpen+inner])
			}
			pos = afterOpen + inner
			continue
		}
		key := content[afterOpen:closeIdx]
		if preserveLayoutTokens && (key == "content" || key == "page.Title") {
			if wrote {
				sb.WriteString(content[pos : closeIdx+2])
			}
		} else if val, ok := vars[key]; ok {
			ensureBuf(start)
			sb.WriteString(html.EscapeString(val))
		} else if stripUnknown && isVarMarkerKey(key) {
			ensureBuf(start)
		} else if wrote {
			sb.WriteString(content[pos : closeIdx+2])
		}
		pos = closeIdx + 2
	}
	if !wrote {
		return content
	}
	sb.WriteString(content[pos:])
	return sb.String()
}

// ── FlowEngine & Copy-on-Write Scenario Cache ──

type FlowEngine struct {
	Store       FlowStore
	Cache       *sessionCache
	HTTPClient  *http.Client
	ValidateURL func(string) error

	sessionLocks         util.KeyedLock
	webhookMu            sync.Mutex
	webhookClosed        bool
	webhookQueue         chan webhookTask
	webhookCtx           context.Context
	webhookCancel        context.CancelFunc
	webhookWG, cleanupWG sync.WaitGroup
	webhookOnce          sync.Once
	formSubmitNotifier   func(ctx context.Context, campaignID, targetID string, fields map[string]string)
	emailBlocker         func(email string) bool
	emailBlockActive     func() bool
	drops                *dropevent.Recorder
	scenarioCache        scenarioCache
	decisionBreaker      decisionBreaker
}

func (e *FlowEngine) lockSession(key string) func() {
	return e.sessionLocks.Lock(key)
}

type compiledPublishedScenario struct {
	scenario               store.Scenario
	safeThemeCSS           string
	pagesByID, pagesByPath map[string]store.ScenarioPage
	pageCfgByID            map[string]domainflow.PageConfig
	entryPage              store.ScenarioPage
	hasEntry               bool
	transitions            map[string]*compiledTransitionBundle
}

type ttlEntry struct {
	val     *compiledPublishedScenario
	expires time.Time
}

type scenarioCache struct {
	mu          sync.RWMutex
	epoch       atomic.Uint64
	entries     map[string]ttlEntry
	anonRenders map[anonRenderKey]anonRenderEntry
	sfCompiled  util.Singleflight[string, *compiledPublishedScenario]
	sfAnon      util.Singleflight[anonRenderKey, string]
}

func compileScenarioSnapshot(rawSnap domainflow.ScenarioPublishedSnapshot) *compiledPublishedScenario {
	c := &compiledPublishedScenario{
		scenario:    rawSnap.Scenario,
		pagesByID:   make(map[string]store.ScenarioPage, len(rawSnap.Pages)),
		pagesByPath: make(map[string]store.ScenarioPage, len(rawSnap.Pages)),
		pageCfgByID: make(map[string]domainflow.PageConfig, len(rawSnap.Pages)),
		transitions: make(map[string]*compiledTransitionBundle, len(rawSnap.Pages)),
	}
	if rawSnap.Scenario.ThemeCSS != "" {
		c.safeThemeCSS = styleCloseRe.ReplaceAllString(rawSnap.Scenario.ThemeCSS, `<\/style`)
	}
	for _, p := range rawSnap.Pages {
		c.pagesByID[p.ID], c.pagesByPath[canonicalClickPath(p.Path)] = p, p
		c.pageCfgByID[p.ID] = domainflow.ParsePageConfig(p.ConfigJSON)
	}
	if ep, ok := domainflow.ResolveEntryPage(c.scenario, rawSnap.Pages); ok {
		c.entryPage, c.hasEntry = ep, true
	}
	byPage := make(map[string][]store.ScenarioTransition, len(rawSnap.Pages))
	for _, tr := range rawSnap.Transitions {
		byPage[tr.FromPageID] = append(byPage[tr.FromPageID], tr)
	}
	for _, p := range rawSnap.Pages {
		c.transitions[p.ID] = buildCompiledTransitionBundle(byPage[p.ID])
	}
	return c
}

func (e *FlowEngine) runtimeCompiled(ctx context.Context, scenarioID string) (*compiledPublishedScenario, error) {
	now := time.Now()
	e.scenarioCache.mu.RLock()
	if ent, ok := e.scenarioCache.entries[scenarioID]; ok && now.Before(ent.expires) {
		e.scenarioCache.mu.RUnlock()
		return ent.val, nil
	}
	e.scenarioCache.mu.RUnlock()

	return e.scenarioCache.sfCompiled.Do(scenarioID, func() (*compiledPublishedScenario, error) {
		now := time.Now()
		startEpoch := e.scenarioCache.epoch.Load()
		e.scenarioCache.mu.RLock()
		if ent, ok := e.scenarioCache.entries[scenarioID]; ok && now.Before(ent.expires) {
			e.scenarioCache.mu.RUnlock()
			return ent.val, nil
		}
		e.scenarioCache.mu.RUnlock()

		var compiled *compiledPublishedScenario
		rawSnap, err := e.Store.GetScenarioPublishedSnapshot(ctx, scenarioID)
		if err == nil {
			compiled = compileScenarioSnapshot(rawSnap)
		} else {
			if !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
			sc, err := e.Store.GetScenario(ctx, scenarioID)
			if err != nil {
				return nil, err
			}
			pages, _, err := e.Store.ListScenarioPages(ctx, scenarioID)
			if err != nil {
				return nil, err
			}
			trans, err := e.Store.ListAllScenarioTransitions(ctx, scenarioID)
			if err != nil {
				return nil, err
			}
			compiled = compileScenarioSnapshot(domainflow.ScenarioPublishedSnapshot{
				Scenario: sc, Pages: pages, Transitions: trans,
			})
		}

		e.scenarioCache.mu.Lock()
		if e.scenarioCache.epoch.Load() == startEpoch {
			if e.scenarioCache.entries == nil {
				e.scenarioCache.entries = make(map[string]ttlEntry, 16)
			}
			if len(e.scenarioCache.entries) >= 512 {
				maps.DeleteFunc(e.scenarioCache.entries, func(_ string, ent ttlEntry) bool { return !now.Before(ent.expires) })
				if len(e.scenarioCache.entries) >= 512 {
					clear(e.scenarioCache.entries)
				}
			}
			e.scenarioCache.entries[scenarioID] = ttlEntry{val: compiled, expires: time.Now().Add(scenarioCacheTTL)}
		}
		e.scenarioCache.mu.Unlock()
		return compiled, nil
	})
}

func pageOrNotFound(m map[string]store.ScenarioPage, k string) (store.ScenarioPage, error) {
	if p, ok := m[k]; ok {
		return p, nil
	}
	return store.ScenarioPage{}, store.ErrNotFound
}

func (e *FlowEngine) RuntimeScenario(ctx context.Context, scenarioID string) (store.Scenario, error) {
	pub, err := e.runtimeCompiled(ctx, scenarioID)
	if err != nil {
		return store.Scenario{}, err
	}
	return pub.scenario, nil
}

func (e *FlowEngine) RuntimePageByPath(ctx context.Context, scenarioID, path string) (store.ScenarioPage, error) {
	pub, err := e.runtimeCompiled(ctx, scenarioID)
	if err != nil {
		return store.ScenarioPage{}, err
	}
	return pageOrNotFound(pub.pagesByPath, canonicalClickPath(path))
}

func (e *FlowEngine) RuntimePageByID(ctx context.Context, scenarioID, pageID string) (store.ScenarioPage, error) {
	pub, err := e.runtimeCompiled(ctx, scenarioID)
	if err != nil {
		return store.ScenarioPage{}, err
	}
	return pageOrNotFound(pub.pagesByID, pageID)
}

func (e *FlowEngine) RuntimeFindEntryPage(ctx context.Context, sc store.Scenario) (store.ScenarioPage, error) {
	pub, err := e.runtimeCompiled(ctx, sc.ID)
	if err != nil {
		return store.ScenarioPage{}, err
	}
	if !pub.hasEntry {
		return store.ScenarioPage{}, fmt.Errorf("scenario has no pages")
	}
	return pub.entryPage, nil
}

func (e *FlowEngine) runtimeTransitionBundle(ctx context.Context, scenarioID, pageID string) (*compiledTransitionBundle, error) {
	pub, err := e.runtimeCompiled(ctx, scenarioID)
	if err != nil {
		return nil, err
	}
	if b, ok := pub.transitions[pageID]; ok {
		return b, nil
	}
	return emptyTransitionBundle, nil
}

func (e *FlowEngine) InvalidateScenarioCache() {
	if e != nil {
		e.scenarioCache.mu.Lock()
		e.scenarioCache.epoch.Add(1)
		clear(e.scenarioCache.entries)
		clear(e.scenarioCache.anonRenders)
		e.scenarioCache.mu.Unlock()
	}
}

func (e *FlowEngine) SetEmailBlocker(fn func(email string) bool) { e.emailBlocker = fn }

func (e *FlowEngine) SetEmailBlockActive(fn func() bool) { e.emailBlockActive = fn }

func (e *FlowEngine) hasEmailBlocker() bool {
	if e == nil || e.emailBlocker == nil {
		return false
	}
	return e.emailBlockActive == nil || e.emailBlockActive()
}

func (e *FlowEngine) SetFormSubmitNotifier(fn func(ctx context.Context, campaignID, targetID string, fields map[string]string)) {
	e.formSubmitNotifier = fn
}

func (e *FlowEngine) validateURL(ctx context.Context, raw string) error {
	if e.ValidateURL != nil {
		return e.ValidateURL(raw)
	}
	_, err := safeweb.ValidateURLContext(ctx, raw)
	return err
}

func NewFlowEngine(st FlowStore) *FlowEngine {
	safeClient := safeweb.NewClient()
	safeClient.Timeout = 30 * time.Second
	webhookCtx, webhookCancel := context.WithCancel(context.Background())
	e := &FlowEngine{
		Store: st, Cache: newSessionCache(sessionTTL, cleanupInterval), HTTPClient: safeClient,
		webhookQueue: make(chan webhookTask, webhookQueueDepth),
		webhookCtx:   webhookCtx, webhookCancel: webhookCancel, drops: dropevent.New(st),
	}
	const webhookWorkers = 4
	e.webhookWG.Add(webhookWorkers)
	for range webhookWorkers {
		go func() {
			defer e.webhookWG.Done()
			for task := range e.webhookQueue {
				if e.webhookCtx.Err() != nil {
					return
				}
				e.fireWebhook(task.url, &task.session)
			}
		}()
	}
	return e
}

type webhookTask struct {
	url     string
	session store.FlowSession
}

func (e *FlowEngine) enqueueWebhookCtx(ctx context.Context, url string, session store.FlowSession) {
	if hooks := deferredTxHooksFromCtx(ctx); hooks != nil {
		hooks.webhooks = append(hooks.webhooks, webhookTask{url: url, session: session})
		return
	}
	e.enqueueWebhook(url, session)
}

func (e *FlowEngine) enqueueWebhook(url string, session store.FlowSession) {
	e.webhookMu.Lock()
	defer e.webhookMu.Unlock()
	if e.webhookClosed || e.webhookQueue == nil {
		return
	}
	select {
	case e.webhookQueue <- webhookTask{url, session}:
	default:
		logutil.Warnf("flow webhook queue full (depth %d), dropping url=%s", webhookQueueDepth, url)
	}
}

func (e *FlowEngine) Close() {
	if e == nil {
		return
	}
	if e.webhookQueue != nil {
		e.webhookOnce.Do(func() {
			e.webhookMu.Lock()
			e.webhookClosed = true
			close(e.webhookQueue)
			e.webhookMu.Unlock()
		})
		done := make(chan struct{})
		go func() { e.webhookWG.Wait(); close(done) }()
		timer := time.NewTimer(webhookDrainTimeout)
		select {
		case <-done:
			timer.Stop()
		case <-timer.C:
			e.webhookCancel()
			<-done
		}
		e.webhookCancel()
	}
	if e.Cache != nil {
		e.Cache.stop()
	}
	e.cleanupWG.Wait()
}

func (e *FlowEngine) CreateSessionWithToken(ctx context.Context, rawToken, scenarioID, campaignID, targetID string, initialPageID ...string) (string, store.FlowSession, error) {
	now := doctime.Now()
	curPageID := ""
	if len(initialPageID) > 0 {
		curPageID = strings.TrimSpace(initialPageID[0])
	}
	// Leave ID empty so store generates an independent random ID; never persist raw bearer page tokens as primary keys.
	session := store.FlowSession{
		PageTokenHash: TokenHash(rawToken),
		ScenarioID:    scenarioID, CampaignID: campaignID, TargetID: targetID,
		CurrentPageID: curPageID,
		VariablesJSON: "{}", VisitedPages: "[]", SubmittedPages: "[]",
		StartedAt: now, LastActiveAt: now, Status: "active",
	}
	created, err := e.Store.CreateFlowSession(ctx, session)
	if err != nil {
		e.Cache.Delete(session.PageTokenHash)
		return "", created, err
	}
	e.Cache.Set(created.PageTokenHash, &created)
	return rawToken, created, nil
}

func (e *FlowEngine) GetSession(ctx context.Context, publicToken string) (*store.FlowSession, error) {
	return e.GetSessionByHash(ctx, TokenHash(publicToken))
}

func (e *FlowEngine) GetSessionByHash(ctx context.Context, tokenHash string) (*store.FlowSession, error) {
	fs, err := e.CachedSessionByHash(ctx, tokenHash)
	if err != nil {
		return nil, err
	}
	if fs.Status != "active" {
		return nil, ErrSessionInactive
	}
	return &fs, nil
}

func (e *FlowEngine) SessionCompletedWithCompletionPath(ctx context.Context, publicToken string) bool {
	if e == nil || strings.TrimSpace(publicToken) == "" {
		return false
	}
	fs, err := e.CachedSessionByHash(ctx, TokenHash(publicToken))
	if err != nil || fs.Status != "completed" {
		return false
	}
	sc, err := e.RuntimeScenario(ctx, fs.ScenarioID)
	return err == nil && sc.Config.ReentryPolicy != domainflow.ReentryNewSessionOnComplete &&
		sc.Config.ReentryPolicy != domainflow.ReentryAlwaysFresh && strings.TrimSpace(sc.CompletionPath) != ""
}

func (e *FlowEngine) ScenarioReentryPolicy(ctx context.Context, scenarioID string) domainflow.ReentryPolicy {
	if e != nil && strings.TrimSpace(scenarioID) != "" {
		if sc, err := e.RuntimeScenario(ctx, scenarioID); err == nil {
			return sc.Config.ReentryPolicy
		}
	}
	return domainflow.ReentryDefault
}

func (e *FlowEngine) CachedSessionByHash(ctx context.Context, tokenHash string) (store.FlowSession, error) {
	if e == nil || tokenHash == "" {
		return store.FlowSession{}, store.ErrNotFound
	}
	var epoch uint64
	if e.Cache != nil {
		if fs, notFound, hit := e.Cache.getState(tokenHash); hit {
			if notFound || fs == nil {
				return store.FlowSession{}, store.ErrNotFound
			}
			return *fs, nil
		}
		epoch = e.Cache.shardEpoch(tokenHash)
	}
	loaded, err := e.Store.GetFlowSessionByToken(ctx, tokenHash)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) && e.Cache != nil {
			e.Cache.putEntryIfEpoch(tokenHash, sessionEntry{notFound: true, expiresAt: time.Now().Add(sessionNotFoundCacheTTL)}, false, epoch)
		}
		return store.FlowSession{}, err
	}
	if e.Cache != nil {
		cp := loaded
		e.Cache.putEntryIfEpoch(tokenHash, sessionEntry{session: &cp, expiresAt: time.Now().Add(e.Cache.ttl)}, true, epoch)
	}
	return loaded, nil
}

func (e *FlowEngine) withActiveSession(ctx context.Context, session *store.FlowSession, fn func() error) error {
	if session == nil || session.PageTokenHash == "" {
		return fmt.Errorf("invalid flow session")
	}
	unlock := e.lockSession(session.PageTokenHash)
	defer unlock()
	current, err := e.CachedSessionByHash(ctx, session.PageTokenHash)
	if err != nil {
		return err
	}
	if current.Status != "active" {
		return ErrSessionInactive
	}
	*session = current
	return fn()
}

func (e *FlowEngine) persistSession(ctx context.Context, session *store.FlowSession) error {
	updated, err := e.Store.UpdateFlowSession(ctx, *session)
	if err != nil {
		if e.Cache != nil && session != nil && session.PageTokenHash != "" {
			e.Cache.Delete(session.PageTokenHash)
		}
		return err
	}
	*session = updated
	if hooks := deferredTxHooksFromCtx(ctx); hooks != nil {
		hooks.finalSession = updated
		hooks.cacheUpdated = true
		hooks.cacheDeleted = false
		return nil
	}
	e.Cache.Set(session.PageTokenHash, session)
	return nil
}

func (e *FlowEngine) applyEmailBlockContext(ctx context.Context, session *store.FlowSession, channel, detail string) (context.Context, bool) {
	if !e.hasEmailBlocker() || session == nil || session.CampaignID == "" || session.TargetID == "" {
		return ctx, false
	}
	if blocked, _ := e.drops.EmailBlocked(ctx, e.emailBlocker, session.CampaignID, session.TargetID, channel, detail); blocked {
		return context.WithValue(context.WithValue(ctx, ctxNoWebhook, true), ctxEmailBlocked, true), true
	}
	return ctx, false
}

func (e *FlowEngine) recordDrop(ctx context.Context, session *store.FlowSession, kind, channel, detail string) {
	e.drops.Record(ctx, store.DropEvent{
		Kind: kind, CampaignID: session.CampaignID, TargetID: session.TargetID, Channel: channel, Detail: detail,
	})
}

func alertResult(key msg.Key) *TransitionResult {
	return &TransitionResult{Action: string(domainflow.ActionFeedback), FeedbackMode: string(domainflow.FeedbackAlert), Message: msg.M(key, nil)}
}

func firstOrZero[T any](s []T) (z T) {
	if len(s) > 0 {
		return s[0]
	}
	return z
}

func autoTimerFromBundle(b *compiledTransitionBundle, err error) (int, bool) {
	if err == nil && b != nil && b.hasAutoTimer {
		return b.autoTimerSeconds, b.autoTimerSilent
	}
	return 0, false
}

func addTraceStep(ctx context.Context, step EvalTraceStep) {
	if steps, ok := ctx.Value(ctxTrace).(*[]EvalTraceStep); ok && steps != nil {
		*steps = append(*steps, step)
	}
}

func webhookSuppressed(ctx context.Context) bool { v, _ := ctx.Value(ctxNoWebhook).(bool); return v }

func sandboxMode(ctx context.Context) bool { v, _ := ctx.Value(ctxSandbox).(bool); return v }

func emailBlockedMode(ctx context.Context) bool { v, _ := ctx.Value(ctxEmailBlocked).(bool); return v }

// ── Page Rendering ──

func (e *FlowEngine) RenderPage(ctx context.Context, session *store.FlowSession, page store.ScenarioPage, behaviors domaintracking.Behaviors, opts ...RenderOptions) (string, error) {
	renderOpts := normalizeRenderOptions(firstOrZero(opts))
	var content string
	err := e.withActiveSession(ctx, session, func() error {
		now := doctime.New(util.Now())
		pub, err := e.runtimeCompiled(ctx, session.ScenarioID)
		if err != nil {
			return fmt.Errorf("load scenario: %w", err)
		}
		sc := pub.scenario
		if !e.isPageAccessible(sc.AccessPolicy, page, session) {
			if cur, ok := pub.pagesByID[session.CurrentPageID]; ok {
				return &AccessDeniedError{RedirectPath: "/" + cur.Path}
			}
			return fmt.Errorf("access denied")
		}
		transBundle := pub.transitions[page.ID]
		if transBundle == nil {
			transBundle = emptyTransitionBundle
		}
		hasMarkers := strings.Contains(page.HTMLContent, "{{.") || strings.Contains(sc.LayoutHTML, "{{.")
		var targetAttrs, campaignAttrs map[string]string
		if (hasMarkers && (strings.Contains(page.HTMLContent, "{{.target.") || strings.Contains(sc.LayoutHTML, "{{.target."))) || (transBundle.hasPageLoad && transBundle.pageLoadDeps&depTarget != 0) {
			targetAttrs = e.loadTargetAttrs(ctx, session.CampaignID, session.TargetID)
		}
		if (hasMarkers && (strings.Contains(page.HTMLContent, "{{.campaign.") || strings.Contains(sc.LayoutHTML, "{{.campaign."))) || (transBundle.hasPageLoad && transBundle.pageLoadDeps&depCampaign != 0) {
			campaignAttrs = e.loadCampaignAttrs(ctx, session.CampaignID)
		}

		sessionVars := parseSessionVars(session.VariablesJSON)
		ctx, _ = e.applyEmailBlockContext(ctx, session, "flow", "邮箱在黑名单中，页面加载动作不入库")
		ctx = context.WithValue(ctx, ctxFlowReqMeta, renderOpts.Meta)
		chain := pageLoadChainFromVars(sessionVars)
		curCanon := canonicalClickPath(page.Path)
		if curCanon != "" && !slices.Contains(chain, curCanon) {
			chain = append(chain, curCanon)
		}
		prevPageID, prevVars, prevVisited := session.CurrentPageID, session.VariablesJSON, session.VisitedPages
		session.CurrentPageID = page.ID
		if sessionVars[pageLoadChainKey] != "" {
			session.SetVariable(pageLoadChainKey, "")
		}
		session.AppendVisitedPage("/"+page.Path, now.Format(time.RFC3339Nano))
		stateChanged := session.CurrentPageID != prevPageID || session.VariablesJSON != prevVars || session.VisitedPages != prevVisited
		needActivityBump := !session.LastActiveAt.Valid() || now.Time.Sub(session.LastActiveAt.Time) >= time.Minute
		if stateChanged || needActivityBump {
			session.LastActiveAt = now
		}
		persisted := false
		if transBundle.hasPageLoad {
			var vl varLookup
			vlReady := false
			for i := range transBundle.compiled {
				ct := &transBundle.compiled[i]
				if ct.raw.TriggerType != string(domainflow.TriggerPageLoad) || ct.cond == invalidExpr {
					continue
				}
				if !vlReady {
					vl = e.buildVarLookup(ctx, session, page, nil, targetAttrs, campaignAttrs, renderOpts.Meta, "page_load", transBundle.pageLoadDeps)
					vlReady = true
				}
				if !ct.cond.eval(&vl) {
					continue
				}
				target := ""
				if ct.raw.ActionType == string(domainflow.ActionNavigate) && ct.action.err == nil {
					target = ct.action.canonicalPath
				}
				if target != "" && slices.Contains(chain, target) {
					e.persistPageLoadChain(ctx, session, chain, "restore")
					persisted = true
					e.recordDrop(ctx, session, store.DropTriggerRejected, "flow", "page_load 回环已阻断（"+page.Path+"）")
					logutil.Warnf("flow: page_load cycle blocked scenario=%s page=%s replaying page=%s", session.ScenarioID, page.Path, target)
					break
				}
				if !persisted {
					if err := e.persistSession(ctx, session); err != nil {
						return fmt.Errorf("update session: %w", err)
					}
					persisted = true
				}
				plCtx := context.WithValue(ctx, ctxPageLoadChain, chain)
				result, actionErr := e.executeCompiledAction(plCtx, sc, session, ct, &vl)
				if errors.Is(actionErr, errPageLoadCycleBlocked) {
					e.persistPageLoadChain(ctx, session, chain, "restore")
					e.recordDrop(ctx, session, store.DropTriggerRejected, "flow", "page_load 回环已阻断（"+page.Path+"）")
					logutil.Warnf("flow: page_load cycle blocked scenario=%s page=%s", session.ScenarioID, page.Path)
					break
				}
				if actionErr != nil {
					return actionErr
				}
				if result != nil && result.Redirect != "" {
					isInternal := strings.HasPrefix(result.Redirect, "/") && !strings.HasPrefix(result.Redirect, "//") && !strings.HasPrefix(result.Redirect, "/\\") && !strings.Contains(result.Redirect, "\\")
					hop := util.FirstNonEmpty(target, canonicalClickPath(result.Redirect))
					if isInternal && hop != "" && slices.Contains(chain, hop) {
						e.persistPageLoadChain(ctx, session, chain, "restore")
						e.recordDrop(ctx, session, store.DropTriggerRejected, "flow", "page_load 回环已阻断（"+page.Path+"）")
						logutil.Warnf("flow: page_load post-exec cycle blocked scenario=%s page=%s target=%s", session.ScenarioID, page.Path, hop)
						break
					}
					if hop != "" && !slices.Contains(chain, hop) {
						chain = append(chain, hop)
					}
					if session.Status == "active" {
						e.persistPageLoadChain(ctx, session, chain, "persist")
					}
					return &RedirectRequiredError{URL: result.Redirect}
				}
				// Re-read variables in case a non-redirecting page_load set_var mutated sessionVars.
				sessionVars = parseSessionVars(session.VariablesJSON)
				break
			}
		}
		if !persisted && (stateChanged || needActivityBump) {
			if err := e.persistSession(ctx, session); err != nil {
				return fmt.Errorf("update session: %w", err)
			}
		}

		rawContent := page.HTMLContent
		renderSc := sc
		if hasMarkers {
			tmplVars := e.buildTemplateVarsFromMap(sessionVars, page, targetAttrs, campaignAttrs)
			if strings.Contains(rawContent, "{{.") {
				rawContent = substituteTemplateVars(rawContent, tmplVars, true, false)
			}
			if renderSc.LayoutHTML != "" && strings.Contains(renderSc.LayoutHTML, "{{.") {
				renderSc.LayoutHTML = substituteTemplateVars(renderSc.LayoutHTML, tmplVars, true, true)
			}
		}
		autoSec, autoSilent := autoTimerFromBundle(transBundle, nil)
		pageCfg, ok := pub.pageCfgByID[page.ID]
		if !ok {
			pageCfg = domainflow.ParsePageConfig(page.ConfigJSON)
		}
		redactPw := renderOpts.RedactPasswords || pageCfg.RedactPasswords
		if !redactPw && !renderOpts.RedactPasswordsResolved {
			redactPw = e.campaignRedactsPasswords(ctx, session.CampaignID)
		}
		content = finalizePageHTMLWithCSS(renderSc, pub.safeThemeCSS, page, rawContent, scriptOptions{
			Behaviors: behaviors, FlowPrefix: renderOpts.FlowPrefix, EventPrefix: renderOpts.EventPrefix,
			AssetsPrefix: renderOpts.AssetsPrefix, MountPrefix: renderOpts.MountPrefix, AutoTimerSeconds: autoSec,
			AutoTimerSilent: autoSilent, RedactPasswords: redactPw,
			CookieSession: renderOpts.CookieSession, TokenParam: renderOpts.TokenParam,
		})
		return nil
	})
	if err != nil {
		return "", err
	}
	return content, nil
}

// RenderCompletedPage renders a completion/debrief page for an already-completed
// session in read-only mode so template variables ({{.var.*}}, {{.target.*}},
// {{.campaign.*}}) and debrief telemetry remain active without mutating session state.
func (e *FlowEngine) RenderCompletedPage(ctx context.Context, session *store.FlowSession, page store.ScenarioPage, behaviors domaintracking.Behaviors, opts ...RenderOptions) (string, error) {
	if session == nil {
		return "", fmt.Errorf("invalid flow session")
	}
	renderOpts := normalizeRenderOptions(firstOrZero(opts))
	pub, err := e.runtimeCompiled(ctx, session.ScenarioID)
	if err != nil {
		return "", fmt.Errorf("load scenario: %w", err)
	}
	sc := pub.scenario
	hasMarkers := strings.Contains(page.HTMLContent, "{{.") || strings.Contains(sc.LayoutHTML, "{{.")
	var targetAttrs, campaignAttrs map[string]string
	if hasMarkers && (strings.Contains(page.HTMLContent, "{{.target.") || strings.Contains(sc.LayoutHTML, "{{.target.")) {
		targetAttrs = e.loadTargetAttrs(ctx, session.CampaignID, session.TargetID)
	}
	if hasMarkers && (strings.Contains(page.HTMLContent, "{{.campaign.") || strings.Contains(sc.LayoutHTML, "{{.campaign.")) {
		campaignAttrs = e.loadCampaignAttrs(ctx, session.CampaignID)
	}
	sessionVars := parseSessionVars(session.VariablesJSON)
	rawContent := page.HTMLContent
	renderSc := sc
	if hasMarkers {
		tmplVars := e.buildTemplateVarsFromMap(sessionVars, page, targetAttrs, campaignAttrs)
		if strings.Contains(rawContent, "{{.") {
			rawContent = substituteTemplateVars(rawContent, tmplVars, true, false)
		}
		if renderSc.LayoutHTML != "" && strings.Contains(renderSc.LayoutHTML, "{{.") {
			renderSc.LayoutHTML = substituteTemplateVars(renderSc.LayoutHTML, tmplVars, true, true)
		}
	}
	pageCfg, ok := pub.pageCfgByID[page.ID]
	if !ok {
		pageCfg = domainflow.ParsePageConfig(page.ConfigJSON)
	}
	redactPw := renderOpts.RedactPasswords || pageCfg.RedactPasswords
	if !redactPw && !renderOpts.RedactPasswordsResolved {
		redactPw = e.campaignRedactsPasswords(ctx, session.CampaignID)
	}
	return finalizePageHTMLWithCSS(renderSc, pub.safeThemeCSS, page, rawContent, scriptOptions{
		Behaviors: behaviors, FlowPrefix: renderOpts.FlowPrefix, EventPrefix: renderOpts.EventPrefix,
		AssetsPrefix: renderOpts.AssetsPrefix, MountPrefix: renderOpts.MountPrefix,
		RedactPasswords: redactPw,
		CookieSession:   renderOpts.CookieSession, TokenParam: renderOpts.TokenParam,
	}), nil
}

func pageLoadChainFromVars(vars map[string]string) []string {
	var out []string
	for _, p := range strings.Split(strings.TrimSpace(vars[pageLoadChainKey]), ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (e *FlowEngine) RenderAnonymousPage(ctx context.Context, page store.ScenarioPage, behaviors domaintracking.Behaviors, opts ...RenderOptions) (string, error) {
	renderOpts := normalizeRenderOptions(firstOrZero(opts))
	pub, err := e.runtimeCompiled(ctx, page.ScenarioID)
	if err != nil {
		return "", fmt.Errorf("load scenario: %w", err)
	}
	sc := pub.scenario
	bundle := pub.transitions[page.ID]
	autoSec, autoSilent := autoTimerFromBundle(bundle, nil)
	key := anonRenderKey{
		scenarioID: page.ScenarioID, pageID: page.ID, behaviorMask: behaviorBitmask(behaviors),
		flowPrefix: renderOpts.FlowPrefix, eventPrefix: renderOpts.EventPrefix,
		mountPrefix: renderOpts.MountPrefix, assetsPrefix: renderOpts.AssetsPrefix,
		cookieSession: renderOpts.CookieSession, tokenParam: renderOpts.TokenParam,
	}
	src := anonRenderSrc{
		layoutHTML: sc.LayoutHTML, themeCSS: sc.ThemeCSS, title: page.Title,
		pageType: page.PageType, htmlContent: page.HTMLContent, configJSON: page.ConfigJSON,
		autoSec: autoSec, autoSilent: autoSilent,
	}
	e.scenarioCache.mu.RLock()
	if ent, ok := e.scenarioCache.anonRenders[key]; ok && ent.src == src {
		e.scenarioCache.mu.RUnlock()
		return ent.rendered, nil
	}
	e.scenarioCache.mu.RUnlock()

	return e.scenarioCache.sfAnon.Do(key, func() (string, error) {
		startEpoch := e.scenarioCache.epoch.Load()
		e.scenarioCache.mu.RLock()
		if ent, ok := e.scenarioCache.anonRenders[key]; ok && ent.src == src {
			e.scenarioCache.mu.RUnlock()
			return ent.rendered, nil
		}
		e.scenarioCache.mu.RUnlock()

		content := page.HTMLContent
		if strings.Contains(content, "{{.") {
			if leftovers := unfilledVarMarker.FindAllString(content, 5); len(leftovers) > 0 {
				logutil.Warnf("flow: anonymous render page=%s has unfilled markers %v", page.Path, leftovers)
			}
			content = StripUnfilledMarkers(content)
		}
		renderSc := sc
		if renderSc.LayoutHTML != "" && strings.Contains(renderSc.LayoutHTML, "{{.") {
			renderSc.LayoutHTML = substituteLayoutVars(renderSc.LayoutHTML, nil)
		}
		pageCfg, ok := pub.pageCfgByID[page.ID]
		if !ok {
			pageCfg = domainflow.ParsePageConfig(page.ConfigJSON)
		}
		rendered := finalizePageHTMLWithCSS(renderSc, pub.safeThemeCSS, page, content, scriptOptions{
			Behaviors: behaviors, Anonymous: true, FlowPrefix: renderOpts.FlowPrefix, EventPrefix: renderOpts.EventPrefix,
			AssetsPrefix: renderOpts.AssetsPrefix, MountPrefix: renderOpts.MountPrefix, AutoTimerSeconds: autoSec,
			AutoTimerSilent: autoSilent, RedactPasswords: pageCfg.RedactPasswords,
			CookieSession: renderOpts.CookieSession, TokenParam: renderOpts.TokenParam,
		})
		e.scenarioCache.mu.Lock()
		if e.scenarioCache.epoch.Load() == startEpoch {
			if e.scenarioCache.anonRenders == nil || len(e.scenarioCache.anonRenders) >= anonRenderCacheCap {
				e.scenarioCache.anonRenders = make(map[anonRenderKey]anonRenderEntry, 16)
			}
			e.scenarioCache.anonRenders[key] = anonRenderEntry{src: src, rendered: rendered}
		}
		e.scenarioCache.mu.Unlock()
		return rendered, nil
	})
}

func StripUnfilledMarkers(content string) string {
	if !strings.Contains(content, "{{.") {
		return content
	}
	return unfilledVarMarker.ReplaceAllString(content, "")
}

func insertBeforeFirstHeadClose(doc, snippet string) string {
	if idx := indexASCIIFold(doc, "</head>"); idx >= 0 {
		return doc[:idx] + snippet + doc[idx:]
	}
	if idx := indexASCIIFold(doc, "<body"); idx >= 0 {
		return doc[:idx] + snippet + doc[idx:]
	}
	return snippet + doc
}

func substituteLayoutVars(layout string, vars map[string]string) string {
	return substituteTemplateVars(layout, vars, true, true)
}

var styleCloseRe = regexp.MustCompile(`(?i)</style`)

func assemblePageHTMLWithCSS(sc store.Scenario, safeCSS string, page store.ScenarioPage, content string) string {
	if sc.LayoutHTML != "" {
		// Replace {{.page.Title}} BEFORE injecting {{.content}} so user content isn't re-substituted.
		layout := strings.ReplaceAll(sc.LayoutHTML, "{{.page.Title}}", html.EscapeString(page.Title))
		content = strings.ReplaceAll(layout, "{{.content}}", content)
	} else {
		content = EnsureDocumentShell(content, page.Title)
	}
	if safeCSS == "" && sc.ThemeCSS != "" {
		safeCSS = styleCloseRe.ReplaceAllString(sc.ThemeCSS, `<\/style`)
	}
	if safeCSS != "" {
		content = insertBeforeFirstHeadClose(content, "<style>"+safeCSS+"</style>")
	}
	return content
}

func finalizePageHTMLWithCSS(sc store.Scenario, safeCSS string, page store.ScenarioPage, content string, opts scriptOptions) string {
	return util.InsertBeforeHTMLBodyEnd(assemblePageHTMLWithCSS(sc, safeCSS, page, content), cachedFlowJS(page, opts))
}

func (e *FlowEngine) persistPageLoadChain(ctx context.Context, session *store.FlowSession, chain []string, op string) {
	if session == nil || session.Status != "active" {
		return
	}
	session.SetVariable(pageLoadChainKey, strings.Join(chain, ","))
	if err := e.persistSession(ctx, session); err != nil {
		logutil.Errorf("flow: %s page_load chain scenario=%s: %v", op, session.ScenarioID, err)
	}
}

// ── Submit, Trigger & Transition Dispatch ──

func (e *FlowEngine) withActivePageAction(ctx context.Context, session *store.FlowSession, pageID string, fn func() (*TransitionResult, error)) (*TransitionResult, error) {
	var out *TransitionResult
	err := e.withActiveSession(ctx, session, func() error {
		if session.CurrentPageID != pageID {
			out = alertResult(contract.FlowAlertPageExpired)
			return nil
		}
		var err error
		out, err = fn()
		return err
	})
	return out, err
}

func (e *FlowEngine) loadAndEval(ctx context.Context, session *store.FlowSession, page store.ScenarioPage, triggerType string, data map[string]string, reqMeta SubmitMeta) (*TransitionResult, error) {
	ctx = context.WithValue(ctx, ctxFlowReqMeta, reqMeta)
	sc, err := e.RuntimeScenario(ctx, session.ScenarioID)
	if err != nil {
		return nil, fmt.Errorf("load scenario: %w", err)
	}
	bundle, err := e.runtimeTransitionBundle(ctx, session.ScenarioID, page.ID)
	if err != nil {
		return nil, fmt.Errorf("load transitions: %w", err)
	}
	return e.evaluateAndExecuteCompiled(ctx, sc, session, page, bundle.compiled, triggerType, data, reqMeta)
}

func (e *FlowEngine) ProcessSubmit(ctx context.Context, session *store.FlowSession, page store.ScenarioPage, formData map[string]string, meta ...SubmitMeta) (*TransitionResult, error) {
	reqMeta := firstOrZero(meta)
	return e.withActivePageAction(ctx, session, page.ID, func() (*TransitionResult, error) {
		if page.PageType != string(domainflow.PageForm) {
			e.recordDrop(ctx, session, store.DropWrongPageType, "form", "非表单页面收到提交，已忽略（"+page.Path+"，"+page.PageType+"）")
			return alertResult(contract.FlowAlertInvalidAction), nil
		}
		var pageCfg domainflow.PageConfig
		if pub, perr := e.runtimeCompiled(ctx, session.ScenarioID); perr == nil {
			if cfg, ok := pub.pageCfgByID[page.ID]; ok {
				pageCfg = cfg
			} else {
				pageCfg = domainflow.ParsePageConfig(page.ConfigJSON)
			}
		} else {
			pageCfg = domainflow.ParsePageConfig(page.ConfigJSON)
		}
		vars := session.GetVariables()
		submittedPages := session.GetSubmittedPages()
		hasSubmitted := slices.Contains(submittedPages, page.ID)
		submitPolicy, prevAttempts, maxSubmits := pageCfg.EffectiveSubmitPolicy(), domainflow.PageSubmitCountFromVars(vars, page.ID), pageCfg.EffectiveMaxSubmits()
		if (submitPolicy == domainflow.SubmitOnce || submitPolicy == domainflow.SubmitUnlimited) && hasSubmitted {
			e.recordDrop(ctx, session, store.DropDuplicateSubmit, "form", "页面已提交过，重复提交被忽略（"+page.Path+"）")
			return alertResult(contract.FlowAlertDuplicateSubmit), nil
		}
		if submitPolicy == domainflow.SubmitAllowRetry && (hasSubmitted || prevAttempts >= maxSubmits) {
			e.recordDrop(ctx, session, store.DropDuplicateSubmit, "form", fmt.Sprintf("页面已达最大提交次数上限（%s，%d/%d）", page.Path, prevAttempts, maxSubmits))
			if strings.TrimSpace(pageCfg.MaxSubmitMessage) != "" {
				return &TransitionResult{Action: string(domainflow.ActionFeedback), FeedbackMode: string(domainflow.FeedbackAlert), Message: msg.TextOf(pageCfg.MaxSubmitMessage)}, nil
			}
			return alertResult(contract.FlowAlertDuplicateSubmit), nil
		}
		emailBlocked := false
		if e.hasEmailBlocker() && session.CampaignID != "" && session.TargetID != "" {
			emailBlocked, _ = e.drops.EmailBlocked(ctx, e.emailBlocker, session.CampaignID, session.TargetID, "form", "邮箱在黑名单中，提交未入库")
		}
		// Strip client-submitted keys that collide with internal session variables (__sc:, __v:, _page_load_chain, etc.).
		cleanFormData := make(map[string]string, len(formData))
		for k, v := range formData {
			if !domainflow.IsReservedSubmitFieldKey(k) {
				cleanFormData[k] = v
			}
		}
		redactPw := pageCfg.RedactPasswords || reqMeta.RedactPasswords
		if !redactPw && !reqMeta.RedactPasswordsResolved {
			redactPw = e.campaignRedactsPasswords(ctx, session.CampaignID)
		}
		storedData := cleanFormData
		var redactedFields []string
		if redactPw {
			pwHints := append([]string(nil), reqMeta.PasswordFields...)
			pwHints = append(pwHints, CachedHTMLPasswordInputNames(page)...)
			storedData, redactedFields = redact.RedactPasswordFields(cleanFormData, pwHints)
		}
		var fieldsToStore map[string]string
		if !emailBlocked {
			fieldsToStore = storedData
		}
		pageAttempt, _ := session.ApplySubmitVars(vars, fieldsToStore, page.ID, pageLoadChainKey)
		if submitPolicy == domainflow.SubmitOnce && !hasSubmitted {
			submittedPages = append(submittedPages, page.ID)
			session.SetSubmittedPages(submittedPages)
			hasSubmitted = true
		}
		session.MarkPageLeft(util.Now().Format(time.RFC3339Nano), "submit")

		var (
			res            *TransitionResult
			notifyDeferred func(context.Context)
		)
		runSubmitSteps := func(stepCtx context.Context) error {
			if err := e.persistSession(stepCtx, session); err != nil {
				return fmt.Errorf("persist submission state: %w", err)
			}
			evalCtx := stepCtx
			if !emailBlocked {
				notifyDeferred = e.writeSubmissionEventDeferred(stepCtx, session, page, storedData, reqMeta, pageAttempt, redactPw, redactedFields)
			} else {
				evalCtx = context.WithValue(context.WithValue(stepCtx, ctxNoWebhook, true), ctxEmailBlocked, true)
			}
			var evalErr error
			res, evalErr = e.loadAndEval(evalCtx, session, page, "form_submit", storedData, reqMeta)
			if evalErr != nil {
				return evalErr
			}
			shouldLock := false
			if submitPolicy == domainflow.SubmitAllowRetry {
				shouldLock = (res != nil && (res.Redirect != "" || res.LockPage)) || pageAttempt >= maxSubmits
			} else if submitPolicy == domainflow.SubmitUnlimited {
				shouldLock = res != nil && res.LockPage
			}
			if shouldLock && session.Status == "active" && !hasSubmitted {
				submittedPages = append(submittedPages, page.ID)
				session.SetSubmittedPages(submittedPages)
				hasSubmitted = true
				if err := e.persistSession(stepCtx, session); err != nil {
					return fmt.Errorf("persist lock state: %w", err)
				}
			}
			return nil
		}
		// Collapse the 3-5 synchronous WAL commits of a form submission into 1 single
		// SQLite transaction when the page has no outbound decision_http pipeline step.
		useTx := false
		if txr, ok := e.Store.(store.TxRunner); ok && !e.pageHasDecisionHTTP(ctx, session.ScenarioID, page.ID) {
			useTx = true
			hooks := &deferredTxHooks{}
			txBaseCtx := context.WithValue(ctx, ctxDeferredTx, hooks)
			if err := txr.RunInTx(txBaseCtx, runSubmitSteps); err != nil {
				if e.Cache != nil && session.PageTokenHash != "" {
					e.Cache.Delete(session.PageTokenHash)
				}
				return nil, err
			}
			if e.Cache != nil && session.PageTokenHash != "" {
				if hooks.cacheDeleted {
					e.Cache.Delete(session.PageTokenHash)
				} else if hooks.cacheUpdated {
					fs := hooks.finalSession
					e.Cache.Set(fs.PageTokenHash, &fs)
				}
			}
			for _, wh := range hooks.webhooks {
				e.enqueueWebhook(wh.url, wh.session)
			}
		}
		if !useTx {
			if err := runSubmitSteps(ctx); err != nil {
				return nil, err
			}
		}
		if notifyDeferred != nil {
			notifyDeferred(context.WithoutCancel(ctx))
		}
		return res, nil
	})
}

func (e *FlowEngine) ProcessTrigger(ctx context.Context, session *store.FlowSession, page store.ScenarioPage, triggerType string, data map[string]string, meta ...SubmitMeta) (*TransitionResult, error) {
	reqMeta := firstOrZero(meta)
	reqMeta.ButtonAction = util.FirstNonEmpty(reqMeta.ButtonAction, data["action"])
	return e.withActivePageAction(ctx, session, page.ID, func() (*TransitionResult, error) {
		session.MarkPageLeft(util.Now().Format(time.RFC3339Nano), triggerType)
		session.SetVariable(pageLoadChainKey, "")
		if err := e.persistSession(ctx, session); err != nil {
			return nil, fmt.Errorf("persist trigger state: %w", err)
		}
		evalCtx, _ := e.applyEmailBlockContext(ctx, session, "flow", "邮箱在黑名单中，触发动作未入库")
		return e.loadAndEval(evalCtx, session, page, triggerType, data, reqMeta)
	})
}

func matchTrigger(ct *compiledTransition, triggerType, formID, wantAction, wantPath string, logErr bool) (bool, string) {
	if triggerType == "form_submit" && ct.trigger.FormID != "" && ct.trigger.FormID != formID {
		return false, "form_id_mismatch"
	}
	if triggerType == "button_click" {
		if ct.trigger.Action != "" {
			if ct.trigger.Action != wantAction {
				return false, "action_mismatch"
			}
		} else if ct.action.err != nil {
			if logErr {
				logutil.Errorf("flow action config invalid JSON (click tracking degraded): scenario=%s transition=%s err=%v", ct.raw.ScenarioID, ct.raw.ID, ct.action.err)
			}
		} else if ct.action.canonicalPath != "" && ct.action.canonicalPath != wantPath {
			return false, "path_mismatch"
		}
	}
	return true, ""
}

func (e *FlowEngine) evaluateAndExecuteCompiled(
	ctx context.Context, sc store.Scenario, session *store.FlowSession, page store.ScenarioPage,
	compiled []compiledTransition, triggerType string, data map[string]string, reqMeta SubmitMeta,
) (*TransitionResult, error) {
	if len(compiled) == 0 {
		return alertResult(contract.FlowAlertInvalidAction), nil
	}
	var wantPath, wantAction string
	if triggerType == "button_click" {
		wantPath, wantAction = canonicalClickPath(data["path"]), util.FirstNonEmpty(data["action"], reqMeta.ButtonAction)
	}
	var deps varDepMask
	anyCandidate := false
	for i := range compiled {
		ct := &compiled[i]
		if ct.raw.TriggerType != triggerType || ct.cond == invalidExpr {
			continue
		}
		if ok, _ := matchTrigger(ct, triggerType, reqMeta.FormID, wantAction, wantPath, false); !ok {
			continue
		}
		anyCandidate = true
		deps |= ct.cond.deps | ct.action.pipelineDeps
	}
	if !anyCandidate {
		return alertResult(contract.FlowAlertInvalidAction), nil
	}
	vl := varLookup{currentPageID: session.CurrentPageID}
	if deps != 0 {
		vl = e.buildVarLookup(ctx, session, page, data, nil, nil, reqMeta, triggerType, deps)
	}
	for i := range compiled {
		ct := &compiled[i]
		if ct.raw.TriggerType != triggerType {
			continue
		}
		trace := func(matched bool, reason string) {
			addTraceStep(ctx, EvalTraceStep{Kind: "transition", ID: ct.raw.ID, Trigger: triggerType, Action: ct.raw.ActionType, Priority: ct.raw.Priority, Matched: matched, Reason: reason})
		}
		if ok, reason := matchTrigger(ct, triggerType, reqMeta.FormID, wantAction, wantPath, true); !ok {
			trace(false, reason)
			continue
		}
		if ct.cond == invalidExpr {
			trace(false, "invalid_condition")
			continue
		}
		if ct.cond.eval(&vl) {
			trace(true, "")
			res, err := e.executeCompiledAction(ctx, sc, session, ct, &vl)
			if res != nil {
				res.MatchedTransitionID, res.MatchedActionType = ct.raw.ID, ct.raw.ActionType
			}
			return res, err
		}
		trace(false, "condition_false")
	}
	return alertResult(contract.FlowAlertInvalidAction), nil
}

func (e *FlowEngine) ButtonClickAllowedFor(ctx context.Context, scenarioID, pageID, action, path string) (allowed, declared bool, err error) {
	bundle, err := e.runtimeTransitionBundle(ctx, scenarioID, pageID)
	if err != nil || !bundle.hasButtonClick {
		return false, false, err
	}
	if act := strings.TrimSpace(action); act != "" {
		if _, ok := bundle.buttonActions[act]; ok {
			return true, true, nil
		}
	}
	if bundle.buttonAnyPath {
		return true, true, nil
	}
	_, ok := bundle.buttonPaths[canonicalClickPath(path)]
	return ok, true, nil
}

func ValidRuntimeTrigger(t string) bool {
	return domainflow.TriggerType(t) == domainflow.TriggerButtonClick || domainflow.TriggerType(t) == domainflow.TriggerAutoTimer
}

func canonicalClickPath(path string) string { return strings.Trim(strings.TrimSpace(path), "/") }

// ── Variable Lookup, Action & Pipeline Execution ──

func (e *FlowEngine) buildVarLookup(
	ctx context.Context, session *store.FlowSession, page store.ScenarioPage,
	formData, targetAttrs, campaignAttrs map[string]string, meta SubmitMeta, triggerType string, deps varDepMask,
) varLookup {
	vl := varLookup{currentPageID: session.CurrentPageID}
	var allVars map[string]string
	if deps&(depInput|depVar|depFlow) != 0 {
		allVars = parseSessionVars(session.VariablesJSON)
	}
	if deps&depInput != 0 {
		vl.maps[nsInput] = make(map[string]string, len(allVars)+len(formData))
	}
	if deps&depVar != 0 {
		vl.maps[nsVar] = make(map[string]string)
	}
	for k, v := range allVars {
		if name, ok := strings.CutPrefix(k, "__v:"); ok && deps&depVar != 0 {
			vl.maps[nsVar][name] = v
		} else if deps&depInput != 0 && !domainflow.IsInternalSessionVarKey(k) {
			vl.maps[nsInput][k] = v
		}
	}
	if deps&depInput != 0 {
		maps.Copy(vl.maps[nsInput], formData)
	}
	if deps&depTarget != 0 {
		if targetAttrs == nil {
			targetAttrs = e.loadTargetAttrs(ctx, session.CampaignID, session.TargetID)
		}
		vl.maps[nsTarget] = targetAttrs
	}
	if deps&depCampaign != 0 {
		if campaignAttrs == nil {
			campaignAttrs = e.loadCampaignAttrs(ctx, session.CampaignID)
		}
		vl.maps[nsCampaign] = campaignAttrs
	}
	if deps&depFlow != 0 {
		pageCount, _ := strconv.Atoi(allVars["__sc:"+page.ID])
		totalCount, _ := strconv.Atoi(allVars["__sc_total"])
		elapsed := 0
		if !session.StartedAt.IsZero() {
			elapsed = max(int(util.Now().Sub(session.StartedAt.Time).Seconds()), 0)
		}
		vl.maps[nsFlow] = map[string]string{
			"current_page": session.CurrentPageID, "current_path": "/" + canonicalClickPath(page.Path),
			"page_submit_count": strconv.Itoa(pageCount), "total_submit_count": strconv.Itoa(totalCount),
			"visited_count": strconv.Itoa(session.VisitedCount()), "elapsed_seconds": strconv.Itoa(elapsed),
			"last_trigger": triggerType, "form_id": meta.FormID, "button_action": meta.ButtonAction,
		}
	}
	if deps&depEnv != 0 {
		vl.maps[nsEnv] = envAttrsFromMeta(meta, util.Now())
	}
	return vl
}

func (e *FlowEngine) resolveTargetPage(ctx context.Context, scenarioID, targetPageID, path string) (store.ScenarioPage, error) {
	if id := strings.TrimSpace(targetPageID); id != "" {
		if p, err := e.RuntimePageByID(ctx, scenarioID, id); err == nil && p.ScenarioID == scenarioID {
			return p, nil
		}
	}
	return e.RuntimePageByPath(ctx, scenarioID, path)
}

// ── Events, Webhooks, Cleanup & Helpers ──

func (e *FlowEngine) writeEvent(ctx context.Context, session *store.FlowSession, ev store.CampaignEvent) error {
	if session == nil || session.CampaignID == "" || session.TargetID == "" || emailBlockedMode(ctx) {
		return nil
	}
	ev.CampaignID, ev.TargetID = session.CampaignID, session.TargetID
	if reqMeta, ok := ctx.Value(ctxFlowReqMeta).(SubmitMeta); ok && reqMeta.TokenID != "" {
		ev.TokenID = reqMeta.TokenID
	} else if session.PageTokenHash != "" {
		if tok, err := e.Store.GetTrackingTokenByHash(ctx, session.PageTokenHash); err == nil {
			ev.TokenID = tok.ID
		}
	}
	return e.Store.WriteCampaignEvent(ctx, ev)
}

type pwInputCacheKey struct {
	pageID      string
	updatedNano int64
	htmlLen     int
}

var (
	pwInputCacheMu sync.RWMutex
	pwInputCache   = make(map[pwInputCacheKey][]string, 64)
)

// CachedHTMLPasswordInputNames memoizes regex-based password <input> extraction
// per (pageID, updatedAt, htmlLen) to avoid re-scanning full HTML on every
// input_typed/input_blurred event and form submission.
func CachedHTMLPasswordInputNames(page store.ScenarioPage) []string {
	if page.HTMLContent == "" {
		return nil
	}
	if page.ID == "" {
		return redact.ExtractHTMLPasswordInputNames(page.HTMLContent)
	}
	key := pwInputCacheKey{pageID: page.ID, updatedNano: page.UpdatedAt.UnixNano(), htmlLen: len(page.HTMLContent)}
	pwInputCacheMu.RLock()
	names, ok := pwInputCache[key]
	pwInputCacheMu.RUnlock()
	if ok {
		return names
	}
	names = redact.ExtractHTMLPasswordInputNames(page.HTMLContent)
	pwInputCacheMu.Lock()
	if len(pwInputCache) >= 512 {
		clear(pwInputCache)
	}
	pwInputCache[key] = names
	pwInputCacheMu.Unlock()
	return names
}

func (e *FlowEngine) campaignRedactsPasswords(ctx context.Context, campaignID string) bool {
	if e == nil || e.Store == nil || strings.TrimSpace(campaignID) == "" {
		return false
	}
	c, err := e.Store.GetCampaign(ctx, campaignID)
	return err == nil && c.RedactPasswords != 0
}

func (e *FlowEngine) pageHasDecisionHTTP(ctx context.Context, scenarioID, pageID string) bool {
	pub, err := e.runtimeCompiled(ctx, scenarioID)
	if err != nil || pub == nil {
		return false
	}
	b := pub.transitions[pageID]
	if b == nil {
		return false
	}
	for i := range b.compiled {
		for _, st := range b.compiled[i].action.steps {
			if st.step.Type == "decision_http" {
				return true
			}
		}
	}
	return false
}

func (e *FlowEngine) writeSubmissionEventDeferred(ctx context.Context, session *store.FlowSession, page store.ScenarioPage, formData map[string]string, reqMeta SubmitMeta, attempt int, redactPw bool, redactedFields []string) func(context.Context) {
	if session == nil || session.CampaignID == "" || session.TargetID == "" {
		return nil
	}
	meta := make(map[string]string, len(formData)+5)
	maps.Copy(meta, formData)
	pagePath := "/" + strings.Trim(page.Path, "/")
	if mp := strings.TrimSpace(reqMeta.MountPrefix); mp != "" {
		mp = "/" + strings.Trim(mp, "/")
		if mp != "/" && pagePath != mp && !strings.HasPrefix(pagePath, mp+"/") {
			if pagePath == "/" {
				pagePath = mp
			} else {
				pagePath = mp + pagePath
			}
		}
	}
	meta["path"] = pagePath
	if attempt > 0 {
		meta["_attempt"] = strconv.Itoa(attempt)
	}
	if reqMeta.FormID != "" {
		meta["_form_id"] = reqMeta.FormID
	}
	if redactPw {
		meta["_passwords_redacted"] = "1"
		if len(redactedFields) > 0 {
			meta["_redacted_fields"] = strings.Join(redactedFields, ",")
		}
	}
	if reqMeta.TokenID != "" {
		ctx = context.WithValue(ctx, ctxFlowReqMeta, reqMeta)
	}
	if err := e.writeEvent(ctx, session, store.CampaignEvent{
		EventType: string(store.EventFormSubmitted), IP: reqMeta.IP, UserAgent: reqMeta.UserAgent,
		Referer: reqMeta.Referer, PageID: page.ID,
		ScannerSuspected: reqMeta.ScannerSuspected, InvalidTokenSuspected: reqMeta.InvalidTokenSuspected,
		MetadataJSON: marshalJSONStr(meta),
	}); err != nil {
		logutil.Errorf("flow: write form_submitted event: campaign=%s target=%s err=%v", session.CampaignID, session.TargetID, err)
	}
	if reqMeta.ScannerSuspected != 0 || reqMeta.InvalidTokenSuspected != 0 {
		kind := store.DropInvalidToken
		detail := "令牌上下文异常（疑似脚本或重放），已入库但未计入统计"
		if reqMeta.ScannerSuspected != 0 {
			kind = store.DropScanner
			detail = "判定为扫描器/预取，已入库但未计入统计"
		}
		e.recordDrop(ctx, session, kind, "form", detail)
	}
	if reqMeta.ScannerSuspected == 0 {
		if fn := e.formSubmitNotifier; fn != nil {
			cid, tid := session.CampaignID, session.TargetID
			return func(notifyCtx context.Context) { fn(notifyCtx, cid, tid, formData) }
		}
	}
	return nil
}

func (e *FlowEngine) writeFlowEvent(ctx context.Context, session *store.FlowSession, eventType string, meta map[string]string) {
	metaJSON := "{}"
	if len(meta) > 0 {
		metaJSON = marshalJSONStr(meta)
	}
	ev := store.CampaignEvent{EventType: eventType, MetadataJSON: metaJSON}
	if session != nil {
		ev.PageID = session.CurrentPageID
	}
	if reqMeta, ok := ctx.Value(ctxFlowReqMeta).(SubmitMeta); ok {
		ev.IP = reqMeta.IP
		ev.UserAgent = reqMeta.UserAgent
		ev.Referer = reqMeta.Referer
		ev.ScannerSuspected = reqMeta.ScannerSuspected
		ev.InvalidTokenSuspected = reqMeta.InvalidTokenSuspected
	}
	_ = e.writeEvent(ctx, session, ev)
}

func (e *FlowEngine) buildTemplateVarsFromMap(flowData map[string]string, page store.ScenarioPage, targetAttrs, campaignAttrs map[string]string) map[string]string {
	vars := map[string]string{
		"page.Title": page.Title, "page.Path": page.Path, "flow.page_submit_count": "0",
		"target.DisplayName": targetAttrs["display_name"], "target.Email": targetAttrs["email"],
		"target.OrgPath": targetAttrs["org_path"], "target.Tags": targetAttrs["tags"],
		"campaign.OrgName": campaignAttrs["org_name"], "campaign.Name": campaignAttrs["name"],
	}
	for k, v := range flowData {
		switch {
		case strings.HasPrefix(k, "__v:"):
			vars["var."+k[4:]] = v
		case k == "__sc:"+page.ID:
			vars["flow.page_submit_count"] = v
		case k == "__sc_total":
			vars["flow.total_submit_count"] = v
		case !domainflow.IsInternalSessionVarKey(k):
			if redact.IsSensitiveField(k) {
				v = redact.Placeholder(v)
			}
			vars["flow."+k] = v
		}
	}
	return vars
}

func (e *FlowEngine) StartCleanupLoop(ctx context.Context) {
	e.cleanupWG.Add(1)
	go func() {
		defer e.cleanupWG.Done()
		ticker := time.NewTicker(cleanupInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				before := doctime.New(doctime.Now().Add(-sessionTTL))
				if hashes, err := e.Store.BatchExpireFlowSessions(ctx, before, 200); err == nil {
					for _, h := range hashes {
						e.Cache.Delete(h)
					}
				}
			}
		}
	}()
}

func (e *FlowEngine) isPageAccessible(policy string, page store.ScenarioPage, session *store.FlowSession) bool {
	if policy == "current_only" {
		return page.ID == session.CurrentPageID
	}
	if (policy != "visited_or_current" && policy != "") || page.ID == session.CurrentPageID {
		return true
	}
	if session.VisitedPages == "" || session.VisitedPages == "[]" {
		return false
	}
	var visited []struct{ Path string }
	_ = json.Unmarshal([]byte(session.VisitedPages), &visited)
	return slices.ContainsFunc(visited, func(v struct{ Path string }) bool { return v.Path == "/"+page.Path })
}

func (e *FlowEngine) loadTargetAttrs(ctx context.Context, campaignID, targetID string) map[string]string {
	if campaignID != "" && targetID != "" {
		if t, err := e.Store.GetTarget(ctx, campaignID, targetID); err == nil {
			return map[string]string{"email": t.Email, "display_name": t.DisplayName, "status": t.Status, "org_path": t.OrgPathSnapshot, "tags": t.Tags}
		}
	}
	return map[string]string{}
}

func (e *FlowEngine) loadCampaignAttrs(ctx context.Context, campaignID string) map[string]string {
	if campaignID != "" {
		if c, err := e.Store.GetCampaign(ctx, campaignID); err == nil {
			return map[string]string{"org_name": c.OrgName, "name": c.Name, "status": c.Status}
		}
	}
	return map[string]string{}
}
