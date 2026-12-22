package site

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	domainflow "fishtool/internal/domain/flow"
	domainsite "fishtool/internal/domain/site"
	"fishtool/internal/store"
	"fishtool/internal/util"
	"fishtool/pkg/apperr"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
	"fishtool/pkg/validator"
)

func exportPagedCSV[T any](w http.ResponseWriter, r *http.Request, st any, filename string, cols []string, fetch func(snapCtx context.Context, page int) ([]T, int, error), emit func(T, func(...string)), truncMsg, errWrap string, onSuccess func(count int)) {
	done, ok := shared.BeginExport(w, r)
	if !ok {
		return
	}
	defer done()
	var (
		exported  int
		exportErr error
	)
	response.ExportCSV(w, filename, cols, func(write func(...string)) error {
		emitted := false
		exportErr = shared.RunInReadSnapshot(r.Context(), st, func(snapCtx context.Context) error {
			return shared.ForEachPage(
				func(p int) ([]T, int, error) { return fetch(snapCtx, p) },
				func(items []T) error {
					for _, it := range items {
						emit(it, write)
						emitted = true
						exported++
					}
					return nil
				})
		})
		if exportErr != nil {
			if emitted {
				row := make([]string, len(cols))
				if len(row) > 0 {
					row[0] = util.Now().Format("2006-01-02 15:04:05")
					row[len(row)-1] = truncMsg
				}
				write(row...)
			}
			return fmt.Errorf("%s: %w", errWrap, exportErr)
		}
		return nil
	})
	if exportErr == nil && onSuccess != nil {
		onSuccess(exported)
	}
}

func (h *Handler) Timeline(w http.ResponseWriter, r *http.Request) {
	id, q := r.PathValue("id"), r.URL.Query()
	ctx := store.WithExcludeBehaviors(r.Context(), shared.BoolParam(r, "exclude_behaviors", false))
	if q.Get("targets") == "1" {
		crud.Serve(w, r, func() {
			targets := crud.Must(h.store.GetSiteTimelineTargets(ctx, id, q.Get("event")))
			if targets == nil {
				targets = []string{}
			}
			response.WriteJSON(w, http.StatusOK, dto.SiteTimelineTargetsResponse{Targets: targets})
		})
		return
	}
	target, event := q.Get("target"), q.Get("event")
	if q.Get("export") == "1" {
		excludeBehaviors := shared.BoolParam(r, "exclude_behaviors", false)
		anonLbl, victimLbl := i18n.T(ctx, "export.identity_anonymous"), i18n.T(ctx, "export.identity_victim")
		pageVisitLbl := i18n.T(ctx, "export.event_page_visited")
		exportPagedCSV(w, r, h.store, "site_timeline_"+response.TruncateRunes(id, 8)+".csv",
			[]string{
				i18n.T(ctx, "export.col_time"), i18n.T(ctx, "export.col_identity"), i18n.T(ctx, "export.col_event"),
				i18n.T(ctx, "export.col_path"), i18n.T(ctx, "export.col_target_email"), i18n.T(ctx, "export.col_ip"),
				i18n.T(ctx, "export.col_user_agent"), i18n.T(ctx, "export.col_referer"), i18n.T(ctx, "export.col_method"),
				i18n.T(ctx, "export.col_status"), i18n.T(ctx, "export.col_duration_ms"), i18n.T(ctx, "export.col_bytes"),
				i18n.T(ctx, "export.col_metadata"),
			},
			func(snapCtx context.Context, p int) ([]domainsite.TimelineItem, int, error) {
				return h.store.GetSiteTimeline(store.WithExcludeBehaviors(snapCtx, excludeBehaviors), id, target, event, p, shared.ExportPageSize)
			},
			func(it domainsite.TimelineItem, write func(...string)) {
				identity, eventName, method, status, tookMs, size := anonLbl, pageVisitLbl, "", "", "", ""
				if it.Source == "event" || it.Tracked {
					identity = victimLbl
				}
				if it.Source == "event" {
					evKey := "export.event_" + it.EventType
					if evLbl := i18n.T(ctx, evKey); evLbl != evKey {
						eventName = evLbl
					} else {
						eventName = it.EventType
					}
				} else {
					method, status, tookMs, size = it.Method, strconv.Itoa(it.Status), strconv.FormatInt(it.DurationMs, 10), strconv.Itoa(it.Bytes)
				}
				write(response.CSVTime(it.CreatedAt), identity, eventName, it.Path, it.Email, it.IP, it.UserAgent, it.Referer, method, status, tookMs, size, it.MetadataJSON)
			}, i18n.T(ctx, "export.truncated"), "timeline export truncated at page fetch",
			func(count int) {
				crud.Audit(h.audit, r, "site_timeline_exported", "site_service", id, fmt.Sprintf(`{"count":%d,"target":%q,"event":%q}`, count, target, event))
			})
		return
	}
	page, pageSize := shared.PageParams(r)
	items, total, err := h.store.GetSiteTimeline(ctx, id, target, event, page, pageSize)
	crud.WriteListResponse(w, r, items, total, page, pageSize, err, "timeline failed")
}

func (h *Handler) ListVisitLogs(w http.ResponseWriter, r *http.Request) {
	id, q, statusCode := r.PathValue("id"), r.URL.Query(), 0
	if s := strings.ToLower(strings.TrimSpace(q.Get("status"))); len(s) == 3 && strings.HasSuffix(s, "xx") && s[0] >= '1' && s[0] <= '5' {
		statusCode = int(s[0] - '0')
	} else if n, err := strconv.Atoi(s); err == nil && n >= 100 && n <= 599 {
		statusCode = n
	}
	filter := store.VisitLogFilter{Query: q.Get("q"), Method: strings.ToUpper(strings.TrimSpace(q.Get("method"))), Status: statusCode}
	ctx := store.WithVisitLogFilter(r.Context(), filter)
	if q.Get("export") == "1" {
		exportPagedCSV(w, r, h.store, "site_visit_logs_"+response.TruncateRunes(id, 8)+".csv",
			[]string{
				i18n.T(ctx, "export.col_time"), i18n.T(ctx, "export.col_method"), i18n.T(ctx, "export.col_path"),
				i18n.T(ctx, "export.col_status_code"), i18n.T(ctx, "export.col_duration_ms"), i18n.T(ctx, "export.col_bytes"),
				i18n.T(ctx, "export.col_ip"), i18n.T(ctx, "export.col_xff"), i18n.T(ctx, "export.col_host"),
				i18n.T(ctx, "export.col_target_email"), i18n.T(ctx, "export.col_tracked"), i18n.T(ctx, "export.col_user_agent"),
				i18n.T(ctx, "export.col_referer"),
			},
			func(snapCtx context.Context, p int) ([]store.SiteVisitLog, int, error) {
				return h.store.ListVisitLogs(store.WithVisitLogFilter(snapCtx, filter), id, p, shared.ExportPageSize)
			},
			func(l store.SiteVisitLog, write func(...string)) {
				write(response.CSVTime(l.CreatedAt), l.Method, l.Path, strconv.Itoa(l.Status),
					strconv.FormatInt(l.DurationMs, 10), strconv.Itoa(l.Bytes), l.IP, l.XFF, l.Host, l.TargetEmail,
					map[bool]string{false: "0", true: "1"}[l.Tracked], l.UserAgent, l.Referer)
			}, i18n.T(ctx, "export.truncated"), "visit logs export truncated",
			func(count int) {
				crud.Audit(h.audit, r, "site_visit_logs_exported", "site_service", id, fmt.Sprintf(`{"count":%d,"q":%q,"method":%q,"status":%d}`, count, filter.Query, filter.Method, filter.Status))
			})
		return
	}
	page, pageSize := shared.PageParams(r)
	list, total, err := h.store.ListVisitLogs(ctx, id, page, pageSize)
	crud.WriteListResponse(w, r, list, total, page, pageSize, err, "visit logs failed")
}

func (h *Handler) ListCallbacks(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		_ = h.mustGetSite(r, id, "site.not_found", "site.service_query_failed")
		page, pageSize := shared.PageParams(r)
		q := r.URL.Query()
		items, total, err := h.store.ListSiteCallbackCaptures(r.Context(), id, strings.TrimSpace(q.Get("q")), strings.TrimSpace(q.Get("attributed")), page, pageSize)
		crud.CheckInt(err, "list site callbacks failed")
		if items == nil {
			items = []store.SiteCallbackCapture{}
		}
		allTotal, attrCount, err := h.store.CountSiteCallbackCaptures(r.Context(), id)
		crud.CheckInt(err, "count site callbacks failed")
		response.WriteJSON(w, http.StatusOK, dto.SiteCallbackCapturesResponse{
			Data:              items,
			Total:             total,
			Page:              page,
			PageSize:          pageSize,
			AttributedCount:   attrCount,
			UnattributedCount: max(allTotal-attrCount, 0),
		})
	})
}

func (h *Handler) DeleteCallback(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id, cid := r.PathValue("id"), r.PathValue("cid")
		_ = h.mustGetSite(r, id, "site.not_found", "site.service_query_failed")
		crud.MustLookupErr(h.store.DeleteSiteCallbackCapture(r.Context(), id, cid), "site.not_found", "site.service_query_failed")
		h.auditLog(r, "site_callback_deleted", "site_service", id)
		response.WriteJSON(w, http.StatusOK, dto.ActionOKResponse{OK: true})
	})
}

func (h *Handler) ClearCallbacks(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		_ = h.mustGetSite(r, id, "site.not_found", "site.service_query_failed")
		deleted := crud.Must(h.store.ClearSiteCallbackCaptures(r.Context(), id))
		h.auditLog(r, "site_callbacks_cleared", "site_service", id)
		response.WriteJSON(w, http.StatusOK, dto.DeletedCountResponse{Deleted: int(deleted)})
	})
}

func (h *Handler) Routes(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		ss := h.mustGetSite(r, id, "site.not_found", "site.service_query_failed")
		ctx, pfx := r.Context(), ss.Config.EffectivePrefixes()
		tr := func(k msg.Key, p msg.Params) string { return i18n.RenderCtx(ctx, msg.M(k, p)) }
		var routes []routeInfo
		add := func(path, method, desc, typ string) { routes = append(routes, routeInfo{path, method, desc, typ}) }
		add("/favicon.ico", "GET", tr(map[bool]msg.Key{false: "site.route_favicon_unset", true: "site.route_favicon"}[ss.FaviconAssetID != ""], nil), "system")
		if !pfx.HideHealthz {
			add("/healthz", "GET", tr("site.route_healthz", nil), "system")
		}
		cookieSession := ss.Config.EntryLink.EffectiveSessionMode() == domainsite.EntryLinkSessionCookie
		for _, t := range [][3]string{
			{pfx.Open, "GET", "site.route_open_pixel"}, {pfx.Click, "GET", "site.route_link_click"},
			{pfx.QR, "GET", "site.route_qr"},
		} {
			add("/"+t[0]+"/{token}", t[1], tr(msg.Key(t[2]), nil), "tracking")
		}
		if cookieSession {
			add("/"+pfx.Event, "POST", tr("site.route_behavior", nil), "tracking")
		} else {
			add("/"+pfx.Event+"/{token}", "POST", tr("site.route_behavior", nil), "tracking")
		}
		hasScenario := false
		primaryEntryPath := ""
		listPages := h.store.ListScenarioPages
		if fast, ok := h.store.(interface {
			ListScenarioPagesMeta(context.Context, string) ([]store.ScenarioPage, int, error)
		}); ok {
			listPages = fast.ListScenarioPagesMeta
		}
		addPages := func(scenarioID, base, typ string) bool {
			pages, _, err := listPages(ctx, scenarioID)
			for _, p := range pages {
				add(base+"/"+strings.TrimPrefix(p.Path, "/"), "GET", p.Title, typ)
			}
			if err == nil && base == "" && len(pages) > 0 && primaryEntryPath == "" {
				var sc store.Scenario
				if s, serr := h.store.GetScenario(ctx, scenarioID); serr == nil {
					sc = s
				}
				if ep, ok := domainflow.ResolveEntryPage(sc, pages); ok {
					primaryEntryPath = domainflow.NormalizeEntryPath(ep.Path)
				}
			}
			return err == nil
		}
		if ss.ScenarioID != "" && addPages(ss.ScenarioID, "", "scenario_page") {
			hasScenario = true
			add("/", "GET", tr("site.route_entry_redirect", nil), "scenario_page")
		}
		if ss.Config.EntryLink.Enabled && len(ss.Config.EntryLink.Formats) > 0 {
			mode := ss.Config.EntryLink.EffectiveSessionMode()
			for _, name := range slices.Sorted(maps.Keys(ss.Config.EntryLink.Formats)) {
				tpl := ss.Config.EntryLink.Formats[name]
				if tpl == "" {
					continue
				}
				displayPath := tpl
				if primaryEntryPath != "" {
					displayPath = domainsite.RenderEntryLinkFormat(tpl, primaryEntryPath, "{token}")
				}
				add(displayPath, "GET", tr("site.route_entry_link", msg.Params{"name": name, "mode": mode}), "tracking")
			}
		}
		for _, m := range ss.Config.Mounts {
			prefix := strings.TrimRight(strings.TrimSpace(m.PathPrefix), "/")
			if prefix == "" {
				continue
			}
			if !strings.HasPrefix(prefix, "/") {
				prefix = "/" + prefix
			}
			switch m.Kind {
			case domainsite.MountKindScenario:
				hasScenario = true
				add(prefix, "GET", tr("site.route_mount_scenario", msg.Params{"scenario": m.ScenarioID}), "mount")
				if m.ScenarioID != "" {
					addPages(m.ScenarioID, prefix, "mount")
				}
			case domainsite.MountKindStaticText:
				add(prefix, "GET", tr("site.route_mount_static", msg.Params{"status": cmp.Or(m.StatusCode, http.StatusOK)}), "mount")
			case domainsite.MountKindRedirect:
				add(prefix, "GET", tr("site.route_mount_redirect", msg.Params{"url": m.RedirectURL, "status": cmp.Or(m.StatusCode, http.StatusFound)}), "mount")
			}
		}
		if hasScenario {
			if cookieSession {
				add("/"+pfx.Flow+"/submit", "POST", tr("site.route_flow_submit", nil), "flow")
				add("/"+pfx.Flow+"/trigger", "GET", tr("site.route_flow_trigger", nil), "flow")
			} else {
				add("/"+pfx.Flow+"/{token}/submit", "POST", tr("site.route_flow_submit", nil), "flow")
				add("/"+pfx.Flow+"/{token}/trigger", "GET", tr("site.route_flow_trigger", nil), "flow")
			}
		}
		if ss.Config.CallbackCapture.Enabled {
			for _, cb := range ss.Config.CallbackCapture.Rules {
				methods := cb.Methods
				if len(methods) == 0 {
					methods = []string{"GET", "POST"}
				}
				desc := cb.Note
				if desc == "" {
					desc = tr("site.route_callback_capture", nil)
				}
				add(cb.Path, strings.Join(methods, ","), desc, "callback")
			}
		}
		if assets, err := h.store.ListSiteAssets(ctx, id); err == nil {
			for _, a := range assets {
				add("/"+pfx.Assets+"/"+a.Name, "GET", a.ContentType, "asset")
			}
		}
		response.WriteJSON(w, http.StatusOK, routes)
	})
}

func (h *Handler) Simulate(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecode[dto.SiteSimulateRequest](r)
		req.IP, req.Path, req.Method = strings.TrimSpace(req.IP), strings.TrimSpace(req.Path), strings.ToUpper(strings.TrimSpace(req.Method))
		v := validator.NewCtx(r.Context())
		if req.IP != "" && net.ParseIP(req.IP) == nil {
			if host, _, err := net.SplitHostPort(req.IP); err != nil || net.ParseIP(host) == nil {
				v.CustomKey("ip", "validator.ip_invalid", nil)
			}
		}
		if req.At < 0 {
			v.CustomKey("at", "validator.out_of_range", nil)
		}
		crud.MustValid(v)
		crud.ReqInt(h.siteRunner != nil, "site runner unavailable")
		res, err := h.siteRunner.SimulateRequest(r.Context(), r.PathValue("id"), req)
		crud.MustLookupErr(err, "site.not_found", "site.service_query_failed")
		response.WriteJSON(w, http.StatusOK, res)
	})
}

func (h *Handler) issuePreviewLink(w http.ResponseWriter, r *http.Request, id, originOverride, auditAction string) {
	rawURL, expiresAt, err := h.siteRunner.PreviewLink(id, 10*time.Minute)
	if err != nil {
		crud.Fail(apperr.NewPreconditionKey(msg.M("site.preview_needs_running", nil)).WithCause(err))
	}
	finalURL := rawURL
	if originOverride != "" {
		pPrev, pOrig := crud.Must(url.Parse(rawURL)), crud.Must(url.Parse(originOverride))
		pOrig.Path, pOrig.RawQuery = pPrev.Path, pPrev.RawQuery
		finalURL = pOrig.String()
	}
	h.auditLog(r, auditAction, "site_service", id)
	response.WriteJSON(w, http.StatusCreated, dto.SitePreviewLinkResponse{URL: finalURL, ExpiresAt: expiresAt.Format(time.RFC3339Nano)})
}

func (h *Handler) PreviewLink(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() { h.issuePreviewLink(w, r, r.PathValue("id"), "", "site_service_preview_link_created") })
}
