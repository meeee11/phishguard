package sitehost

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"

	"phishguard/internal/api/shared"
	"phishguard/internal/crypto"
	"phishguard/internal/doctime"
	domainsite "phishguard/internal/domain/site"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/dropevent"
	"phishguard/internal/guard"
	"phishguard/internal/logutil"
	"phishguard/internal/secret"
	"phishguard/internal/service/events"
	flowengine "phishguard/internal/service/flow"
	notification "phishguard/internal/service/notification"
	"phishguard/internal/store"
	"phishguard/internal/util"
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
	mu, vhostMu, liveMu                       sync.RWMutex
	startedMu, limiterMu, submittedNotifiedMu sync.Mutex
	previewMu, proxyMu, vhostLifecycleMu      sync.Mutex
	closed                                    atomic.Bool
	writerClosed                              atomic.Bool
	siteOpLocks                               util.KeyedLock
	callbackRateMu                            sync.Mutex
	callbackRates                             map[string]callbackRateWindow
	lastCallbackPrune                         time.Time
	servers                                   map[string]*http.Server
	startedAt                                 map[string]time.Time
	store                                     RunnerStore
	broker                                    *events.Broker
	flowEngine                                *flowengine.FlowEngine
	ipLimiters                                [4]atomic.Pointer[ipWindowLimiter]
	tokThrottles                              [4]atomic.Pointer[shardedTTL[[32]byte, struct{}]]
	writerPtr                                 atomic.Pointer[asyncWriter]
	notifier                                              notification.Notifier
	submittedNotified, downloadNotified, clickNotified    map[string]struct{}
	alertOnce                                 atomic.Bool
	ingress                                   *guard.Guard
	drops                                     *dropevent.Recorder
	tokenCache                                *tokenCache
	campaignSites                             rwCache[string, campaignSiteEntry]
	redirectPageTokens                        redirectPageTokenCache
	targetInfo                                shardedTTL[[2]string, targetInfoEntry]
	assetMeta                                 rwCache[[2]string, assetMetaEntry]
	sfToken                                   util.Singleflight[[32]byte, tokenLookupResult]
	sfCampaignSite                            util.Singleflight[string, campaignSiteEntry]
	sfSiteMeta                                util.Singleflight[string, siteMetaEntry]
	sfAssetBlob                               util.Singleflight[assetBlobKey, *compressedBody]
	previewTokens                             map[string]previewAccess
	proxyCache                                map[string]*httputil.ReverseProxy
	proxyTransport                            *http.Transport
	siteMeta                                  rwCache[string, siteMetaEntry]
	assetCache                                assetBlobCache
	renderCache                               rwCache[renderedRespKey, *renderedRespEntry]
	behaviorsCache                            rwCache[string, resolvedBehaviorsEntry]
	vhostRegistry                             map[string]vhostEntry
	vhostSnap                                 atomic.Pointer[map[string]vhostEntry]
	vhostSites                                map[string][]string
	vhostHTTPSrv, vhostTLSSrv                 *http.Server
	vhostHTTPPort, vhostTLSPort               int
	vhostBindAddr                             string
	vhostFallback                             tls.Certificate
	vhostFallbackMinted                       bool
	certDir, assetsDir, acmeEmail             string
	acmeManager                               *autocert.Manager
	acmeHTTPHandler                           http.Handler
	acmeActive                                *atomic.Bool
	tunnelActiveFn                            func(siteID string) bool
	liveHandlers                              map[string]*liveSiteHandler
	portCerts                                 map[string]*atomic.Pointer[tls.Certificate]
	geoIP                                     atomic.Pointer[geoIPLookupFunc]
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

func (sr *Runner) SetFlowEngine(eng *flowengine.FlowEngine)  { sr.flowEngine = eng }
func (sr *Runner) SetNotifier(n notification.Notifier)       { sr.notifier = n }
func (sr *Runner) SetTunnelActiveProbe(fn func(string) bool) { sr.tunnelActiveFn = fn }
func (sr *Runner) SetCredentialAlertOnce(once bool)          { sr.alertOnce.Store(once) }
func (sr *Runner) SetGuard(g *guard.Guard)                   { sr.ingress = g }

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
	sr.siteMeta.delete(id)
	sr.InvalidateSiteAssets(id)
	sr.renderCache.clear()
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
	sr.siteMeta.delete(id)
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
	base := ss.PublicURL
	if base == "" {
		if ss.ServingMode == string(domainsite.ServingModeDomain) && len(ss.Hostnames) > 0 {
			base = ss.Scheme + "://" + ss.Hostnames[0]
		} else {
			host := pick(ss.BindAddr == "" || ss.BindAddr == "0.0.0.0" || ss.BindAddr == "::", "127.0.0.1", ss.BindAddr)
			base = pick(ss.Scheme == string(domainsite.SchemeHTTPS), "https", "http") + "://" + net.JoinHostPort(host, strconv.Itoa(ss.Port))
		}
	}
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
	sr.redirectPageTokens.m.prune(func(_ redirectPageTokenKey, st redirectState) bool {
		return st.campaignID == campaignID
	})
	sr.targetInfo.prune(func(k [2]string, _ targetInfoEntry) bool {
		return k[0] == campaignID
	})
	if sr.tokenCache == nil {
		return 0
	}
	return sr.tokenCache.prune(func(_ [32]byte, ent tokenCacheEntry) bool {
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
	sr.redirectPageTokens.m.prune(func(_ redirectPageTokenKey, st redirectState) bool {
		_, ok := wanted[st.targetID]
		return st.campaignID == campaignID && ok
	})
	if sr.tokenCache == nil {
		return 0
	}
	return sr.tokenCache.prune(func(_ [32]byte, ent tokenCacheEntry) bool {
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
	sr.assetMeta.deleteFunc(func(k [2]string, _ assetMetaEntry) bool { return k[0] == siteID })
}

func (sr *Runner) InvalidateCampaignSite(campaignID string) {
	if sr != nil && campaignID != "" {
		sr.campaignSites.delete(campaignID)
	}
}
func (sr *Runner) InvalidateScenarioRenderCache() {
	if sr != nil {
		sr.renderCache.clear()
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

// ── Vhost listeners & TLS certificates ──────────────────────────────────────

func (sr *Runner) effectiveVhostPortsLocked() (int, int) {
	return cmp.Or(sr.vhostHTTPPort, defaultVhostHTTPPort), cmp.Or(sr.vhostTLSPort, defaultVhostTLSPort)
}
func (sr *Runner) SetVhostPorts(httpPort, tlsPort int) {
	sr.vhostMu.Lock()
	if sr.vhostHTTPSrv == nil && sr.vhostTLSSrv == nil {
		sr.vhostHTTPPort, sr.vhostTLSPort = httpPort, tlsPort
	}
	sr.vhostMu.Unlock()
}
func (sr *Runner) VhostPorts() (int, int) {
	sr.vhostMu.RLock()
	defer sr.vhostMu.RUnlock()
	return sr.effectiveVhostPortsLocked()
}

func listenVhostPair(bindAddr string, needHTTP bool, httpPort int, needTLS bool, tlsPort int) (httpLn, tlsLn net.Listener, err error) {
	if needHTTP {
		if httpLn, err = net.Listen("tcp", net.JoinHostPort(bindAddr, strconv.Itoa(httpPort))); err != nil {
			return nil, nil, fmt.Errorf("监听 vhost :%d 失败（可能需要管理员权限）: %w", httpPort, err)
		}
	}
	if needTLS {
		if tlsLn, err = net.Listen("tcp", net.JoinHostPort(bindAddr, strconv.Itoa(tlsPort))); err != nil {
			if httpLn != nil {
				_ = httpLn.Close()
			}
			return nil, nil, fmt.Errorf("监听 vhost :%d 失败（可能需要管理员权限）: %w", tlsPort, err)
		}
	}
	return httpLn, tlsLn, nil
}

func (sr *Runner) startVhostPairLocked(httpLn, tlsLn net.Listener, tag string) (oldHTTP, oldTLS *http.Server) {
	launch := func(label string, fn func() error) {
		go func() {
			if err := fn(); err != nil && err != http.ErrServerClosed {
				logutil.Errorf("vhost %s listener%s: %v", label, tag, err)
			}
		}()
	}
	if httpLn != nil {
		srv := newSiteHTTPServer("", http.HandlerFunc(sr.vhostHTTPHandler), nil, 10*time.Second, 30*time.Second)
		oldHTTP, sr.vhostHTTPSrv = sr.vhostHTTPSrv, srv
		launch("http", func() error { return srv.Serve(httpLn) })
	}
	if tlsLn != nil {
		srv := newSiteHTTPServer("", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { sr.dispatchVhost(w, r, true) }),
			&tls.Config{
				GetCertificate: sr.certificateForHost,
				MinVersion:     tls.VersionTLS12,
				NextProtos:     []string{"h2", "http/1.1", acme.ALPNProto},
			}, 10*time.Second, 30*time.Second)
		oldTLS, sr.vhostTLSSrv = sr.vhostTLSSrv, srv
		launch("tls", func() error { return srv.ServeTLS(tlsLn, "", "") })
	}
	return oldHTTP, oldTLS
}

func (sr *Runner) ApplyVhostPorts(httpPort, tlsPort int) error {
	if httpPort < 1 || httpPort > 65535 || tlsPort < 1 || tlsPort > 65535 {
		return fmt.Errorf("vhost 端口必须在 1-65535 之间")
	}
	if httpPort == tlsPort {
		return fmt.Errorf("vhost HTTP 端口与 HTTPS 端口不能相同")
	}
	sr.vhostLifecycleMu.Lock()
	defer sr.vhostLifecycleMu.Unlock()
	sr.vhostMu.Lock()
	curHTTP, curTLS := sr.effectiveVhostPortsLocked()
	if curHTTP == httpPort && curTLS == tlsPort {
		sr.vhostMu.Unlock()
		return nil
	}
	if (sr.vhostHTTPSrv == nil && sr.vhostTLSSrv == nil) || len(sr.vhostSites) == 0 {
		oldHTTP, oldTLS := sr.vhostHTTPSrv, sr.vhostTLSSrv
		sr.vhostHTTPSrv, sr.vhostTLSSrv, sr.vhostHTTPPort, sr.vhostTLSPort = nil, nil, httpPort, tlsPort
		sr.vhostMu.Unlock()
		shutdownVhostServers(oldHTTP, oldTLS)
		return nil
	}
	needHTTP, needTLS := httpPort != curHTTP || sr.vhostHTTPSrv == nil, tlsPort != curTLS || sr.vhostTLSSrv == nil
	crossSwap := (needHTTP && httpPort == curTLS) || (needTLS && tlsPort == curHTTP)
	if crossSwap {
		oldHTTP, oldTLS := sr.vhostHTTPSrv, sr.vhostTLSSrv
		sr.vhostHTTPSrv, sr.vhostTLSSrv = nil, nil
		sr.vhostMu.Unlock()
		shutdownVhostServers(oldHTTP, oldTLS)
		sr.vhostMu.Lock()
		if len(sr.vhostSites) == 0 {
			sr.vhostHTTPPort, sr.vhostTLSPort = httpPort, tlsPort
			sr.vhostMu.Unlock()
			return nil
		}
		if sr.vhostHTTPSrv != nil || sr.vhostTLSSrv != nil {
			sr.vhostMu.Unlock()
			return fmt.Errorf("重绑定 vhost 端口冲突：监听器状态已变更")
		}
		needHTTP, needTLS = true, true
	}
	httpLn, tlsLn, err := listenVhostPair(sr.vhostBindAddr, needHTTP, httpPort, needTLS, tlsPort)
	if err != nil {
		if crossSwap {
			sr.vhostHTTPPort, sr.vhostTLSPort = curHTTP, curTLS
			rbHTTP, _ := net.Listen("tcp", net.JoinHostPort(sr.vhostBindAddr, strconv.Itoa(curHTTP)))
			rbTLS, _ := net.Listen("tcp", net.JoinHostPort(sr.vhostBindAddr, strconv.Itoa(curTLS)))
			sr.startVhostPairLocked(rbHTTP, rbTLS, " rollback")
			err = fmt.Errorf("重绑定 vhost 端口 :%d/:%d 失败: %w", httpPort, tlsPort, err)
		}
		sr.vhostMu.Unlock()
		return err
	}
	sr.vhostHTTPPort, sr.vhostTLSPort = httpPort, tlsPort
	oldHTTP, oldTLS := sr.startVhostPairLocked(httpLn, tlsLn, "")
	sr.vhostMu.Unlock()
	shutdownVhostServers(oldHTTP, oldTLS)
	logutil.Infof("vhost listeners rebound to :%d (http) and :%d (tls)", httpPort, tlsPort)
	return nil
}

func (sr *Runner) registerVhostSite(ss store.SiteService, handler http.Handler) error {
	hostnames := domainsite.NormalizeHostnames(ss.Hostnames)
	if len(hostnames) == 0 {
		return fmt.Errorf("域名模式站点至少需要一个主机名")
	}
	uploadedCerts := map[string]*tls.Certificate{}
	if certDir, err := sr.requireCertDir(); err == nil {
		for _, h := range hostnames {
			if cert, lerr := loadUploadedCert(certDir, h); lerr != nil {
				logutil.Warnf("vhost: uploaded cert %s: %v", h, lerr)
			} else if cert != nil {
				uploadedCerts[h] = cert
			}
		}
	}
	sr.vhostMu.Lock()
	if sr.closed.Load() {
		sr.vhostMu.Unlock()
		return errors.New("site runner is closed")
	}
	for _, h := range hostnames {
		if entry, ok := sr.vhostRegistry[h]; ok && entry.siteID != ss.ID {
			sr.vhostMu.Unlock()
			return fmt.Errorf("主机名 %s 已被站点占用", h)
		}
	}
	for _, h := range hostnames {
		certPtr := &atomic.Pointer[tls.Certificate]{}
		if c := uploadedCerts[h]; c != nil {
			certPtr.Store(c)
		}
		sr.vhostRegistry[h] = vhostEntry{ss.ID, ss.Scheme, handler, certPtr}
	}
	sr.vhostSites[ss.ID] = hostnames
	sr.publishVhostSnapshotLocked()
	sr.vhostMu.Unlock()
	if err := sr.ensureVhostListeners(); err != nil {
		sr.unregisterVhostSite(ss.ID)
		return err
	}
	sr.ensureVhostFallback()
	return nil
}

func (sr *Runner) unregisterVhostSite(siteID string) {
	sr.vhostLifecycleMu.Lock()
	defer sr.vhostLifecycleMu.Unlock()
	sr.vhostMu.Lock()
	for _, h := range sr.vhostSites[siteID] {
		if entry, ok := sr.vhostRegistry[h]; ok && entry.siteID == siteID {
			delete(sr.vhostRegistry, h)
		}
	}
	delete(sr.vhostSites, siteID)
	sr.publishVhostSnapshotLocked()
	empty, httpSrv, tlsSrv := len(sr.vhostSites) == 0, sr.vhostHTTPSrv, sr.vhostTLSSrv
	if empty {
		sr.vhostHTTPSrv, sr.vhostTLSSrv = nil, nil
	}
	sr.vhostMu.Unlock()
	if empty && (httpSrv != nil || tlsSrv != nil) {
		shutdownVhostServers(httpSrv, tlsSrv)
		logutil.Infof("vhost listeners stopped (no domain-mode sites running)")
	}
}

func shutdownVhostServers(httpSrv, tlsSrv *http.Server) {
	if httpSrv == nil && tlsSrv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, srv := range [...]*http.Server{httpSrv, tlsSrv} {
		if srv != nil {
			wg.Add(1)
			go func(s *http.Server) {
				defer wg.Done()
				if err := s.Shutdown(ctx); err != nil {
					logutil.Warnf("vhost listener shutdown: %v", err)
					_ = s.Close()
				}
			}(srv)
		}
	}
	wg.Wait()
}

func (sr *Runner) publishVhostSnapshotLocked() {
	if len(sr.vhostRegistry) == 0 {
		sr.vhostSnap.Store(nil)
		return
	}
	cp := maps.Clone(sr.vhostRegistry)
	sr.vhostSnap.Store(&cp)
}

func (sr *Runner) lookupVhostEntry(hostname string) (vhostEntry, bool) {
	if snap := sr.vhostSnap.Load(); snap != nil {
		e, ok := (*snap)[hostname]
		return e, ok
	}
	sr.vhostMu.Lock()
	defer sr.vhostMu.Unlock()
	if len(sr.vhostRegistry) == 0 {
		return vhostEntry{}, false
	}
	if sr.vhostSnap.Load() == nil {
		sr.publishVhostSnapshotLocked()
	}
	e, ok := sr.vhostRegistry[hostname]
	return e, ok
}

func (sr *Runner) ensureVhostListeners() error {
	sr.vhostLifecycleMu.Lock()
	defer sr.vhostLifecycleMu.Unlock()
	sr.vhostMu.Lock()
	defer sr.vhostMu.Unlock()
	if sr.closed.Load() {
		return errors.New("site runner is closed")
	}
	if len(sr.vhostSites) == 0 || (sr.vhostHTTPSrv != nil && sr.vhostTLSSrv != nil) {
		return nil
	}
	httpPort, tlsPort := sr.effectiveVhostPortsLocked()
	httpLn, tlsLn, err := listenVhostPair(sr.vhostBindAddr, sr.vhostHTTPSrv == nil, httpPort, sr.vhostTLSSrv == nil, tlsPort)
	if err != nil {
		return err
	}
	sr.startVhostPairLocked(httpLn, tlsLn, "")
	logutil.Infof("vhost listeners up on :%d (http) and :%d (tls)", httpPort, tlsPort)
	return nil
}

func (sr *Runner) vhostHTTPHandler(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/.well-known/acme-challenge/") {
		sr.vhostMu.RLock()
		handler := sr.acmeHTTPHandler
		sr.vhostMu.RUnlock()
		if handler != nil {
			handler.ServeHTTP(w, r)
			return
		}
	}
	sr.dispatchVhost(w, r, false)
}

func (sr *Runner) dispatchVhost(w http.ResponseWriter, r *http.Request, isTLS bool) {
	hostname := domainsite.NormalizeHostname(r.Host)
	entry, ok := sr.lookupVhostEntry(hostname)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if sr.tunnelActiveFn != nil && sr.tunnelActiveFn(entry.siteID) {
		r = shared.WithTrustLoopbackCF(r)
	}
	effectiveTLS := isTLS || shared.RequestIsTLS(r)
	if !effectiveTLS && entry.scheme == string(domainsite.SchemeHTTPS) {
		sr.vhostMu.RLock()
		tlsPort := sr.vhostTLSPort
		sr.vhostMu.RUnlock()
		_, reqPort, splitErr := net.SplitHostPort(strings.TrimSpace(r.Host))
		behindStandardPort := splitErr != nil || reqPort == "80"
		hostPort := hostname
		if tlsPort > 0 && tlsPort != 443 && !behindStandardPort {
			hostPort = net.JoinHostPort(hostname, strconv.Itoa(tlsPort))
		}
		target := "https://" + hostPort + r.URL.EscapedPath()
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		code := http.StatusMovedPermanently
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			code = http.StatusPermanentRedirect
		}
		http.Redirect(w, r, target, code)
		return
	}
	entry.handler.ServeHTTP(w, r)
}

func (sr *Runner) ensureVhostFallback() (tls.Certificate, bool) {
	sr.vhostMu.Lock()
	defer sr.vhostMu.Unlock()
	if !sr.vhostFallbackMinted {
		cert, err := crypto.NewVhostFallbackCert()
		if err != nil {
			logutil.Errorf("vhost fallback cert: %v", err)
			return tls.Certificate{}, false
		}
		sr.vhostFallback, sr.vhostFallbackMinted = cert, true
	}
	return sr.vhostFallback, sr.vhostFallback.Certificate != nil
}

func uploadedCertPath(certDir, key string) string { return filepath.Join(certDir, key+".pem") }

func portCertKey(siteID string) (string, error) {
	id := strings.TrimSpace(siteID)
	if id == "" || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return "", fmt.Errorf("无效的站点 ID")
	}
	return "port-" + id, nil
}

func hostCoveredByCert(leaf *x509.Certificate, hostname string) bool {
	return leaf != nil && leaf.VerifyHostname(hostname) == nil
}

func loadUploadedCert(certDir, key string) (*tls.Certificate, error) {
	raw, err := os.ReadFile(filepath.Join(certDir, key+".pem"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取证书文件: %w", err)
	}
	cert, err := tls.X509KeyPair(raw, raw)
	if err != nil {
		return nil, fmt.Errorf("解析证书文件 %s: %w", key, err)
	}
	if cert.Leaf == nil && len(cert.Certificate) > 0 {
		cert.Leaf, _ = x509.ParseCertificate(cert.Certificate[0])
	}
	return &cert, nil
}

func acmeDirCache(dir string) autocert.Cache {
	if dir == "" {
		return nil
	}
	cacheDir := filepath.Join(dir, "acme")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		logutil.Warnf("acme cache dir: %v", err)
		return nil
	}
	return autocert.DirCache(cacheDir)
}

func (sr *Runner) newACMEManagerLocked(email, certDir string) *autocert.Manager {
	if sr.acmeActive != nil {
		sr.acmeActive.Store(false)
	}
	active := &atomic.Bool{}
	active.Store(true)
	sr.acmeActive = active
	m := &autocert.Manager{
		Prompt: autocert.AcceptTOS, Email: email, Cache: acmeDirCache(certDir),
		HostPolicy: func(ctx context.Context, host string) error {
			if !active.Load() {
				return errors.New("acme: manager disabled")
			}
			return sr.acmeHostPolicy(ctx, host)
		},
		RenewBefore: 30 * 24 * time.Hour,
	}
	sr.acmeHTTPHandler = m.HTTPHandler(http.NotFoundHandler())
	return m
}

func (sr *Runner) SetCertDir(dir string) {
	sr.vhostMu.Lock()
	defer sr.vhostMu.Unlock()
	if dir == sr.certDir {
		return
	}
	sr.certDir = dir
	if sr.acmeManager != nil {
		sr.acmeManager = sr.newACMEManagerLocked(sr.acmeEmail, dir)
	}
}

func (sr *Runner) ConfigureACME(enabled bool, email string) {
	sr.vhostMu.Lock()
	defer sr.vhostMu.Unlock()
	if !enabled {
		if sr.acmeActive != nil {
			sr.acmeActive.Store(false)
			sr.acmeActive = nil
		}
		sr.acmeManager, sr.acmeHTTPHandler, sr.acmeEmail = nil, nil, ""
		return
	}
	trimmed := strings.TrimSpace(email)
	if sr.acmeManager != nil && sr.acmeEmail == trimmed {
		return
	}
	sr.acmeManager = sr.newACMEManagerLocked(trimmed, sr.certDir)
	sr.acmeEmail = trimmed
}

func (sr *Runner) acmeHostPolicy(_ context.Context, hostname string) error {
	sr.vhostMu.RLock()
	defer sr.vhostMu.RUnlock()
	entry, ok := sr.vhostRegistry[domainsite.NormalizeHostname(hostname)]
	if !ok || entry.siteID == "" {
		return fmt.Errorf("acme: host %q is not a registered site", hostname)
	}
	if entry.scheme != string(domainsite.SchemeHTTPS) {
		return fmt.Errorf("acme: host %q is not an https site", hostname)
	}
	if entry.uploadedCert != nil && entry.uploadedCert.Load() != nil {
		return fmt.Errorf("acme: host %q has an uploaded certificate", hostname)
	}
	return nil
}

func (sr *Runner) certificateForHost(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	entry, registered := sr.lookupVhostEntry(domainsite.NormalizeHostname(hello.ServerName))
	if registered && entry.uploadedCert != nil {
		if cert := entry.uploadedCert.Load(); cert != nil {
			return cert, nil
		}
	}
	sr.vhostMu.RLock()
	manager := sr.acmeManager
	sr.vhostMu.RUnlock()
	if manager != nil && registered && entry.scheme == string(domainsite.SchemeHTTPS) {
		if cert, err := manager.GetCertificate(hello); err == nil {
			return cert, nil
		} else {
			logutil.Warnf("acme: get certificate for %q failed: %v", hello.ServerName, err)
		}
	}
	return sr.vhostFallbackCertificate()
}

func (sr *Runner) vhostFallbackCertificate() (*tls.Certificate, error) {
	sr.vhostMu.RLock()
	cert := sr.vhostFallback
	sr.vhostMu.RUnlock()
	if cert.Certificate != nil {
		return &cert, nil
	}
	if cert, ok := sr.ensureVhostFallback(); ok {
		return &cert, nil
	}
	return nil, fmt.Errorf("vhost fallback certificate unavailable")
}

func (sr *Runner) requireCertDir() (string, error) {
	sr.vhostMu.RLock()
	certDir := sr.certDir
	sr.vhostMu.RUnlock()
	if certDir == "" {
		return "", fmt.Errorf("证书目录未初始化（数据目录未设置）")
	}
	return certDir, nil
}

func (sr *Runner) mutateUploadedCert(ss store.SiteService, hostname string, isClear bool, fn func(certDir, fileKey, matchHost string) (*tls.Certificate, error)) error {
	h, fileKey, matchHost, isDomain := domainsite.NormalizeHostname(hostname), "", "", ss.ServingMode == string(domainsite.ServingModeDomain)
	if isDomain {
		if !slices.ContainsFunc(ss.Hostnames, func(owned string) bool { return domainsite.NormalizeHostname(owned) == h }) {
			return fmt.Errorf("主机名 %s 不属于该站点", h)
		}
		fileKey, matchHost = h, h
	} else {
		if ss.Scheme != string(domainsite.SchemeHTTPS) {
			return fmt.Errorf("只有域名模式或 HTTPS 端口模式站点可以%s证书", pick(isClear, "移除", "上传"))
		}
		if h != "" && h != portCertHostname {
			if isClear || strings.ContainsAny(h, `/\`) || strings.Contains(h, "..") {
				return fmt.Errorf("主机名 %s 不属于该站点", hostname)
			}
			matchHost = h
		}
		var err error
		if fileKey, err = portCertKey(ss.ID); err != nil {
			return err
		}
	}
	certDir, err := sr.requireCertDir()
	if err != nil {
		return err
	}
	cert, err := fn(certDir, fileKey, matchHost)
	if err != nil {
		return err
	}
	sr.vhostMu.RLock()
	if isDomain {
		if entry, ok := sr.vhostRegistry[fileKey]; ok && entry.siteID == ss.ID && entry.uploadedCert != nil {
			entry.uploadedCert.Store(cert)
		}
	} else if ptr := sr.portCerts[ss.ID]; ptr != nil {
		ptr.Store(cert)
	}
	sr.vhostMu.RUnlock()
	return nil
}

func (sr *Runner) SetCertificate(ss store.SiteService, hostname, certPEM, keyPEM string) error {
	return sr.mutateUploadedCert(ss, hostname, false, func(certDir, fileKey, matchHost string) (*tls.Certificate, error) {
		cert, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
		if err != nil {
			return nil, fmt.Errorf("证书或私钥无法解析: %w", err)
		}
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			return nil, fmt.Errorf("解析证书失败: %w", err)
		}
		cert.Leaf = leaf
		if matchHost != "" && !hostCoveredByCert(leaf, matchHost) {
			return nil, fmt.Errorf("证书不覆盖主机名 %s（SAN: %v）", matchHost, leaf.DNSNames)
		}
		if time.Now().After(leaf.NotAfter) {
			return nil, fmt.Errorf("证书已于 %s 过期", leaf.NotAfter.Format(time.RFC3339))
		}
		if err := os.MkdirAll(certDir, 0o700); err != nil {
			return nil, fmt.Errorf("创建证书目录失败: %w", err)
		}
		combined := []byte(strings.TrimSpace(certPEM) + "\n" + strings.TrimSpace(keyPEM) + "\n")
		tmp, err := os.CreateTemp(certDir, ".cert-*.tmp")
		if err != nil {
			return nil, fmt.Errorf("创建临时证书文件失败: %w", err)
		}
		tmpPath := tmp.Name()
		if err := tmp.Chmod(0o600); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
			return nil, fmt.Errorf("设置证书权限失败: %w", err)
		}
		if _, err := tmp.Write(combined); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
			return nil, fmt.Errorf("写入证书文件失败: %w", err)
		}
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tmpPath)
			return nil, fmt.Errorf("关闭证书文件失败: %w", err)
		}
		if err := os.Rename(tmpPath, uploadedCertPath(certDir, fileKey)); err != nil {
			_ = os.Remove(tmpPath)
			return nil, fmt.Errorf("替换证书文件失败: %w", err)
		}
		return &cert, nil
	})
}
func (sr *Runner) ClearCertificate(ss store.SiteService, hostname string) error {
	return sr.mutateUploadedCert(ss, hostname, true, func(certDir, fileKey, _ string) (*tls.Certificate, error) {
		if err := os.Remove(uploadedCertPath(certDir, fileKey)); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		return nil, nil
	})
}

func fillCertLeafStatus(cert *tls.Certificate, st *CertStatus) {
	st.Source = "uploaded"
	leaf := cert.Leaf
	if leaf == nil && len(cert.Certificate) > 0 {
		leaf, _ = x509.ParseCertificate(cert.Certificate[0])
	}
	if leaf != nil {
		st.NotAfter, st.DaysLeft = leaf.NotAfter.Format(time.RFC3339), int(time.Until(leaf.NotAfter).Hours()/24)
	}
}

func fillUploadedCertStatus(inMem *tls.Certificate, certDir, fileKey string, st *CertStatus) bool {
	if inMem != nil {
		fillCertLeafStatus(inMem, st)
		return true
	}
	if certDir == "" {
		return false
	}
	cert, err := loadUploadedCert(certDir, fileKey)
	if err != nil {
		st.Source, st.NotAfter, st.DaysLeft = "uploaded", time.Now().Format(time.RFC3339), 0
		return true
	}
	if cert == nil {
		return false
	}
	fillCertLeafStatus(cert, st)
	return true
}

func (sr *Runner) CertificateStatus(ss store.SiteService) []CertStatus {
	sr.vhostMu.RLock()
	certDir, manager := sr.certDir, sr.acmeManager
	var portInMem *tls.Certificate
	if ptr := sr.portCerts[ss.ID]; ptr != nil {
		portInMem = ptr.Load()
	}
	var hostInMem map[string]*tls.Certificate
	if ss.ServingMode == string(domainsite.ServingModeDomain) && len(ss.Hostnames) > 0 {
		hostInMem = make(map[string]*tls.Certificate, len(ss.Hostnames))
		for _, raw := range ss.Hostnames {
			h := domainsite.NormalizeHostname(raw)
			if ent, ok := sr.vhostRegistry[h]; ok && ent.siteID == ss.ID && ent.uploadedCert != nil {
				if c := ent.uploadedCert.Load(); c != nil {
					hostInMem[h] = c
				}
			}
		}
	}
	sr.vhostMu.RUnlock()
	if ss.ServingMode != string(domainsite.ServingModeDomain) {
		if ss.Scheme != string(domainsite.SchemeHTTPS) {
			return []CertStatus{}
		}
		st := CertStatus{Hostname: portCertHostname, Source: "self-signed"}
		if fileKey, err := portCertKey(ss.ID); err == nil {
			fillUploadedCertStatus(portInMem, certDir, fileKey, &st)
		}
		return []CertStatus{st}
	}
	out := make([]CertStatus, 0, len(ss.Hostnames))
	for _, raw := range ss.Hostnames {
		h := domainsite.NormalizeHostname(raw)
		st := CertStatus{Hostname: h, Source: "self-signed"}
		if !fillUploadedCertStatus(hostInMem[h], certDir, h, &st) && manager != nil {
			st.Source = "acme"
			if manager.Cache != nil {
				if rawCert, err := manager.Cache.Get(context.Background(), h); err == nil {
					for block, rest := pem.Decode(rawCert); block != nil; block, rest = pem.Decode(rest) {
						if block.Type == "CERTIFICATE" {
							if leaf, err := x509.ParseCertificate(block.Bytes); err == nil {
								st.NotAfter, st.DaysLeft = leaf.NotAfter.Format(time.RFC3339), int(time.Until(leaf.NotAfter).Hours()/24)
							}
							break
						}
					}
				}
			}
		}
		out = append(out, st)
	}
	return out
}

func (sr *Runner) CertSummary() ([]CertStatus, int, bool) {
	sr.vhostMu.RLock()
	seen := make(map[string]struct{}, len(sr.vhostSites)+len(sr.portCerts))
	for id := range sr.vhostSites {
		seen[id] = struct{}{}
	}
	for id := range sr.portCerts {
		seen[id] = struct{}{}
	}
	sr.vhostMu.RUnlock()
	if len(seen) == 0 {
		return nil, 0, false
	}
	var all []CertStatus
	minDays := -1
	for id := range seen {
		if ss, err := sr.store.GetSiteService(context.Background(), id); err == nil {
			for _, st := range sr.CertificateStatus(ss) {
				all = append(all, st)
				if st.Source != "self-signed" && st.NotAfter != "" && (minDays < 0 || st.DaysLeft < minDays) {
					minDays = st.DaysLeft
				}
			}
		}
	}
	return all, minDays, true
}

// ── Port & hostname conflict checking ───────────────────────────────────────

type ConflictKind string

const (
	ConflictPort      ConflictKind = "port"
	ConflictVhostPort ConflictKind = "vhost_port"
	ConflictHostname  ConflictKind = "hostname"
)

type Conflict struct {
	Kind    ConflictKind
	Port    int
	Holder  string
	IsAdmin bool
}
type ConflictStore interface {
	ListSiteServices(ctx context.Context, search, scenarioID string, page, pageSize int) ([]store.SiteService, int, error)
}
type ConflictChecker struct {
	store      ConflictStore
	vhostPorts func() (httpPort, tlsPort int)
	adminAddr  string
}

func NewConflictChecker(s ConflictStore) *ConflictChecker                       { return &ConflictChecker{store: s} }
func (c *ConflictChecker) SetVhostPortSource(fn func() (httpPort, tlsPort int)) { c.vhostPorts = fn }
func (c *ConflictChecker) SetAdminListenAddr(addr string)                       { c.adminAddr = addr }

func (c *ConflictChecker) CheckConflicts(ctx context.Context, candidate store.SiteService, excludeID string) ([]Conflict, error) {
	if c == nil || c.store == nil {
		return nil, nil
	}
	isPort := candidate.ServingMode == string(domainsite.ServingModePort)
	if !isPort && len(candidate.Hostnames) == 0 {
		return nil, nil
	}
	if isPort && c.adminAddr != "" {
		if host, portStr, err := net.SplitHostPort(c.adminAddr); err == nil {
			if p, err := strconv.Atoi(portStr); err == nil && p == candidate.Port && bindsOverlap(cmp.Or(host, "0.0.0.0"), candidate.BindAddr) {
				return []Conflict{{Kind: ConflictPort, Port: candidate.Port, Holder: "admin", IsAdmin: true}}, nil
			}
		}
	}
	list, _, err := c.store.ListSiteServices(ctx, "", "", 0, 0)
	if err != nil {
		return nil, err
	}
	var conflicts []Conflict
	if !isPort {
		wanted := make(map[string]struct{}, len(candidate.Hostnames))
		for _, h := range candidate.Hostnames {
			wanted[domainsite.NormalizeHostname(h)] = struct{}{}
		}
		for _, ss := range list {
			if ss.ID != excludeID && ss.ServingMode == string(domainsite.ServingModeDomain) &&
				slices.ContainsFunc(ss.Hostnames, func(h string) bool { _, hit := wanted[domainsite.NormalizeHostname(h)]; return hit }) {
				conflicts = append(conflicts, Conflict{Kind: ConflictHostname, Holder: ss.Name})
			}
		}
		return conflicts, nil
	}
	for _, ss := range list {
		if ss.ID != excludeID && ss.ServingMode != string(domainsite.ServingModeDomain) && ss.Port == candidate.Port && bindsOverlap(ss.BindAddr, candidate.BindAddr) {
			conflicts = append(conflicts, Conflict{Kind: ConflictPort, Port: candidate.Port, Holder: ss.Name})
		}
	}
	if c.vhostPorts != nil {
		if hp, tp := c.vhostPorts(); candidate.Port == hp || candidate.Port == tp {
			for _, ss := range list {
				if ss.ServingMode == string(domainsite.ServingModeDomain) {
					conflicts = append(conflicts, Conflict{Kind: ConflictVhostPort, Port: candidate.Port, Holder: ss.Name})
					break
				}
			}
		}
	}
	return conflicts, nil
}

func bindsOverlap(a, b string) bool {
	a, b = cmp.Or(strings.TrimSpace(a), "127.0.0.1"), cmp.Or(strings.TrimSpace(b), "127.0.0.1")
	return a == b || a == "0.0.0.0" || a == "::" || b == "0.0.0.0" || b == "::"
}
