package audit

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/logutil"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

type SiteRunner interface{ Start(id string) error }

type Handler struct {
	store      store.Store
	siteRunner SiteRunner
}

func New(st store.Store, sr SiteRunner) *Handler { return &Handler{store: st, siteRunner: sr} }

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
	done, ok := shared.BeginExport(w, r)
	if !ok {
		return
	}
	defer done()
	filter := filterFrom(r)
	response.ExportCSV(w, fmt.Sprintf("audit_logs_%s.csv", time.Now().Format("20060102_150405")),
		[]string{"时间", "操作者", "操作", "资源类型", "资源ID", "IP", "User-Agent", "详情"},
		func(write func(...string)) error {
			err := shared.ForEachPage(
				func(page int) ([]store.AuditLog, int, error) {
					return h.store.ListAuditLogs(r.Context(), filter, page, shared.ExportPageSize)
				},
				func(logs []store.AuditLog) error {
					for _, l := range logs {
						actor := l.ActorUsername
						if actor == "" {
							actor = l.ActorUserID
						}
						write(response.CSVTime(l.CreatedAt), actor, l.Action, l.ResourceType, l.ResourceID, l.IP, l.UserAgent, l.MetadataJSON)
					}
					return nil
				})
			if err != nil {
				write(time.Now().Format("2006-01-02 15:04:05"), "", "", "", "", "", "", "", "导出中断：后续页拉取失败，文件不完整: "+err.Error())
				return fmt.Errorf("audit export truncated at page fetch: %w", err)
			}
			return nil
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
	if req.Port < 0 || req.Port > 65535 {
		response.WriteAppError(w, r, apperr.NewValidationKey(msg.M("audit.invalid_port", nil)))
		return
	}
	display := req.BindAddr
	if display == "" {
		display = "0.0.0.0"
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", req.Port))
	if err != nil {
		response.WriteJSON(w, http.StatusOK, dto.CheckPortResponse{
			Available: false, Message: i18n.RenderCtx(r.Context(), msg.M("audit.port_in_use", msg.Params{"error": err.Error()})),
		})
		return
	}
	ln.Close()
	response.WriteJSON(w, http.StatusOK, dto.CheckPortResponse{
		Available: true, Message: i18n.RenderCtx(r.Context(), msg.M("audit.port_available", msg.Params{"addr": display, "port": req.Port})),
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
	if norm, ok := h.siteRunner.(interface {
		NormalizePersistedStatuses(context.Context) (int, error)
	}); ok {
		if n, nerr := norm.NormalizePersistedStatuses(ctx); nerr != nil {
			logutil.Warnf("site status normalization: %v", nerr)
		} else if n > 0 {
			logutil.Infof("site status normalization: %d site(s) queued for restart", n)
		}
	}
	for _, ss := range toRestart {
		if err := h.siteRunner.Start(ss.ID); err != nil {
			logutil.Errorf("restore site %s (%s) failed, marking stopped: %v", ss.ID, ss.Name, err)
			_ = h.store.SetSiteServiceStatus(ctx, ss.ID, "stopped")
		}
	}
}
