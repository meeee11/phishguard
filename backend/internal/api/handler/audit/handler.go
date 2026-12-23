package audit

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/logutil"
	"fishtool/internal/store"
	"fishtool/internal/util"
	"fishtool/pkg/apperr"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

type SiteRunner interface {
	Start(id string) error
	NormalizePersistedStatuses(ctx context.Context) (int, error)
}

type Handler struct {
	store      store.Store
	siteRunner SiteRunner
	audit      shared.AuditFn
}

func New(st store.Store, sr SiteRunner) *Handler { return &Handler{store: st, siteRunner: sr} }
func (h *Handler) SetAudit(a shared.AuditFn)     { h.audit = a }

func filterFrom(r *http.Request) store.AuditLogFilter {
	q := r.URL.Query()
	return store.AuditLogFilter{Action: q.Get("action"), ResourceType: q.Get("resource_type"), Query: q.Get("q"), From: q.Get("from"), To: q.Get("to")}
}

func (h *Handler) ListAuditLogs(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	logs, total, err := h.store.ListAuditLogs(shared.SortContext(r), filterFrom(r), page, pageSize)
	crud.WriteListResponse(w, r, logs, total, page, pageSize, err, "audit.query_failed")
}

func (h *Handler) ListAuditLogFacets(w http.ResponseWriter, r *http.Request) {
	actions, resourceTypes, err := h.store.ListAuditLogFacets(r.Context(), filterFrom(r))
	if err != nil {
		crud.Internal(w, r, "facets failed", err)
		return
	}
	if actions == nil {
		actions = []string{}
	}
	if resourceTypes == nil {
		resourceTypes = []string{}
	}
	response.WriteJSON(w, http.StatusOK, dto.AuditFacetsResponse{Actions: actions, ResourceTypes: resourceTypes})
}

func (h *Handler) ExportAuditLogs(w http.ResponseWriter, r *http.Request) {
	filter, ctx := filterFrom(r), r.Context()
	crud.ExportPagedCSV(w, r, h.store, fmt.Sprintf("audit_logs_%s.csv", util.Now().Format("20060102_150405")),
		[]string{
			i18n.T(ctx, "export.col_time"),
			i18n.T(ctx, "export.col_actor"),
			i18n.T(ctx, "export.col_action"),
			i18n.T(ctx, "export.col_resource_type"),
			i18n.T(ctx, "export.col_resource_id"),
			i18n.T(ctx, "export.col_ip"),
			i18n.T(ctx, "export.col_user_agent"),
			i18n.T(ctx, "export.col_detail"),
		},
		"audit export truncated at page fetch",
		func(snapCtx context.Context, page int) ([]store.AuditLog, int, error) {
			return h.store.ListAuditLogs(snapCtx, filter, page, shared.ExportPageSize)
		},
		func(_ context.Context, logs []store.AuditLog, write func(...string)) int {
			for _, l := range logs {
				actor := l.ActorUsername
				if actor == "" {
					actor = l.ActorUserID
				}
				write(response.CSVTime(l.CreatedAt), actor, l.Action, l.ResourceType, l.ResourceID, l.IP, l.UserAgent, l.MetadataJSON)
			}
			return len(logs)
		},
		func(exported int) {
			crud.Audit(h.audit, r, "audit_logs_exported", "audit_log", "", fmt.Sprintf(`{"count":%d,"action":%q,"resource_type":%q}`, exported, filter.Action, filter.ResourceType))
		})
}

func (h *Handler) CheckPort(w http.ResponseWriter, r *http.Request) {
	req, ok := crud.DecodeJSON[struct {
		BindAddr string `json:"bind_addr"`
		Port     int    `json:"port"`
	}](w, r)
	if !ok {
		return
	}
	if req.Port < 1 || req.Port > 65535 {
		response.WriteAppError(w, r, apperr.NewValidationKey(msg.M("audit.invalid_port", nil)))
		return
	}
	bindAddr := strings.TrimSpace(req.BindAddr)
	if bindAddr == "" {
		bindAddr = "127.0.0.1"
	} else if net.ParseIP(bindAddr) == nil {
		response.WriteAppError(w, r, apperr.NewValidationKey(msg.M("validator.ip_invalid", nil)))
		return
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(bindAddr, strconv.Itoa(req.Port)))
	if err != nil {
		response.WriteJSON(w, http.StatusOK, dto.CheckPortResponse{
			Available: false, Message: i18n.RenderCtx(r.Context(), msg.M("audit.port_in_use", msg.Params{"error": err.Error()})),
		})
		return
	}
	ln.Close()
	response.WriteJSON(w, http.StatusOK, dto.CheckPortResponse{
		Available: true, Message: i18n.RenderCtx(r.Context(), msg.M("audit.port_available", msg.Params{"addr": bindAddr, "port": req.Port})),
	})
}

func (h *Handler) RestartRunningSites(ctx context.Context) {
	list, _, err := h.store.ListSiteServices(ctx, "", 0, 0)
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
