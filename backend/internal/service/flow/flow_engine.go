package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"phishguard/internal/doctime"
	domainflow "phishguard/internal/domain/flow"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/dropevent"
	"phishguard/internal/logutil"
	"phishguard/internal/redact"
	"phishguard/internal/store"
	"phishguard/internal/util"
	"phishguard/pkg/contract"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
	"phishguard/pkg/safeweb"
)

const (
	scenarioCacheTTL, sessionNotFoundCacheTTL                              = 30 * time.Second, 5 * time.Second
	sessionTTL, cleanupInterval                                            = 30 * time.Minute, 60 * time.Second
	sessionCacheShards, sessionCacheMaxPerShd                              = 64, (100_000 + 63) / 64
	webhookQueueDepth, webhookDrainTimeout                                 = 64, 5 * time.Second
	decisionBreakerThreshold, decisionBreakerCap                           = 5, 128
	decisionBreakerCooldown, decisionMaxRespBytes                          = 30 * time.Second, 16 << 10
	pageLoadChainKey                                                                                      = "_page_load_chain"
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
	GetScenarioPage(context.Context, string) (store.ScenarioPage, error)
	GetScenarioPageByPath(context.Context, string, string) (store.ScenarioPage, error)
	ListScenarioPages(context.Context, string) ([]store.ScenarioPage, int, error)
	ListScenarioTransitions(context.Context, string) ([]store.ScenarioTransition, int, error)
	ListAllScenarioTransitions(context.Context, string) ([]store.ScenarioTransition, error)
	CreateFlowSession(context.Context, store.FlowSession) (store.FlowSession, error)
	GetFlowSessionByToken(context.Context, string) (store.FlowSession, error)
	UpdateFlowSession(context.Context, store.FlowSession) (store.FlowSession, error)
	FinishFlowSession(context.Context, string, string) error
	BatchExpireFlowSessions(context.Context, doctime.Instant, int) ([]string, error)
	GetTrackingTokenByHash(context.Context, string) (store.TrackingToken, error)
	GetCampaign(context.Context, string) (store.Campaign, error)
	GetTarget(context.Context, string, string) (store.CampaignTarget, error)
	GetCanaryTarget(context.Context, string, string) (store.CanaryTarget, error)
	GetCanaryTokenByHash(context.Context, string) (store.CanaryToken, error)
	RecordCanaryEvent(context.Context, store.CanaryEvent) (store.CanaryEvent, error)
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

type sessionCacheShard struct {
	mu       sync.RWMutex
	sessions map[string]sessionEntry
	epoch    atomic.Uint64
	_        [16]byte
}

type sessionEntry struct {
	session   *store.FlowSession
	notFound  bool
	expiresAt time.Time
}

type sessionCache struct {
	shards   [sessionCacheShards]sessionCacheShard
	ttl      time.Duration
	stopCh   chan struct{}
	stopWg   sync.WaitGroup
	stopOnce sync.Once
}

func sessionShardIndex(tokenHash string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(tokenHash) && i < 8; i++ {
		h = (h ^ uint32(tokenHash[i])) * 16777619
	}
	return (h ^ (h >> 6)) & (sessionCacheShards - 1)
}

func newSessionCache(ttl, interval time.Duration) *sessionCache {
	c := &sessionCache{ttl: ttl, stopCh: make(chan struct{})}
	c.stopWg.Add(1)
	go func() {
		defer c.stopWg.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-c.stopCh:
				return
			case <-ticker.C:
				now := time.Now()
				for i := range c.shards {
					c.shards[i].mu.Lock()
					c.shards[i].evictExpiredLocked(now)
					c.shards[i].mu.Unlock()
				}
			}
		}
	}()
	return c
}

func (sh *sessionCacheShard) evictExpiredLocked(now time.Time) {
	for k, e := range sh.sessions {
		if now.After(e.expiresAt) {
			delete(sh.sessions, k)
		}
	}
}

func (c *sessionCache) getState(tokenHash string) (*store.FlowSession, bool, bool) {
	sh := &c.shards[sessionShardIndex(tokenHash)]
	sh.mu.RLock()
	entry, ok := sh.sessions[tokenHash]
	sh.mu.RUnlock()
	if !ok {
		return nil, false, false
	}
	if now := time.Now(); now.After(entry.expiresAt) {
		sh.mu.Lock()
		if cur, still := sh.sessions[tokenHash]; still && now.After(cur.expiresAt) {
			delete(sh.sessions, tokenHash)
		}
		sh.mu.Unlock()
		return nil, false, false
	}
	if entry.notFound {
		return nil, true, true
	}
	cp := *entry.session
	return &cp, false, true
}

func (c *sessionCache) shardEpoch(tokenHash string) uint64 {
	return c.shards[sessionShardIndex(tokenHash)].epoch.Load()
}

func (c *sessionCache) putEntryIfEpoch(tokenHash string, entry sessionEntry, forceEvict bool, expectedEpoch uint64) {
	c.putEntryMode(tokenHash, entry, forceEvict, expectedEpoch, true, false)
}

func (c *sessionCache) putEntryMode(tokenHash string, entry sessionEntry, forceEvict bool, expectedEpoch uint64, checkEpoch, bumpEpoch bool) {
	now := time.Now()
	sh := &c.shards[sessionShardIndex(tokenHash)]
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if checkEpoch && sh.epoch.Load() != expectedEpoch {
		return
	}
	if sh.sessions == nil {
		sh.sessions = make(map[string]sessionEntry, 16)
	}
	if cur, ok := sh.sessions[tokenHash]; entry.notFound && ok && !cur.notFound && now.Before(cur.expiresAt) {
		return
	}
	if len(sh.sessions) >= sessionCacheMaxPerShd {
		sh.evictExpiredLocked(now)
		if len(sh.sessions) >= sessionCacheMaxPerShd {
			if !forceEvict {
				return
			}
			target := sessionCacheMaxPerShd - max(sessionCacheMaxPerShd/10, 1)
			for k := range sh.sessions {
				delete(sh.sessions, k)
				if len(sh.sessions) <= target {
					break
				}
			}
		}
	}
	sh.sessions[tokenHash] = entry
	if bumpEpoch {
		sh.epoch.Add(1)
	}
}

func (c *sessionCache) Set(tokenHash string, fs *store.FlowSession) {
	if fs != nil {
		cp := *fs
		c.putEntryMode(tokenHash, sessionEntry{session: &cp, expiresAt: time.Now().Add(c.ttl)}, true, 0, false, true)
	}
}

func (c *sessionCache) Delete(tokenHash string) {
	sh := &c.shards[sessionShardIndex(tokenHash)]
	sh.mu.Lock()
	sh.epoch.Add(1)
	delete(sh.sessions, tokenHash)
	sh.mu.Unlock()
}

func (c *sessionCache) stop() {
	c.stopOnce.Do(func() { close(c.stopCh) })
	c.stopWg.Wait()
}

// ── Template Substitution ──

func substituteVars(content string, vars map[string]string) string {
	if len(vars) == 0 || !strings.Contains(content, "{{.") {
		return content
	}
	var sb strings.Builder
	wrote, pos := false, 0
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
		if val, ok := vars[content[afterOpen:closeIdx]]; ok {
			if !wrote {
				sb.Grow(len(content) + 64)
				sb.WriteString(content[:start])
				wrote = true
			} else {
				sb.WriteString(content[pos:start])
			}
			sb.WriteString(html.EscapeString(val))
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
	canaryEventNotifier  func(ctx context.Context, campaignID string)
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
func (e *FlowEngine) SetEmailBlockActive(fn func() bool)         { e.emailBlockActive = fn }

func (e *FlowEngine) hasEmailBlocker() bool {
	if e == nil || e.emailBlocker == nil {
		return false
	}
	return e.emailBlockActive == nil || e.emailBlockActive()
}

func (e *FlowEngine) SetFormSubmitNotifier(fn func(ctx context.Context, campaignID, targetID string, fields map[string]string)) {
	e.formSubmitNotifier = fn
}

func (e *FlowEngine) SetCanaryEventNotifier(fn func(ctx context.Context, campaignID string)) {
	e.canaryEventNotifier = fn
}

func (e *FlowEngine) InvalidateCanarySessions(hashes []string) {
	if e == nil || e.Cache == nil {
		return
	}
	for _, h := range hashes {
		if h != "" {
			e.Cache.Delete(h)
		}
	}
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
	tokenHash := TokenHash(publicToken)
	fs, notFound, hit := e.Cache.getState(tokenHash)
	if hit && notFound {
		return nil, store.ErrNotFound
	}
	var epoch uint64
	if !hit {
		epoch = e.Cache.shardEpoch(tokenHash)
		loaded, err := e.Store.GetFlowSessionByToken(ctx, tokenHash)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				e.Cache.putEntryIfEpoch(tokenHash, sessionEntry{notFound: true, expiresAt: time.Now().Add(sessionNotFoundCacheTTL)}, false, epoch)
			}
			return nil, err
		}
		fs = &loaded
	}
	if fs.Status != "active" {
		return nil, ErrSessionInactive
	}
	if !hit {
		cp := *fs
		e.Cache.putEntryIfEpoch(tokenHash, sessionEntry{session: &cp, expiresAt: time.Now().Add(e.Cache.ttl)}, true, epoch)
	}
	return fs, nil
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
	if !e.hasEmailBlocker() || session == nil || session.CampaignID == "" || session.TargetID == "" || domaintracking.IsCanaryTargetID(session.TargetID) {
		return ctx, false
	}
	if blocked, _ := e.drops.EmailBlocked(ctx, e.emailBlocker, session.CampaignID, session.TargetID, channel, detail); blocked {
		return context.WithValue(context.WithValue(ctx, ctxNoWebhook, true), ctxEmailBlocked, true), true
	}
	return ctx, false
}

func (e *FlowEngine) recordDrop(ctx context.Context, session *store.FlowSession, kind, channel, detail string) {
	if session != nil && domaintracking.IsCanaryTargetID(session.TargetID) {
		return
	}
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
func sandboxMode(ctx context.Context) bool       { v, _ := ctx.Value(ctxSandbox).(bool); return v }
func emailBlockedMode(ctx context.Context) bool  { v, _ := ctx.Value(ctxEmailBlocked).(bool); return v }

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
		if domaintracking.IsCanaryTargetID(session.TargetID) {
			ctx = context.WithValue(ctx, ctxNoWebhook, true)
		}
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
					hop := defaultStr(target, canonicalClickPath(result.Redirect))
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
				rawContent = StripUnfilledMarkers(substituteVars(rawContent, tmplVars))
			}
			if renderSc.LayoutHTML != "" && strings.Contains(renderSc.LayoutHTML, "{{.") {
				renderSc.LayoutHTML = substituteLayoutVars(renderSc.LayoutHTML, tmplVars)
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
			rawContent = StripUnfilledMarkers(substituteVars(rawContent, tmplVars))
		}
		if renderSc.LayoutHTML != "" && strings.Contains(renderSc.LayoutHTML, "{{.") {
			renderSc.LayoutHTML = substituteLayoutVars(renderSc.LayoutHTML, tmplVars)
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
	// Single-pass substitution in LayoutHTML preserving {{.content}} and {{.page.Title}}
	// without sentinel collisions against user-supplied variable values.
	if !strings.Contains(layout, "{{.") {
		return layout
	}
	var sb strings.Builder
	sb.Grow(len(layout) + 64)
	pos := 0
	for pos < len(layout) {
		rel := strings.Index(layout[pos:], "{{.")
		if rel < 0 {
			sb.WriteString(layout[pos:])
			return sb.String()
		}
		start, afterOpen := pos+rel, pos+rel+3
		relClose := strings.Index(layout[afterOpen:], "}}")
		if relClose < 0 {
			sb.WriteString(layout[pos:])
			return sb.String()
		}
		closeIdx := afterOpen + relClose
		if inner := strings.Index(layout[afterOpen:closeIdx], "{{."); inner >= 0 {
			sb.WriteString(layout[pos : afterOpen+inner])
			pos = afterOpen + inner
			continue
		}
		sb.WriteString(layout[pos:start])
		key := layout[afterOpen:closeIdx]
		switch key {
		case "content", "page.Title":
			sb.WriteString(layout[start : closeIdx+2])
		default:
			if val, ok := vars[key]; ok {
				sb.WriteString(html.EscapeString(val))
			} else if !unfilledVarMarker.MatchString(layout[start : closeIdx+2]) {
				sb.WriteString(layout[start : closeIdx+2])
			}
		}
		pos = closeIdx + 2
	}
	return sb.String()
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
		pageCfg := domainflow.ParsePageConfig(page.ConfigJSON)
		submitPolicy, prevAttempts, maxSubmits := pageCfg.EffectiveSubmitPolicy(), session.PageSubmitCount(page.ID), pageCfg.EffectiveMaxSubmits()
		if (submitPolicy == domainflow.SubmitOnce || submitPolicy == domainflow.SubmitUnlimited) && session.HasSubmittedPage(page.ID) {
			e.recordDrop(ctx, session, store.DropDuplicateSubmit, "form", "页面已提交过，重复提交被忽略（"+page.Path+"）")
			return alertResult(contract.FlowAlertDuplicateSubmit), nil
		}
		if submitPolicy == domainflow.SubmitAllowRetry && (session.HasSubmittedPage(page.ID) || prevAttempts >= maxSubmits) {
			e.recordDrop(ctx, session, store.DropDuplicateSubmit, "form", fmt.Sprintf("页面已达最大提交次数上限（%s，%d/%d）", page.Path, prevAttempts, maxSubmits))
			if strings.TrimSpace(pageCfg.MaxSubmitMessage) != "" {
				return &TransitionResult{Action: string(domainflow.ActionFeedback), FeedbackMode: string(domainflow.FeedbackAlert), Message: msg.TextOf(pageCfg.MaxSubmitMessage)}, nil
			}
			return alertResult(contract.FlowAlertDuplicateSubmit), nil
		}
		emailBlocked := false
		if e.hasEmailBlocker() && session.CampaignID != "" && session.TargetID != "" && !domaintracking.IsCanaryTargetID(session.TargetID) {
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
		pageAttempt, _ := session.ApplySubmitVars(fieldsToStore, page.ID, pageLoadChainKey)
		if submitPolicy == domainflow.SubmitOnce {
			session.MarkPageSubmitted(page.ID)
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
			if shouldLock && session.Status == "active" && !session.HasSubmittedPage(page.ID) {
				session.MarkPageSubmitted(page.ID)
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
	reqMeta.ButtonAction = defaultStr(reqMeta.ButtonAction, strings.TrimSpace(data["action"]))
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
		wantPath, wantAction = canonicalClickPath(data["path"]), defaultStr(data["action"], strings.TrimSpace(reqMeta.ButtonAction))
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
			if st.URL != "" && !webhookSuppressed(ctx) && !domaintracking.IsCanaryTargetID(session.TargetID) {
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
		if cfg.URL != "" && !webhookSuppressed(ctx) && !domaintracking.IsCanaryTargetID(session.TargetID) {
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

// ── Events, Webhooks, Cleanup & Helpers ──

func (e *FlowEngine) writeEvent(ctx context.Context, session *store.FlowSession, ev store.CampaignEvent) error {
	if session == nil || session.CampaignID == "" || session.TargetID == "" || emailBlockedMode(ctx) {
		return nil
	}
	if domaintracking.IsCanaryTargetID(session.TargetID) {
		tokID := ""
		if reqMeta, ok := ctx.Value(ctxFlowReqMeta).(SubmitMeta); ok && reqMeta.TokenID != "" {
			tokID = reqMeta.TokenID
		} else if session.PageTokenHash != "" {
			if tok, err := e.Store.GetCanaryTokenByHash(ctx, session.PageTokenHash); err == nil {
				tokID = tok.ID
			}
		}
		if _, err := e.Store.RecordCanaryEvent(ctx, store.CanaryEvent{
			CampaignID: session.CampaignID, CanaryTargetID: session.TargetID, TokenID: tokID,
			EventType: ev.EventType, PageID: ev.PageID, IP: ev.IP, UserAgent: ev.UserAgent, MetadataJSON: ev.MetadataJSON,
		}); err != nil {
			return err
		}
		if fn := e.canaryEventNotifier; fn != nil {
			fn(ctx, session.CampaignID)
		}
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
		if fn := e.formSubmitNotifier; fn != nil && !domaintracking.IsCanaryTargetID(session.TargetID) {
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
	return slices.ContainsFunc(visited, func(v struct{ Path string }) bool { return v.Path == "/"+page.Path || v.Path == page.Path })
}

func (e *FlowEngine) loadTargetAttrs(ctx context.Context, campaignID, targetID string) map[string]string {
	if campaignID != "" && targetID != "" {
		if domaintracking.IsCanaryTargetID(targetID) {
			if ct, err := e.Store.GetCanaryTarget(ctx, campaignID, targetID); err == nil {
				return map[string]string{"email": ct.Email, "display_name": ct.DisplayName, "status": "canary", "org_path": "", "tags": "canary"}
			}
			return map[string]string{}
		}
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
