package sqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"fishtool/internal/doctime"
	domaincampaign "fishtool/internal/domain/campaign"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/store"
)

type TargetStats = domaintracking.TargetStats
type PageLinkStat = domaintracking.PageLinkStat
type CampaignFunnel = domaintracking.CampaignFunnel
type StatsStage = string

const (
	allTargetSendStatusesSQL = `('pending','claimed','sent','failed')`

	targetFunnelCountsSQL = `COUNT(*),
		COALESCE(SUM(CASE WHEN send_status='pending' AND status='active' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN send_status='sent' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN send_status='failed' THEN 1 ELSE 0 END), 0)`

	targetMaterializedFunnelSQL = `COUNT(*),
		COALESCE(SUM(CASE WHEN send_status='pending' AND status='active' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN send_status='sent' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN send_status='failed' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN first_opened_at IS NOT NULL THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN first_clicked_at IS NOT NULL THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN first_qr_at IS NOT NULL THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN first_interacted_at IS NOT NULL THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN first_downloaded_at IS NOT NULL THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN first_submitted_at IS NOT NULL THEN 1 ELSE 0 END), 0)`

	StatsStageSent       StatsStage = "sent"
	StatsStageOpened     StatsStage = "opened"
	StatsStageClicked    StatsStage = "clicked"
	StatsStageInteracted StatsStage = "interacted"
	StatsStagePageLinked StatsStage = "page_linked"
	StatsStageDownloaded StatsStage = "downloaded"
	StatsStageSubmitted  StatsStage = "submitted"
)

var statsStageColCond = map[StatsStage]string{
	StatsStageSent:       `(sent_count > 0 OR first_sent_at IS NOT NULL)`,
	StatsStageOpened:     `first_opened_at IS NOT NULL`,
	StatsStageClicked:    `first_clicked_at IS NOT NULL`,
	StatsStageInteracted: `first_interacted_at IS NOT NULL`,
	StatsStagePageLinked: `page_link_count > 0`,
	StatsStageDownloaded: `first_downloaded_at IS NOT NULL`,
	StatsStageSubmitted:  `first_submitted_at IS NOT NULL`,
}

func ValidStatsStage(stage string) bool {
	_, ok := statsStageColCond[StatsStage(stage)]
	return ok || stage == ""
}

func (s *Store) GetCampaignFunnel(ctx context.Context, campaignID string) (CampaignFunnel, error) {
	countedState := string(domaincampaign.DrillCountedTargetState)
	var f CampaignFunnel
	var archivedAt doctime.Instant
	var summary string
	isArchived := s.cachedQueryRow(ctx, `SELECT archived_at, archive_summary FROM campaigns WHERE id = ?`, campaignID).Scan(&archivedAt, &summary) == nil && archivedAt.Valid() && summary != ""

	if err := s.cachedQueryRow(ctx, `SELECT `+targetMaterializedFunnelSQL+` FROM campaign_targets
		WHERE campaign_id = ? AND status = ?`,
		campaignID, countedState).Scan(
		&f.TargetTotal, &f.Pending, &f.Sent, &f.Failed,
		&f.Opened, &f.Clicked, &f.QRScanned, &f.Interacted, &f.Downloaded, &f.Submitted,
	); err != nil {
		return CampaignFunnel{}, wrapErr("get funnel target counts", err)
	}
	if isArchived {
		overlayArchivedFunnel(&f, summary)
	}
	computeFunnelRates(&f)
	return f, nil
}

func (s *Store) GetCampaignFunnels(ctx context.Context, campaignIDs []string) (map[string]CampaignFunnel, error) {
	unique, result := make([]string, 0, len(campaignIDs)), make(map[string]CampaignFunnel, len(campaignIDs))
	for _, id := range campaignIDs {
		if _, ok := result[id]; id != "" && !ok {
			result[id], unique = CampaignFunnel{}, append(unique, id)
		}
	}
	if len(unique) == 0 {
		return result, nil
	}
	exec, inPh, countedState, idArgs := s.reader(ctx), placeholders(len(unique)), string(domaincampaign.DrillCountedTargetState), toAnySlice(unique)
	if err := forEachRow(ctx, exec, `SELECT campaign_id, `+targetMaterializedFunnelSQL+` FROM campaign_targets
		WHERE campaign_id IN (`+inPh+`) AND status = ? GROUP BY campaign_id`,
		append(append([]any{}, idArgs...), countedState), func(r rowScanner) error {
			var cid string
			var f CampaignFunnel
			if err := r.Scan(&cid, &f.TargetTotal, &f.Pending, &f.Sent, &f.Failed,
				&f.Opened, &f.Clicked, &f.QRScanned, &f.Interacted, &f.Downloaded, &f.Submitted); err != nil {
				return err
			}
			result[cid] = f
			return nil
		}); err != nil {
		return nil, wrapErr("get batch funnel target counts", err)
	}
	var zeroIDs []string
	for _, cid := range unique {
		f := result[cid]
		if f.Opened == 0 && f.Clicked == 0 && f.QRScanned == 0 && f.Interacted == 0 && f.Downloaded == 0 && f.Submitted == 0 {
			zeroIDs = append(zeroIDs, cid)
		}
	}
	if len(zeroIDs) > 0 {
		_ = forEachRow(ctx, exec, `SELECT id, archive_summary FROM campaigns WHERE id IN (`+placeholders(len(zeroIDs))+`) AND archived_at IS NOT NULL AND archive_summary != ''`, toAnySlice(zeroIDs), func(r rowScanner) error {
			var cid, summary string
			if err := r.Scan(&cid, &summary); err != nil {
				return err
			}
			f := result[cid]
			overlayArchivedFunnel(&f, summary)
			result[cid] = f
			return nil
		})
	}
	for cid, f := range result {
		computeFunnelRates(&f)
		result[cid] = f
	}
	return result, nil
}

func overlayArchivedFunnel(f *CampaignFunnel, summaryJSON string) {
	if f == nil || strings.TrimSpace(summaryJSON) == "" {
		return
	}
	var counts map[string]int
	if json.Unmarshal([]byte(summaryJSON), &counts) != nil {
		return
	}
	if v, ok := counts["funnel_opened"]; ok {
		f.Opened = v
	}
	if v, ok := counts["funnel_clicked"]; ok {
		f.Clicked = v
	}
	if v, ok := counts["funnel_qr_scanned"]; ok {
		f.QRScanned = v
	}
	if v, ok := counts["funnel_interacted"]; ok {
		f.Interacted = v
	}
	if v, ok := counts["funnel_downloaded"]; ok {
		f.Downloaded = v
	}
	if v, ok := counts["funnel_submitted"]; ok {
		f.Submitted = v
	}
	if f.Sent == 0 {
		if v, ok := counts["funnel_sent"]; ok {
			f.Sent = v
		}
	}
	if f.TargetTotal == 0 {
		if v, ok := counts["funnel_target_total"]; ok {
			f.TargetTotal = v
		}
	}
}

func (s *Store) GetWorkspaceFunnel(ctx context.Context) (CampaignFunnel, error) {
	countedState := string(domaincampaign.DrillCountedTargetState)
	var f CampaignFunnel
	if err := s.cachedQueryRow(ctx, `SELECT `+targetMaterializedFunnelSQL+` FROM campaign_targets
		WHERE status = ? AND EXISTS (SELECT 1 FROM campaigns c WHERE c.id = campaign_targets.campaign_id AND c.archived_at IS NULL)`,
		countedState).Scan(
		&f.TargetTotal, &f.Pending, &f.Sent, &f.Failed,
		&f.Opened, &f.Clicked, &f.QRScanned, &f.Interacted, &f.Downloaded, &f.Submitted,
	); err != nil {
		return CampaignFunnel{}, wrapErr("get funnel target counts", err)
	}
	computeFunnelRates(&f)
	return f, nil
}

func computeFunnelRates(f *CampaignFunnel) {
	if f.TargetTotal > 0 {
		f.DeliveryRate = roundedPercent(f.Sent, f.TargetTotal)
	}
	if f.Sent > 0 {
		f.OpenRate, f.ClickRate = roundedPercent(f.Opened, f.Sent), roundedPercent(f.Clicked, f.Sent)
		f.DownloadRate, f.SubmitRate = roundedPercent(f.Downloaded, f.Sent), roundedPercent(f.Submitted, f.Sent)
	}
}

func roundedPercent(n, d int) int {
	if d <= 0 {
		return 0
	}
	return int(float64(n)/float64(d)*100 + 0.5)
}

func statsStageCond(stage StatsStage) (string, error) {
	cond, ok := statsStageColCond[stage]
	if !ok {
		return "", fmt.Errorf("unknown stats stage %q", stage)
	}
	return cond, nil
}

func (s *Store) GetCampaignStats(ctx context.Context, campaignID string, search string, stage StatsStage, page, pageSize int) ([]TargetStats, int, error) {
	exec := s.reader(ctx)
	var w whereBuilder
	w.add(`campaign_id = ?`, campaignID)
	w.add(`status = ?`, string(domaincampaign.DrillCountedTargetState))
	w.like(search, "address", "display_name", "org_path_snapshot")
	if stage != "" {
		cond, err := statsStageCond(stage)
		if err != nil {
			return nil, 0, err
		}
		w.add(cond)
	}
	where := w.sql()
	return listPage(ctx, exec, `SELECT COUNT(*) FROM campaign_targets`+where,
		`SELECT id, address, COALESCE(display_name,''), COALESCE(org_path_snapshot,''),
			sent_count, open_count, click_count, qr_count, fields_touched_count,
			page_link_count, download_count, submit_count,
			last_opened_at, last_clicked_at, last_downloaded_at, last_submitted_at
		FROM campaign_targets`+where+` ORDER BY created_at, rowid`,
		w.args, page, pageSize, func(r rowScanner) (TargetStats, error) {
			var ts TargetStats
			var orgPath string
			if err := r.Scan(&ts.TargetID, &ts.Email, &ts.DisplayName, &orgPath,
				&ts.EmailSent, &ts.EmailOpened, &ts.LinkClicked, &ts.QRScanned, &ts.FieldsTouched,
				&ts.PageLinkClicked, &ts.FileDownloaded, &ts.FormSubmitted,
				&ts.OpenedAt, &ts.ClickedAt, &ts.DownloadedAt, &ts.SubmittedAt); err != nil {
				return TargetStats{}, err
			}
			ts.Company, ts.Department = splitOrgPath(orgPath)
			return ts, nil
		})
}

func (s *Store) CountDirectLinkTargets(ctx context.Context, campaignID string) (int, error) {
	n, err := queryCount(ctx, s.cached(),
		`SELECT COUNT(*) FROM campaign_targets WHERE campaign_id = ? AND status = ? AND click_count > qr_count`,
		campaignID, string(domaincampaign.DrillCountedTargetState))
	return n, wrapErr("count direct link targets", err)
}

type TargetFirstTouchTimes = domaintracking.TargetFirstTouchTimes

func (s *Store) GetCampaignTargetFirstTouchTimes(ctx context.Context, campaignID string) (map[string]TargetFirstTouchTimes, error) {
	const q = `SELECT id, first_opened_at, first_clicked_at, first_interacted_at, first_downloaded_at
		FROM campaign_targets
		WHERE campaign_id = ? AND status = ?
		  AND (first_opened_at IS NOT NULL OR first_clicked_at IS NOT NULL OR first_interacted_at IS NOT NULL OR first_downloaded_at IS NOT NULL)`
	out := make(map[string]TargetFirstTouchTimes)
	err := forEachRow(ctx, s.cached(), q, []any{campaignID, string(domaincampaign.DrillCountedTargetState)}, func(r rowScanner) error {
		var tid string
		var ft TargetFirstTouchTimes
		if err := r.Scan(&tid, &ft.OpenedAt, &ft.ClickedAt, &ft.InteractedAt, &ft.DownloadedAt); err != nil {
			return err
		}
		if tid != "" {
			out[tid] = ft
		}
		return nil
	})
	return out, wrapErr("target first touch times", err)
}

func (s *Store) GetCampaignWarRoomAggregates(ctx context.Context, campaignID string) (store.WarRoomSQLAggregates, error) {
	var out store.WarRoomSQLAggregates
	countedState := string(domaincampaign.DrillCountedTargetState)
	const warRoomAllSignalSQL = `('email_sent','email_opened','link_clicked','qr_scanned','page_link_clicked','file_downloaded','form_submitted','flow_completed','payload_executed')`
	const warRoomNonOpenSignalSQL = `('link_clicked','qr_scanned','page_link_clicked','file_downloaded','form_submitted','flow_completed','payload_executed')`

	// 1. Per-target sent/click/submit timings + payload_executed count directly from materialized campaign_targets.
	const timingSQL = `SELECT first_sent_at, first_clicked_at, first_submitted_at
		FROM campaign_targets
		WHERE campaign_id = ? AND status = ? AND (first_clicked_at IS NOT NULL OR first_submitted_at IS NOT NULL)`
	if err := forEachRow(ctx, s.cached(), timingSQL, []any{campaignID, countedState}, func(r rowScanner) error {
		var row store.WarRoomTargetTiming
		if err := r.Scan(&row.SentAt, &row.FirstClick, &row.FirstSubmit); err != nil {
			return err
		}
		out.TargetTimings = append(out.TargetTimings, row)
		return nil
	}); err != nil {
		return out, wrapErr("war room target timings", err)
	}

	if err := s.cachedQueryRow(ctx,
		`SELECT COUNT(*) FROM campaign_targets WHERE campaign_id = ? AND status = ? AND first_executed_at IS NOT NULL`,
		campaignID, countedState).Scan(&out.PayloadExecuted); err != nil {
		return out, wrapErr("war room payload executed count", err)
	}

	// 2. Scanner-flagged signal count (uses tiny partial index idx_perf_ce_scanner) & Geo IP aggregates (covering idx_perf_ce_geo_ip).
	const sigSQL = `SELECT COUNT(*)
		FROM campaign_events e
		JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = ?
		WHERE e.campaign_id = ? AND e.scanner_suspected = 1 AND e.invalid_token_suspected = 0 AND e.event_type IN ` + warRoomAllSignalSQL
	if err := s.cachedQueryRow(ctx, sigSQL, countedState, campaignID).Scan(&out.ScannerInEvents); err != nil {
		return out, wrapErr("war room scanner signal count", err)
	}

	const ipSQL = `SELECT e.ip, COUNT(*),
		COALESCE(SUM(CASE WHEN e.event_type IN ('link_clicked','qr_scanned') THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN e.event_type = 'form_submitted' THEN 1 ELSE 0 END), 0)
		FROM campaign_events e INDEXED BY idx_perf_ce_geo_ip
		JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = ?
		WHERE e.campaign_id = ? AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0 AND e.ip != '' AND e.event_type IN ` + warRoomNonOpenSignalSQL + `
		GROUP BY e.ip`
	if err := forEachRow(ctx, s.cached(), ipSQL, []any{countedState, campaignID}, func(r rowScanner) error {
		var row store.WarRoomIPStat
		if err := r.Scan(&row.IP, &row.Hits, &row.Clicks, &row.Submits); err != nil {
			return err
		}
		out.IPStats = append(out.IPStats, row)
		return nil
	}); err != nil {
		return out, wrapErr("war room ip stats", err)
	}

	// 3. Latest human User-Agent per active target directly from materialized campaign_targets (zero window sort).
	var err error
	out.NonOpenUAs, err = queryAllCached(ctx, s,
		`SELECT last_ua, COUNT(*) FROM campaign_targets WHERE campaign_id = ? AND status = ? AND last_ua != '' GROUP BY last_ua`,
		[]any{campaignID, countedState}, func(r rowScanner) (store.WarRoomUACount, error) {
			var row store.WarRoomUACount
			return row, r.Scan(&row.UserAgent, &row.Count)
		})
	if err != nil {
		return out, wrapErr("war room non-open UAs", err)
	}
	if len(out.NonOpenUAs) == 0 {
		out.OpenFallbackUAs, err = queryAllCached(ctx, s,
			`SELECT last_open_ua, COUNT(*) FROM campaign_targets WHERE campaign_id = ? AND status = ? AND last_open_ua != '' GROUP BY last_open_ua`,
			[]any{campaignID, countedState}, func(r rowScanner) (store.WarRoomUACount, error) {
				var row store.WarRoomUACount
				return row, r.Scan(&row.UserAgent, &row.Count)
			})
		if err != nil {
			return out, wrapErr("war room open fallback UAs", err)
		}
	}
	return out, nil
}

func (s *Store) GetWarRoomTimelineBuckets(ctx context.Context, campaignID string, startMs, endMs, stepMs int64) ([]store.WarRoomTimelineBucket, error) {
	if stepMs <= 0 || endMs <= startMs {
		return nil, nil
	}
	countedState := string(domaincampaign.DrillCountedTargetState)
	const q = `SELECT ((e.created_at - ?) / ?) AS bucket_idx, e.event_type, COUNT(*)
		FROM campaign_events e
		JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = ?
		WHERE e.campaign_id = ? AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0
		  AND e.created_at >= ? AND e.created_at < ?
		  AND e.event_type IN ('email_sent','email_opened','link_clicked','qr_scanned','form_submitted')
		GROUP BY bucket_idx, e.event_type`
	out, err := queryAllCached(ctx, s, q, []any{startMs, stepMs, countedState, campaignID, startMs, endMs}, func(r rowScanner) (store.WarRoomTimelineBucket, error) {
		var row store.WarRoomTimelineBucket
		return row, r.Scan(&row.BucketIndex, &row.EventType, &row.Count)
	})
	return out, wrapErr("war room timeline buckets", err)
}

func (s *Store) GetLabelClickCounts(ctx context.Context, campaignID string) (map[string]map[string]int, error) {
	countedState := string(domaincampaign.DrillCountedTargetState)
	const q = `SELECT ce.target_id, COALESCE(tt.label,''), COUNT(*)
		FROM campaign_events ce
		JOIN campaign_targets ct ON ct.id = ce.target_id AND ct.status = ?
		JOIN campaign_tracking_tokens tt ON ce.token_id = tt.id
		WHERE ce.campaign_id = ? AND ce.event_type IN ('link_clicked','qr_scanned') AND ce.scanner_suspected = 0 AND ce.invalid_token_suspected = 0 AND ce.token_id IS NOT NULL AND tt.label != ''
		GROUP BY ce.target_id, tt.label`
	out := make(map[string]map[string]int)
	err := forEachRow(ctx, s.cached(), q, []any{countedState, campaignID}, func(r rowScanner) error {
		var targetID, label string
		var count int
		if err := r.Scan(&targetID, &label, &count); err != nil {
			return err
		}
		if out[targetID] == nil {
			out[targetID] = make(map[string]int)
		}
		out[targetID][label] = count
		return nil
	})
	return out, wrapErr("query label click counts", err)
}

func metaFirstStr(meta map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := meta[k].(string); ok {
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func (s *Store) GetCampaignLinkStats(ctx context.Context, campaignID string) ([]PageLinkStat, error) {
	countedState := string(domaincampaign.DrillCountedTargetState)
	const q = `SELECT e.target_id, e.event_type, COALESCE(e.metadata_json, '{}'), e.created_at
		FROM campaign_events e
		JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = ?
		WHERE e.campaign_id = ? AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0 AND e.event_type IN ('page_link_clicked', 'file_downloaded')`
	type linkAgg struct {
		stat    PageLinkStat
		targets map[string]struct{}
	}
	byKey := make(map[string]*linkAgg)
	if err := forEachRow(ctx, s.cached(), q, []any{countedState, campaignID}, func(r rowScanner) error {
		var targetID, eventType, metaRaw string
		var createdAt doctime.Instant
		if err := r.Scan(&targetID, &eventType, &metaRaw, &createdAt); err != nil {
			return err
		}
		var meta map[string]any
		_ = json.Unmarshal([]byte(metaRaw), &meta)
		href, defKind := metaFirstStr(meta, "href"), "external"
		if eventType == string(domaintracking.EventFileDownloaded) {
			defKind = "download"
		}
		label, linkKind, pagePath := defaultStr(metaFirstStr(meta, "label", "file_name", "text"), href), defaultStr(metaFirstStr(meta, "link_kind"), defKind), metaFirstStr(meta, "from_path", "page_path", "path")
		goal, _ := meta["goal"].(bool)
		key := eventType + "\x00" + linkKind + "\x00" + href + "\x00" + label
		agg, ok := byKey[key]
		if !ok {
			agg = &linkAgg{stat: PageLinkStat{EventType: eventType, LinkKind: linkKind, Label: label, Href: href, PagePath: pagePath, Goal: goal}, targets: map[string]struct{}{}}
			byKey[key] = agg
		}
		agg.stat.ClickCount++
		agg.stat.Goal = agg.stat.Goal || goal
		agg.stat.PagePath = defaultStr(agg.stat.PagePath, pagePath)
		if targetID != "" {
			agg.targets[targetID] = struct{}{}
		}
		if createdAt.Valid() && (!agg.stat.LastClickedAt.Valid() || createdAt.After(agg.stat.LastClickedAt)) {
			agg.stat.LastClickedAt = createdAt
		}
		return nil
	}); err != nil {
		return nil, wrapErr("query campaign link stats", err)
	}

	out := make([]PageLinkStat, 0, len(byKey))
	for _, agg := range byKey {
		agg.stat.UniqueTargets = len(agg.targets)
		out = append(out, agg.stat)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Goal != out[j].Goal {
			return out[i].Goal
		}
		if dlI, dlJ := out[i].EventType == string(domaintracking.EventFileDownloaded), out[j].EventType == string(domaintracking.EventFileDownloaded); dlI != dlJ {
			return dlI
		}
		if out[i].UniqueTargets != out[j].UniqueTargets {
			return out[i].UniqueTargets > out[j].UniqueTargets
		}
		if out[i].ClickCount != out[j].ClickCount {
			return out[i].ClickCount > out[j].ClickCount
		}
		return out[i].Label < out[j].Label
	})
	return out, nil
}
