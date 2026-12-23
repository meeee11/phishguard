package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"fishtool/internal/doctime"
	domaincampaign "fishtool/internal/domain/campaign"
	domainsite "fishtool/internal/domain/site"
	"fishtool/internal/secret"
	"fishtool/internal/store"
)

type (
	SiteService  = domainsite.SiteService
	SiteVisitLog = domainsite.SiteVisitLog
)

const (
	siteServiceColumns      = `id, name, bind_addr, port, serving_mode, scheme, scenario_id, track_behaviors, public_url, favicon_asset_id, status, config_json, cf_tunnel_token_enc, request_count, submission_count, created_at, updated_at`
	dashboardSiteCap        = 8
	SiteTimelineFilterVisit = "visit"
)

var (
	SiteTimelineEventExclusions = []string{"page_visited", "page_heartbeat", "page_left", "input_focused", "input_blurred"}
	allCampaignEventTypes = []string{
		"email_sent", "email_failed", "email_opened", "link_clicked", "qr_scanned",
		"page_visited", "page_heartbeat", "input_focused", "input_blurred", "page_left", "input_typed",
		"button_clicked", "page_link_clicked", "file_downloaded", "form_submitted", "education_opened",
		"flow_completed", "payload_executed",
	}
)

func scanSiteService(r rowScanner) (SiteService, error) {
	var ss SiteService
	var cfgJSON, cfTokenEnc string
	if err := r.Scan(&ss.ID, &ss.Name, &ss.BindAddr, &ss.Port, &ss.ServingMode, &ss.Scheme,
		&ss.ScenarioID, &ss.TrackBehaviors, &ss.PublicURL, &ss.FaviconAssetID, &ss.Status, &cfgJSON, &cfTokenEnc, &ss.Requests, &ss.Submissions, &ss.CreatedAt, &ss.UpdatedAt); err != nil {
		return ss, err
	}
	cfg, err := decodeSiteConfig(ss.ID, cfgJSON)
	if err != nil {
		return ss, err
	}
	ss.Config = cfg
	ss.HasCFTunnelToken = strings.TrimSpace(cfTokenEnc) != ""
	return ss, nil
}
func (s *Store) hydrateSiteServices(ctx context.Context, list []SiteService) error {
	// request_count and submission_count are materialized columns on site_services,
	// so hydration only attaches hostnames & scenario names with zero log/event scans.
	return s.hydrateSiteServiceMeta(ctx, list)
}
func (s *Store) ListSiteServices(ctx context.Context, search string, page, pageSize int) ([]SiteService, int, error) {
	var w whereBuilder
	w.like(search, "name")
	return s.listSiteServices(ctx, &w, page, pageSize)
}

// SearchSiteServices performs a lightweight metadata search over site services
// without running visit-log or form-submission usage aggregations.
func (s *Store) SearchSiteServices(ctx context.Context, search string, limit int) ([]SiteService, error) {
	var w whereBuilder
	w.like(search, "name", "public_url")
	args := append(append([]any{}, w.args...), defaultLimit(limit, 8))
	list, err := queryAll(ctx, s.reader(ctx),
		`SELECT id, name, bind_addr, port, public_url, status FROM site_services`+w.sql()+` ORDER BY created_at DESC, rowid DESC LIMIT ?`,
		args, func(r rowScanner) (SiteService, error) {
			var ss SiteService
			return ss, r.Scan(&ss.ID, &ss.Name, &ss.BindAddr, &ss.Port, &ss.PublicURL, &ss.Status)
		})
	return list, wrapErr("search site services", err)
}
func (s *Store) ListSiteServicesByRuntime(ctx context.Context, search, runtimeStatus string, runningIDs []string, page, pageSize int) ([]SiteService, int, error) {
	var w whereBuilder
	w.like(search, "name")
	switch runtimeStatus {
	case "running":
		if len(runningIDs) == 0 {
			return []SiteService{}, 0, nil
		}
		w.in("id", runningIDs)
	case "stopped":
		if len(runningIDs) > 0 {
			w.add(`id NOT IN (`+placeholders(len(runningIDs))+`)`, toAnySlice(runningIDs)...)
		}
	}
	return s.listSiteServices(ctx, &w, page, pageSize)
}
func (s *Store) listSiteServices(ctx context.Context, w *whereBuilder, page, pageSize int) ([]SiteService, int, error) {
	if sid := store.ScenarioFilterFromContext(ctx); sid != "" {
		ids, err := siteIDsUsingScenario(ctx, s.reader(ctx), sid)
		if err != nil {
			return nil, 0, fmt.Errorf("filter sites by scenario: %w", err)
		}
		if len(ids) == 0 {
			return []SiteService{}, 0, nil
		}
		w.in("id", ids)
	}
	where := w.sql()
	orderBy := resolveOrderBy(ctx, map[string]string{"name": "name", "port": "port", "status": "status", "created_at": "created_at", "updated_at": "updated_at"}, "rowid", "created_at DESC, rowid DESC")
	list, total, err := listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM site_services`+where, `SELECT `+siteServiceColumns+` FROM site_services`+where+` ORDER BY `+orderBy, w.args, page, pageSize, scanSiteService)
	if err != nil {
		return nil, 0, err
	}
	return list, total, s.hydrateSiteServices(ctx, list)
}
func (s *Store) GetSiteDashboardSummary(ctx context.Context) (SiteDashboardSummary, error) {
	var total, runningTotal int
	if err := s.cachedQueryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN status = 'running' THEN 1 ELSE 0 END), 0) FROM site_services`).Scan(&total, &runningTotal); err != nil {
		return SiteDashboardSummary{}, fmt.Errorf("site dashboard summary: count: %w", err)
	}
	running, err := queryAllCached(ctx, s, `SELECT `+siteServiceColumns+` FROM site_services WHERE status = 'running' ORDER BY updated_at DESC LIMIT ?`, []any{dashboardSiteCap}, scanSiteService)
	if err != nil {
		return SiteDashboardSummary{}, fmt.Errorf("site dashboard summary: running: %w", err)
	}
	recent, err := queryAllCached(ctx, s, `SELECT `+siteServiceColumns+` FROM site_services ORDER BY updated_at DESC, rowid DESC LIMIT ?`, []any{dashboardSiteCap}, scanSiteService)
	if err != nil {
		return SiteDashboardSummary{}, fmt.Errorf("site dashboard summary: recent: %w", err)
	}
	combined := append(append(make([]SiteService, 0, len(recent)+len(running)), recent...), running...)
	if err := s.hydrateSiteServices(ctx, combined); err != nil {
		return SiteDashboardSummary{}, err
	}
	copy(recent, combined[:len(recent)])
	copy(running, combined[len(recent):])
	return SiteDashboardSummary{Total: total, RunningTotal: runningTotal, Running: running, Recent: recent}, nil
}
func (s *Store) SiteTrackBehaviors(ctx context.Context, id string) (string, error) {
	return queryScalar[string](ctx, s.cached(), `SELECT track_behaviors FROM site_services WHERE id = ?`, id)
}
func (s *Store) PruneSiteVisitLogs(ctx context.Context, before doctime.Instant, limit int) (int64, error) {
	n, err := execAffected(ctx, s.executor(ctx), `DELETE FROM site_visit_logs WHERE id IN (SELECT id FROM site_visit_logs WHERE created_at < ? LIMIT ?)`, before, limit)
	if err == nil && n > 0 {
		_, _ = s.executor(ctx).ExecContext(ctx, `UPDATE site_services SET request_count = (SELECT COUNT(*) FROM site_visit_logs WHERE site_service_id = site_services.id)`)
	}
	return n, wrapErr("prune site visit logs", err)
}
func (s *Store) hydrateSiteServiceMeta(ctx context.Context, list []SiteService) error {
	for _, fn := range []func(context.Context, []SiteService) error{s.attachHostnames, s.attachScenarioNames} {
		if err := fn(ctx, list); err != nil {
			return err
		}
	}
	return nil
}

// GetSiteService returns site metadata (including hostnames & scenario name) without
// running heavy visit-log/submission usage aggregations. Use GetSiteServiceWithStats
// when Requests/Submissions counters are needed for UI display.
func (s *Store) GetSiteService(ctx context.Context, id string) (SiteService, error) {
	ss, err := getOneCached(ctx, s, `SELECT `+siteServiceColumns+` FROM site_services WHERE id = ?`, []any{id}, scanSiteService)
	if err != nil {
		return SiteService{}, wrapErr("get site service", err)
	}
	list := []SiteService{ss}
	return list[0], s.hydrateSiteServiceMeta(ctx, list)
}

func (s *Store) GetSiteServiceWithStats(ctx context.Context, id string) (SiteService, error) {
	// Materialized request_count and submission_count are already scanned by GetSiteService.
	return s.GetSiteService(ctx, id)
}

func (s *Store) resyncSiteSubmissionCount(ctx context.Context, siteID string) {
	if siteID == "" {
		return
	}
	_, _ = s.executor(ctx).ExecContext(ctx, `UPDATE site_services SET submission_count = COALESCE((
		SELECT SUM(t.submit_count) FROM campaigns c
		JOIN campaign_targets t ON t.campaign_id = c.id AND t.status = ?
		WHERE c.site_service_id = site_services.id
	), 0) WHERE id = ?`, string(domaincampaign.DrillCountedTargetState), siteID)
}
func siteTimelineIncludedSQL(ctx context.Context) string {
	excl := make(map[string]struct{}, len(SiteTimelineEventExclusions)+3)
	for _, t := range SiteTimelineEventExclusions {
		excl[t] = struct{}{}
	}
	if store.ExcludeBehaviorsFromContext(ctx) {
		excl["input_typed"], excl["button_clicked"], excl["page_link_clicked"] = struct{}{}, struct{}{}, struct{}{}
	}
	inc := make([]string, 0, len(allCampaignEventTypes))
	for _, t := range allCampaignEventTypes {
		if _, skip := excl[t]; !skip {
			inc = append(inc, t)
		}
	}
	return `('` + strings.Join(inc, `','`) + `')`
}
func isSiteTimelineEventExcluded(ctx context.Context, eventType string) bool {
	for _, ex := range SiteTimelineEventExclusions {
		if ex == eventType {
			return true
		}
	}
	return store.ExcludeBehaviorsFromContext(ctx) && (eventType == "input_typed" || eventType == "button_clicked" || eventType == "page_link_clicked")
}
func (s *Store) listSiteCampaignIDs(ctx context.Context, siteID string) ([]string, error) {
	return queryAllCached(ctx, s, `SELECT id FROM campaigns WHERE site_service_id = ?`, []any{siteID}, scanString)
}
func (s *Store) GetSiteTimeline(ctx context.Context, siteID, target, eventFilter string, page, pageSize int) ([]domainsite.TimelineItem, int, error) {
	exec, target, eventFilter, included := s.reader(ctx), strings.TrimSpace(target), strings.TrimSpace(eventFilter), siteTimelineIncludedSQL(ctx)
	includeVisits := eventFilter == "" || eventFilter == SiteTimelineFilterVisit
	includeEvents := eventFilter != SiteTimelineFilterVisit && (eventFilter == "" || !isSiteTimelineEventExcluded(ctx, eventFilter))
	if !includeVisits && !includeEvents {
		return []domainsite.TimelineItem{}, 0, nil
	}
	var siteCampaignIDs []string
	if includeEvents {
		var err error
		if siteCampaignIDs, err = s.listSiteCampaignIDs(ctx, siteID); err != nil {
			return nil, 0, fmt.Errorf("site timeline campaigns: %w", err)
		}
		if len(siteCampaignIDs) == 0 {
			if includeEvents = false; !includeVisits {
				return []domainsite.TimelineItem{}, 0, nil
			}
		}
	}
	visitWhere, visitArgs := ` WHERE vl.site_service_id = ?`, []any{siteID}
	if target != "" {
		visitWhere, visitArgs = visitWhere+` AND (vl.person_id = ? OR vl.target_email = ?)`, append(visitArgs, target, target)
	}
	limit, offset, paged := pageLimitOffset(page, pageSize)
	evTypeSQL, evTypeArgs := ` AND e.event_type IN `+included, []any(nil)
	if eventFilter != "" {
		evTypeSQL, evTypeArgs = ` AND e.event_type = ?`, []any{eventFilter}
	}
	var eventWhere string
	var eventArgs []any
	if includeEvents {
		eventWhere = ` WHERE e.campaign_id IN (` + placeholders(len(siteCampaignIDs)) + `) AND t.status = 'active'` + evTypeSQL
		eventArgs = append(append([]any{}, toAnySlice(siteCampaignIDs)...), evTypeArgs...)
		if target != "" {
			eventWhere, eventArgs = eventWhere+` AND (t.person_id = ? OR t.address = ?)`, append(eventArgs, target, target)
		}
	}
	total := 0
	if paged {
		var countParts []string
		var countArgs []any
		if includeVisits {
			countParts, countArgs = append(countParts, `(SELECT COUNT(*) FROM site_visit_logs vl`+visitWhere+`)`), append(countArgs, visitArgs...)
		}
		if includeEvents {
			countParts, countArgs = append(countParts, `(SELECT COUNT(*) FROM campaign_events e JOIN campaign_targets t ON t.id = e.target_id`+eventWhere+`)`), append(countArgs, eventArgs...)
		}
		var err error
		if total, err = queryCount(ctx, exec, `SELECT `+strings.Join(countParts, ` + `), countArgs...); err != nil {
			return nil, 0, fmt.Errorf("site timeline count: %w", err)
		}
		if total == 0 || offset >= total {
			return []domainsite.TimelineItem{}, total, nil
		}
	}
	topK := limit + offset
	if paged && target == "" && topK > 0 && topK <= 1000 && len(siteCampaignIDs) <= 20 {
		return s.streamSiteTimelinePage(ctx, siteID, eventFilter, included, siteCampaignIDs, includeVisits, includeEvents, offset, limit, topK, total)
	}
	visitSelect := `SELECT vl.id AS row_id, vl.created_at, 'visit' AS src, '' AS event_type, vl.path, vl.target_email AS email, vl.ip, vl.user_agent, vl.referer, vl.tracked, vl.method, vl.status, vl.duration_ms, vl.bytes, vl.host, vl.xff, '' AS metadata_json FROM site_visit_logs vl` + visitWhere
	eventSelect := `SELECT e.id AS row_id, e.created_at, 'event' AS src, e.event_type, e.path AS path, COALESCE(t.address, '') AS email, COALESCE(e.ip, '') AS ip, COALESCE(e.user_agent, '') AS user_agent, COALESCE(e.referer, '') AS referer, 1 AS tracked, '' AS method, 0 AS status, 0 AS duration_ms, 0 AS bytes, '' AS host, '' AS xff, COALESCE(e.metadata_json, '') AS metadata_json FROM campaign_events e JOIN campaign_targets t ON t.id = e.target_id` + eventWhere
	const outerCols = `SELECT created_at, src, event_type, path, email, ip, user_agent, referer, tracked, method, status, duration_ms, bytes, host, xff, metadata_json FROM (`
	var rows *sql.Rows
	var err error
	if includeVisits && !includeEvents {
		rows, _, err = queryPage(ctx, exec, outerCols+visitSelect+`) ORDER BY created_at DESC, row_id DESC`, visitArgs, page, pageSize)
	} else {
		var arms []string
		var qArgs []any
		addArm := func(sel, ord string, a []any) {
			if paged {
				arms, qArgs = append(arms, `SELECT * FROM (`+sel+` ORDER BY `+ord+` DESC LIMIT ?)`), append(append(qArgs, a...), topK)
			} else {
				arms, qArgs = append(arms, sel), append(qArgs, a...)
			}
		}
		if includeVisits {
			addArm(visitSelect, `vl.created_at DESC, vl.id`, visitArgs)
		}
		if includeEvents {
			addArm(eventSelect, `e.created_at DESC, e.id`, eventArgs)
		}
		q := outerCols + strings.Join(arms, ` UNION ALL `) + `) ORDER BY created_at DESC, row_id DESC`
		if paged {
			rows, err = exec.QueryContext(ctx, q+` LIMIT ? OFFSET ?`, append(qArgs, limit, offset)...)
		} else {
			rows, err = exec.QueryContext(ctx, q, qArgs...)
		}
	}
	items, err := scanAll(rows, err, func(r rowScanner) (domainsite.TimelineItem, error) {
		var it domainsite.TimelineItem
		return it, r.Scan(&it.CreatedAt, &it.Source, &it.EventType, &it.Path, &it.Email, &it.IP, &it.UserAgent, &it.Referer, &it.Tracked, &it.Method, &it.Status, &it.DurationMs, &it.Bytes, &it.Host, &it.XFF, &it.MetadataJSON)
	})
	if err != nil {
		return nil, 0, fmt.Errorf("site timeline: %w", err)
	}
	if !paged {
		total = len(items)
	}
	return items, total, nil
}
func (s *Store) streamSiteTimelinePage(ctx context.Context, siteID, eventFilter, included string, siteCampaignIDs []string, includeVisits, includeEvents bool, offset, limit, topK, total int) ([]domainsite.TimelineItem, int, error) {
	type timelineRow struct {
		rowID string
		tsMs  int64
		item  domainsite.TimelineItem
	}
	candidates := make([]timelineRow, 0, min(topK*(1+len(siteCampaignIDs)), 512))
	streamInto := func(rows *sql.Rows, qerr error, scan func(*sql.Rows) (timelineRow, error)) error {
		if qerr != nil {
			return qerr
		}
		defer rows.Close()
		kept, boundaryMs := 0, int64(0)
		for rows.Next() {
			r, err := scan(rows)
			if err != nil {
				return err
			}
			if kept >= topK && r.tsMs != boundaryMs {
				break
			}
			candidates = append(candidates, r)
			if kept++; kept == topK {
				boundaryMs = r.tsMs
			}
		}
		return rows.Err()
	}
	fetchCap := max(topK+64, topK*2)
	if includeVisits {
		vRows, err := s.cachedQuery(ctx, `SELECT vl.id, vl.created_at, vl.path, vl.target_email, vl.ip, vl.user_agent, vl.referer, vl.tracked, vl.method, vl.status, vl.duration_ms, vl.bytes, vl.host, vl.xff FROM site_visit_logs vl INDEXED BY idx_site_visit_logs_site WHERE vl.site_service_id = ? ORDER BY vl.created_at DESC LIMIT ?`, siteID, fetchCap)
		if err := streamInto(vRows, err, func(r *sql.Rows) (timelineRow, error) {
			var tr timelineRow
			tr.item.Source = "visit"
			err := r.Scan(&tr.rowID, &tr.item.CreatedAt, &tr.item.Path, &tr.item.Email, &tr.item.IP, &tr.item.UserAgent, &tr.item.Referer, &tr.item.Tracked, &tr.item.Method, &tr.item.Status, &tr.item.DurationMs, &tr.item.Bytes, &tr.item.Host, &tr.item.XFF)
			tr.tsMs, _ = tr.item.CreatedAt.Encode()
			return tr, err
		}); err != nil {
			return nil, 0, fmt.Errorf("site timeline visits: %w", err)
		}
	}
	if includeEvents && len(siteCampaignIDs) > 0 {
		pred := `WHERE e.campaign_id = ? AND +e.event_type IN ` + included
		if eventFilter != "" {
			pred = `WHERE e.campaign_id = ? AND e.event_type = ?`
		}
		armSQL := `SELECT * FROM (SELECT e.id, e.created_at, e.event_type, e.path, COALESCE(t.address, ''), COALESCE(e.ip, ''), COALESCE(e.user_agent, ''), COALESCE(e.referer, ''), COALESCE(e.metadata_json, '') FROM campaign_events e INDEXED BY idx_campaign_events_campaign_created JOIN campaign_targets t ON t.id = e.target_id AND t.status = 'active' ` + pred + ` ORDER BY e.created_at DESC LIMIT ?)`
		arms := make([]string, len(siteCampaignIDs))
		args := make([]any, 0, len(siteCampaignIDs)*3)
		for i, cid := range siteCampaignIDs {
			arms[i] = armSQL
			args = append(args, cid)
			if eventFilter != "" {
				args = append(args, eventFilter)
			}
			args = append(args, fetchCap)
		}
		eRows, qerr := s.reader(ctx).QueryContext(ctx, strings.Join(arms, ` UNION ALL `), args...)
		if qerr != nil {
			return nil, 0, fmt.Errorf("site timeline events: %w", qerr)
		}
		defer eRows.Close()
		for eRows.Next() {
			var tr timelineRow
			tr.item.Source, tr.item.Tracked = "event", true
			if err := eRows.Scan(&tr.rowID, &tr.item.CreatedAt, &tr.item.EventType, &tr.item.Path, &tr.item.Email, &tr.item.IP, &tr.item.UserAgent, &tr.item.Referer, &tr.item.MetadataJSON); err != nil {
				return nil, 0, fmt.Errorf("site timeline events: %w", err)
			}
			tr.tsMs, _ = tr.item.CreatedAt.Encode()
			candidates = append(candidates, tr)
		}
		if err := eRows.Err(); err != nil {
			return nil, 0, fmt.Errorf("site timeline events: %w", err)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].tsMs != candidates[j].tsMs {
			return candidates[i].tsMs > candidates[j].tsMs
		}
		return candidates[i].rowID > candidates[j].rowID
	})
	if offset >= len(candidates) {
		return []domainsite.TimelineItem{}, total, nil
	}
	end := min(offset+limit, len(candidates))
	items := make([]domainsite.TimelineItem, end-offset)
	for i, c := range candidates[offset:end] {
		items[i] = c.item
	}
	return items, total, nil
}
func (s *Store) GetSiteTimelineTargets(ctx context.Context, siteID, eventFilter string) ([]string, error) {
	eventFilter = strings.TrimSpace(eventFilter)
	eventWhere, eventArgs := ` WHERE c.site_service_id = ? AND t.status = 'active' AND e.event_type IN `+siteTimelineIncludedSQL(ctx), []any{siteID}
	wantVisit := eventFilter == "" || eventFilter == SiteTimelineFilterVisit
	wantEvent := eventFilter != SiteTimelineFilterVisit && (eventFilter == "" || !isSiteTimelineEventExcluded(ctx, eventFilter))
	if !wantVisit && !wantEvent {
		return []string{}, nil
	}
	if eventFilter != "" && eventFilter != SiteTimelineFilterVisit {
		eventWhere, eventArgs = ` WHERE c.site_service_id = ? AND t.status = 'active' AND e.event_type = ?`, []any{siteID, eventFilter}
	}
	var arms []string
	var args []any
	if wantVisit {
		arms, args = append(arms, `SELECT target_email AS email FROM site_visit_logs WHERE site_service_id = ? AND target_email != ''`), append(args, siteID)
	}
	if wantEvent {
		arms = append(arms, `SELECT t.address AS email FROM campaign_events e JOIN campaigns c ON c.id = e.campaign_id JOIN campaign_targets t ON t.id = e.target_id`+eventWhere)
		args = append(args, eventArgs...)
	}
	out, err := queryStrings(ctx, s.reader(ctx), `SELECT DISTINCT email FROM (`+strings.Join(arms, ` UNION `)+`) ORDER BY email`, args...)
	return out, wrapErr("site timeline targets", err)
}
func (s *Store) GetSiteStats(ctx context.Context, weekCutoff doctime.Instant) (domainsite.Stats, error) {
	cutoffMs, ok := weekCutoff.Encode()
	if !ok {
		return domainsite.Stats{}, fmt.Errorf("site stats: cutoff %v is not a representable instant", weekCutoff)
	}
	const q = `SELECT (SELECT COUNT(*) FROM site_services), (SELECT COUNT(*) FROM site_services WHERE status = 'running'), (SELECT COUNT(*) FROM site_visit_logs), (SELECT COUNT(*) FROM site_visit_logs WHERE created_at >= ?), COALESCE(sub.total_subs, 0), COALESCE(sub.week_subs, 0)
		FROM (
			SELECT COUNT(*) AS total_subs, SUM(CASE WHEN e.created_at >= ? THEN 1 ELSE 0 END) AS week_subs
			FROM campaign_events e
			JOIN campaigns c ON c.id = e.campaign_id AND c.site_service_id != ''
			JOIN campaign_targets t ON t.id = e.target_id AND t.status = ?
			WHERE e.event_type = 'form_submitted' AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0
		) sub`
	var st domainsite.Stats
	err := s.cachedQueryRow(ctx, q, cutoffMs, cutoffMs, string(domaincampaign.DrillCountedTargetState)).Scan(&st.Total, &st.Running, &st.Requests, &st.RequestsWeek, &st.Submissions, &st.SubmissionsWeek)
	return st, wrapErr("site stats", err)
}
func (s *Store) attachHostnames(ctx context.Context, sites []SiteService) error {
	if len(sites) == 0 {
		return nil
	}
	args := make([]any, len(sites))
	for i := range sites {
		args[i] = sites[i].ID
	}
	bySite, err := queryMultiMap(ctx, s.reader(ctx), `SELECT site_id, hostname FROM site_hostnames WHERE site_id IN (`+placeholders(len(args))+`) ORDER BY is_primary DESC, created_at, hostname`, args...)
	if err != nil {
		return fmt.Errorf("list site hostnames: %w", err)
	}
	for i := range sites {
		sites[i].Hostnames = bySite[sites[i].ID]
	}
	return nil
}
func (s *Store) attachScenarioNames(ctx context.Context, sites []SiteService) error {
	raw := make([]string, len(sites))
	for i := range sites {
		raw[i] = sites[i].ScenarioID
	}
	ids := uniqueNonEmpty(raw)
	if len(ids) == 0 {
		return nil
	}
	names, err := queryMap[string, string](ctx, s.reader(ctx), `SELECT id, name FROM scenarios WHERE id IN (`+placeholders(len(ids))+`)`, toAnySlice(ids)...)
	if err != nil {
		return fmt.Errorf("list site scenario names: %w", err)
	}
	for i := range sites {
		if n, ok := names[sites[i].ScenarioID]; ok {
			sites[i].ScenarioName = n
		}
	}
	return nil
}
func normalizeSiteService(ss *SiteService, normalizeHosts bool) {
	ss.ServingMode = defaultStr(ss.ServingMode, string(domainsite.ServingModePort))
	if ss.Scheme == "" {
		ss.Scheme = string(domainsite.SchemeHTTP)
		if ss.ServingMode == string(domainsite.ServingModeDomain) {
			ss.Scheme = string(domainsite.SchemeHTTPS)
		}
	}
	if ss.ServingMode != string(domainsite.ServingModeDomain) {
		ss.Hostnames = nil
	} else if normalizeHosts {
		ss.Hostnames = domainsite.NormalizeHostnames(ss.Hostnames)
	}
	ss.Config.Normalize()
	if ss.Config.IsDefault() {
		ss.Config = domainsite.Config{}
	}
}
func saveSiteHostnames(ctx context.Context, exec sqlExecutor, ss SiteService, now doctime.Instant) error {
	for i, h := range ss.Hostnames {
		id, err := secret.Token(128)
		if err != nil {
			return err
		}
		if err := execOp(ctx, exec, "insert hostname "+h, `INSERT INTO site_hostnames (id, site_id, hostname, is_primary, created_at) VALUES (?, ?, ?, ?, ?)`, id, ss.ID, h, boolToInt(i == 0), now); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) CreateSiteService(ctx context.Context, ss SiteService) (SiteService, error) {
	id, err := secret.Token(128)
	if err != nil {
		return SiteService{}, err
	}
	now := doctime.Now()
	ss.ID, ss.CreatedAt, ss.UpdatedAt, ss.Status, ss.BindAddr = id, now, now, defaultStr(ss.Status, "stopped"), defaultStr(ss.BindAddr, "127.0.0.1")
	normalizeSiteService(&ss, true)
	cfgJSON, err := encodeSiteConfig(ss.Config)
	if err != nil {
		return SiteService{}, err
	}
	err = RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		if err := execOp(ctx, exec, "create site service",
			`INSERT INTO site_services (`+siteServiceColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', 0, 0, ?, ?)`,
			ss.ID, ss.Name, ss.BindAddr, ss.Port, ss.ServingMode, ss.Scheme, ss.ScenarioID, ss.TrackBehaviors, ss.PublicURL, ss.FaviconAssetID, ss.Status, cfgJSON, ss.CreatedAt, ss.UpdatedAt); err != nil {
			return err
		}
		if err := syncSiteScenarioBindingsTx(ctx, exec, ss.ID, ss.ScenarioID, ss.Config); err != nil {
			return err
		}
		return saveSiteHostnames(ctx, exec, ss, now)
	})
	if err != nil {
		return SiteService{}, err
	}
	return ss, nil
}
func (s *Store) UpdateSiteService(ctx context.Context, ss SiteService) (SiteService, error) {
	now := doctime.Now()
	ss.UpdatedAt = now
	normalizeSiteService(&ss, false)
	cfgJSON, err := encodeSiteConfig(ss.Config)
	if err != nil {
		return SiteService{}, err
	}
	err = RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		if err := execMustAffect(ctx, exec,
			`UPDATE site_services SET name=?, bind_addr=?, port=?, serving_mode=?, scheme=?, scenario_id=?, track_behaviors=?, public_url=?, status=?, config_json=?, updated_at=? WHERE id=?`,
			ss.Name, ss.BindAddr, ss.Port, ss.ServingMode, ss.Scheme, ss.ScenarioID, ss.TrackBehaviors, ss.PublicURL, ss.Status, cfgJSON, ss.UpdatedAt, ss.ID); err != nil {
			return wrapErr("update site service", err)
		}
		if err := execOp(ctx, exec, "clear site hostnames", `DELETE FROM site_hostnames WHERE site_id = ?`, ss.ID); err != nil {
			return err
		}
		if err := syncSiteScenarioBindingsTx(ctx, exec, ss.ID, ss.ScenarioID, ss.Config); err != nil {
			return err
		}
		return saveSiteHostnames(ctx, exec, ss, now)
	})
	if err != nil {
		return SiteService{}, err
	}
	return ss, nil
}
func (s *Store) SetSiteServiceStatus(ctx context.Context, id, status string) error {
	return execOp(ctx, s.executor(ctx), "set site status", `UPDATE site_services SET status = ?, updated_at = ? WHERE id = ?`, status, doctime.Now(), id)
}
func (s *Store) ResetRunningSiteStatuses(ctx context.Context) (int, error) {
	n, err := execAffected(ctx, s.executor(ctx), `UPDATE site_services SET status = 'stopped', updated_at = ? WHERE status = 'running'`, doctime.Now())
	return int(n), wrapErr("reset running site statuses", err)
}
func syncSiteScenarioBindingsTx(ctx context.Context, exec sqlExecutor, siteID, primaryScenarioID string, cfg domainsite.Config) error {
	if _, err := exec.ExecContext(ctx, `DELETE FROM site_scenario_bindings WHERE site_id = ?`, siteID); err != nil {
		return fmt.Errorf("clear site scenario bindings: %w", err)
	}
	if sid := strings.TrimSpace(primaryScenarioID); sid != "" {
		if _, err := exec.ExecContext(ctx, `INSERT OR REPLACE INTO site_scenario_bindings (site_id, path_prefix, scenario_id) VALUES (?, '', ?)`, siteID, sid); err != nil {
			return fmt.Errorf("insert root site scenario binding: %w", err)
		}
	}
	for _, m := range cfg.Mounts {
		if m.Kind == domainsite.MountKindScenario && strings.TrimSpace(m.ScenarioID) != "" {
			if _, err := exec.ExecContext(ctx, `INSERT OR REPLACE INTO site_scenario_bindings (site_id, path_prefix, scenario_id) VALUES (?, ?, ?)`, siteID, m.PathPrefix, strings.TrimSpace(m.ScenarioID)); err != nil {
				return fmt.Errorf("insert mount site scenario binding: %w", err)
			}
		}
	}
	return nil
}

func (s *Store) DeleteSiteService(ctx context.Context, id string) error {
	return RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		for _, step := range [][2]string{
			{"delete site visit logs", `DELETE FROM site_visit_logs WHERE site_service_id = ?`},
			{"delete site callback captures", `DELETE FROM site_callback_captures WHERE site_service_id = ?`},
			{"unbind campaigns from site", `UPDATE campaigns SET site_service_id = '' WHERE site_service_id = ?`},
		} {
			if err := execOp(ctx, exec, step[0], step[1], id); err != nil {
				return err
			}
		}
		_, err := exec.ExecContext(ctx, `DELETE FROM site_services WHERE id = ?`, id)
		return err
	})
}
func (s *Store) WriteVisitLog(ctx context.Context, log SiteVisitLog) error {
	id, err := secret.OrderedToken()
	if err != nil {
		return fmt.Errorf("generate token: %w", err)
	}
	log.ID = id
	if !log.CreatedAt.Valid() {
		log.CreatedAt = doctime.Now()
	}
	log.CreatedDate = log.CreatedAt.Date()
	if err := execOp(ctx, s.cached(), "write visit log",
		`INSERT INTO site_visit_logs (id, site_service_id, ip, user_agent, referer, path, target_email, person_id, created_at, created_date, method, status, duration_ms, bytes, host, xff, tracked) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		log.ID, log.SiteServiceID, log.IP, log.UserAgent, log.Referer, log.Path, log.TargetEmail, log.PersonID, log.CreatedAt, log.CreatedDate, log.Method, log.Status, log.DurationMs, log.Bytes, log.Host, log.XFF, boolToInt(log.Tracked)); err != nil {
		return err
	}
	if log.SiteServiceID != "" {
		_, _ = s.cachedExec(ctx, `UPDATE site_services SET request_count = request_count + 1 WHERE id = ?`, log.SiteServiceID)
	}
	return nil
}
func (s *Store) ListVisitLogs(ctx context.Context, siteServiceID string, page, pageSize int) ([]SiteVisitLog, int, error) {
	f := store.VisitLogFilterFromContext(ctx)
	var w whereBuilder
	w.add(`site_service_id = ?`, siteServiceID)
	w.like(f.Query, "path", "ip", "target_email", "user_agent", "host")
	w.eq("UPPER(method)", strings.ToUpper(strings.TrimSpace(f.Method)))
	if f.Status > 0 {
		if f.Status <= 5 {
			w.add(`status >= ? AND status < ?`, f.Status*100, (f.Status+1)*100)
		} else {
			w.add(`status = ?`, f.Status)
		}
	}
	where := w.sql()
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM site_visit_logs`+where,
		`SELECT id, site_service_id, ip, user_agent, referer, path, target_email, person_id, created_at, created_date, method, status, duration_ms, bytes, host, xff, tracked FROM site_visit_logs`+where+` ORDER BY created_at DESC, rowid DESC`,
		w.args, page, pageSize, func(r rowScanner) (SiteVisitLog, error) {
			var l SiteVisitLog
			return l, r.Scan(&l.ID, &l.SiteServiceID, &l.IP, &l.UserAgent, &l.Referer, &l.Path, &l.TargetEmail, &l.PersonID, &l.CreatedAt, &l.CreatedDate, &l.Method, &l.Status, &l.DurationMs, &l.Bytes, &l.Host, &l.XFF, &l.Tracked)
		})
}
