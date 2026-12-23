package api

import (
	"bytes"
	"net/http"
	"net/url"
	"strings"

	"fishtool/internal/api/response"
	"fishtool/internal/frontend"
	"fishtool/pkg/apperr"
	"fishtool/pkg/msg"
)

const maxInternalCaptureBytes = (4 << 20) + 1

type captureRecorder struct {
	status  int
	header  http.Header
	body    bytes.Buffer
	written bool
}

func (c *captureRecorder) Header() http.Header {
	if c.header == nil {
		c.header = make(http.Header)
	}
	return c.header
}

func (c *captureRecorder) WriteHeader(code int) {
	if !c.written {
		c.status, c.written = code, true
	}
}

func (c *captureRecorder) Write(p []byte) (int, error) {
	if !c.written {
		c.WriteHeader(http.StatusOK)
	}
	if rem := maxInternalCaptureBytes - c.body.Len(); rem > 0 {
		_, _ = c.body.Write(p[:min(len(p), rem)])
	}
	return len(p), nil
}

func (s *Server) dispatchInternal(r *http.Request) (int, http.Header, []byte) {
	rec, h := &captureRecorder{}, s.internalMux
	if h == nil {
		h = s.buildRouter()
	}
	h.ServeHTTP(rec, r)
	if rec.status == 0 {
		rec.status = http.StatusOK
	}
	return rec.status, rec.Header(), rec.body.Bytes()
}

type statusCaptureWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusCaptureWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusCaptureWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

func (w *statusCaptureWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusCaptureWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (s *Server) invalidateReadCachesForPath(subPath string) {
	if isCachePreservingMutation(subPath) {
		return
	}
	invalidateDashboard := func() {
		if s.dashboardHandler != nil {
			s.dashboardHandler.InvalidateCache()
		}
	}
	invalidateWarRoom := func(cid string) {
		if s.campaignHandler != nil {
			s.campaignHandler.InvalidateWarRoom(cid)
		}
	}
	// Specific campaign mutation: /api/campaigns/{id}[/...]
	if rest, ok := strings.CutPrefix(subPath, "/api/campaigns/"); ok {
		seg, _, _ := strings.Cut(rest, "/")
		invalidateDashboard()
		if seg != "" && seg != "batch-delete" && seg != "bundle" {
			invalidateWarRoom(seg)
		} else {
			invalidateWarRoom("")
		}
		return
	}
	switch {
	case subPath == "/api/campaigns":
		invalidateDashboard()
		invalidateWarRoom("")
	case strings.HasPrefix(subPath, "/api/site-services"),
		strings.HasPrefix(subPath, "/api/org-units"),
		strings.HasPrefix(subPath, "/api/persons"),
		strings.HasPrefix(subPath, "/api/scenarios"):
		invalidateDashboard()
		invalidateWarRoom("")
	case strings.HasPrefix(subPath, "/api/rosters"),
		strings.HasPrefix(subPath, "/api/roster-versions"),
		strings.HasPrefix(subPath, "/api/beacon-"),
		strings.HasPrefix(subPath, "/api/email-templates"),
		strings.HasPrefix(subPath, "/api/smtp-"):
		// Affects dashboard summary/readiness only; WarRoom caches remain hot.
		invalidateDashboard()
	case strings.HasPrefix(subPath, "/api/settings/"),
		strings.HasPrefix(subPath, "/api/attachments"),
		strings.HasPrefix(subPath, "/api/kits"),
		strings.HasPrefix(subPath, "/api/llm"),
		strings.HasPrefix(subPath, "/api/exetools"),
		strings.HasPrefix(subPath, "/api/mcp"),
		strings.HasPrefix(subPath, "/api/notifications"),
		strings.HasPrefix(subPath, "/api/auth/"):
		// Does not affect Dashboard summary or WarRoom caches (geoip changes invalidate explicitly).
	default:
		invalidateDashboard()
		invalidateWarRoom("")
	}
}

func isCachePreservingMutation(subPath string) bool {
	switch subPath {
	case "/api/check-port", "/api/email-templates/spam-check", "/api/exetools/check-signature",
		"/api/persons/resolve", "/api/llm/test", "/api/notifications/read-all":
		return true
	}
	return (strings.HasPrefix(subPath, "/api/notifications/") && strings.HasSuffix(subPath, "/read")) ||
		(strings.HasPrefix(subPath, "/api/site-services/") && strings.HasSuffix(subPath, "/simulate")) ||
		(strings.HasPrefix(subPath, "/api/campaigns/") && (strings.HasSuffix(subPath, "/canary") || strings.HasSuffix(subPath, "/canary/send")))
}

// buildRouter enforces fail-closed API access via explicit public vs authenticated sub-routers:
// any /api/ request not matched by an explicit method+path entry on publicAPIMux unconditionally
// passes through RequireAuth + CSRF before reaching authedAPIMux (including 404/405 probing).
func (s *Server) buildRouter() http.Handler {
	apiPrefix, apLen := s.adminPath+"/api/", len(s.adminPath)
	authedAPI := s.authHandler.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		isMutation := r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions
		if !isMutation {
			s.authedAPIMux.ServeHTTP(w, r)
			return
		}
		sw := &statusCaptureWriter{ResponseWriter: w}
		s.authedAPIMux.ServeHTTP(sw, r)
		status := sw.status
		if status == 0 {
			status = http.StatusOK
		}
		if status >= 200 && status < 300 {
			s.invalidateReadCachesForPath(r.URL.Path[apLen:])
		}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, apiPrefix) {
			if h, pat := s.publicAPIMux.Handler(r); pat != "" {
				h.ServeHTTP(w, r)
				return
			}
			authedAPI(w, r)
			return
		}
		s.mux.ServeHTTP(w, r)
	})
}

func (s *Server) serveFrontend(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	dev := s.dev
	s.mu.RUnlock()
	if dev {
		http.NotFound(w, r)
		return
	}
	if s.frontendHandler != nil {
		s.frontendHandler(w, r)
		return
	}
	frontend.Handler(s.adminPath, false).ServeHTTP(w, r)
}

func (s *Server) apiNotFound(w http.ResponseWriter, r *http.Request) {
	if allow := s.methodsForPath(r.URL.Path); len(allow) > 0 {
		w.Header().Set("Allow", strings.Join(allow, ", "))
		response.WriteMethodNotAllowed(w, r)
		return
	}
	response.WriteAppError(w, r, apperr.NewNotFoundKey(msg.M("error.not_found", nil)))
}

func (s *Server) methodsForPath(path string) []string {
	catchAlls := map[string]bool{s.adminPath + "/api/": true, s.adminPath + "/": true}
	var out []string
	for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		_, pattern := s.mux.Handler(&http.Request{Method: m, URL: &url.URL{Path: path}, Host: "probe.invalid"})
		if pattern != "" && !catchAlls[pattern] {
			out = append(out, m)
		}
	}
	return out
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /healthz", s.healthHandler.Healthz)
	s.mux.HandleFunc("HEAD /healthz", s.healthHandler.Healthz)
	s.mux.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("User-agent: *\nDisallow: /\n"))
	})
	ap := s.adminPath
	fullPattern := func(spec string) string {
		if m, p, ok := strings.Cut(spec, " "); ok {
			return m + " " + ap + "/api" + p
		}
		return ap + "/api" + spec
	}
	publicAPI := func(spec string, fn http.HandlerFunc) {
		pat := fullPattern(spec)
		s.publicAPIMux.HandleFunc(pat, fn)
		s.mux.HandleFunc(pat, fn)
	}
	api := func(spec string, fn http.HandlerFunc) {
		pat := fullPattern(spec)
		s.authedAPIMux.HandleFunc(pat, fn)
		s.mux.HandleFunc(pat, fn)
	}
	crud := func(p string, list, create, get, update, del http.HandlerFunc) {
		api("GET "+p, list)
		api("POST "+p, create)
		api("GET "+p+"/{id}", get)
		api("PUT "+p+"/{id}", update)
		api("DELETE "+p+"/{id}", del)
	}
	s.mux.HandleFunc(ap+"/mcp", s.mcpServer.ServeHTTP)

	// Explicitly public auth bootstrap endpoints (only routes reachable without a session cookie).
	publicAPI("POST /auth/login", s.authHandler.Login)
	publicAPI("POST /auth/logout", s.authHandler.Logout)
	publicAPI("GET /auth/me", s.authHandler.Me)

	crud("/smtp-accounts", s.smtpHandler.List, s.smtpHandler.Create, s.smtpHandler.Get, s.smtpHandler.Update, s.smtpHandler.Delete)
	crud("/smtp-pools", s.smtpHandler.ListPools, s.smtpHandler.CreatePool, s.smtpHandler.GetPool, s.smtpHandler.UpdatePool, s.smtpHandler.DeletePool)
	crud("/email-templates", s.templateHandler.List, s.templateHandler.Create, s.templateHandler.Get, s.templateHandler.Update, s.templateHandler.Delete)
	crud("/kits", s.kitHandler.List, s.kitHandler.Create, s.kitHandler.Get, s.kitHandler.Update, s.kitHandler.Delete)
	crud("/org-units", s.orgHandler.List, s.orgHandler.Create, s.orgHandler.Get, s.orgHandler.Update, s.orgHandler.Delete)
	crud("/persons", s.personHandler.List, s.personHandler.Create, s.personHandler.Get, s.personHandler.Update, s.personHandler.Delete)
	crud("/rosters", s.rosterHandler.List, s.rosterHandler.Create, s.rosterHandler.Get, s.rosterHandler.Update, s.rosterHandler.Delete)
	crud("/campaigns", s.campaignHandler.List, s.campaignHandler.Create, s.campaignHandler.Get, s.campaignHandler.Update, s.campaignHandler.Delete)
	crud("/llm-configs", s.llmHandler.List, s.llmHandler.Create, s.llmHandler.Get, s.llmHandler.Update, s.llmHandler.Delete)
	crud("/site-services", s.siteHandler.List, s.siteHandler.Create, s.siteHandler.Get, s.siteHandler.Update, s.siteHandler.Delete)
	crud("/beacon-listeners", s.beaconHandler.ListListeners, s.beaconHandler.CreateListener, s.beaconHandler.GetListener, s.beaconHandler.UpdateListener, s.beaconHandler.DeleteListener)
	crud("/exetools/code-templates", s.exeToolsHandler.ListCodeTemplates, s.exeToolsHandler.CreateCodeTemplate, s.exeToolsHandler.GetCodeTemplate, s.exeToolsHandler.UpdateCodeTemplate, s.exeToolsHandler.DeleteCodeTemplate)
	crud("/scenarios", s.flowHandler.List, s.flowHandler.Create, s.flowHandler.GetScenario, s.flowHandler.UpdateScenario, s.flowHandler.DeleteScenario)

	type route struct {
		p string
		h http.HandlerFunc
	}
	for _, rt := range []route{
		{"GET /mcp/groups", s.mcpAdminHandler.Groups},
		{"GET /mcp/stats", s.mcpAdminHandler.Stats},
		{"POST /mcp/stats/reset", s.mcpAdminHandler.ResetStats},
		{"GET /mcp/tokens", s.mcpAdminHandler.List},
		{"POST /mcp/tokens", s.mcpAdminHandler.Create},
		{"DELETE /mcp/tokens/{id}", s.mcpAdminHandler.Revoke},
		{"GET /settings/mcp", s.settingsHandler.HandleMCP},
		{"PUT /settings/mcp", s.settingsHandler.HandleMCP},
		{"POST /auth/change-password", s.authHandler.ChangePassword},
		{"GET /healthz/detail", s.healthHandler.Detail},
		{"GET /metrics", s.healthHandler.Metrics},
		{"GET /operations/status", s.healthHandler.Operations},
		{"GET /dashboard/summary", s.dashboardHandler.Summary},
		{"GET /dashboard/readiness", s.dashboardHandler.Readiness},
		{"GET /dashboard/timeseries", s.dashboardHandler.TimeSeries},
		{"GET /events/stream", s.eventsHandler.HandleStream},
		{"GET /search", s.searchHandler.Search},
		{"GET /attachments", s.attachmentHandler.List},
		{"POST /attachments", s.attachmentHandler.Upload},
		{"POST /attachments/batch-delete", s.attachmentHandler.BatchDelete},
		{"GET /attachments/{id}", s.attachmentHandler.Get},
		{"HEAD /attachments/{id}", s.attachmentHandler.Get},
		{"DELETE /attachments/{id}", s.attachmentHandler.Delete},
		{"GET /attachments/{id}/download", s.attachmentHandler.Download},
		{"HEAD /attachments/{id}/download", s.attachmentHandler.Download},
		{"GET /smtp-accounts/stats", s.smtpHandler.HandleAccountsStats},
		{"POST /smtp-accounts/batch-delete", s.smtpHandler.BatchDelete},
		{"POST /smtp-accounts/{id}/test", s.smtpHandler.TestConnection},
		{"POST /smtp-accounts/{id}/dns-check", s.smtpHandler.CheckDNS},
		{"POST /smtp-accounts/{id}/default", s.smtpHandler.DefaultFlag},
		{"DELETE /smtp-accounts/{id}/default", s.smtpHandler.DefaultFlag},
		{"POST /smtp-pools/{id}/test", s.smtpHandler.TestPool},
		{"POST /email-templates/batch-delete", s.templateHandler.BatchDelete},
		{"POST /email-templates/spam-check", s.templateHandler.HandleSpamCheck},
		{"POST /email-templates/import", s.templateHandler.Import},
		{"GET /email-templates/qr-preview", s.templateHandler.HandleQRPreview},
		{"POST /email-templates/{id}/clone", s.templateHandler.Clone},
		{"GET /email-templates/{id}/export", s.templateHandler.Export},
		{"GET /kits/page-presets", s.kitHandler.PagePresets},
		{"POST /kits/import", s.kitHandler.Import},
		{"POST /kits/{id}/clone", s.kitHandler.Clone},
		{"POST /kits/{id}/instantiate", s.kitHandler.Instantiate},
		{"GET /kits/{id}/export", s.kitHandler.Export},
		{"POST /org-units/{id}/move", s.orgHandler.Move},
		{"GET /org-units/{id}/risk-trend", s.orgHandler.RiskTrend},
		{"GET /org-units/{id}/members", s.orgHandler.Members},
		{"GET /org-units/{id}/memberships", s.orgHandler.Memberships},
		{"POST /org-units/{id}/memberships", s.orgHandler.AssignMembership},
		{"POST /org-units/{id}/memberships/batch-end", s.orgHandler.BatchEndMemberships},
		{"DELETE /org-units/{id}/memberships/{mid}", s.orgHandler.EndMembership},
		{"PUT /org-units/{id}/memberships/{mid}/primary", s.orgHandler.PromoteMembership},
		{"GET /org-units/{id}/deletion-impact", s.orgHandler.DeletionImpact},
		{"POST /persons/batch-delete", s.personHandler.BatchDelete},
		{"POST /persons/import", s.personHandler.Import},
		{"POST /persons/import-csv", s.personHandler.ImportCSV},
		{"POST /persons/resolve", s.personHandler.ResolveAddresses},
		{"GET /persons/facets", s.personHandler.Facets},
		{"GET /persons/export", s.personHandler.Export},
		{"GET /persons/{id}/memberships", s.personHandler.ListMemberships},
		{"POST /persons/{id}/memberships", s.personHandler.AssignMembership},
		{"GET /persons/{id}/rosters", s.personHandler.Rosters},
		{"GET /persons/{id}/risk", s.personHandler.Risk},
		{"GET /persons/{id}/submissions", s.personHandler.Submissions},
		{"POST /rosters/batch-delete", s.rosterHandler.BatchDelete},
		{"GET /rosters/{id}/versions", s.rosterHandler.ListVersions},
		{"POST /rosters/{id}/versions", s.rosterHandler.CreateVersion},
		{"GET /roster-versions/diff", s.rosterHandler.HandleVersionDiff},
		{"GET /roster-versions/{vid}/usage", s.rosterHandler.VersionUsage},
		{"GET /roster-versions/{vid}/export", s.rosterHandler.ExportVersion},
		{"GET /roster-versions/{vid}", s.rosterHandler.GetVersion},
		{"DELETE /roster-versions/{vid}", s.rosterHandler.DeleteVersion},
		{"POST /roster-versions/{vid}/publish", s.rosterHandler.PublishVersion},
		{"GET /roster-versions/{vid}/members", s.rosterHandler.ListVersionMembers},
		{"POST /roster-versions/{vid}/members", s.rosterHandler.AddMembers},
		{"POST /roster-versions/{vid}/members/batch-remove", s.rosterHandler.BatchRemoveMembers},
		{"DELETE /roster-versions/{vid}/members/{pid}", s.rosterHandler.RemoveMember},
		{"POST /campaigns/batch-delete", s.campaignHandler.BatchDelete},
		{"POST /campaigns/bundle/import", s.campaignHandler.ImportBundle},
		{"GET /analytics/campaigns/compare", s.campaignHandler.CompareCampaigns},
		{"POST /campaigns/{id}/start", s.campaignHandler.SetStatus("start")},
		{"POST /campaigns/{id}/pause", s.campaignHandler.SetStatus("pause")},
		{"POST /campaigns/{id}/complete", s.campaignHandler.SetStatus("complete")},
		{"POST /campaigns/{id}/cancel", s.campaignHandler.SetStatus("cancel")},
		{"POST /campaigns/{id}/archive", s.campaignHandler.HandleArchive},
		{"GET /campaigns/{id}/archive", s.campaignHandler.HandleArchiveDownload},
		{"POST /campaigns/{id}/restore", s.campaignHandler.HandleRestore},
		{"GET /campaigns/{id}/targets", s.campaignHandler.ListTargets},
		{"POST /campaigns/{id}/targets", s.campaignHandler.AddTargets},
		{"POST /campaigns/{id}/targets/batch-remove", s.campaignHandler.BatchRemoveTargets},
		{"POST /campaigns/{id}/targets/batch-resend", s.campaignHandler.BatchResendTargets},
		{"DELETE /campaigns/{id}/targets/{targetId}", s.campaignHandler.RemoveTarget},
		{"GET /campaigns/{id}/targets/{targetId}/events", s.campaignHandler.TargetEvents},
		{"GET /campaigns/{id}/targets/{targetId}/events/export", s.campaignHandler.ExportTargetEvents},
		{"GET /campaigns/{id}/links", s.campaignHandler.LinkStatuses},
		{"GET /campaigns/{id}/links/export", s.campaignHandler.ExportLinks},
		{"POST /campaigns/{id}/links", s.campaignHandler.DistributionLinks},
		{"POST /campaigns/{id}/links/revoke", s.campaignHandler.RevokeLinks},
		{"GET /campaigns/{id}/attachments/status", s.campaignHandler.AttachmentStatus},
		{"GET /campaigns/{id}/attachment", s.campaignHandler.AttachmentDownload},
		{"POST /campaigns/{id}/attachments/export", s.campaignHandler.AttachmentExport},
		{"POST /campaigns/{id}/send", s.campaignHandler.SendEmails},
		{"POST /campaigns/{id}/test-send", s.campaignHandler.TestSend},
		{"GET /campaigns/{id}/canary", s.campaignHandler.GetCanaryStatus},
		{"POST /campaigns/{id}/canary/send", s.campaignHandler.SendCanaryTest},
		{"DELETE /campaigns/{id}/canary", s.campaignHandler.ClearCanary},
		{"GET /campaigns/{id}/precheck", s.campaignHandler.Precheck},
		{"GET /campaigns/{id}/deletion-impact", s.campaignHandler.DeletionImpact},
		{"GET /campaigns/{id}/jobs", s.campaignHandler.Jobs},
		{"GET /campaigns/{id}/jobs/{jobId}/targets", s.campaignHandler.JobTargets},
		{"GET /campaigns/{id}/funnel", s.campaignHandler.Funnel},
		{"GET /campaigns/{id}/war-room", s.campaignHandler.WarRoom},
		{"POST /campaigns/{id}/resend/{targetId}", s.campaignHandler.ResendEmail},
		{"POST /campaigns/{id}/retry-failed", s.campaignHandler.RetryFailedTargets},
		{"GET /campaigns/{id}/org-unit-stats", s.campaignHandler.OrgUnitStats},
		{"GET /campaigns/{id}/stats", s.campaignHandler.Stats},
		{"GET /campaigns/{id}/link-stats", s.campaignHandler.LinkStats},
		{"GET /campaigns/{id}/stats/export", s.campaignHandler.ExportStats},
		{"GET /campaigns/{id}/form-submissions", s.campaignHandler.FormSubmissions},
		{"GET /campaigns/{id}/form-submissions/export", s.campaignHandler.ExportFormSubmissions},
		{"GET /campaigns/{id}/report", s.campaignHandler.Report},
		{"GET /campaigns/{id}/report.svg", s.campaignHandler.ReportPreview},
		{"GET /campaigns/{id}/events/export", s.campaignHandler.ExportEvents},
		{"GET /campaigns/{id}/logs", s.campaignHandler.SendLogs},
		{"GET /campaigns/{id}/logs/export", s.campaignHandler.ExportSendLogs},
		{"POST /campaigns/{id}/clone", s.campaignHandler.Clone},
		{"GET /campaigns/{id}/bundle", s.campaignHandler.ExportBundle},
		{"POST /llm-configs/models", s.llmHandler.FetchModels},
		{"POST /llm-configs/{id}/test", s.llmHandler.TestConnection},
		{"POST /llm/test", s.llmHandler.HandleTestBody},
		{"POST /llm/generate", s.llmHandler.HandleGenerate},
		{"POST /llm/generate-stream", s.llmHandler.HandleGenerateStream},
		{"GET /site-services/stats", s.siteHandler.HandleSitesStats},
		{"POST /site-services/batch-action", s.siteHandler.BatchAction},
		{"POST /site-services/tunnel/install", s.siteHandler.TunnelInstallBinary},
		{"POST /site-services/{id}/start", s.siteHandler.Start},
		{"POST /site-services/{id}/stop", s.siteHandler.Stop},
		{"POST /site-services/{id}/preview-link", s.siteHandler.PreviewLink},
		{"POST /site-services/{id}/probe-url", s.siteHandler.ProbeURL},
		{"GET /site-services/{id}/tunnel", s.siteHandler.TunnelStatus},
		{"POST /site-services/{id}/tunnel/start", s.siteHandler.TunnelStart},
		{"POST /site-services/{id}/tunnel/stop", s.siteHandler.TunnelStop},
		{"POST /site-services/{id}/tunnel/preview-link", s.siteHandler.TunnelPreviewLink},
		{"GET /site-services/{id}/routes", s.siteHandler.Routes},
		{"POST /site-services/{id}/simulate", s.siteHandler.Simulate},
		{"GET /site-services/{id}/timeline", s.siteHandler.Timeline},
		{"GET /site-services/{id}/certificate", s.siteHandler.Certificate},
		{"POST /site-services/{id}/certificate", s.siteHandler.Certificate},
		{"DELETE /site-services/{id}/certificate", s.siteHandler.Certificate},
		{"GET /site-services/{id}/deletion-impact", s.siteHandler.DeletionImpact},
		{"GET /site-services/{id}/favicon", s.siteHandler.Favicon},
		{"PUT /site-services/{id}/favicon", s.siteHandler.Favicon},
		{"DELETE /site-services/{id}/favicon", s.siteHandler.Favicon},
		{"GET /site-services/{id}/assets", s.siteHandler.ListAssets},
		{"POST /site-services/{id}/assets", s.siteHandler.UploadAsset},
		{"DELETE /site-services/{id}/assets/{aid}", s.siteHandler.DeleteAsset},
		{"GET /site-services/{id}/callbacks", s.siteHandler.ListCallbacks},
		{"DELETE /site-services/{id}/callbacks", s.siteHandler.ClearCallbacks},
		{"DELETE /site-services/{id}/callbacks/{cid}", s.siteHandler.DeleteCallback},
		{"GET /network-interfaces", s.siteHandler.ListNetworkInterfaces},
		{"GET /site-visit-logs/{id}", s.siteHandler.ListVisitLogs},
		{"GET /settings/ua-filters", s.settingsHandler.HandleUAFilters},
		{"PUT /settings/ua-filters", s.settingsHandler.HandleUAFilters},
		{"GET /settings/access-guard", s.settingsHandler.HandleAccessGuard},
		{"PUT /settings/access-guard", s.settingsHandler.HandleAccessGuard},
		{"POST /settings/access-guard/unban", s.settingsHandler.HandleAccessGuardUnban},
		{"POST /settings/access-guard/bans", s.settingsHandler.HandleAccessGuardBans},
		{"DELETE /settings/access-guard/bans", s.settingsHandler.HandleAccessGuardBans},
		{"GET /settings/blocked-emails", s.settingsHandler.HandleBlockedEmails},
		{"POST /settings/blocked-emails", s.settingsHandler.HandleBlockedEmails},
		{"DELETE /settings/blocked-emails", s.settingsHandler.HandleBlockedEmails},
		{"GET /settings/trusted-proxies", s.settingsHandler.HandleTrustedProxies},
		{"PUT /settings/trusted-proxies", s.settingsHandler.HandleTrustedProxies},
		{"GET /settings/vhost-ports", s.settingsHandler.HandleVhostPorts},
		{"PUT /settings/vhost-ports", s.settingsHandler.HandleVhostPorts},
		{"GET /settings/connectivity", s.settingsHandler.HandleConnectivity},
		{"PUT /settings/connectivity", s.settingsHandler.HandleConnectivity},
		{"GET /settings/acme", s.settingsHandler.HandleACME},
		{"PUT /settings/acme", s.settingsHandler.HandleACME},
		{"GET /settings/notification", s.settingsHandler.HandleNotification},
		{"PUT /settings/notification", s.settingsHandler.HandleNotification},
		{"GET /settings/llm", s.settingsHandler.HandleLLM},
		{"PUT /settings/llm", s.settingsHandler.HandleLLM},
		{"POST /settings/webhooks/test", s.settingsHandler.HandleWebhookTest},
		{"GET /settings/webhooks", s.settingsHandler.HandleWebhooks},
		{"PUT /settings/webhooks", s.settingsHandler.HandleWebhooks},
		{"GET /settings/mingw", s.settingsHandler.HandleMinGW},
		{"PUT /settings/mingw", s.settingsHandler.HandleMinGW},
		{"GET /settings/retention", s.settingsHandler.HandleRetention},
		{"PUT /settings/retention", s.settingsHandler.HandleRetention},
		{"POST /settings/retention/run", s.settingsHandler.HandleRetentionRun},
		{"POST /settings/db/backup", s.settingsHandler.HandleDBBackup},
		{"POST /settings/db/vacuum", s.settingsHandler.HandleDBVacuum},
		{"GET /settings/bounces", s.settingsHandler.HandleBounces},
		{"POST /settings/bounces", s.settingsHandler.HandleBounces},
		{"DELETE /settings/bounces", s.settingsHandler.HandleBounces},
		{"GET /settings/geoip", s.settingsHandler.HandleGeoIP},
		{"DELETE /settings/geoip", s.settingsHandler.HandleGeoIP},
		{"GET /settings/geoip/zones", s.settingsHandler.HandleGeoIPZones},
		{"PUT /settings/geoip/zones", s.settingsHandler.HandleGeoIPZones},
		{"POST /settings/geoip/download", s.settingsHandler.HandleGeoIPDownload},
		{"POST /settings/geoip/upload", s.settingsHandler.HandleGeoIPUpload},
		{"GET /settings/geoip/lookup", s.settingsHandler.HandleGeoIPLookup},
		{"GET /settings/update", s.settingsHandler.HandleSystemUpdateStatus},
		{"PUT /settings/update/config", s.settingsHandler.HandleSystemUpdateConfig},
		{"POST /settings/update/check", s.settingsHandler.HandleSystemUpdateCheck},
		{"POST /settings/update/stage", s.settingsHandler.HandleSystemUpdateStage},
		{"DELETE /settings/update/stage", s.settingsHandler.HandleSystemUpdateDiscard},
		{"POST /settings/update/apply", s.settingsHandler.HandleSystemUpdateApply},
		{"GET /notifications/unread-count", s.notifHandler.HandleUnreadCount},
		{"GET /notifications/stats", s.notifHandler.HandleStats},
		{"POST /notifications/simulate", s.notifHandler.HandleSimulate},
		{"POST /notifications/read-all", s.notifHandler.HandleReadAll},
		{"POST /notifications/clear-read", s.notifHandler.HandleClearRead},
		{"POST /notifications/batch-action", s.notifHandler.BatchAction},
		{"POST /notifications/{id}/read", s.notifHandler.MarkRead},
		{"DELETE /notifications/{id}", s.notifHandler.Delete},
		{"GET /notifications", s.notifHandler.HandleList},
		{"GET /drop-events", s.dropHandler.ListDropEvents},
		{"GET /drop-events/export", s.dropHandler.ExportDropEvents},
		{"GET /audit-logs", s.auditHandler.ListAuditLogs},
		{"GET /audit-logs/facets", s.auditHandler.ListAuditLogFacets},
		{"GET /audit-logs/export", s.auditHandler.ExportAuditLogs},
		{"POST /check-port", s.auditHandler.CheckPort},
		{"POST /beacon-listeners/{id}/start", s.beaconHandler.StartListener},
		{"POST /beacon-listeners/{id}/stop", s.beaconHandler.StopListener},
		{"POST /beacon-payloads/{payloadId}/revoke", s.beaconHandler.HandleRevokePayload},
		{"GET /beacon-victims", s.beaconHandler.ListVictims},
		{"DELETE /beacon-victims", s.beaconHandler.DeleteAllVictims},
		{"GET /beacon-victims/activity-summary", s.beaconHandler.HandleVictimActivitySummary},
		{"GET /beacon-victims/tag-groups", s.beaconHandler.HandleVictimTagGroups},
		{"GET /beacon-victims/by-tag", s.beaconHandler.HandleVictimsByTag},
		{"GET /beacon-victims/export-by-tag", s.beaconHandler.HandleExportVictimsByTag},
		{"GET /beacon-victims/export-tag-groups", s.beaconHandler.HandleExportTagGroups},
		{"POST /beacon-victims/bulk-delete", s.beaconHandler.DeleteVictimsBatch},
		{"GET /beacon-victims/{id}/screenshots", s.beaconHandler.VictimScreenshots},
		{"GET /beacon-victims/{id}", s.beaconHandler.GetVictim},
		{"DELETE /beacon-victims/{id}", s.beaconHandler.DeleteVictim},
		{"GET /beacon/listener-host-counts", s.beaconHandler.HandleListenerHostCounts},
		{"GET /beacon/export-victims", s.beaconHandler.HandleExportVictims},
		{"GET /beacon/screenshots/", s.beaconHandler.HandleScreenshot},
		{"POST /exetools/check-signature", s.exeToolsHandler.HandleCheckSignature},
		{"POST /exetools/extract-signature", s.exeToolsHandler.HandleExtractSignature},
		{"POST /exetools/remove-signature", s.exeToolsHandler.HandleRemoveSignature},
		{"POST /exetools/copy-signature", s.exeToolsHandler.HandleCopySignature},
		{"POST /exetools/add-signature", s.exeToolsHandler.HandleAddSignature},
		{"POST /exetools/replace-icon", s.exeToolsHandler.HandleReplaceIcon},
		{"POST /exetools/copy-resources", s.exeToolsHandler.HandleCopyResources},
		{"POST /exetools/strip-manifest", s.exeToolsHandler.HandleStripManifest},
		{"POST /exetools/full-process", s.exeToolsHandler.HandleFullProcess},
		{"POST /exetools/generate-exe", s.exeToolsHandler.HandleGenerateEXE},
		{"POST /exetools/generate-code", s.exeToolsHandler.HandleGenerateCode},
		{"GET /exetools/mingw-check", s.exeToolsHandler.HandleMinGWCheck},
		{"POST /exetools/check-connectivity", s.exeToolsHandler.HandleCheckConnectivity},
		{"GET /exetools/default-template", s.exeToolsHandler.HandleDefaultTemplate},
		{"GET /exetools/post-process-steps", s.exeToolsHandler.HandlePostProcessSteps},
		{"GET /exetools/post-process-profiles", s.exeToolsHandler.HandlePostProcessProfiles},
		{"POST /exetools/post-process-profiles", s.exeToolsHandler.HandlePostProcessProfiles},
		{"GET /exetools/post-process-profiles/{id}", s.exeToolsHandler.HandlePostProcessProfileByID},
		{"PUT /exetools/post-process-profiles/{id}", s.exeToolsHandler.HandlePostProcessProfileByID},
		{"DELETE /exetools/post-process-profiles/{id}", s.exeToolsHandler.HandlePostProcessProfileByID},
		{"GET /exetools/build-audits", s.exeToolsHandler.HandleBuildAudits},
		{"POST /scenarios/batch-delete", s.flowHandler.BatchDeleteScenarios},
		{"POST /scenarios/import", s.flowHandler.HandleScenarioImport},
		{"GET /scenarios/stats", s.flowHandler.HandleScenarioStats},
		{"GET /scenarios/catalog", s.flowHandler.HandleScenarioCatalog},
		{"GET /scenarios/blueprints", s.flowHandler.ListBlueprints},
		{"POST /scenarios/from-blueprint", s.flowHandler.CreateFromBlueprint},
		{"POST /scenarios/ai/generate", s.flowHandler.GenerateScenarioAI},
		{"POST /scenarios/ai/generate-page-stream", s.flowHandler.GeneratePageAIStream},
		{"GET /scenarios/{id}/publish", s.flowHandler.GetPublishStatus},
		{"POST /scenarios/{id}/publish", s.flowHandler.PublishScenario},
		{"PUT /scenarios/{id}/layout", s.flowHandler.UpdateLayout},
		{"GET /scenarios/{id}/export", s.flowHandler.ExportScenario},
		{"GET /scenarios/{id}/preview", s.flowHandler.PreviewScenario},
		{"POST /scenarios/{id}/sandbox/render", s.flowHandler.SandboxRender},
		{"GET /scenarios/{id}/validate", s.flowHandler.ValidateScenario},
		{"GET /scenarios/{id}/flow-graph", s.flowHandler.FlowGraph},
		{"POST /scenarios/{id}/duplicate", s.flowHandler.DuplicateScenario},
		{"GET /scenarios/{id}/pages", s.flowHandler.Pages},
		{"POST /scenarios/{id}/pages", s.flowHandler.Pages},
		{"PUT /scenarios/{id}/pages/order", s.flowHandler.PagesOrder},
		{"GET /scenarios/{id}/pages/{pid}", s.flowHandler.PageByID},
		{"PUT /scenarios/{id}/pages/{pid}", s.flowHandler.PageByID},
		{"DELETE /scenarios/{id}/pages/{pid}", s.flowHandler.PageByID},
		{"GET /scenarios/{id}/pages/{pid}/transitions", s.flowHandler.Transitions},
		{"POST /scenarios/{id}/pages/{pid}/transitions", s.flowHandler.Transitions},
		{"GET /scenarios/{id}/pages/{pid}/transitions/{tid}", s.flowHandler.TransitionByID},
		{"PUT /scenarios/{id}/pages/{pid}/transitions/{tid}", s.flowHandler.TransitionByID},
		{"DELETE /scenarios/{id}/pages/{pid}/transitions/{tid}", s.flowHandler.TransitionByID},
		{"GET /flow/funnel", s.flowHandler.HandleFlowFunnel},
		{"GET /flow/branches", s.flowHandler.HandleFlowBranches},
		{"GET /flow/journey", s.flowHandler.HandleFlowJourney},
		{"GET /flow/status", s.flowHandler.HandleFlowStatus},
	} {
		api(rt.p, rt.h)
	}
	s.authedAPIMux.HandleFunc(ap+"/api/", s.apiNotFound)
	s.mux.HandleFunc(ap+"/api/", s.apiNotFound)
	s.mux.HandleFunc(ap+"/", s.serveFrontend)
}
