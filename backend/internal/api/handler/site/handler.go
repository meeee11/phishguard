package site

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"phishguard/internal/api/dto"
	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	"phishguard/internal/attachmentfile"
	"phishguard/internal/doctime"
	domainsite "phishguard/internal/domain/site"
	"phishguard/internal/logutil"
	"phishguard/internal/service/cftunnel"
	"phishguard/internal/service/events"
	"phishguard/internal/service/sitehost"
	"phishguard/internal/store"
	"phishguard/internal/util"
	"phishguard/pkg/apperr"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
	"phishguard/pkg/validator"
)

type SiteRunner interface {
	Start(string) error
	Stop(string) error
	IsRunning(string) bool
	RunningSince() map[string]time.Time
	PreviewLink(string, time.Duration) (string, time.Time, error)
	SetCertificate(store.SiteService, string, string, string) error
	ClearCertificate(store.SiteService, string) error
	CertificateStatus(store.SiteService) []domainsite.CertStatus
	ReloadSiteConfig(string) error
	SimulateRequest(context.Context, string, domainsite.SimulateRequest) (domainsite.SimulateResult, error)
	NormalizePersistedStatuses(context.Context) (int, error)
}
type routeInfo struct {
	Path   string `json:"path"`
	Method string `json:"method"`
	Desc   string `json:"desc"`
	Type   string `json:"type"`
}
type Handler struct {
	store      store.Store
	siteRunner SiteRunner
	conflicts  *sitehost.ConflictChecker
	audit      shared.AuditFn
	broker     *events.Broker
	assetsDir         string
	tunnel            *cftunnel.Manager
	secretSvc         shared.SecretCipher
	tunnelAutoMu      sync.Mutex
	tunnelAutoCancels map[string]*tunnelAutoEntry
}

type tunnelAutoEntry struct {
	cancel context.CancelFunc
}

func New(st store.Store, sr SiteRunner, conflicts *sitehost.ConflictChecker, a shared.AuditFn) *Handler {
	return &Handler{store: st, siteRunner: sr, conflicts: conflicts, audit: a}
}
func (h *Handler) SetBroker(b *events.Broker)             { h.broker = b }
func (h *Handler) SetTunnel(t *cftunnel.Manager)          { h.tunnel = t }
func (h *Handler) SetSecretService(s shared.SecretCipher) { h.secretSvc = s }
func (h *Handler) SetAssetsDir(dir string)                { h.assetsDir = strings.TrimSpace(dir) }

func (h *Handler) mustGetSite(r *http.Request, id, notFoundKey, failKey string) store.SiteService {
	ss, err := h.store.GetSiteService(r.Context(), id)
	crud.MustLookupErr(err, notFoundKey, failKey)
	return ss
}
func (h *Handler) publishStatus(id string) {
	h.broker.Publish(events.Event{Topic: events.SiteTopic(id), Type: events.TypeSiteStatus, SiteID: id})
	h.broker.Publish(events.Event{Topic: events.TopicDashboard, Type: events.TypeSiteStatus, SiteID: id})
}
func (h *Handler) auditLog(r *http.Request, action, resType, id string) {
	crud.Audit(h.audit, r, action, resType, id, "{}")
}
func (h *Handler) removeAssetFile(storageName string) {
	if h.assetsDir != "" && storageName != "" {
		if p, err := attachmentfile.StoragePath(h.assetsDir, storageName); err == nil {
			_ = os.Remove(p)
		}
	}
}
func (h *Handler) withRuntime(ss store.SiteService) store.SiteService {
	sites := []store.SiteService{ss}
	h.overlayRuntime(sites)
	return sites[0]
}
func (h *Handler) checkConflicts(r *http.Request, candidate store.SiteService, excludeID string) {
	if h.conflicts == nil {
		return
	}
	conflicts, err := h.conflicts.CheckConflicts(r.Context(), candidate, excludeID)
	if err != nil || len(conflicts) == 0 {
		return
	}
	c, v := conflicts[0], validator.NewCtx(r.Context())
	switch c.Kind {
	case sitehost.ConflictPort:
		if c.IsAdmin {
			v.CustomKey("port", "site.conflict_port_admin", msg.Params{"port": c.Port})
		} else {
			v.CustomKey("port", "site.conflict_port_taken", msg.Params{"port": c.Port, "holder": c.Holder})
		}
	case sitehost.ConflictVhostPort:
		v.CustomKey("port", "site.conflict_vhost_port", msg.Params{"port": c.Port, "holder": c.Holder})
	case sitehost.ConflictHostname:
		v.CustomKey("hostnames", "site.conflict_hostname", msg.Params{"holder": c.Holder})
	}
	crud.MustValid(v)
}
func (h *Handler) overlayRuntime(sites []store.SiteService) {
	var runningSince map[string]time.Time
	if h.siteRunner != nil {
		runningSince = h.siteRunner.RunningSince()
	}
	var tunnelSnaps map[string]cftunnel.RuntimeSnapshot
	if h.tunnel != nil {
		tunnelSnaps = h.tunnel.RuntimeSnapshots()
	}
	for i := range sites {
		if start, ok := runningSince[sites[i].ID]; ok {
			sites[i].Status, sites[i].StartedAt = string(store.StatusRunning), start.Format(time.RFC3339)
		} else {
			if sites[i].Status == string(store.StatusRunning) {
				sites[i].Status = "stopped"
			}
			sites[i].StartedAt = ""
		}
		snap := tunnelSnaps[sites[i].ID]
		sites[i].TunnelState, sites[i].TunnelMode, sites[i].TunnelURL = snap.State, snap.Mode, snap.PublicURL
	}
}
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	q := r.URL.Query()
	search, scenarioID, ctx := strings.TrimSpace(q.Get("q")), strings.TrimSpace(q.Get("scenario_id")), shared.SortContext(r)
	var list []store.SiteService
	var total int
	var err error
	if st := strings.TrimSpace(q.Get("status")); st == "running" || st == "stopped" {
		var runningIDs []string
		if h.siteRunner != nil {
			runningIDs = slices.Collect(maps.Keys(h.siteRunner.RunningSince()))
		}
		list, total, err = h.store.ListSiteServicesByRuntime(ctx, search, scenarioID, st, runningIDs, page, pageSize)
	} else {
		list, total, err = h.store.ListSiteServices(ctx, search, scenarioID, page, pageSize)
	}
	if err == nil {
		h.overlayRuntime(list)
	}
	crud.WriteListResponse(w, r, list, total, page, pageSize, err, "service query failed")
}
func (h *Handler) HandleSitesStats(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		stats := crud.Must(h.store.GetSiteStats(r.Context(), doctime.New(util.Now().AddDate(0, 0, -7))))
		if h.siteRunner != nil {
			stats.Running = len(h.siteRunner.RunningSince())
		}
		response.WriteJSON(w, http.StatusOK, stats)
	})
}
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecode[dto.CreateSiteServiceRequest](r)
		crud.MustValid(req.Validate(r.Context()))
		ss := req.SiteService()
		h.checkConflicts(r, ss, "")
		created := crud.Must(h.store.CreateSiteService(r.Context(), ss))
		if tok := strings.TrimSpace(req.CFTunnelToken); tok != "" {
			if err := h.saveSiteCFTunnelToken(r.Context(), created.ID, tok); err != nil {
				_ = h.store.DeleteSiteService(r.Context(), created.ID)
				crud.Fail(apperr.NewInternal("save cf tunnel token failed", err))
			}
			created.HasCFTunnelToken = true
		}
		h.auditLog(r, "site_service_created", "site_service", created.ID)
		response.WriteJSON(w, http.StatusCreated, created)
	})
}
func listenerBindingChanged(before, after store.SiteService) bool {
	norm := func(ss store.SiteService) (string, string, []string) {
		m, defSc := cmp.Or(ss.ServingMode, string(domainsite.ServingModePort)), string(domainsite.SchemeHTTP)
		var hosts []string
		if m == string(domainsite.ServingModeDomain) {
			defSc, hosts = string(domainsite.SchemeHTTPS), domainsite.NormalizeHostnames(ss.Hostnames)
			sort.Strings(hosts)
		}
		return m, cmp.Or(ss.Scheme, defSc), hosts
	}
	bm, bs, bh := norm(before)
	am, as, ah := norm(after)
	return bm != am || bs != as || !slices.Equal(bh, ah) ||
		(bm == string(domainsite.ServingModePort) && (cmp.Or(strings.TrimSpace(before.BindAddr), "127.0.0.1") != cmp.Or(strings.TrimSpace(after.BindAddr), "127.0.0.1") || before.Port != after.Port))
}
func siteConfigAuditSummary(cfg domainsite.Config) map[string]any {
	sum := ""
	if raw, err := json.Marshal(cfg); err == nil {
		h := sha256.Sum256(raw)
		sum = hex.EncodeToString(h[:8])
	}
	return map[string]any{
		"digest":             sum,
		"mount_count":        len(cfg.Mounts),
		"fallback_mode":      cfg.Fallback.Mode,
		"callback_enabled":   cfg.CallbackCapture.Enabled,
		"callback_rules":     len(cfg.CallbackCapture.Rules),
		"header_overrides":   len(cfg.ResponseHeaders),
		"entry_link_enabled": cfg.EntryLink.Enabled,
		"entry_link_mode":    cfg.EntryLink.EffectiveSessionMode(),
		"entry_link_formats": len(cfg.EntryLink.Formats),
	}
}
func siteAuditFields(ss store.SiteService) map[string]any {
	return map[string]any{
		"name": ss.Name, "serving_mode": ss.ServingMode, "bind_addr": ss.BindAddr, "port": ss.Port,
		"hostnames": ss.Hostnames, "scheme": ss.Scheme, "public_url": ss.PublicURL, "scenario_id": ss.ScenarioID,
		"config": siteConfigAuditSummary(ss.Config), "has_cf_tunnel_token": ss.HasCFTunnelToken,
	}
}
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		existing := h.mustGetSite(r, id, "site.service_not_found", "site.service_query_failed")
		req, before := crud.MustDecode[dto.UpdateSiteServiceRequest](r), existing
		mode, scheme, hostnames := req.ApplyTo(&existing)
		running := h.siteRunner != nil && h.siteRunner.IsRunning(id)
		if running && listenerBindingChanged(before, existing) {
			crud.Fail(apperr.NewConflictKey(msg.M("site.running_cannot_edit", nil)))
		}
		v := validator.NewCtx(r.Context())
		v.Required("name", existing.Name)
		dto.ValidateServingFor(r.Context(), v, mode, scheme, hostnames)
		if mode != "domain" {
			v.Range("port", existing.Port, 1, 65535)
		}
		dto.ValidateDetailFieldsFor(v, existing.BindAddr, existing.PublicURL)
		dto.ValidateConfigFor(v, existing.Config)
		if req.CFTunnelToken != nil {
			dto.ValidateCFTunnelTokenFor(v, *req.CFTunnelToken)
		}
		crud.MustValid(v)
		h.checkConflicts(r, existing, id)
		ss := crud.Must(h.store.UpdateSiteService(r.Context(), existing))
		switch {
		case req.ClearCFTunnelToken:
			crud.CheckInt(h.saveSiteCFTunnelToken(r.Context(), ss.ID, ""), "clear cf tunnel token failed")
			ss.HasCFTunnelToken = false
		case req.CFTunnelToken != nil && strings.TrimSpace(*req.CFTunnelToken) != "":
			crud.CheckInt(h.saveSiteCFTunnelToken(r.Context(), ss.ID, strings.TrimSpace(*req.CFTunnelToken)), "save cf tunnel token failed")
			ss.HasCFTunnelToken = true
		default:
			ss.HasCFTunnelToken = before.HasCFTunnelToken
		}
		if running {
			crud.CheckInt(h.siteRunner.ReloadSiteConfig(id), "reload site config failed")
		}
		crud.Audit(h.audit, r, "site_service_updated", "site_service", ss.ID, shared.AuditChangeDiff(ss.Name, siteAuditFields(before), siteAuditFields(ss)))
		ss = h.withRuntime(ss)
		if running {
			ss.Status = string(store.StatusRunning)
		}
		response.WriteJSON(w, http.StatusOK, ss)
	})
}
func (h *Handler) deleteSiteCore(ctx context.Context, id string) error {
	h.cancelAutoStartTunnel(id)
	if h.tunnel != nil {
		h.tunnel.Stop(id)
	}
	if err := h.siteRunner.Stop(id); err != nil {
		return apperr.NewInternal("stop failed keep", err)
	}
	assets, _ := h.store.ListSiteAssets(ctx, id)
	if err := h.store.DeleteSiteService(ctx, id); err != nil {
		return apperr.NewInternal("delete failed", err)
	}
	for _, a := range assets {
		h.removeAssetFile(a.StorageName)
	}
	return nil
}
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		if ss, err := h.store.GetSiteService(r.Context(), id); err == nil && (ss.Status == "running" || (h.siteRunner != nil && h.siteRunner.IsRunning(id))) {
			crud.Fail(apperr.NewConflictKey(msg.M("site.running_cannot_delete", nil)))
		}
		if err := h.deleteSiteCore(r.Context(), id); err != nil {
			crud.Fail(err)
		}
		h.auditLog(r, "site_service_deleted", "site_service", id)
		w.WriteHeader(http.StatusNoContent)
	})
}
func (h *Handler) Start(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		ss := h.mustGetSite(r, id, "site.not_found", "service query failed")
		crud.CheckInt(h.siteRunner.Start(id), "start failed")
		h.auditLog(r, "site_service_started", "site_service", id)
		h.maybeAutoStartTunnel(ss)
		h.publishStatus(id)
		if latest, err := h.store.GetSiteService(r.Context(), id); err == nil {
			for _, st := range h.siteRunner.CertificateStatus(latest) {
				if st.Source == "uploaded" && st.DaysLeft <= 14 {
					crud.Audit(h.audit, r, "site_cert_expiring_soon", "site_service", id, fmt.Sprintf(`{"hostname":%q,"days_left":%d}`, st.Hostname, st.DaysLeft))
				}
			}
		}
		response.WriteJSON(w, http.StatusOK, dto.StatusResponse{Status: string(store.StatusRunning)})
	})
}
func (h *Handler) Stop(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		h.cancelAutoStartTunnel(id)
		if h.tunnel != nil {
			h.tunnel.Stop(id)
		}
		crud.CheckInt(h.siteRunner.Stop(id), "stop failed")
		h.auditLog(r, "site_service_stopped", "site_service", id)
		h.publishStatus(id)
		response.WriteJSON(w, http.StatusOK, dto.StatusResponse{Status: "stopped"})
	})
}
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		ss := h.mustGetSite(r, r.PathValue("id"), "site.not_found", "site.service_query_failed")
		response.WriteJSON(w, http.StatusOK, h.withRuntime(ss))
	})
}

func (h *Handler) RestartRunningSites(ctx context.Context) {
	list, _, err := h.store.ListSiteServices(ctx, "", "", 0, 0)
	if err != nil {
		return
	}
	var toRestart []store.SiteService
	for _, ss := range list {
		if ss.Status == string(store.StatusRunning) {
			toRestart = append(toRestart, ss)
		}
	}
	if len(toRestart) == 0 {
		return
	}
	if n, nerr := h.siteRunner.NormalizePersistedStatuses(ctx); nerr != nil {
		logutil.Warnf("site status normalization: %v", nerr)
	} else if n > 0 {
		logutil.Infof("site status normalization: %d site(s) queued for restart", n)
	}
	for _, ss := range toRestart {
		if err := h.siteRunner.Start(ss.ID); err != nil {
			logutil.Errorf("restore site %s (%s) failed, marking stopped: %v", ss.ID, ss.Name, err)
			_ = h.store.SetSiteServiceStatus(ctx, ss.ID, "stopped")
		}
	}
}

func (h *Handler) ListNetworkInterfaces(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		list := []map[string]any{{"name": i18n.T(r.Context(), "site.all_interfaces"), "address": "0.0.0.0", "ips": []string{"0.0.0.0"}}}
		for _, iface := range crud.Must(net.Interfaces()) {
			addrs, _ := iface.Addrs()
			var ips []string
			for _, addr := range addrs {
				if ipNet, ok := addr.(*net.IPNet); ok && ipNet.IP.To4() != nil {
					ips = append(ips, ipNet.IP.String())
				}
			}
			if len(ips) > 0 {
				list = append(list, map[string]any{"name": iface.Name, "address": ips[0], "ips": ips})
			}
		}
		response.WriteJSON(w, http.StatusOK, list)
	})
}

func (h *Handler) BatchAction(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecode[dto.BatchActionRequest](r)
		action := strings.ToLower(strings.TrimSpace(req.Action))
		crud.ReqVal(action == "start" || action == "stop" || action == "delete", "batch.invalid_action")
		ids := shared.NormalizeBatchIDs(req.IDs, shared.MaxBatchSize)
		crud.ReqVal(len(ids) > 0, "batch.ids_required")
		rules := []crud.ErrRule{{Target: store.ErrNotFound, Make: apperr.NewNotFoundKey, Key: "site.not_found"}}
		crud.RunBatchIDs(w, r, ids, func(ctx context.Context, id string) error {
			var err error
			switch action {
			case "start":
				var ss store.SiteService
				if ss, err = h.store.GetSiteService(ctx, id); err == nil {
					if err = h.siteRunner.Start(id); err == nil {
						h.maybeAutoStartTunnel(ss)
					}
				}
			case "stop":
				h.cancelAutoStartTunnel(id)
				if h.tunnel != nil {
					h.tunnel.Stop(id)
				}
				err = h.siteRunner.Stop(id)
			case "delete":
				if ss, gerr := h.store.GetSiteService(ctx, id); gerr == nil && (ss.Status == "running" || (h.siteRunner != nil && h.siteRunner.IsRunning(id))) {
					err = apperr.NewConflictKey(msg.M("site.running_cannot_delete", nil))
				} else {
					err = h.deleteSiteCore(ctx, id)
				}
			}
			if err == nil {
				h.publishStatus(id)
			}
			return err
		}, rules, h.audit, "site_services_batch_"+action, "site_service")
	})
}

func (h *Handler) DeletionImpact(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		h.mustGetSite(r, id, "site.not_found", "site.service_query_failed")
		response.WriteJSON(w, http.StatusOK, crud.Must(h.store.SiteDeletionImpact(r.Context(), id)))
	})
}
