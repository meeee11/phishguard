package sitehost

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"golang.org/x/crypto/acme/autocert"
	"maps"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"phishguard/internal/api/shared"
	"phishguard/internal/doctime"
	domainsite "phishguard/internal/domain/site"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/dropevent"
	"phishguard/internal/guard"
	"phishguard/internal/logutil"
	"phishguard/internal/ratelimit"
	"phishguard/internal/secret"
	"phishguard/internal/service/events"
	flowengine "phishguard/internal/service/flow"
	notification "phishguard/internal/service/notification"
	"phishguard/internal/store"
	"phishguard/internal/ttlcache"
	"phishguard/internal/util"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type CertStatus = domainsite.CertStatus

const (
	defaultVhostHTTPPort = 80
	defaultVhostTLSPort  = 443
	portCertHostname     = "port"
)

type RunnerStore interface {
	store.TxRunner
	GetSiteService(ctx context.Context, id string) (store.SiteService, error)
	SetSiteServiceStatus(ctx context.Context, id, status string) error
	ResetRunningSiteStatuses(ctx context.Context) (int, error)
	GetSiteAssetByName(ctx context.Context, siteID, name string) (store.SiteAsset, error)
	SiteFaviconAsset(ctx context.Context, siteID string) (store.SiteAsset, error)
	CreateSiteCallbackCapture(ctx context.Context, item store.SiteCallbackCapture) (store.SiteCallbackCapture, error)
	GetCampaign(ctx context.Context, id string) (store.Campaign, error)
	GetTarget(ctx context.Context, campaignID, targetID string) (store.CampaignTarget, error)
	WriteCampaignEvent(ctx context.Context, e store.CampaignEvent) error
	RecordTargetDwell(ctx context.Context, targetID string, dwellMs int64, touchedFields []string, at doctime.Instant) error
	WriteVisitLog(ctx context.Context, log store.SiteVisitLog) error
	WriteDropEvent(ctx context.Context, e store.DropEvent) error
	CreateTrackingToken(ctx context.Context, t store.TrackingToken) (store.TrackingToken, error)
	GetTrackingTokenByHash(ctx context.Context, hash string) (store.TrackingToken, error)
	MarkTokenSeen(ctx context.Context, id string) (first bool, err error)
	TouchTokenSeen(ctx context.Context, id string) error
	GetScenario(ctx context.Context, id string) (store.Scenario, error)
	GetScenarioPage(ctx context.Context, id string) (store.ScenarioPage, error)
	GetScenarioPageByPath(ctx context.Context, scenarioID, path string) (store.ScenarioPage, error)
}

type previewAccess struct {
	siteID    string
	expiresAt time.Time
}

type siteMetaEntry struct {
	scenarioID string
	hasMeta    bool
	expires    time.Time
}

type vhostEntry struct {
	siteID, scheme string
	handler        http.Handler
	uploadedCert   *atomic.Pointer[tls.Certificate]
}

type Runner struct {
	mu, vhostMu, liveMu                                sync.RWMutex
	startedMu, limiterMu, submittedNotifiedMu          sync.Mutex
	previewMu, proxyMu, vhostLifecycleMu               sync.Mutex
	closed                                             atomic.Bool
	writerClosed                                       atomic.Bool
	siteOpLocks                                        util.KeyedLock
	callbackRateMu                                     sync.Mutex
	callbackRates                                      *ratelimit.Map[*ratelimit.FixedWindow]
	lastCallbackPrune                                  time.Time
	servers                                            map[string]*http.Server
	startedAt                                          map[string]time.Time
	store                                              RunnerStore
	broker                                             *events.Broker
	flowEngine                                         *flowengine.FlowEngine
	ipLimiters                                         [4]atomic.Pointer[ipWindowLimiter]
	tokThrottles                                       [4]atomic.Pointer[ttlcache.Sharded[[32]byte, struct{}]]
	writerPtr                                          atomic.Pointer[asyncWriter]
	notifier                                           notification.Notifier
	submittedNotified, downloadNotified, clickNotified map[string]struct{}
	alertOnce                                          atomic.Bool
	ingress                                            *guard.Guard
	drops                                              *dropevent.Recorder
	tokenCache                                         *tokenCache
	campaignSites                                      ttlcache.Map[string, campaignSiteEntry]
	redirectPageTokens                                 redirectPageTokenCache
	targetInfo                                         ttlcache.Sharded[[2]string, targetInfoEntry]
	assetMeta                                          ttlcache.Map[[2]string, assetMetaEntry]
	sfToken                                            util.Singleflight[[32]byte, tokenLookupResult]
	sfCampaignSite                                     util.Singleflight[string, campaignSiteEntry]
	sfSiteMeta                                         util.Singleflight[string, siteMetaEntry]
	sfAssetBlob                                        util.Singleflight[assetBlobKey, *compressedBody]
	previewTokens                                      map[string]previewAccess
	proxyCache                                         map[string]*httputil.ReverseProxy
	proxyTransport                                     *http.Transport
	siteMeta                                           ttlcache.Map[string, siteMetaEntry]
	assetCache                                         assetBlobCache
	renderCache                                        ttlcache.Map[renderedRespKey, *renderedRespEntry]
	behaviorsCache                                     ttlcache.Map[string, resolvedBehaviorsEntry]
	vhostRegistry                                      map[string]vhostEntry
	vhostSnap                                          atomic.Pointer[map[string]vhostEntry]
	vhostSites                                         map[string][]string
	vhostHTTPSrv, vhostTLSSrv                          *http.Server
	vhostHTTPPort, vhostTLSPort                        int
	vhostBindAddr                                      string
	vhostFallback                                      tls.Certificate
	vhostFallbackMinted                                bool
	certDir, assetsDir, acmeEmail                      string
	acmeManager                                        *autocert.Manager
	acmeHTTPHandler                                    http.Handler
	acmeActive                                         *atomic.Bool
	tunnelActiveFn                                     func(siteID string) bool
	liveHandlers                                       map[string]*liveSiteHandler
	portCerts                                          map[string]*atomic.Pointer[tls.Certificate]
	geoIP                                              atomic.Pointer[geoIPLookupFunc]
}

func NewRunner(s RunnerStore, broker *events.Broker) *Runner {
	sr := &Runner{
		servers: map[string]*http.Server{}, startedAt: map[string]time.Time{},
		store: s, broker: broker, drops: dropevent.New(s),
		tokenCache:        newTokenCache(5*time.Minute, 3*time.Minute),
		submittedNotified: map[string]struct{}{}, downloadNotified: map[string]struct{}{}, clickNotified: map[string]struct{}{},
		previewTokens: map[string]previewAccess{}, proxyCache: map[string]*httputil.ReverseProxy{},
		vhostRegistry: map[string]vhostEntry{}, vhostSites: map[string][]string{},
		vhostHTTPPort: defaultVhostHTTPPort, vhostTLSPort: defaultVhostTLSPort,
		liveHandlers: map[string]*liveSiteHandler{}, portCerts: map[string]*atomic.Pointer[tls.Certificate]{},
	}
	sr.alertOnce.Store(true)
	return sr
}

func (sr *Runner) SetFlowEngine(eng *flowengine.FlowEngine) { sr.flowEngine = eng }

func (sr *Runner) SetNotifier(n notification.Notifier) { sr.notifier = n }

func (sr *Runner) SetTunnelActiveProbe(fn func(string) bool) { sr.tunnelActiveFn = fn }

func (sr *Runner) SetCredentialAlertOnce(once bool) { sr.alertOnce.Store(once) }

func (sr *Runner) SetGuard(g *guard.Guard) { sr.ingress = g }

func newSiteHTTPServer(addr string, h http.Handler, tlsCfg *tls.Config, readHdr, read time.Duration) *http.Server {
	return &http.Server{
		Addr: addr, Handler: h, TLSConfig: tlsCfg,
		ReadHeaderTimeout: readHdr, ReadTimeout: read, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10,
	}
}

func (sr *Runner) cleanupPortSite(id string, srv *http.Server, live *liveSiteHandler, portCert *atomic.Pointer[tls.Certificate]) {
	sr.mu.Lock()
	if sr.servers[id] == srv {
		delete(sr.servers, id)
	}
	sr.mu.Unlock()
	sr.liveMu.Lock()
	if sr.liveHandlers[id] == live {
		delete(sr.liveHandlers, id)
	}
	sr.liveMu.Unlock()
	if portCert != nil {
		sr.vhostMu.Lock()
		if sr.portCerts[id] == portCert {
			delete(sr.portCerts, id)
		}
		sr.vhostMu.Unlock()
	}
}

func (sr *Runner) Close() {
	sr.mu.Lock()
	sr.closed.Store(true)
	sr.mu.Unlock()
	for deadline := time.Now().Add(8 * time.Second); ; {
		if time.Now().After(deadline) {
			logutil.Warnf("site runner: shutdown timed out, stopping remaining sites")
			break
		}
		sr.mu.Lock()
		ids := slices.Collect(maps.Keys(sr.servers))
		sr.mu.Unlock()
		if len(ids) == 0 {
			break
		}
		var wg sync.WaitGroup
		for _, id := range ids {
			wg.Add(1)
			go func(siteID string) {
				defer wg.Done()
				if err := sr.Stop(siteID); err != nil {
					logutil.Warnf("stop site %s during shutdown: %v", siteID, err)
				}
			}(id)
		}
		wg.Wait()
	}
	if sr.tokenCache != nil {
		sr.tokenCache.stop()
	}
	sr.vhostLifecycleMu.Lock()
	sr.vhostMu.Lock()
	vhostIDs := slices.Collect(maps.Keys(sr.vhostSites))
	httpSrv, tlsSrv := sr.vhostHTTPSrv, sr.vhostTLSSrv
	sr.vhostHTTPSrv, sr.vhostTLSSrv = nil, nil
	if sr.acmeActive != nil {
		sr.acmeActive.Store(false)
		sr.acmeActive = nil
	}
	sr.acmeManager = nil
	clear(sr.vhostRegistry)
	clear(sr.vhostSites)
	clear(sr.portCerts)
	sr.vhostSnap.Store(nil)
	sr.vhostMu.Unlock()
	if sr.store != nil {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 3*time.Second)
		for _, id := range vhostIDs {
			_ = sr.store.SetSiteServiceStatus(stopCtx, id, "stopped")
		}
		stopCancel()
	}
	sr.proxyMu.Lock()
	if sr.proxyTransport != nil {
		sr.proxyTransport.CloseIdleConnections()
	}
	clear(sr.proxyCache)
	sr.proxyMu.Unlock()
	sr.liveMu.Lock()
	clear(sr.liveHandlers)
	sr.liveMu.Unlock()
	sr.startedMu.Lock()
	clear(sr.startedAt)
	sr.startedMu.Unlock()
	shutdownVhostServers(httpSrv, tlsSrv)
	sr.vhostLifecycleMu.Unlock()
	sr.writerClosed.Store(true)
	sr.writerPtr.Load().stop()
}

func (sr *Runner) lockSiteOp(id string) func() {
	return sr.siteOpLocks.Lock(id)
}

func (sr *Runner) Start(id string) error {
	if sr.closed.Load() {
		return errors.New("site runner is closed")
	}
	unlock := sr.lockSiteOp(id)
	defer unlock()
	if sr.closed.Load() {
		return errors.New("site runner is closed")
	}
	sr.mu.RLock()
	_, exists := sr.servers[id]
	sr.mu.RUnlock()
	if exists {
		return nil
	}
	ss, err := sr.store.GetSiteService(context.Background(), id)
	if err != nil {
		return err
	}
	live := newLiveSiteHandler(sr.buildSiteHandler(id, ss))
	if ss.ServingMode == string(domainsite.ServingModeDomain) {
		sr.vhostMu.RLock()
		_, running := sr.vhostSites[id]
		sr.vhostMu.RUnlock()
		if running {
			return nil
		}
		if err := sr.registerVhostSite(ss, live); err != nil {
			return err
		}
		if err := sr.store.SetSiteServiceStatus(context.Background(), id, string(domainsite.ServiceStatusRunning)); err != nil {
			sr.unregisterVhostSite(id)
			return err
		}
		sr.liveMu.Lock()
		sr.liveHandlers[id] = live
		sr.liveMu.Unlock()
		sr.markStarted(id)
		return nil
	}
	addr := net.JoinHostPort(cmp.Or(ss.BindAddr, "127.0.0.1"), strconv.Itoa(ss.Port))
	srv := newSiteHTTPServer(addr, live, nil, 5*time.Second, 10*time.Second)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("监听 %s 失败: %w", addr, err)
	}
	var portCertPtr *atomic.Pointer[tls.Certificate]
	if ss.Scheme == string(domainsite.SchemeHTTPS) {
		portCertPtr = &atomic.Pointer[tls.Certificate]{}
		if certDir, cerr := sr.requireCertDir(); cerr == nil {
			if fileKey, kerr := portCertKey(id); kerr == nil {
				if cert, lerr := loadUploadedCert(certDir, fileKey); lerr != nil {
					logutil.Warnf("load uploaded port cert for site %s: %v (falling back to self-signed)", id, lerr)
				} else if cert != nil {
					portCertPtr.Store(cert)
				}
			}
		}
		sr.ensureVhostFallback()
		ln = tls.NewListener(ln, &tls.Config{
			MinVersion: tls.VersionTLS12,
			GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
				if c := portCertPtr.Load(); c != nil {
					return c, nil
				}
				return sr.vhostFallbackCertificate()
			},
		})
	}
	sr.mu.Lock()
	if sr.closed.Load() {
		sr.mu.Unlock()
		_ = ln.Close()
		return errors.New("site runner is closed")
	}
	if _, exists := sr.servers[id]; exists {
		sr.mu.Unlock()
		_ = ln.Close()
		return nil
	}
	sr.servers[id] = srv
	sr.mu.Unlock()
	if portCertPtr != nil {
		sr.vhostMu.Lock()
		sr.portCerts[id] = portCertPtr
		sr.vhostMu.Unlock()
	}
	sr.liveMu.Lock()
	sr.liveHandlers[id] = live
	sr.liveMu.Unlock()
	if err := sr.store.SetSiteServiceStatus(context.Background(), id, string(domainsite.ServiceStatusRunning)); err != nil {
		sr.cleanupPortSite(id, srv, live, portCertPtr)
		_ = ln.Close()
		return err
	}
	sr.markStarted(id)
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			logutil.Errorf("site %s error: %v", id, err)
			sr.cleanupPortSite(id, srv, live, portCertPtr)
			sr.markStopped(id)
			_ = sr.store.SetSiteServiceStatus(context.Background(), id, string(domainsite.ServiceStatusStopped))
		}
	}()
	return nil
}

func (sr *Runner) ReloadSiteConfig(id string) error {
	if sr == nil || id == "" {
		return nil
	}
	unlock := sr.lockSiteOp(id)
	defer unlock()
	sr.siteMeta.Delete(id)
	sr.InvalidateSiteAssets(id)
	sr.renderCache.Clear()
	sr.liveMu.RLock()
	live := sr.liveHandlers[id]
	sr.liveMu.RUnlock()
	if live == nil || sr.store == nil {
		return nil
	}
	ss, err := sr.store.GetSiteService(context.Background(), id)
	if err != nil {
		return err
	}
	nextHandler := sr.buildSiteHandler(id, ss)
	sr.liveMu.RLock()
	if cur := sr.liveHandlers[id]; cur != nil {
		cur.store(nextHandler)
	}
	sr.liveMu.RUnlock()
	if ss.ServingMode == string(domainsite.ServingModeDomain) {
		sr.vhostMu.Lock()
		changed := false
		for _, h := range sr.vhostSites[id] {
			if ent, ok := sr.vhostRegistry[h]; ok && ent.siteID == id && ent.scheme != ss.Scheme {
				ent.scheme = ss.Scheme
				sr.vhostRegistry[h], changed = ent, true
			}
		}
		if changed {
			sr.publishVhostSnapshotLocked()
		}
		sr.vhostMu.Unlock()
	}
	return nil
}

func (sr *Runner) buildSiteHandler(id string, ss store.SiteService) http.Handler {
	cfg := compileSiteConfig(ss.Config)
	sr.seedSiteMeta(ss)
	inner := sr.wrapPolicyAndHeaders(id, cfg, sr.buildMuxWithConfig(id, ss, cfg))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fn := sr.tunnelActiveFn; fn != nil && fn(id) {
			r = shared.WithTrustTunnelCF(r, ss.BindAddr)
		}
		inner.ServeHTTP(w, r)
	})
}

func (sr *Runner) buildMuxWithConfig(id string, ss store.SiteService, cfg *compiledSiteConfig) *http.ServeMux {
	openSlash, clickSlash, qrSlash, eventSlash, assetsSlash, flowSlash, hideHealthz := "/o/", "/r/", "/qr/", "/event/", "/assets/", "/flow/", false
	if cfg != nil {
		openSlash, clickSlash, qrSlash, eventSlash, assetsSlash, flowSlash, hideHealthz =
			cfg.openSlash, cfg.clickSlash, cfg.qrSlash, cfg.eventSlash, cfg.assetsSlash, cfg.flowSlash, cfg.prefixes.HideHealthz
	}
	sc := sr.siteCtx(id, cfg)
	sc.scenarioID, sc.hasMeta = ss.ScenarioID, true
	mux := http.NewServeMux()
	sr.mu.RLock()
	hasAssetsDir := sr.assetsDir != ""
	sr.mu.RUnlock()
	if hasAssetsDir {
		mux.HandleFunc(assetsSlash, sc.siteAssetHandler(assetsSlash))
	}
	// Serve the immutable, pre-minified, pre-gzipped flow runtime script once per browser
	// instead of inlining & live-gzipping 24.6KB of JS into every tracked scenario page.
	if rtFile, rtRaw, rtGz, rtETag := flowengine.ExternalRuntimeAsset(); rtFile != "" {
		mux.HandleFunc(assetsSlash+rtFile, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			hdr := w.Header()
			hdr.Set("Content-Type", "application/javascript; charset=utf-8")
			hdr.Set("Cache-Control", "public, max-age=31536000, immutable")
			hdr.Set("ETag", rtETag)
			hdr.Set("Vary", "Accept-Encoding")
			if util.ETagMatches(r.Header.Get("If-None-Match"), rtETag) {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			body := rtRaw
			if len(rtGz) > 0 && util.RequestAcceptsGzip(r) {
				hdr.Set("Content-Encoding", "gzip")
				body = rtGz
			}
			hdr.Set("Content-Length", strconv.Itoa(len(body)))
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusOK)
				return
			}
			_, _ = w.Write(body)
		})
	}
	if allowed := cfg.allowedFlowScenarios(ss.ScenarioID); sr.flowEngine != nil && len(allowed) > 0 {
		mux.HandleFunc(flowSlash, sc.flowRoutesHandler(allowed, ss.ScenarioID, flowSlash))
	}
	if (ss.ScenarioID != "" && sr.flowEngine != nil) ||
		(cfg != nil && (len(cfg.mounts) > 0 || (cfg.callbacks.enabled && len(cfg.callbacks.rules) > 0) || cfg.fallback.mode != domainsite.FallbackModeNotFound || cfg.fallback.statusCode != http.StatusNotFound)) {
		mux.HandleFunc("/", sc.siteDispatchHandler(ss.ScenarioID))
	}
	mux.HandleFunc("/favicon.ico", sc.siteAssetHandler(""))
	mux.HandleFunc(openSlash, func(w http.ResponseWriter, r *http.Request) {
		sc.handlePixel(w, r, openSlash, "email_opened")
	})
	mux.HandleFunc(clickSlash, func(w http.ResponseWriter, r *http.Request) {
		sc.handleTrackedRedirect(w, r, clickSlash, string(domaintracking.TokenClick), string(domaintracking.EventLinkClicked))
	})
	mux.HandleFunc(qrSlash, func(w http.ResponseWriter, r *http.Request) {
		sc.handleTrackedRedirect(w, r, qrSlash, string(domaintracking.TokenQR), string(domaintracking.EventQRScanned))
	})
	eventHandler := func(w http.ResponseWriter, r *http.Request) { sc.handleEvent(w, r, eventSlash) }
	mux.HandleFunc(eventSlash, eventHandler)
	if eventExact := strings.TrimSuffix(eventSlash, "/"); eventExact != "" && eventExact != "/" {
		mux.HandleFunc(eventExact, eventHandler)
	}
	if !hideHealthz {
		mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
			if servePageMethod(w, r) {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				_, _ = w.Write([]byte(`{"status":"ok"}`))
			}
		})
	}
	return mux
}

func (sr *Runner) finalizeStop(id string) error {
	sr.writerPtr.Load().flush()
	sr.siteMeta.Delete(id)
	sr.InvalidateSiteAssets(id)
	sr.clearCallbackRate(id)
	sr.markStopped(id)
	sr.previewMu.Lock()
	maps.DeleteFunc(sr.previewTokens, func(_ string, a previewAccess) bool { return a.siteID == id })
	sr.previewMu.Unlock()
	return sr.store.SetSiteServiceStatus(context.Background(), id, string(domainsite.ServiceStatusStopped))
}

func (sr *Runner) Stop(id string) error {
	unlock := sr.lockSiteOp(id)
	defer unlock()
	sr.vhostMu.RLock()
	_, isVhost := sr.vhostSites[id]
	sr.vhostMu.RUnlock()
	sr.liveMu.Lock()
	delete(sr.liveHandlers, id)
	sr.liveMu.Unlock()
	if isVhost {
		sr.unregisterVhostSite(id)
		return sr.finalizeStop(id)
	}
	sr.mu.Lock()
	srv, exists := sr.servers[id]
	delete(sr.servers, id)
	sr.mu.Unlock()
	sr.vhostMu.Lock()
	delete(sr.portCerts, id)
	sr.vhostMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !exists {
		return sr.store.SetSiteServiceStatus(ctx, id, string(domainsite.ServiceStatusStopped))
	}
	if err := srv.Shutdown(ctx); err != nil {
		logutil.Errorf("graceful shutdown of site %s timed out, closing hard: %v", id, err)
		_ = srv.Close()
	}
	return sr.finalizeStop(id)
}

func (sr *Runner) PreviewLink(id string, ttl time.Duration) (string, time.Time, error) {
	if ttl <= 0 {
		return "", time.Time{}, fmt.Errorf("预览有效期必须大于 0")
	}
	if !sr.IsRunning(id) {
		return "", time.Time{}, fmt.Errorf("站点未运行")
	}
	ss, err := sr.store.GetSiteService(context.Background(), id)
	if err != nil {
		return "", time.Time{}, err
	}
	raw, err := secret.Token(128)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("生成预览令牌: %w", err)
	}
	now := util.Now()
	expiresAt := now.Add(ttl)
	sr.previewMu.Lock()
	maps.DeleteFunc(sr.previewTokens, func(_ string, a previewAccess) bool { return now.After(a.expiresAt) })
	sr.previewTokens[secret.SHA256Hex(raw)] = previewAccess{id, expiresAt}
	sr.previewMu.Unlock()
	base := ss.BaseURL(true)
	u, err := url.Parse(base)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("解析站点公开地址: %w", err)
	}
	q := u.Query()
	q.Set("preview", raw)
	u.RawQuery = q.Encode()
	return u.String(), expiresAt, nil
}

func (sr *Runner) previewTokenAllowed(raw, siteID string) bool {
	if raw == "" {
		return false
	}
	hash, now := secret.SHA256Hex(raw), util.Now()
	sr.previewMu.Lock()
	defer sr.previewMu.Unlock()
	access, ok := sr.previewTokens[hash]
	if !ok {
		return false
	}
	if !access.expiresAt.After(now) {
		delete(sr.previewTokens, hash)
		return false
	}
	return access.siteID == siteID
}

func (sr *Runner) IsRunning(id string) bool {
	sr.mu.RLock()
	_, portMode := sr.servers[id]
	sr.mu.RUnlock()
	if portMode {
		return true
	}
	sr.vhostMu.RLock()
	_, domainMode := sr.vhostSites[id]
	sr.vhostMu.RUnlock()
	return domainMode
}

func (sr *Runner) InvalidateCampaignTokens(campaignID string) int {
	if sr == nil || campaignID == "" {
		return 0
	}
	sr.redirectPageTokens.m.Prune(func(_ redirectPageTokenKey, st redirectState) bool {
		return st.campaignID == campaignID
	})
	sr.targetInfo.Prune(func(k [2]string, _ targetInfoEntry) bool {
		return k[0] == campaignID
	})
	if sr.tokenCache == nil {
		return 0
	}
	return sr.tokenCache.Prune(func(_ [32]byte, ent tokenCacheEntry) bool {
		return !ent.notFound && ent.tok.CampaignID == campaignID
	})
}

func (sr *Runner) InvalidateTargetTokens(campaignID string, targetIDs []string) int {
	if sr == nil || len(targetIDs) == 0 {
		return 0
	}
	wanted := make(map[string]struct{}, len(targetIDs))
	for _, id := range targetIDs {
		wanted[id] = struct{}{}
	}
	sr.redirectPageTokens.m.Prune(func(_ redirectPageTokenKey, st redirectState) bool {
		_, ok := wanted[st.targetID]
		return st.campaignID == campaignID && ok
	})
	if sr.tokenCache == nil {
		return 0
	}
	return sr.tokenCache.Prune(func(_ [32]byte, ent tokenCacheEntry) bool {
		if ent.notFound {
			return false
		}
		_, ok := wanted[ent.tok.TargetID]
		return ent.tok.CampaignID == campaignID && ok
	})
}

func (sr *Runner) InvalidateSiteAssets(siteID string) {
	if sr == nil || siteID == "" {
		return
	}
	sr.assetMeta.DeleteFunc(func(k [2]string, _ assetMetaEntry) bool { return k[0] == siteID })
}

func (sr *Runner) InvalidateCampaignSite(campaignID string) {
	if sr != nil && campaignID != "" {
		sr.campaignSites.Delete(campaignID)
	}
}

func (sr *Runner) InvalidateScenarioRenderCache() {
	if sr != nil {
		sr.renderCache.Clear()
	}
}

func (sr *Runner) NormalizePersistedStatuses(ctx context.Context) (int, error) {
	if sr == nil || sr.store == nil {
		return 0, nil
	}
	return sr.store.ResetRunningSiteStatuses(ctx)
}

func (sr *Runner) RunningCount() int {
	if sr == nil {
		return 0
	}
	sr.startedMu.Lock()
	defer sr.startedMu.Unlock()
	return len(sr.startedAt)
}

func (sr *Runner) RunningSince() map[string]time.Time {
	sr.startedMu.Lock()
	defer sr.startedMu.Unlock()
	if sr.startedAt == nil {
		return map[string]time.Time{}
	}
	return maps.Clone(sr.startedAt)
}

func (sr *Runner) markStarted(id string) {
	sr.startedMu.Lock()
	sr.startedAt[id] = time.Now()
	sr.startedMu.Unlock()
}

func (sr *Runner) markStopped(id string) {
	sr.startedMu.Lock()
	delete(sr.startedAt, id)
	sr.startedMu.Unlock()
}
