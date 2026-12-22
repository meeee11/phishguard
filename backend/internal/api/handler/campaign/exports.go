package campaign

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/doctime"
	domainsite "fishtool/internal/domain/site"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/geoip"
	"fishtool/internal/store"
	"fishtool/internal/store/sqlite"
	"fishtool/internal/util"
	"fishtool/pkg/i18n"
)

var exportStatStage = map[string]int{
	string(domaintracking.EventEmailOpened): 0, string(domaintracking.EventLinkClicked): 1, string(domaintracking.EventQRScanned): 1,
	string(domaintracking.EventInputFocused): 2, string(domaintracking.EventInputBlurred): 2, string(domaintracking.EventInputTyped): 2,
	string(domaintracking.EventButtonClicked): 2, string(domaintracking.EventPageLinkClicked): 2, string(domaintracking.EventFileDownloaded): 2,
}

func (h *Handler) SendLogs(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	q := r.URL.Query()
	list, total, err := h.store.ListSendLogsFiltered(r.Context(), r.PathValue("id"), q.Get("q"), q.Get("status"), page, pageSize)
	crud.WriteListResponse(w, r, list, total, page, pageSize, err, "campaign.send_logs_failed")
}

func (h *Handler) streamPagedCSV(w http.ResponseWriter, r *http.Request, filename, errLabel string, headers []string, run func(snapCtx context.Context, write func(...string)) (int, error), truncRow func() []string, onSuccess func(count int)) {
	withExport(w, r, func() {
		var (
			exported  int
			exportErr error
		)
		response.ExportCSV(w, filename, headers, func(write func(...string)) error {
			var emitted bool
			wrappedWrite := func(fields ...string) {
				emitted = true
				write(fields...)
			}
			exportErr = shared.RunInReadSnapshot(r.Context(), h.store, func(snapCtx context.Context) error {
				var err error
				exported, err = run(snapCtx, wrappedWrite)
				return err
			})
			if exportErr != nil {
				if emitted && truncRow != nil {
					write(truncRow()...)
				}
				return fmt.Errorf("%s export truncated at page fetch: %w", errLabel, exportErr)
			}
			return nil
		})
		if exportErr == nil && onSuccess != nil {
			onSuccess(exported)
		}
	})
}

func (h *Handler) ExportSendLogs(w http.ResponseWriter, r *http.Request) {
	cid, ctx, q := r.PathValue("id"), r.Context(), r.URL.Query()
	search, status := strings.TrimSpace(q.Get("q")), strings.TrimSpace(q.Get("status"))
	headers := translateCols(ctx, "export.col_time", "export.col_email", "export.col_action", "export.col_status", "export.col_message", "export.col_click_token_hash")
	h.streamPagedCSV(w, r, fmt.Sprintf("send_logs_%s.csv", util.Now().Format("20060102_150405")), "send-logs", headers,
		func(snapCtx context.Context, write func(...string)) (int, error) {
			count := 0
			err := shared.ForEachPage(
				func(p int) ([]store.CampaignSendLog, int, error) {
					return h.store.ListSendLogsFiltered(snapCtx, cid, search, status, p, shared.ExportPageSize)
				},
				func(batch []store.CampaignSendLog) error {
					for _, l := range batch {
						write(response.CSVTime(l.CreatedAt), l.Email, l.Action, l.Status, l.Message, l.ClickTokenHash)
						count++
					}
					return nil
				})
			return count, err
		},
		func() []string {
			return []string{util.Now().Format("2006-01-02 15:04:05"), "", "", "", i18n.T(ctx, "export.truncated"), ""}
		},
		func(count int) {
			h.auditLog(r, "campaign_send_logs_exported", cid, fmt.Sprintf(`{"count":%d,"q":%q,"status":%q}`, count, search, status))
		},
	)
}

func (h *Handler) ExportStats(w http.ResponseWriter, r *http.Request) {
	withExport(w, r, func() {
		cid, ctx := r.PathValue("id"), r.Context()
		var (
			list     []store.TargetStats
			first    = [4]map[string]string{{}, {}, {}, {}}
			subLines = map[string][]string{}
		)
		setMin := func(idx int, tid, at string) {
			if at == "" {
				return
			}
			if old, ok := first[idx][tid]; !ok || at < old {
				first[idx][tid] = at
			}
		}
		err := shared.RunInReadSnapshot(ctx, h.store, func(snapCtx context.Context) error {
			var err error
			list, _, err = h.store.GetCampaignStats(snapCtx, cid, "", "", 0, 0)
			if err != nil {
				return fmt.Errorf("stats: %w", err)
			}
			if fast, ok := h.store.(interface {
				GetCampaignTargetFirstTouchTimes(context.Context, string) (map[string]sqlite.TargetFirstTouchTimes, error)
			}); ok {
				ftMap, ferr := fast.GetCampaignTargetFirstTouchTimes(snapCtx, cid)
				if ferr != nil {
					return fmt.Errorf("first touch times: %w", ferr)
				}
				for tid, ft := range ftMap {
					setMin(0, tid, response.CSVTime(ft.OpenedAt))
					setMin(1, tid, response.CSVTime(ft.ClickedAt))
					setMin(2, tid, response.CSVTime(ft.InteractedAt))
					setMin(3, tid, response.CSVTime(ft.DownloadedAt))
				}
				return shared.ForEachPage(
					func(p int) ([]store.CampaignEvent, int, error) {
						return h.store.ListCampaignEventsByType(snapCtx, cid, string(domaintracking.EventFormSubmitted), p, shared.ExportPageSize)
					},
					func(events []store.CampaignEvent) error {
						for _, e := range events {
							if e.TargetID == "" || e.ScannerSuspected != 0 || e.InvalidTokenSuspected != 0 {
								continue
							}
							at := response.CSVTime(e.CreatedAt)
							subLines[e.TargetID] = append(subLines[e.TargetID], at+" "+formatSortedKV(domaintracking.FormFieldsFromMetadata(e.MetadataJSON)))
						}
						return nil
					})
			}
			return shared.ForEachPage(
				func(p int) ([]store.CampaignEvent, int, error) {
					return h.store.ListCampaignEvents(snapCtx, cid, p, shared.ExportPageSize)
				},
				func(events []store.CampaignEvent) error {
					for _, e := range events {
						if e.TargetID == "" || e.ScannerSuspected != 0 || e.InvalidTokenSuspected != 0 {
							continue
						}
						at := response.CSVTime(e.CreatedAt)
						if idx, ok := exportStatStage[e.EventType]; ok {
							setMin(idx, e.TargetID, at)
							if e.EventType == string(domaintracking.EventFileDownloaded) {
								setMin(3, e.TargetID, at)
							}
						} else if e.EventType == string(domaintracking.EventFormSubmitted) {
							subLines[e.TargetID] = append(subLines[e.TargetID], at+" "+formatSortedKV(domaintracking.FormFieldsFromMetadata(e.MetadataJSON)))
						}
					}
					return nil
				})
		})
		if failInt(w, r, "stats export failed", err) {
			return
		}
		for _, lines := range subLines {
			sort.Strings(lines)
		}
		yesStr, noStr := i18n.T(ctx, "export.yes"), i18n.T(ctx, "export.no")
		yn := func(n int) string { return tern(n > 0, yesStr, noStr) }
		headers := translateCols(ctx, "export.col_display_name", "export.col_email", "export.col_company", "export.col_department", "export.col_opened_yn", "export.col_opened_first", "export.col_clicked_yn", "export.col_clicked_first", "export.col_interacted_yn", "export.col_interacted_first", "export.col_page_links", "export.col_downloaded_yn", "export.col_downloaded_first", "export.col_submitted_yn", "export.col_submission_details")
		response.ExportCSV(w, fmt.Sprintf("campaign_stats_%s.csv", util.Now().Format("20060102_150405")), headers, func(write func(...string)) error {
			for _, s := range list {
				write(s.DisplayName, s.Email, s.Company, s.Department, yn(s.EmailOpened), first[0][s.TargetID], yn(s.LinkClicked), first[1][s.TargetID], yn(s.FieldsTouched), first[2][s.TargetID], strconv.Itoa(s.PageLinkClicked), yn(s.FileDownloaded), first[3][s.TargetID], yn(s.FormSubmitted), strings.Join(subLines[s.TargetID], "\n"))
			}
			return nil
		})
		h.auditLog(r, "campaign_stats_exported", cid, fmt.Sprintf(`{"count":%d}`, len(list)))
	})
}

func translateCols(ctx context.Context, keys ...string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = i18n.T(ctx, k)
	}
	return out
}

func formatSortedKV(fields map[string]string) string {
	parts := make([]string, 0, len(fields))
	for k, v := range fields {
		parts = append(parts, k+"="+v)
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

func eventPage(e store.CampaignEvent) string {
	var meta map[string]any
	if json.Unmarshal([]byte(e.MetadataJSON), &meta) == nil {
		for _, k := range []string{"path", "from_path", "page_path"} {
			if p, ok := meta[k].(string); ok && p != "" {
				return p
			}
		}
	}
	return e.PageID
}

func (h *Handler) exportEvents(w http.ResponseWriter, r *http.Request, cid, tid string) {
	ctx, ts := r.Context(), util.Now().Format("20060102_150405")
	idents, err := h.store.ListTargetIdentities(ctx, cid)
	if failInt(w, r, "list target identities failed", err) {
		return
	}
	filename, errLabel := fmt.Sprintf("campaign_events_%s.csv", ts), "events"
	if tid != "" {
		id := idents[tid]
		safe := strings.NewReplacer("/", "_", "\\", "_", ":", "_").Replace(cmp.Or(id.DisplayName, id.Email, tid))
		filename, errLabel = fmt.Sprintf("target_events_%s_%s.csv", safe, ts), "target events"
	}
	yesStr, noStr := i18n.T(ctx, "export.yes"), i18n.T(ctx, "export.no")
	var uaFilters []string
	if ua := strings.TrimSpace(r.URL.Query().Get("ua_filter")); ua != "" {
		uaFilters = strings.Split(ua, ",")
	}
	headers := translateCols(ctx, "export.col_time", "export.col_event", "export.col_scanner_suspected", "export.col_name", "export.col_email", "export.col_company", "export.col_department", "export.col_ip", "export.col_user_agent", "export.col_page", "export.col_detail")
	h.streamPagedCSV(w, r, filename, errLabel, headers,
		func(snapCtx context.Context, write func(...string)) (int, error) {
			count := 0
			err := shared.ForEachPage(
				func(p int) ([]store.CampaignEvent, int, error) {
					if tid != "" {
						if len(uaFilters) > 0 {
							return h.store.ListTargetEventsFiltered(snapCtx, cid, tid, p, shared.ExportPageSize, uaFilters)
						}
						return h.store.ListTargetEvents(snapCtx, cid, tid, p, shared.ExportPageSize)
					}
					return h.store.ListCampaignEvents(snapCtx, cid, p, shared.ExportPageSize)
				},
				func(batch []store.CampaignEvent) error {
					for _, e := range batch {
						id, k := idents[tern(tid != "", tid, e.TargetID)], "export.event_"+e.EventType
						lbl := i18n.T(ctx, k)
						det := tern(e.EventType == string(domaintracking.EventFormSubmitted), domaintracking.FormFieldsFromMetadata(e.MetadataJSON), domaintracking.MetadataWithoutHeaders(e.MetadataJSON))
						write(response.CSVTime(e.CreatedAt), tern(lbl != k, lbl, e.EventType), tern(e.ScannerSuspected != 0, yesStr, noStr), id.DisplayName, id.Email, id.Company, id.Department, e.IP, e.UserAgent, eventPage(e), formatSortedKV(det))
						count++
					}
					return nil
				})
			return count, err
		},
		func() []string {
			return []string{util.Now().Format("2006-01-02 15:04:05"), i18n.T(ctx, "export.truncated"), "", "", "", "", "", "", "", "", ""}
		},
		func(count int) {
			h.auditLog(r, "campaign_events_exported", cid, fmt.Sprintf(`{"count":%d,"target_id":%q}`, count, tid))
		},
	)
}

func (h *Handler) ExportEvents(w http.ResponseWriter, r *http.Request) {
	h.exportEvents(w, r, r.PathValue("id"), "")
}

func (h *Handler) ExportTargetEvents(w http.ResponseWriter, r *http.Request) {
	h.exportEvents(w, r, r.PathValue("id"), r.PathValue("targetId"))
}

func normalizeFormPagePath(raw string) string {
	t := strings.TrimSpace(raw)
	return tern(t == "" || strings.HasPrefix(t, "/"), t, "/"+t)
}

func normalizeFormMode(raw string) string {
	return tern(strings.EqualFold(strings.TrimSpace(raw), "entry"), "entry", "target")
}

func sortedBoolKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (h *Handler) collectFormSubmissions(ctx context.Context, cid, search, mode, pagePathFilter string, resolveGeo bool) ([]dto.FormSubmissionRow, []string, []dto.FormSubmissionPageSummary, error) {
	identities, err := h.store.ListTargetIdentities(ctx, cid)
	if err != nil {
		return nil, nil, nil, err
	}
	type pageMeta struct {
		path, title string
		order       int
	}
	byID, byPath := map[string]pageMeta{}, map[string]pageMeta{}
	if camp, err := h.store.GetCampaign(ctx, cid); err == nil && camp.SiteServiceID != "" {
		if site, err := h.store.GetSiteService(ctx, camp.SiteServiceID); err == nil {
			type scenarioRef struct {
				id     string
				prefix string
			}
			var refs []scenarioRef
			if site.ScenarioID != "" {
				refs = append(refs, scenarioRef{id: site.ScenarioID})
			}
			for _, m := range site.Config.Mounts {
				if m.Kind == domainsite.MountKindScenario && m.ScenarioID != "" {
					refs = append(refs, scenarioRef{id: m.ScenarioID, prefix: strings.TrimRight(normalizeFormPagePath(m.PathPrefix), "/")})
				}
			}
			orderIdx := 0
			for _, ref := range refs {
				var pages []store.ScenarioPage
				if fast, ok := h.store.(interface {
					ListScenarioPagesMeta(context.Context, string) ([]store.ScenarioPage, int, error)
				}); ok {
					pages, _, _ = fast.ListScenarioPagesMeta(ctx, ref.id)
				} else {
					pages, _, _ = h.store.ListScenarioPages(ctx, ref.id)
				}
				for _, p := range pages {
					norm := normalizeFormPagePath(p.Path)
					fullPath := norm
					if ref.prefix != "" && ref.prefix != "/" {
						if norm == "" || norm == "/" {
							fullPath = ref.prefix
						} else {
							fullPath = ref.prefix + norm
						}
					}
					m := pageMeta{fullPath, strings.TrimSpace(p.Title), orderIdx}
					orderIdx++
					if p.ID != "" {
						if _, exists := byID[p.ID]; !exists {
							byID[p.ID] = m
						}
					}
					if fullPath != "" {
						if _, exists := byPath[fullPath]; !exists {
							byPath[fullPath] = m
						}
					}
					if norm != "" && norm != fullPath {
						if _, exists := byPath[norm]; !exists {
							byPath[norm] = m
						}
					}
				}
			}
		}
	}
	resolvePage := func(e store.CampaignEvent) (string, string, int) {
		if m, ok := byID[e.PageID]; ok && e.PageID != "" {
			return m.path, m.title, m.order
		}
		var mm map[string]any
		if json.Unmarshal([]byte(e.MetadataJSON), &mm) == nil {
			if p, ok := mm["path"].(string); ok && strings.TrimSpace(p) != "" {
				norm := normalizeFormPagePath(p)
				if m, ok := byPath[norm]; ok {
					return m.path, m.title, m.order
				}
				return norm, "", 1_000_000
			}
		}
		return e.PageID, "", 1_000_000
	}
	type pageAgg struct {
		path, title     string
		order, count    int
		targets, fields map[string]bool
	}
	type timedStep struct {
		at   doctime.Instant
		step dto.FormSubmissionStep
	}
	type formRow struct {
		dto.FormSubmissionRow
		rawAt      doctime.Instant
		pageSeen   map[string]bool
		timedSteps []timedStep
	}
	pageMap, groups, fieldSet := map[string]*pageAgg{}, map[string]*formRow{}, map[string]bool{}
	normFilter, entryMode := normalizeFormPagePath(pagePathFilter), normalizeFormMode(mode) == "entry"
	needGeoInLoop := resolveGeo || strings.TrimSpace(search) != ""
	var ipCache map[string]geoip.Location
	lookupIP := func(ip string) geoip.Location {
		if !needGeoInLoop || ip == "" {
			return geoip.Location{}
		}
		if ipCache == nil {
			ipCache = make(map[string]geoip.Location, 64)
		}
		if loc, ok := ipCache[ip]; ok {
			return loc
		}
		loc := h.geoip.Lookup(ip)
		ipCache[ip] = loc
		return loc
	}
	err = shared.RunInReadSnapshot(ctx, h.store, func(snapCtx context.Context) error {
		return shared.ForEachPage(
			func(page int) ([]store.CampaignEvent, int, error) {
				return h.store.ListCampaignEventsByType(snapCtx, cid, string(domaintracking.EventFormSubmitted), page, shared.ExportPageSize)
			},
			func(events []store.CampaignEvent) error {
				for _, ev := range events {
					if ev.EventType != string(domaintracking.EventFormSubmitted) || ev.TargetID == "" || ev.ScannerSuspected != 0 || ev.InvalidTokenSuspected != 0 {
						continue
					}
					ident, activeTarget := identities[ev.TargetID]
					if !activeTarget {
						continue
					}
					fields := domaintracking.FormFieldsFromMetadata(ev.MetadataJSON)
					if fields == nil {
						fields = map[string]string{}
					}
					pPath, pTitle, pOrder := resolvePage(ev)
					if pPath != "" {
						agg, ok := pageMap[pPath]
						if !ok {
							agg = &pageAgg{path: pPath, title: pTitle, order: pOrder, targets: map[string]bool{}, fields: map[string]bool{}}
							pageMap[pPath] = agg
						}
						agg.title, agg.count, agg.targets[ev.TargetID] = cmp.Or(agg.title, pTitle), agg.count+1, true
						for k := range fields {
							agg.fields[k] = true
						}
					}
					if normFilter != "" && pPath != normFilter {
						continue
					}
					for k := range fields {
						fieldSet[k] = true
					}
					loc, gk := lookupIP(ev.IP), tern(entryMode, ev.ID, ev.TargetID)
					g, ok := groups[gk]
					if !ok {
						g = &formRow{FormSubmissionRow: dto.FormSubmissionRow{EventID: tern(entryMode, ev.ID, ""), TargetID: ev.TargetID, Email: ident.Email, DisplayName: ident.DisplayName, Fields: map[string]string{}}, pageSeen: map[string]bool{}}
						groups[gk] = g
					}
					g.timedSteps = append(g.timedSteps, timedStep{
						at:   ev.CreatedAt,
						step: dto.FormSubmissionStep{EventID: ev.ID, PagePath: pPath, PageTitle: pTitle, SubmittedAt: response.CSVTime(ev.CreatedAt), IP: ev.IP, Country: loc.Country, Province: loc.Province, City: loc.City, District: loc.District, ISP: loc.ISP, Location: loc.Display, UserAgent: ev.UserAgent, Fields: fields},
					})
				}
				return nil
			},
		)
	})
	if err != nil {
		return nil, nil, nil, err
	}
	for _, g := range groups {
		slices.SortFunc(g.timedSteps, func(a, b timedStep) int {
			return cmp.Or(a.at.Time.Compare(b.at.Time), cmp.Compare(a.step.EventID, b.step.EventID))
		})
		g.Steps = make([]dto.FormSubmissionStep, len(g.timedSteps))
		for i, ts := range g.timedSteps {
			st := ts.step
			g.Steps[i] = st
			if !g.rawAt.Valid() || !ts.at.Before(g.rawAt) {
				g.rawAt, g.SubmittedAt, g.UserAgent = ts.at, st.SubmittedAt, cmp.Or(st.UserAgent, g.UserAgent)
				if st.IP != "" {
					g.IP, g.Country, g.Province, g.City, g.District, g.ISP, g.Location = st.IP, st.Country, st.Province, st.City, st.District, st.ISP, st.Location
				}
			}
			for k, v := range st.Fields {
				g.Fields[k] = v
			}
			if st.PagePath != "" && !g.pageSeen[st.PagePath] {
				g.pageSeen[st.PagePath], g.Pages = true, append(g.Pages, st.PagePath)
			}
		}
		g.timedSteps = nil
	}
	pageSummaries := make([]dto.FormSubmissionPageSummary, 0, len(pageMap))
	for _, agg := range pageMap {
		pageSummaries = append(pageSummaries, dto.FormSubmissionPageSummary{PagePath: agg.path, PageTitle: agg.title, Submissions: agg.count, Targets: len(agg.targets), FieldKeys: sortedBoolKeys(agg.fields)})
	}
	slices.SortFunc(pageSummaries, func(a, b dto.FormSubmissionPageSummary) int {
		return cmp.Or(cmp.Compare(pageMap[a.PagePath].order, pageMap[b.PagePath].order), cmp.Compare(a.PagePath, b.PagePath))
	})
	needle, kept := strings.ToLower(strings.TrimSpace(search)), make([]*formRow, 0, len(groups))
	for _, g := range groups {
		if needle != "" && !matchesForm(needle, g.Fields, g.Email, g.DisplayName) && !slices.ContainsFunc(g.Steps, func(st dto.FormSubmissionStep) bool {
			return matchesForm(needle, st.Fields, st.PagePath, st.PageTitle, st.IP, st.Location, st.UserAgent)
		}) {
			continue
		}
		g.SubmissionCount = len(g.Steps)
		if len(g.Pages) == 1 {
			g.PagePath = g.Pages[0]
			for _, st := range g.Steps {
				if st.PagePath == g.PagePath && st.PageTitle != "" {
					g.PageTitle = st.PageTitle
					break
				}
			}
		}
		kept = append(kept, g)
	}
	slices.SortFunc(kept, func(a, b *formRow) int {
		return cmp.Or(b.rawAt.Time.Compare(a.rawAt.Time), cmp.Compare(a.Email, b.Email), cmp.Compare(b.EventID, a.EventID))
	})
	out := make([]dto.FormSubmissionRow, len(kept))
	for i, g := range kept {
		out[i] = g.FormSubmissionRow
	}
	return out, sortedBoolKeys(fieldSet), pageSummaries, nil
}

func matchesForm(needle string, fields map[string]string, vals ...string) bool {
	if slices.ContainsFunc(vals, func(v string) bool { return v != "" && strings.Contains(strings.ToLower(v), needle) }) {
		return true
	}
	for k, v := range fields {
		if strings.Contains(strings.ToLower(k), needle) || strings.Contains(strings.ToLower(v), needle) {
			return true
		}
	}
	return false
}

func (h *Handler) enrichFormSubmissionsGeo(rows []dto.FormSubmissionRow) {
	if len(rows) == 0 {
		return
	}
	ipCache := make(map[string]geoip.Location, len(rows))
	lookup := func(ip string) geoip.Location {
		if ip == "" {
			return geoip.Location{}
		}
		if loc, ok := ipCache[ip]; ok {
			return loc
		}
		loc := h.geoip.Lookup(ip)
		ipCache[ip] = loc
		return loc
	}
	for i := range rows {
		r := &rows[i]
		if r.IP != "" && r.Location == "" && r.Country == "" {
			loc := lookup(r.IP)
			r.Country, r.Province, r.City, r.District, r.ISP, r.Location = loc.Country, loc.Province, loc.City, loc.District, loc.ISP, loc.Display
		}
		for j := range r.Steps {
			st := &r.Steps[j]
			if st.IP != "" && st.Location == "" && st.Country == "" {
				loc := lookup(st.IP)
				st.Country, st.Province, st.City, st.District, st.ISP, st.Location = loc.Country, loc.Province, loc.City, loc.District, loc.ISP, loc.Display
			}
		}
	}
}

func (h *Handler) FormSubmissions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	mode := normalizeFormMode(q.Get("mode"))
	paged := q.Get("page") != "" || q.Get("page_size") != ""
	rows, fieldKeys, pages, err := h.collectFormSubmissions(r.Context(), r.PathValue("id"), q.Get("q"), mode, q.Get("page_path"), !paged)
	if failInt(w, r, "submissions failed", err) {
		return
	}
	total, page, pageSize := len(rows), 1, len(rows)
	if paged {
		page, pageSize = shared.PageParams(r)
		start := (page - 1) * pageSize
		rows = tern(start >= total, []dto.FormSubmissionRow{}, rows[min(start, total):min(start+pageSize, total)])
		h.enrichFormSubmissionsGeo(rows)
	}
	response.WriteJSON(w, http.StatusOK, dto.FormSubmissionsResponse{Submissions: rows, Total: total, Page: page, PageSize: pageSize, FieldKeys: fieldKeys, Pages: pages, Mode: mode})
}

func (h *Handler) ExportFormSubmissions(w http.ResponseWriter, r *http.Request) {
	withExport(w, r, func() {
		ctx, q := r.Context(), r.URL.Query()
		mode, pageFilter := normalizeFormMode(q.Get("mode")), q.Get("page_path")
		rows, fieldKeys, pages, err := h.collectFormSubmissions(ctx, r.PathValue("id"), q.Get("q"), mode, pageFilter, true)
		if failInt(w, r, "submissions export failed", err) {
			return
		}
		includePageCol := mode == "entry" || len(pages) > 1 || strings.TrimSpace(pageFilter) != ""
		headers := translateCols(ctx, "export.col_email", "export.col_display_name")
		if includePageCol {
			headers = append(headers, i18n.T(ctx, "export.col_page"))
		}
		headers = append(append(headers, translateCols(ctx, "export.col_time", "export.col_ip", "export.col_location", "export.col_user_agent")...), fieldKeys...)
		response.ExportCSV(w, fmt.Sprintf("form_submissions_%s.csv", util.Now().Format("20060102_150405")), headers, func(write func(...string)) error {
			for _, row := range rows {
				cols := append(make([]string, 0, len(headers)), row.Email, row.DisplayName)
				if includePageCol {
					cols = append(cols, tern(row.PageTitle != "" && row.PagePath != "", row.PageTitle+" ("+row.PagePath+")", cmp.Or(row.PagePath, strings.Join(row.Pages, ", "))))
				}
				cols = append(cols, row.SubmittedAt, row.IP, row.Location, row.UserAgent)
				for _, k := range fieldKeys {
					cols = append(cols, row.Fields[k])
				}
				write(cols...)
			}
			return nil
		})
		h.auditLog(r, "campaign_submissions_exported", r.PathValue("id"), fmt.Sprintf(`{"count":%d,"mode":%q,"page_path":%q}`, len(rows), mode, pageFilter))
	})
}
