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
	funnelEventTypesSQL      = `('email_opened','link_clicked','qr_scanned','input_focused','input_blurred','input_typed','button_clicked','page_link_clicked','file_downloaded','form_submitted')`
	allTargetSendStatusesSQL = `('pending','claimed','sent','failed')`
	statsEventTypesSQL       = `('email_sent','email_opened','link_clicked','qr_scanned','input_focused','input_blurred','input_typed','button_clicked','page_link_clicked','file_downloaded','form_submitted')`

	targetFunnelCountsSQL = `COUNT(*),
		COALESCE(SUM(CASE WHEN send_status='pending' AND status='active' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN send_status='sent' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN send_status='failed' THEN 1 ELSE 0 END), 0)`

	funnelAggColsSQL = `MAX(CASE WHEN event_type='email_opened' THEN 1 ELSE 0 END) AS opened,
		MAX(CASE WHEN event_type IN ('link_clicked','qr_scanned') THEN 1 ELSE 0 END) AS clicked,
		MAX(CASE WHEN event_type='qr_scanned' THEN 1 ELSE 0 END) AS qr,
		MAX(CASE WHEN event_type IN ('input_focused','input_blurred','input_typed','button_clicked','page_link_clicked','file_downloaded') THEN 1 ELSE 0 END) AS interacted,
		MAX(CASE WHEN event_type='file_downloaded' THEN 1 ELSE 0 END) AS downloaded,
		MAX(CASE WHEN event_type='form_submitted' THEN 1 ELSE 0 END) AS submitted`

	funnelSumColsSQL = `COALESCE(SUM(pt.opened),0), COALESCE(SUM(pt.clicked),0), COALESCE(SUM(pt.qr),0),
		COALESCE(SUM(pt.interacted),0), COALESCE(SUM(pt.downloaded),0), COALESCE(SUM(pt.submitted),0)`

	StatsStageSent       StatsStage = "sent"
	StatsStageOpened     StatsStage = "opened"
	StatsStageClicked    StatsStage = "clicked"
	StatsStageInteracted StatsStage = "interacted"
	StatsStagePageLinked StatsStage = "page_linked"
	StatsStageDownloaded StatsStage = "downloaded"
	StatsStageSubmitted  StatsStage = "submitted"
)

var statsStageEvents = map[StatsStage][]string{
	StatsStageSent:       {"email_sent"},
	StatsStageOpened:     {"email_opened"},
	StatsStageClicked:    {"link_clicked", "qr_scanned"},
	StatsStageInteracted: {"input_focused", "input_blurred", "input_typed", "button_clicked", "page_link_clicked", "file_downloaded"},
	StatsStagePageLinked: {"page_link_clicked"},
	StatsStageDownloaded: {"file_downloaded"},
	StatsStageSubmitted:  {"form_submitted"},
}

func ValidStatsStage(stage string) bool {
	_, ok := statsStageEvents[StatsStage(stage)]
	return ok || stage == ""
}

func (s *Store) GetCampaignFunnel(ctx context.Context, campaignID string) (CampaignFunnel, error) {
	countedState := string(domaincampaign.DrillCountedTargetState)
	var f CampaignFunnel
	if err := s.cachedQueryRow(ctx, `SELECT `+targetFunnelCountsSQL+` FROM campaign_targets INDEXED BY idx_campaign_targets_pending_created
		WHERE campaign_id = ? AND send_status IN `+allTargetSendStatusesSQL+` AND status = ?`,
		campaignID, countedState).Scan(&f.TargetTotal, &f.Pending, &f.Sent, &f.Failed); err != nil {
		return CampaignFunnel{}, wrapErr("get funnel target counts", err)
	}
	if f.TargetTotal == 0 {
		return f, nil
	}
	hasArchive, hasNonActive, err := s.campaignEventFlags(ctx, campaignID)
	if err != nil {
		return CampaignFunnel{}, wrapErr("get funnel check flags", err)
	}
	evFrom, args := eventsSource("target_id, event_type", "idx_perf_ce_funnel", "idx_perf_cea_funnel",
		`campaign_id = ? AND scanner_suspected = 0 AND invalid_token_suspected = 0 AND event_type IN `+funnelEventTypesSQL, hasArchive, []any{campaignID})
	outerJoin := ``
	if hasArchive || hasNonActive {
		outerJoin, args = ` JOIN campaign_targets ct ON ct.id = pt.target_id WHERE ct.status = ?`, append(args, countedState)
	}
	q := `WITH per_target AS (SELECT target_id, ` + funnelAggColsSQL + ` FROM ` + evFrom + ` GROUP BY target_id) SELECT ` + funnelSumColsSQL + ` FROM per_target pt` + outerJoin
	if err := s.cachedQueryRow(ctx, q, args...).Scan(&f.Opened, &f.Clicked, &f.QRScanned, &f.Interacted, &f.Downloaded, &f.Submitted); err != nil {
		return CampaignFunnel{}, wrapErr("get funnel event counts", err)
	}
	if f.Opened == 0 && f.Clicked == 0 && f.QRScanned == 0 && f.Interacted == 0 && f.Downloaded == 0 && f.Submitted == 0 {
		var archivedAt int64
		var summary string
		if err := s.cachedQueryRow(ctx, `SELECT archived_at, archive_summary FROM campaigns WHERE id = ?`, campaignID).Scan(&archivedAt, &summary); err == nil && archivedAt > 0 && summary != "" {
			overlayArchivedFunnel(&f, summary)
		}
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
	if err := forEachRow(ctx, exec, `SELECT campaign_id, `+targetFunnelCountsSQL+` FROM campaign_targets INDEXED BY idx_campaign_targets_pending_created
		WHERE campaign_id IN (`+inPh+`) AND send_status IN `+allTargetSendStatusesSQL+` AND status = ? GROUP BY campaign_id`,
		append(append([]any{}, idArgs...), countedState), func(r rowScanner) error {
			var cid string
			var f CampaignFunnel
			if err := r.Scan(&cid, &f.TargetTotal, &f.Pending, &f.Sent, &f.Failed); err != nil {
				return err
			}
			result[cid] = f
			return nil
		}); err != nil {
		return nil, wrapErr("get batch funnel target counts", err)
	}
	hasArchive, err := s.hasArchiveEventsForCampaigns(ctx, unique)
	if err != nil {
		return nil, wrapErr("batch funnel check archive", err)
	}
	hasNonActive, err := s.hasNonActiveTargets(ctx)
	if err != nil {
		return nil, wrapErr("batch funnel check active targets", err)
	}
	evFrom, evArgs := eventsSource("campaign_id, target_id, event_type", "idx_perf_ce_funnel", "idx_perf_cea_funnel",
		`campaign_id IN (`+inPh+`) AND scanner_suspected = 0 AND invalid_token_suspected = 0 AND event_type IN `+funnelEventTypesSQL, hasArchive, idArgs)
	outerJoin := ``
	if hasArchive || hasNonActive {
		outerJoin, evArgs = ` JOIN campaign_targets ct ON ct.id = pt.target_id WHERE ct.status = ?`, append(evArgs, countedState)
	}
	q := `WITH per_target AS (SELECT campaign_id AS cid, target_id, ` + funnelAggColsSQL + ` FROM ` + evFrom + ` GROUP BY campaign_id, target_id)
		SELECT pt.cid, ` + funnelSumColsSQL + ` FROM per_target pt` + outerJoin + ` GROUP BY pt.cid`
	if err := forEachRow(ctx, exec, q, evArgs, func(r rowScanner) error {
		var cid string
		var o, c, qrc, i, d, sub int
		if err := r.Scan(&cid, &o, &c, &qrc, &i, &d, &sub); err != nil {
			return err
		}
		f := result[cid]
		f.Opened, f.Clicked, f.QRScanned, f.Interacted, f.Downloaded, f.Submitted = o, c, qrc, i, d, sub
		result[cid] = f
		return nil
	}); err != nil {
		return nil, wrapErr("get batch funnel event counts", err)
	}
	var zeroIDs []string
	for _, cid := range unique {
		f := result[cid]
		if f.Opened == 0 && f.Clicked == 0 && f.QRScanned == 0 && f.Interacted == 0 && f.Downloaded == 0 && f.Submitted == 0 {
			zeroIDs = append(zeroIDs, cid)
		}
	}
	if len(zeroIDs) > 0 {
		_ = forEachRow(ctx, exec, `SELECT id, archive_summary FROM campaigns WHERE id IN (`+placeholders(len(zeroIDs))+`) AND archived_at > 0 AND archive_summary != ''`, toAnySlice(zeroIDs), func(r rowScanner) error {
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
	if err := s.cachedQueryRow(ctx, `SELECT `+targetFunnelCountsSQL+` FROM campaign_targets INDEXED BY idx_campaign_targets_status_send
		WHERE status = ? AND EXISTS (SELECT 1 FROM campaigns c WHERE c.id = campaign_targets.campaign_id AND c.archived_at = 0)`,
		countedState).Scan(&f.TargetTotal, &f.Pending, &f.Sent, &f.Failed); err != nil {
		return CampaignFunnel{}, wrapErr("get funnel target counts", err)
	}
	if f.TargetTotal == 0 {
		return f, nil
	}
	hasArchive, err := s.hasAnyArchiveEvents(ctx)
	if err != nil {
		return CampaignFunnel{}, wrapErr("get workspace funnel check archive", err)
	}
	hasNonActive, err := s.hasNonActiveTargets(ctx)
	if err != nil {
		return CampaignFunnel{}, wrapErr("get workspace funnel check active targets", err)
	}
	var q string
	var args []any
	if !hasArchive {
		outerJoin := ``
		if hasNonActive {
			outerJoin, args = ` JOIN campaign_targets ct ON ct.id = pt.target_id WHERE ct.status = ?`, []any{countedState}
		}
		q = `WITH per_target AS (SELECT campaign_id, target_id, ` + funnelAggColsSQL + ` FROM campaign_events INDEXED BY idx_perf_ce_funnel WHERE scanner_suspected = 0 AND invalid_token_suspected = 0 AND event_type IN ` + funnelEventTypesSQL + ` GROUP BY campaign_id, target_id) SELECT ` + funnelSumColsSQL + ` FROM per_target pt` + outerJoin
	} else {
		q = `WITH live_pt AS (SELECT target_id, ` + funnelAggColsSQL + ` FROM campaign_events INDEXED BY idx_perf_ce_funnel WHERE scanner_suspected = 0 AND invalid_token_suspected = 0 AND event_type IN ` + funnelEventTypesSQL + ` GROUP BY campaign_id, target_id),
			arch_pt AS (SELECT target_id, ` + funnelAggColsSQL + ` FROM campaign_events_archive INDEXED BY idx_perf_cea_funnel WHERE scanner_suspected = 0 AND invalid_token_suspected = 0 AND event_type IN ` + funnelEventTypesSQL + ` GROUP BY campaign_id, target_id),
			per_target AS (SELECT target_id, MAX(opened) AS opened, MAX(clicked) AS clicked, MAX(qr) AS qr, MAX(interacted) AS interacted, MAX(downloaded) AS downloaded, MAX(submitted) AS submitted FROM (SELECT * FROM live_pt UNION ALL SELECT * FROM arch_pt) GROUP BY target_id)
			SELECT ` + funnelSumColsSQL + ` FROM per_target pt JOIN campaign_targets ct ON ct.id = pt.target_id WHERE ct.status = ?`
		args = []any{countedState}
	}
	if err := s.cachedQueryRow(ctx, q, args...).Scan(&f.Opened, &f.Clicked, &f.QRScanned, &f.Interacted, &f.Downloaded, &f.Submitted); err != nil {
		return CampaignFunnel{}, wrapErr("get funnel event counts", err)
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

func statsStageCond(campaignID string, stage StatsStage, hasArchive bool) (string, []any, error) {
	events, ok := statsStageEvents[stage]
	if !ok {
		return "", nil, fmt.Errorf("unknown stats stage %q", stage)
	}
	in := `'` + strings.Join(events, `','`) + `'`
	ex := func(table, a string) string {
		return `EXISTS (SELECT 1 FROM ` + table + ` ` + a + ` WHERE ` + a + `.campaign_id = ? AND ` + a + `.target_id = campaign_targets.id AND ` + a + `.scanner_suspected = 0 AND ` + a + `.invalid_token_suspected = 0 AND ` + a + `.event_type IN (` + in + `))`
	}
	if !hasArchive {
		return ex("campaign_events", "ce"), []any{campaignID}, nil
	}
	return `(` + ex("campaign_events", "ce") + ` OR ` + ex("campaign_events_archive", "ca") + `)`, []any{campaignID, campaignID}, nil
}

func (s *Store) GetCampaignStats(ctx context.Context, campaignID string, search string, stage StatsStage, page, pageSize int) ([]TargetStats, int, error) {
	exec := s.reader(ctx)
	hasArchive, err := s.hasArchiveEventsForCampaign(ctx, campaignID)
	if err != nil {
		return nil, 0, err
	}
	var w whereBuilder
	w.add(`campaign_id = ?`, campaignID)
	w.add(`status = ?`, string(domaincampaign.DrillCountedTargetState))
	w.like(search, "address", "display_name", "org_path_snapshot")
	if stage != "" {
		cond, sargs, err := statsStageCond(campaignID, stage, hasArchive)
		if err != nil {
			return nil, 0, err
		}
		w.add(cond, sargs...)
	}
	where := w.sql()
	list, total, err := listPage(ctx, exec, `SELECT COUNT(*) FROM campaign_targets`+where,
		`SELECT id, address, COALESCE(display_name,''), COALESCE(org_path_snapshot,'') FROM campaign_targets`+where+` ORDER BY created_at, rowid`,
		w.args, page, pageSize, func(r rowScanner) (TargetStats, error) {
			var ts TargetStats
			var orgPath string
			if err := r.Scan(&ts.TargetID, &ts.Email, &ts.DisplayName, &orgPath); err != nil {
				return TargetStats{}, err
			}
			ts.Company, ts.Department = splitOrgPath(orgPath)
			return ts, nil
		})
	if err != nil || len(list) == 0 {
		return list, total, err
	}

	idxByTarget, targetIDs := make(map[string]int, len(list)), make([]string, len(list))
	for i := range list {
		idxByTarget[list[i].TargetID], targetIDs[i] = i, list[i].TargetID
	}
	const aggSelect = `SELECT target_id,
		COALESCE(SUM(CASE WHEN event_type='email_sent' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN event_type='email_opened' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN event_type IN ('link_clicked','qr_scanned') THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN event_type='qr_scanned' THEN 1 ELSE 0 END), 0),
		COALESCE(COUNT(DISTINCT CASE WHEN event_type IN ('input_focused','input_blurred','input_typed','button_clicked','page_link_clicked','file_downloaded') THEN COALESCE(json_extract(metadata_json, '$.field'), json_extract(metadata_json, '$.href'), event_type) END), 0),
		COALESCE(SUM(CASE WHEN event_type='page_link_clicked' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN event_type='file_downloaded' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN event_type='form_submitted' THEN 1 ELSE 0 END), 0),
		MAX(CASE WHEN event_type='email_opened' THEN created_at END),
		MAX(CASE WHEN event_type IN ('link_clicked','qr_scanned') THEN created_at END),
		MAX(CASE WHEN event_type='file_downloaded' THEN created_at END),
		MAX(CASE WHEN event_type='form_submitted' THEN created_at END)`

	aggExec, pred, oneArgs := s.cached(), `campaign_id = ? AND scanner_suspected = 0 AND invalid_token_suspected = 0 AND event_type IN `+statsEventTypesSQL, []any{campaignID}
	if len(targetIDs) <= chunkSize {
		aggExec = exec
		pred = `campaign_id = ? AND target_id IN (` + placeholders(len(targetIDs)) + `) AND scanner_suspected = 0 AND invalid_token_suspected = 0 AND event_type IN ` + statsEventTypesSQL
		oneArgs = append(oneArgs, toAnySlice(targetIDs)...)
	}
	from, args := eventsSource("target_id, event_type, metadata_json, created_at", "", "", pred, hasArchive, oneArgs)
	if err := forEachRow(ctx, aggExec, aggSelect+` FROM `+from+` GROUP BY target_id`, args, func(r rowScanner) error {
		var tid string
		var ts TargetStats
		if err := r.Scan(&tid, &ts.EmailSent, &ts.EmailOpened, &ts.LinkClicked, &ts.QRScanned, &ts.FieldsTouched,
			&ts.PageLinkClicked, &ts.FileDownloaded, &ts.FormSubmitted, &ts.OpenedAt, &ts.ClickedAt, &ts.DownloadedAt, &ts.SubmittedAt); err != nil {
			return err
		}
		if idx, ok := idxByTarget[tid]; ok {
			cur := list[idx]
			ts.TargetID, ts.Email, ts.DisplayName, ts.Company, ts.Department = cur.TargetID, cur.Email, cur.DisplayName, cur.Company, cur.Department
			list[idx] = ts
		}
		return nil
	}); err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// TargetFirstTouchTimes holds the earliest non-scanner timestamp for each
// funnel stage of a campaign target, aggregated directly in SQL for fast stats export.
type TargetFirstTouchTimes struct {
	OpenedAt     doctime.Instant
	ClickedAt    doctime.Instant
	InteractedAt doctime.Instant
	DownloadedAt doctime.Instant
}

func (s *Store) GetCampaignTargetFirstTouchTimes(ctx context.Context, campaignID string) (map[string]TargetFirstTouchTimes, error) {
	hasArchive, err := s.hasArchiveEventsForCampaign(ctx, campaignID)
	if err != nil {
		return nil, wrapErr("target first touch times", err)
	}
	const cond = `campaign_id = ? AND scanner_suspected = 0 AND invalid_token_suspected = 0 AND event_type IN ` + funnelEventTypesSQL
	from, args := eventsSource("target_id, event_type, created_at", "", "", cond, hasArchive, []any{campaignID})
	q := `SELECT target_id,
		MIN(CASE WHEN event_type='email_opened' THEN created_at END),
		MIN(CASE WHEN event_type IN ('link_clicked','qr_scanned') THEN created_at END),
		MIN(CASE WHEN event_type IN ('input_focused','input_blurred','input_typed','button_clicked','page_link_clicked','file_downloaded') THEN created_at END),
		MIN(CASE WHEN event_type='file_downloaded' THEN created_at END)
		FROM ` + from + ` GROUP BY target_id`
	out := make(map[string]TargetFirstTouchTimes)
	err = forEachRow(ctx, s.cached(), q, args, func(r rowScanner) error {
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
	hasArchive, err := s.hasArchiveEventsForCampaign(ctx, campaignID)
	if err != nil {
		return out, wrapErr("war room aggregates check archive", err)
	}
	countedState := string(domaincampaign.DrillCountedTargetState)
	const warRoomAllSignalSQL = `('email_sent','email_opened','link_clicked','qr_scanned','page_link_clicked','file_downloaded','form_submitted','flow_completed','payload_executed')`
	const warRoomNonOpenSignalSQL = `('link_clicked','qr_scanned','page_link_clicked','file_downloaded','form_submitted','flow_completed','payload_executed')`

	// 1. Per-target sent/click/submit first timestamps across ALL active targets (no row cap).
	const timingCond = `campaign_id = ? AND invalid_token_suspected = 0 AND event_type IN ('email_sent','link_clicked','qr_scanned','form_submitted')`
	timingFrom, timingArgs := eventsSource("target_id, event_type, scanner_suspected, created_at", "", "", timingCond, hasArchive, []any{campaignID})
	timingArgs = append(timingArgs, countedState)
	timingSQL := `WITH pt AS (
		SELECT target_id,
			MIN(CASE WHEN event_type = 'email_sent' THEN created_at END) AS sent_at,
			MIN(CASE WHEN scanner_suspected = 0 AND event_type IN ('link_clicked','qr_scanned') THEN created_at END) AS click_at,
			MIN(CASE WHEN scanner_suspected = 0 AND event_type = 'form_submitted' THEN created_at END) AS submit_at
		FROM ` + timingFrom + `
		WHERE target_id != ''
		GROUP BY target_id
	)
	SELECT COALESCE(pt.sent_at, ct.first_sent_at), pt.click_at, pt.submit_at
	FROM pt
	JOIN campaign_targets ct ON ct.id = pt.target_id AND ct.status = ?
	WHERE pt.click_at IS NOT NULL OR pt.submit_at IS NOT NULL`
	if err := forEachRow(ctx, s.cached(), timingSQL, timingArgs, func(r rowScanner) error {
		var row store.WarRoomTargetTiming
		if err := r.Scan(&row.SentAt, &row.FirstClick, &row.FirstSubmit); err != nil {
			return err
		}
		out.TargetTimings = append(out.TargetTimings, row)
		return nil
	}); err != nil {
		return out, wrapErr("war room target timings", err)
	}

	// 2. PayloadExecuted distinct active non-scanner targets & scanner-flagged signal count.
	const sigCond = `campaign_id = ? AND invalid_token_suspected = 0 AND event_type IN ` + warRoomAllSignalSQL
	sigFrom, sigArgs := eventsSource("target_id, event_type, scanner_suspected", "", "", sigCond, hasArchive, []any{campaignID})
	sigArgs = append(sigArgs, countedState)
	sigSQL := `SELECT
		COUNT(DISTINCT CASE WHEN e.event_type = 'payload_executed' AND e.scanner_suspected = 0 AND e.target_id != '' THEN e.target_id END),
		COALESCE(SUM(CASE WHEN e.scanner_suspected = 1 THEN 1 ELSE 0 END), 0)
		FROM ` + sigFrom + ` e
		JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = ?`
	if err := s.cachedQueryRow(ctx, sigSQL, sigArgs...).Scan(&out.PayloadExecuted, &out.ScannerInEvents); err != nil {
		return out, wrapErr("war room signal counts", err)
	}

	// 3. Geo IP aggregates for all non-open human signal events.
	const ipCond = `campaign_id = ? AND scanner_suspected = 0 AND invalid_token_suspected = 0 AND ip != '' AND event_type IN ` + warRoomNonOpenSignalSQL
	ipFrom, ipArgs := eventsSource("target_id, ip, event_type", "", "", ipCond, hasArchive, []any{campaignID})
	ipArgs = append(ipArgs, countedState)
	ipSQL := `SELECT e.ip, COUNT(*),
		COALESCE(SUM(CASE WHEN e.event_type IN ('link_clicked','qr_scanned') THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN e.event_type = 'form_submitted' THEN 1 ELSE 0 END), 0)
		FROM ` + ipFrom + ` e
		JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = ?
		GROUP BY e.ip`
	if err := forEachRow(ctx, s.cached(), ipSQL, ipArgs, func(r rowScanner) error {
		var row store.WarRoomIPStat
		if err := r.Scan(&row.IP, &row.Hits, &row.Clicks, &row.Submits); err != nil {
			return err
		}
		out.IPStats = append(out.IPStats, row)
		return nil
	}); err != nil {
		return out, wrapErr("war room ip stats", err)
	}

	// 4. Latest human User-Agent per active target (non-open first, email_opened fallback).
	queryLatestUAs := func(typeClause string) ([]string, error) {
		cond := `campaign_id = ? AND scanner_suspected = 0 AND invalid_token_suspected = 0 AND target_id != '' AND user_agent != '' AND ` + typeClause
		from, args := eventsSource("id, target_id, user_agent, created_at", "", "", cond, hasArchive, []any{campaignID})
		args = append(args, countedState)
		q := `WITH ranked AS (
			SELECT e.user_agent, ROW_NUMBER() OVER (PARTITION BY e.target_id ORDER BY e.created_at DESC, e.id DESC) AS rn
			FROM ` + from + ` e
			JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = ?
		) SELECT user_agent FROM ranked WHERE rn = 1`
		return queryStrings(ctx, s.cached(), q, args...)
	}
	if out.NonOpenUAs, err = queryLatestUAs(`event_type IN ` + warRoomNonOpenSignalSQL); err != nil {
		return out, wrapErr("war room non-open UAs", err)
	}
	if len(out.NonOpenUAs) == 0 {
		if out.OpenFallbackUAs, err = queryLatestUAs(`event_type = 'email_opened'`); err != nil {
			return out, wrapErr("war room open fallback UAs", err)
		}
	}
	return out, nil
}

func (s *Store) GetLabelClickCounts(ctx context.Context, campaignID string) (map[string]map[string]int, error) {
	hasArchive, err := s.hasArchiveEventsForCampaign(ctx, campaignID)
	if err != nil {
		return nil, wrapErr("query label click counts", err)
	}
	countedState := string(domaincampaign.DrillCountedTargetState)
	const cond = `campaign_id = ? AND event_type IN ('link_clicked','qr_scanned') AND scanner_suspected = 0 AND invalid_token_suspected = 0 AND token_id IS NOT NULL`
	q, args := `SELECT ce.target_id, COALESCE(tt.label,''), COUNT(*) FROM campaign_events ce JOIN campaign_targets ct ON ct.id = ce.target_id AND ct.status = ? JOIN campaign_tracking_tokens tt ON ce.token_id = tt.id WHERE ce.`+cond+` AND tt.label != '' GROUP BY ce.target_id, tt.label`, []any{countedState, campaignID}
	if hasArchive {
		q = `SELECT ce.target_id, COALESCE(tt.label,''), COUNT(*) FROM (SELECT target_id, token_id FROM campaign_events WHERE ` + cond +
			` UNION ALL SELECT target_id, token_id FROM campaign_events_archive WHERE ` + cond +
			`) ce JOIN campaign_targets ct ON ct.id = ce.target_id AND ct.status = ? JOIN campaign_tracking_tokens tt ON ce.token_id = tt.id WHERE tt.label != '' GROUP BY ce.target_id, tt.label`
		args = []any{campaignID, campaignID, countedState}
	}
	out := make(map[string]map[string]int)
	err = forEachRow(ctx, s.cached(), q, args, func(r rowScanner) error {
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
	hasArchive, err := s.hasArchiveEventsForCampaign(ctx, campaignID)
	if err != nil {
		return nil, wrapErr("campaign link stats check archive", err)
	}
	countedState := string(domaincampaign.DrillCountedTargetState)
	const cond = `campaign_id = ? AND scanner_suspected = 0 AND invalid_token_suspected = 0 AND event_type IN ('page_link_clicked', 'file_downloaded')`
	q, args := `SELECT e.target_id, e.event_type, COALESCE(e.metadata_json, '{}'), e.created_at FROM campaign_events e JOIN campaign_targets ct ON ct.id = e.target_id WHERE e.`+cond+` AND ct.status = ?`, []any{campaignID, countedState}
	if hasArchive {
		q = `SELECT e.target_id, e.event_type, COALESCE(e.metadata_json, '{}'), e.created_at FROM (SELECT target_id, event_type, metadata_json, created_at FROM campaign_events WHERE ` + cond +
			` UNION ALL SELECT target_id, event_type, metadata_json, created_at FROM campaign_events_archive WHERE ` + cond +
			`) e JOIN campaign_targets ct ON ct.id = e.target_id WHERE ct.status = ?`
		args = []any{campaignID, campaignID, countedState}
	}
	type linkAgg struct {
		stat    PageLinkStat
		targets map[string]struct{}
	}
	byKey := make(map[string]*linkAgg)
	if err := forEachRow(ctx, s.cached(), q, args, func(r rowScanner) error {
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
