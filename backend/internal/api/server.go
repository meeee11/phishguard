package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"fishtool/internal/api/dto"
	attachmenthdlr "fishtool/internal/api/handler/attachment"
	"fishtool/internal/api/handler/audit"
	"fishtool/internal/api/handler/auth"
	beaconhdlr "fishtool/internal/api/handler/beacon"
	campaignhdlr "fishtool/internal/api/handler/campaign"
	"fishtool/internal/api/handler/dashboard"
	"fishtool/internal/api/handler/drop"
	eventshdlr "fishtool/internal/api/handler/events"
	exetoolshdlr "fishtool/internal/api/handler/exetools"
	flowhdlr "fishtool/internal/api/handler/flow"
	"fishtool/internal/api/handler/health"
	kithdlr "fishtool/internal/api/handler/kit"
	"fishtool/internal/api/handler/llm"
	mcphdlr "fishtool/internal/api/handler/mcp"
	notificationhdlr "fishtool/internal/api/handler/notification"
	orghdlr "fishtool/internal/api/handler/org"
	personhdlr "fishtool/internal/api/handler/person"
	rosterhdlr "fishtool/internal/api/handler/roster"
	searchhdlr "fishtool/internal/api/handler/search"
	"fishtool/internal/api/handler/settings"
	sitehdlr "fishtool/internal/api/handler/site"
	"fishtool/internal/api/handler/smtp"
	"fishtool/internal/api/handler/template"
	"fishtool/internal/api/middleware"
	"fishtool/internal/api/shared"
	"fishtool/internal/attachmentfile"
	"fishtool/internal/crypto"
	domainsite "fishtool/internal/domain/site"
	"fishtool/internal/frontend"
	"fishtool/internal/geoip"
	"fishtool/internal/guard"
	"fishtool/internal/logutil"
	mcpsvc "fishtool/internal/mcp"
	beaconservice "fishtool/internal/service/beacon"
	campaignservice "fishtool/internal/service/campaign"
	"fishtool/internal/service/cftunnel"
	eventservice "fishtool/internal/service/events"
	"fishtool/internal/service/exebuild"
	"fishtool/internal/service/exebuild/steps/anti_vm"
	"fishtool/internal/service/exebuild/steps/icon"
	"fishtool/internal/service/exebuild/steps/manifest"
	"fishtool/internal/service/exebuild/steps/payload_encrypt"
	"fishtool/internal/service/exebuild/steps/pdf_bundle"
	"fishtool/internal/service/exebuild/steps/resources"
	"fishtool/internal/service/exebuild/steps/rlo"
	"fishtool/internal/service/exebuild/steps/sign"
	"fishtool/internal/service/exebuild/steps/zip"
	exetoolsservice "fishtool/internal/service/exetools"
	flowengine "fishtool/internal/service/flow"
	"fishtool/internal/service/mailer"
	notificationservice "fishtool/internal/service/notification"
	"fishtool/internal/service/postprocess"
	_ "fishtool/internal/service/postprocess/templates"
	"fishtool/internal/service/sitehost"
	"fishtool/internal/store"
	"fishtool/internal/updater"
	"fishtool/pkg/apperr"
	"fishtool/pkg/msg"
)

// serverHandlers groups HTTP handler instances mounted by Server.
type serverHandlers struct {
	frontendHandler   http.HandlerFunc
	healthHandler     *health.Handler
	authHandler       *auth.Handler
	dashboardHandler  *dashboard.Handler
	smtpHandler       *smtp.Handler
	templateHandler   *template.Handler
	kitHandler        *kithdlr.Handler
	siteHandler       *sitehdlr.Handler
	settingsHandler   *settings.Handler
	notifHandler      *notificationhdlr.Handler
	auditHandler      *audit.Handler
	dropHandler       *drop.Handler
	searchHandler     *searchhdlr.Handler
	attachmentHandler *attachmenthdlr.Handler
	llmHandler        *llm.Handler
	campaignHandler   *campaignhdlr.Handler
	eventsHandler     *eventshdlr.Handler
	personHandler     *personhdlr.Handler
	orgHandler        *orghdlr.Handler
	rosterHandler     *rosterhdlr.Handler
	beaconHandler     *beaconhdlr.Handler
	exeToolsHandler   *exetoolshdlr.Handler
	flowHandler       *flowhdlr.Handler
	mcpAdminHandler   *mcphdlr.Handler
}

// serverServices groups domain/background services owned by Server.
type serverServices struct {
	siteRunner    *sitehost.Runner
	siteConflicts *sitehost.ConflictChecker
	campaign      *campaignservice.Service
	scheduler     *campaignservice.Scheduler
	broker        *eventservice.Broker
	notifSvc      *notificationservice.Service
	mcpServer     *mcpsvc.Server
	beaconService *beaconservice.Service
	ingressGuard  *guard.Guard
	geoipSvc      *geoip.Service
	updaterSvc    *updater.Service
	cfTunnel      *cftunnel.Manager
	exeToolsSvc   *exetoolsservice.Service
	exeBuildSvc   *exebuild.Service
	exeGen        *beaconservice.EXEGenerator
	flowEngine    *flowengine.FlowEngine
	auditLogger   *shared.AuditLogger
	secretSvc     *shared.SecretService
}

type Server struct {
	mux                  *http.ServeMux
	publicAPIMux         *http.ServeMux
	authedAPIMux         *http.ServeMux
	adminPath            string
	store                store.Store
	masterKey            []byte
	dev, beaconKeyWired  bool
	mu                   sync.RWMutex
	chain, internalMux   http.Handler
	closeCtx             context.Context
	cancel               context.CancelFunc
	attachmentDir, evDir string
	serverHandlers
	serverServices
}

func (s *Server) WakeScheduler() {
	if s.campaign != nil {
		s.campaign.WakeScheduler()
	}
}

func (s *Server) SchedWake() <-chan struct{} {
	if s.campaign == nil {
		return nil
	}
	return s.campaign.SchedWake()
}

func NewServerWithStore(adminPath string, st store.Store, masterKey []byte, dataDir string) *Server {
	ap := strings.TrimRight(adminPath, "/")
	if strings.TrimSpace(dataDir) == "" {
		panic("api: NewServerWithStore requires an explicit dataDir")
	}
	secretSvc, broker := shared.NewSecretService(masterKey), eventservice.New()
	auditLogger := shared.NewAuditLogger(st)
	auditLogger.SetBroker(broker)
	if hook, ok := st.(interface{ SetOnDropEvent(func()) }); ok {
		hook.SetOnDropEvent(func() {
			broker.Publish(eventservice.Event{Topic: eventservice.TopicAudit, Type: eventservice.TypeDropNew})
		})
	}
	siteRunner, siteConflicts := sitehost.NewRunner(st, broker), sitehost.NewConflictChecker(st)
	siteConflicts.SetVhostPortSource(siteRunner.VhostPorts)
	attachmentDir, evidenceDir := filepath.Join(dataDir, "attachments"), filepath.Join(dataDir, "evidence")
	closeCtx, cancel := context.WithCancel(context.Background())
	notifSvc := notificationservice.New(st, broker)
	notifSvc.SetSecretDecryptor(secretSvc.Decrypt)
	siteRunner.SetNotifier(notifSvc)

	ingressGuard := guard.New()
	ingressGuard.SetOnChange(func() {
		broker.Publish(eventservice.Event{Topic: eventservice.TopicSecurity, Type: eventservice.TypeSecurityGuard})
	})
	siteRunner.SetGuard(ingressGuard)
	geoipSvc, cfTunnel := geoip.New(filepath.Join(dataDir, "geoip")), cftunnel.New(filepath.Join(dataDir, "tools"))
	if st != nil {
		cfTunnel.SetPublicURLSync(func(ctx context.Context, siteID, publicURL string) error {
			ss, err := st.GetSiteService(ctx, siteID)
			if err != nil {
				return err
			}
			ss.PublicURL = publicURL
			if _, err := st.UpdateSiteService(ctx, ss); err != nil {
				return err
			}
			broker.Publish(eventservice.Event{Topic: eventservice.SiteTopic(siteID), Type: eventservice.TypeSiteStatus, SiteID: siteID})
			return nil
		})
	}
	siteRunner.SetTunnelActiveProbe(cfTunnel.IsActive)
	cfTunnel.SetVhostPorts(siteRunner.VhostPorts)

	smtpH := smtp.New(st, secretSvc, auditLogger.Write)
	siteH := sitehdlr.New(st, siteRunner, siteConflicts, auditLogger.Write)
	siteH.SetBroker(broker)
	siteH.SetTunnel(cfTunnel)
	siteH.SetSecretService(secretSvc)
	siteH.SetAssetsDir(filepath.Join(dataDir, "site_assets"))
	settingsH := settings.New(st, auditLogger.Write)
	settingsH.SetSecretService(secretSvc)
	settingsH.SetGeoIP(geoipSvc)
	settingsH.SetOnWebhooksChanged(notifSvc.InvalidateChannelCache)
	settingsH.SetMaintenanceStore(st)
	settingsH.SetBounceStore(st)
	settingsH.SetDataDir(dataDir)
	auditH := audit.New(st, siteRunner)
	auditH.SetAudit(auditLogger.Write)
	dropH := drop.New(st)
	dropH.SetAudit(auditLogger.Write)
	personH := personhdlr.New(st, auditLogger.Write)
	personH.SetGeoIP(geoipSvc)

	s := &Server{
		mux: http.NewServeMux(), publicAPIMux: http.NewServeMux(), authedAPIMux: http.NewServeMux(),
		adminPath: ap, store: st, masterKey: masterKey,
		closeCtx: closeCtx, cancel: cancel, attachmentDir: attachmentDir, evDir: evidenceDir,
		serverServices: serverServices{
			siteRunner: siteRunner, siteConflicts: siteConflicts, broker: broker,
			secretSvc: secretSvc, auditLogger: auditLogger,
			mcpServer: mcpsvc.New(st, ap), geoipSvc: geoipSvc, cfTunnel: cfTunnel, notifSvc: notifSvc,
		},
		serverHandlers: serverHandlers{
			frontendHandler: frontend.Handler(ap, false), authHandler: auth.New(st, ap),
			dashboardHandler: dashboard.New(st), eventsHandler: eventshdlr.New(broker),
			smtpHandler: smtpH, templateHandler: template.New(st, auditLogger.Write),
			kitHandler: kithdlr.New(st, auditLogger.Write), siteHandler: siteH, settingsHandler: settingsH,
			notifHandler: notificationhdlr.New(st, broker), auditHandler: auditH,
			dropHandler: dropH, searchHandler: searchhdlr.New(st),
			attachmentHandler: attachmenthdlr.New(st, attachmentDir, auditLogger.Write),
			personHandler:     personH, orgHandler: orghdlr.New(st, auditLogger.Write),
			rosterHandler: rosterhdlr.New(st, auditLogger.Write), llmHandler: llm.New(st, secretSvc, auditLogger.Write),
			mcpAdminHandler: mcphdlr.New(st, auditLogger.Write),
		},
	}
	s.initServices(st, dataDir, attachmentDir, evidenceDir)
	s.applyPersistedSettings(st, ingressGuard)
	s.registerRoutes()
	s.internalMux = s.buildRouter()
	s.authHandler.SetOnSessionRevoked(s.eventsHandler.RevokeStreams)
	s.eventsHandler.SetSessionVerifier(s.authHandler.VerifyActiveSession)
	if st != nil {
		s.mcpServer.SetActorResolver(st.GetAdminUser)
	}
	s.mcpServer.SetRoutePatternCheck(func(r *http.Request) string {
		_, pat := s.mux.Handler(r)
		return pat
	})
	s.mcpServer.SetDispatch(s.dispatchInternal)

	cspSources := append(frontend.CSPScriptSources(ap), flowengine.SandboxBridgeCSPSource())
	s.chain = middleware.Chain(s.internalMux,
		middleware.RequestID,
		middleware.SecurityHeadersScoped(ap, strings.Join(cspSources, " ")),
		middleware.LimitRequestBody(32<<20, isArchiveUpload(ap)),
		middleware.APIContextTimeoutFunc(isLongRunningArchiveOp(ap),
			ap+"/api/events/stream", ap+"/api/llm/generate", ap+"/api/llm/generate-stream",
			ap+"/api/scenarios/ai/generate", ap+"/api/scenarios/ai/generate-page-stream", ap+"/mcp"),
		middleware.Lang, middleware.Logger, middleware.Compress, middleware.Recovery,
	)
	if st != nil {
		s.siteRunner.SetCertDir(filepath.Join(dataDir, "certs"))
		s.auditHandler.RestartRunningSites(context.Background())
		s.authHandler.StartSessionCleanupLoop(s.closeCtx)
	}
	return s
}

func (s *Server) initServices(st store.Store, dataDir, attachmentDir, evidenceDir string) {
	beaconSvc := beaconservice.New(st, evidenceDir)
	exeToolsSvc, err := exetoolsservice.New()
	if err != nil {
		logutil.Warnf("exetools: %v", err)
	}
	exeGen := beaconservice.NewEXEGenerator()
	s.exeGen, s.beaconService, s.exeToolsSvc = exeGen, beaconSvc, exeToolsSvc
	beaconSvc.SetBroker(s.broker)
	s.beaconHandler = beaconhdlr.New(st, beaconSvc, s.auditLogger.Write, evidenceDir)
	s.beaconHandler.SetBroker(s.broker)
	s.exeToolsHandler = exetoolshdlr.NewWithOptions(exeToolsSvc, exetoolshdlr.Options{
		BeaconStore: st, EXEGenerator: exeGen, TemplateStore: st, LLMStore: st, Secret: s.secretSvc,
		Audit: s.auditLogger.Write, AttachmentStore: st, AttachmentDir: attachmentDir, ProfileStore: st, BuildAuditStore: st,
	})

	buildSvc := exebuild.New(exeGen)
	buildSvc.SetCodeTemplateStore(st)
	buildSvc.SetProfileStore(st)
	buildSvc.SetListenerStore(st)
	buildSvc.SetAuditStore(st)
	buildSvc.SetBroker(s.broker)
	if exeToolsSvc != nil {
		buildSvc.SetPEProcessor(exeToolsSvc)
	}
	for _, reg := range []func(*exebuild.Service){
		anti_vm.RegisterInto, payload_encrypt.RegisterInto, pdf_bundle.RegisterInto,
		resources.RegisterInto, icon.RegisterInto, manifest.RegisterInto,
		rlo.RegisterInto, sign.RegisterInto, zip.RegisterInto,
	} {
		reg(buildSvc)
	}
	if builtin := postprocess.FireAndForgetTemplate; builtin != nil {
		tmpl := builtin()
		buildSvc.RegisterTemplate(exebuild.Template{
			Name: tmpl.Name, Label: tmpl.Label, Description: tmpl.Description,
			InjectionPoints: exebuild.AllInjectPoints(), Source: tmpl.Source,
		})
	}
	s.exeBuildSvc = buildSvc
	s.exeToolsHandler.SetBuildService(buildSvc)

	s.flowEngine = flowengine.NewFlowEngine(st, s.masterKey)
	s.flowHandler = flowhdlr.New(st, s.flowEngine)
	s.flowHandler.SetAudit(s.auditLogger.Write)
	s.flowHandler.SetSiteRuntime(s.siteRunner.IsRunning)
	s.flowHandler.SetRenderCacheInvalidator(s.siteRunner.InvalidateScenarioRenderCache)
	s.flowHandler.SetLLMResolver(s.llmHandler.ResolveProvider)
	s.siteRunner.SetFlowEngine(s.flowEngine)
	s.siteRunner.SetAssetsDir(filepath.Join(dataDir, "site_assets"))
	s.siteRunner.SetGeoIP(func(ip string) (string, string, string, string) {
		loc := s.geoipSvc.Lookup(ip)
		return loc.Country, loc.Province, loc.City, loc.Display
	})
	s.flowEngine.SetFormSubmitNotifier(func(ctx context.Context, campaignID, targetID string, fields map[string]string) {
		s.siteRunner.PublishCampaignActivity(ctx, campaignID)
		s.siteRunner.NotifyFormSubmitted(ctx, campaignID, targetID, fields)
	})
	s.flowEngine.SetCanaryEventNotifier(func(_ context.Context, campaignID string) {
		s.siteRunner.PublishCampaignCanary(campaignID)
	})
	s.flowEngine.StartCleanupLoop(s.closeCtx)

	s.campaign = campaignservice.New(st, s.siteRunner, s.secretSvc.Decrypt, s.broker)
	s.campaign.SetBuildService(buildSvc)
	s.campaign.SetNotifier(s.notifSvc)
	s.campaign.SetAttachmentDir(attachmentDir)
	s.campaign.SetSiteAssetsDir(filepath.Join(dataDir, "site_assets"))
	s.campaign.SetGeoIP(s.geoipSvc)
	s.campaign.SetTokenRevocationHook(func(cid string, tids []string) { s.siteRunner.InvalidateTargetTokens(cid, tids) })
	s.campaign.SetCanaryClearHook(func(cid string, hashes []string) {
		s.siteRunner.InvalidateCanaryTokens(cid)
		s.flowEngine.InvalidateCanarySessions(hashes)
	})
	s.campaign.SetCampaignSiteInvalidationHook(s.siteRunner.InvalidateCampaignSite)
	if len(s.masterKey) == 32 {
		s.campaign.SetSecretCipher(s.secretSvc.Encrypt)
	}
	buildSvc.SetAttachmentResolver(s.makeAttachmentResolver(st, attachmentDir))
	s.scheduler = campaignservice.NewScheduler(s.campaign)
	s.campaign.SetMetrics(s.scheduler)
	if err := s.campaign.WarmupSenderDailyCaps(context.Background()); err != nil {
		logutil.Warnf("campaign: warmup sender daily caps: %v", err)
	}
	s.campaignHandler = campaignhdlr.New(st, s.campaign, s.auditLogger.Write, s.WakeScheduler, s.broker)
	s.campaignHandler.SetGeoIP(s.geoipSvc)
	s.campaign.SetArchiveDirs(filepath.Join(dataDir, "archives"), evidenceDir)
	s.smtpHandler.SetBreakerClear(s.campaign.ClearSenderBreaker)

	s.broker.AddPublishHook(func(ev eventservice.Event) {
		// Invalidate immediately on lifecycle transitions and victim campaign activity;
		// let the 1.5s ReadCache TTL coalesce high-frequency site visits, drops, and send ticks.
		switch ev.Type {
		case eventservice.TypeCampaignStatus, eventservice.TypeCampaignActivity, eventservice.TypeSiteStatus, eventservice.TypeBeaconListener:
			s.dashboardHandler.InvalidateCache()
		}
	})
	s.healthHandler = health.New(st, func() campaignservice.SchedulerStats { return s.scheduler.Stats() }, dataDir)
	s.healthHandler.SetRuntimeProbes(
		func(id string) (bool, error) { return s.siteRunner.IsRunning(id), nil },
		func(id string) (bool, error) { return s.beaconService.IsRunning(id), nil },
	)
	s.healthHandler.SetRuntimeCounters(s.siteRunner.RunningCount, s.beaconService.RunningCount)
	s.healthHandler.SetCertSummary(s.siteRunner.CertSummary)
	s.healthHandler.SetExtraMetrics(func() string {
		var sb strings.Builder
		fmt.Fprintf(&sb, "# TYPE fishtool_sse_subscribers gauge\nfishtool_sse_subscribers %d\n", s.broker.ActiveSubscribers())
		if info, err := os.Stat(filepath.Join(dataDir, "fishtool.db-wal")); err == nil {
			fmt.Fprintf(&sb, "# TYPE fishtool_sqlite_wal_bytes gauge\nfishtool_sqlite_wal_bytes %d\n", info.Size())
		}
		return sb.String()
	})
	s.settingsHandler.SetApplyRetention(func(p dto.RetentionPolicy) {
		s.authHandler.SetRetentionPolicy(auth.RetentionPolicy{
			AutoCleanup: p.AutoCleanup, AuditLogDays: p.AuditLogDays, VisitLogDays: p.VisitLogDays, EventArchiveDays: p.EventArchiveDays, NotificationDays: p.NotificationDays,
		})
	})
	s.settingsHandler.SetRunRetention(func(ctx context.Context) dto.RetentionRunResult {
		res := s.authHandler.RunRetentionNow(ctx)
		return dto.RetentionRunResult{
			SessionsDeleted: res.SessionsDeleted, NotificationsDeleted: res.NotificationsDeleted,
			AuditLogsDeleted: res.AuditLogsDeleted, VisitLogsDeleted: res.VisitLogsDeleted, EventsArchived: res.EventsArchived,
		}
	})
	s.updaterSvc = updater.NewService(dataDir)
	s.updaterSvc.SetRuntimeProbe(func(ctx context.Context) (int, int, int) {
		runningCampaigns := 0
		if st != nil {
			if counts, err := st.CountCampaignsByStatus(ctx); err == nil {
				runningCampaigns = counts["running"]
			}
		}
		return runningCampaigns, s.siteRunner.RunningCount(), s.beaconService.RunningCount()
	})
	if st != nil {
		s.updaterSvc.SetBackupDB(st.BackupTo)
	}
	s.settingsHandler.SetUpdater(s.updaterSvc)
	s.settingsHandler.SetPasswordVerifier(func(r *http.Request, password string) (string, error) {
		if s.authHandler == nil {
			return "", apperr.NewServiceUnavailableKey(msg.M("error.not_configured", nil))
		}
		return s.authHandler.VerifyCurrentUserPassword(r, password)
	})
}

func (s *Server) makeAttachmentResolver(st store.Store, dir string) func(string) ([]byte, string, error) {
	if s == nil || st == nil || strings.TrimSpace(dir) == "" {
		return nil
	}
	return func(attachmentID string) ([]byte, string, error) {
		att, err := st.GetAttachment(context.Background(), attachmentID)
		if err != nil {
			return nil, "", err
		}
		s.mu.RLock()
		currentDir := s.attachmentDir
		s.mu.RUnlock()
		if strings.TrimSpace(currentDir) == "" {
			currentDir = dir
		}
		path, err := attachmentfile.StoragePath(currentDir, att.StorageName)
		if err != nil {
			return nil, "", err
		}
		data, err := os.ReadFile(path)
		return data, att.Name, err
	}
}

func loadSettingJSON[T any](st store.Store, ctx context.Context, key string, dst *T) bool {
	if st == nil {
		return false
	}
	raw, ok, err := st.GetSystemSetting(ctx, key)
	return err == nil && ok && json.Unmarshal([]byte(raw), dst) == nil
}

func (s *Server) applyPersistedSettings(st store.Store, ingressGuard *guard.Guard) {
	ctx := context.Background()
	s.beaconService.SetGuard(ingressGuard)
	s.settingsHandler.SetAccessGuard(ingressGuard)
	s.ingressGuard = ingressGuard
	cfg := guard.DefaultConfig()
	if loadSettingJSON(st, ctx, "access_guard", &cfg) {
		_ = ingressGuard.UpdateConfig(cfg)
	}
	if st != nil {
		if raw, ok, err := st.GetSystemSetting(ctx, "blocked_emails"); err == nil && ok {
			s.settingsHandler.LoadBlockedEmails(raw)
		}
		if raw, ok, err := st.GetSystemSetting(ctx, "guard_manual_bans"); err == nil && ok {
			s.settingsHandler.LoadManualBans(raw)
		}
		if raw, ok, err := st.GetSystemSetting(ctx, settings.GeoIPIntranetZonesSettingKey); err == nil && ok {
			s.settingsHandler.LoadGeoIPIntranetZones(raw)
		}
		if raw, ok, err := st.GetSystemSetting(ctx, settings.SystemUpdateSettingKey); err == nil && ok {
			s.settingsHandler.LoadSystemUpdateConfig(raw)
		}
	}
	s.settingsHandler.SetOnGeoIPChanged(s.campaignHandler.InvalidateAllWarRooms)
	s.flowEngine.SetEmailBlocker(ingressGuard.EmailBlocked)
	var tp struct {
		Spec string `json:"spec"`
	}
	if loadSettingJSON(st, ctx, "trusted_proxies", &tp) {
		if err := shared.SetTrustedProxiesFromSettings(tp.Spec); err != nil {
			logutil.Warnf("trusted proxies setting ignored (invalid): %v", err)
		}
	}
	logutil.Infof("trusted proxies in effect from %s: %q (startup flag %q)",
		shared.TrustedProxiesOrigin(), shared.TrustedProxiesSpec(), shared.TrustedProxiesFlag())

	s.settingsHandler.SetApplyACME(s.siteRunner.ConfigureACME)
	var acme struct {
		Enabled bool   `json:"enabled"`
		Email   string `json:"email"`
	}
	if loadSettingJSON(st, ctx, "acme", &acme) && acme.Enabled {
		s.siteRunner.ConfigureACME(true, acme.Email)
	}
	s.settingsHandler.SetVhostPorts(s.siteRunner, st)
	var vp domainsite.VhostPortsConfig
	if loadSettingJSON(st, ctx, settings.VhostPortsSettingKey, &vp) &&
		vp.HTTPPort >= 1 && vp.HTTPPort <= 65535 && vp.TLSPort >= 1 && vp.TLSPort <= 65535 && vp.HTTPPort != vp.TLSPort {
		s.siteRunner.SetVhostPorts(vp.HTTPPort, vp.TLSPort)
	}
	s.settingsHandler.SetApplyNotification(s.siteRunner.SetCredentialAlertOnce)
	var notif struct {
		CredentialAlertOnce *bool `json:"credential_alert_once"`
	}
	if loadSettingJSON(st, ctx, "notification", &notif) && notif.CredentialAlertOnce != nil {
		s.siteRunner.SetCredentialAlertOnce(*notif.CredentialAlertOnce)
	}
	s.settingsHandler.SetApplyConnectivity(mailer.SetAllowPrivateRelay)
	var conn struct {
		AllowPrivateTargets *bool `json:"allow_private_targets"`
	}
	if loadSettingJSON(st, ctx, "connectivity", &conn) && conn.AllowPrivateTargets != nil {
		mailer.SetAllowPrivateRelay(*conn.AllowPrivateTargets)
	} else {
		mailer.SetAllowPrivateRelay(true)
	}
	s.settingsHandler.SetApplyMinGW(s.exeGen.Configure)
	s.exeGen.Configure(settings.ReadMinGW(ctx, st))
	if st != nil {
		rp := settings.ReadRetentionPolicy(ctx, st)
		s.authHandler.SetRetentionPolicy(auth.RetentionPolicy{
			AutoCleanup: rp.AutoCleanup, AuditLogDays: rp.AuditLogDays, VisitLogDays: rp.VisitLogDays, EventArchiveDays: rp.EventArchiveDays, NotificationDays: rp.NotificationDays,
		})
		if postprocess.FireAndForgetTemplate != nil {
			if err := st.EnsureDefaultTemplate(ctx, postprocess.FireAndForgetTemplate().Source); err != nil {
				logutil.Warnf("seed default code template: %v", err)
			}
		}
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.chain != nil {
		s.chain.ServeHTTP(w, r)
		return
	}
	s.buildRouter().ServeHTTP(w, r)
}

func isArchiveUpload(ap string) func(*http.Request) bool {
	prefix := ap + "/api/campaigns/"
	return func(r *http.Request) bool {
		p := r.URL.Path
		return r.Method == http.MethodPost && (p == ap+"/api/settings/geoip/upload" || p == ap+"/api/settings/update/stage" || p == ap+"/api/exetools/generate-exe" || p == ap+"/api/campaigns/bundle/import" ||
			(strings.HasPrefix(p, prefix) && strings.HasSuffix(p, "/restore")))
	}
}

func isLongRunningArchiveOp(ap string) func(*http.Request) bool {
	prefix := ap + "/api/campaigns/"
	sitePrefix := ap + "/api/site-services/"
	beaconExportPrefix := ap + "/api/beacon/export-"
	return func(r *http.Request) bool {
		p := r.URL.Path
		if r.Method == http.MethodPost {
			switch p {
			case ap + "/api/settings/db/backup", ap + "/api/settings/db/vacuum",
				ap + "/api/settings/retention/run", ap + "/api/settings/geoip/upload",
				ap + "/api/settings/update/stage", ap + "/api/settings/update/apply", ap + "/api/settings/update/check",
				ap + "/api/exetools/generate-exe", ap + "/api/exetools/generate-code":
				return true
			}
			if strings.HasPrefix(p, ap+"/api/smtp-pools/") && strings.HasSuffix(p, "/test") {
				return true
			}
		}
		if r.Method == http.MethodGet {
			if strings.HasSuffix(p, "/export") || strings.HasPrefix(p, beaconExportPrefix) {
				return true
			}
			if strings.HasPrefix(p, sitePrefix) && r.URL.Query().Get("export") == "1" &&
				(strings.HasSuffix(p, "/timeline") || strings.HasSuffix(p, "/visit-logs")) {
				return true
			}
			if strings.HasPrefix(p, ap+"/api/site-visit-logs/") && r.URL.Query().Get("export") == "1" {
				return true
			}
		}
		if !strings.HasPrefix(p, prefix) {
			return false
		}
		return (r.Method == http.MethodPost && (strings.HasSuffix(p, "/archive") || strings.HasSuffix(p, "/restore") || strings.HasSuffix(p, "/export") || strings.HasSuffix(p, "/canary/send") || p == ap+"/api/campaigns/bundle/import")) ||
			(r.Method == http.MethodGet && (strings.HasSuffix(p, "/archive") || strings.HasSuffix(p, "/export") || strings.HasSuffix(p, "/attachment") || strings.HasSuffix(p, "/bundle") || strings.HasSuffix(p, "/report") || strings.HasSuffix(p, "/report.svg")))
	}
}

func (s *Server) SetDev(v bool) { s.mu.Lock(); s.dev = v; s.mu.Unlock() }

func (s *Server) SetRestartCallback(fn func(newExePath string)) {
	if s != nil && s.updaterSvc != nil {
		s.updaterSvc.SetRestartCallback(fn)
	}
}

func (s *Server) SetGuardMaxBuckets(n int) {
	if s != nil && s.ingressGuard != nil {
		s.ingressGuard.SetMaxBuckets(n)
	}
}

func (s *Server) SetListenAddr(addr string) {
	if s == nil {
		return
	}
	if s.siteConflicts != nil {
		s.siteConflicts.SetAdminListenAddr(addr)
	}
	if s.settingsHandler != nil {
		s.settingsHandler.SetAdminListenAddr(addr)
	}
}

func (s *Server) SetDataDir(dir string) {
	if s == nil || strings.TrimSpace(dir) == "" {
		return
	}
	runIf(s.healthHandler != nil, func() { s.healthHandler.SetDataDir(dir) })
	runIf(s.settingsHandler != nil, func() { s.settingsHandler.SetDataDir(dir) })
	runIf(s.siteRunner != nil, func() {
		s.siteRunner.SetCertDir(filepath.Join(dir, "certs"))
		s.siteRunner.SetAssetsDir(filepath.Join(dir, "site_assets"))
	})
	runIf(s.siteHandler != nil, func() { s.siteHandler.SetAssetsDir(filepath.Join(dir, "site_assets")) })
	runIf(s.geoipSvc != nil, func() { s.geoipSvc.SetDir(filepath.Join(dir, "geoip")) })
	runIf(s.updaterSvc != nil, func() { s.updaterSvc.SetDataDir(dir) })
	runIf(s.cfTunnel != nil, func() { s.cfTunnel.SetDir(filepath.Join(dir, "tools")) })
	s.SetAttachmentDir(filepath.Join(dir, "attachments"))
	s.SetEvidenceDir(filepath.Join(dir, "evidence"))

	s.mu.RLock()
	wired := s.beaconKeyWired
	s.mu.RUnlock()
	if wired {
		return
	}
	priv, err := crypto.EnsureBeaconKeyPair(dir)
	if err != nil {
		logutil.Warnf("beacon: key pair unavailable: %v (callback encryption disabled)", err)
		return
	}
	nHex, eHex := crypto.BeaconPublicKeyHex(&priv.PublicKey)
	s.mu.Lock()
	if s.beaconKeyWired {
		s.mu.Unlock()
		return
	}
	s.beaconKeyWired = true
	s.mu.Unlock()
	runIf(s.exeBuildSvc != nil, func() { s.exeBuildSvc.SetBeaconPublicKey(nHex, eHex) })
	runIf(s.exeGen != nil, func() { s.exeGen.SetBeaconPublicKey(nHex, eHex) })
	runIf(s.beaconService != nil, func() {
		s.beaconService.SetDecryptionKey(priv)
		if cert, err := crypto.EnsureBeaconTLSCert(dir); err != nil {
			logutil.Warnf("beacon: TLS certificate unavailable: %v (listeners will use an ephemeral one)", err)
		} else {
			s.beaconService.SetTLSCertificate(cert)
			logutil.Infof("beacon: HTTPS listener certificate ready (%s)", filepath.Join(dir, "beacon_tls.pem"))
		}
	})
	logutil.Infof("beacon: callback encryption ready (key pair at %s)", filepath.Join(dir, "beacon_rsa.pem"))
}

func runIf(ok bool, fn func()) {
	if ok {
		fn()
	}
}

func (s *Server) SetAttachmentDir(dir string) {
	if s == nil || strings.TrimSpace(dir) == "" {
		return
	}
	s.mu.Lock()
	s.attachmentDir = dir
	s.mu.Unlock()
	runIf(s.healthHandler != nil, func() { s.healthHandler.SetAttachmentDir(dir) })
	runIf(s.attachmentHandler != nil, func() { s.attachmentHandler.SetStorageDir(dir) })
	runIf(s.exeToolsHandler != nil, func() { s.exeToolsHandler.SetAttachmentStore(s.store, dir) })
	runIf(s.campaign != nil, func() { s.campaign.SetAttachmentDir(dir) })
}

func (s *Server) SetEvidenceDir(dir string) {
	if s == nil || strings.TrimSpace(dir) == "" {
		return
	}
	s.mu.Lock()
	s.evDir = dir
	s.mu.Unlock()
	runIf(s.healthHandler != nil, func() { s.healthHandler.SetScreenshotDir(dir) })
	runIf(s.beaconService != nil, func() { s.beaconService.SetEvidenceDir(dir) })
	runIf(s.beaconHandler != nil, func() { s.beaconHandler.SetEvidenceDir(dir) })
}

func (s *Server) RestoreBeaconListeners(ctx context.Context) error {
	if s == nil || s.beaconService == nil {
		return nil
	}
	return s.beaconService.RestoreRunningListeners(ctx)
}

func (s *Server) CloseBroker() {
	if s != nil && s.broker != nil {
		s.broker.Close()
	}
}

func (s *Server) Close() {
	if s == nil {
		return
	}
	if s.cancel != nil {
		s.cancel()
	}
	var wg sync.WaitGroup
	run := func(ok bool, fn func()) {
		if ok {
			wg.Add(1)
			go func() { defer wg.Done(); fn() }()
		}
	}
	run(s.scheduler != nil, func() { s.scheduler.Stop(8 * time.Second) })
	run(s.siteRunner != nil, func() { s.siteRunner.Close() })
	run(s.flowEngine != nil, func() { s.flowEngine.Close() })
	run(s.beaconService != nil, func() { s.beaconService.Close() })
	run(s.authHandler != nil, func() { s.authHandler.WaitCleanup() })
	run(s.geoipSvc != nil, func() { s.geoipSvc.Close() })
	run(s.cfTunnel != nil, func() { s.cfTunnel.Close() })
	wg.Wait()
	if s.notifSvc != nil {
		s.notifSvc.Close()
	}
	if s.broker != nil {
		s.broker.Close()
	}
}

func (s *Server) RunScheduler(ctx context.Context) {
	if s == nil || s.scheduler == nil {
		return
	}
	s.scheduler.Start()
	<-ctx.Done()
	s.scheduler.Stop(8 * time.Second)
}
