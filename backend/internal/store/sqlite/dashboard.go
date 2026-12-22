package sqlite

import (
	"context"
	"fmt"
	"math"
	"sort"

	"fishtool/internal/doctime"
	domaincampaign "fishtool/internal/domain/campaign"
	domaindashboard "fishtool/internal/domain/dashboard"
	"fishtool/internal/logutil"
)

type (
	DashboardCampaignOverview = domaindashboard.CampaignOverview
	EventDayCount             = domaindashboard.EventDayCount
)

const (
	dayRollupSelect = `SELECT created_date, SUM(CASE WHEN event_type='email_sent' THEN 1 ELSE 0 END), SUM(CASE WHEN event_type='email_opened' THEN 1 ELSE 0 END), SUM(CASE WHEN event_type IN ('link_clicked','qr_scanned') THEN 1 ELSE 0 END), SUM(CASE WHEN event_type='form_submitted' THEN 1 ELSE 0 END)`
	dayRollupWhere  = ` WHERE created_at >= ? AND event_type IN ('email_sent','email_opened','link_clicked','qr_scanned','form_submitted') AND scanner_suspected = 0 AND invalid_token_suspected = 0`
)

func (s *Store) CountEventsByDay(ctx context.Context, since doctime.Instant) ([]EventDayCount, error) {
	sinceMs, ok := since.Encode()
	if !ok {
		return nil, fmt.Errorf("count events by day: since %v is not a representable instant", since)
	}
	hasArchive, err := s.hasAnyArchiveEvents(ctx)
	if err != nil {
		return nil, fmt.Errorf("count events by day: %w", err)
	}
	hasNonActive, err := s.hasNonActiveTargets(ctx)
	if err != nil {
		return nil, fmt.Errorf("count events by day: %w", err)
	}
	countedState := string(domaincampaign.DrillCountedTargetState)
	var q string
	var args []any
	if hasArchive {
		q = `SELECT e.created_date,
			SUM(CASE WHEN e.event_type='email_sent' THEN 1 ELSE 0 END),
			SUM(CASE WHEN e.event_type='email_opened' THEN 1 ELSE 0 END),
			SUM(CASE WHEN e.event_type IN ('link_clicked','qr_scanned') THEN 1 ELSE 0 END),
			SUM(CASE WHEN e.event_type='form_submitted' THEN 1 ELSE 0 END)
			FROM (
				SELECT target_id, created_date, event_type FROM campaign_events INDEXED BY idx_perf_ce_day_rollup` + dayRollupWhere + `
				UNION ALL
				SELECT target_id, created_date, event_type FROM campaign_events_archive INDEXED BY idx_perf_cea_day_rollup` + dayRollupWhere + `
			) e JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = ?
			GROUP BY e.created_date ORDER BY e.created_date`
		args = []any{sinceMs, sinceMs, countedState}
	} else if hasNonActive {
		q = `SELECT e.created_date,
			SUM(CASE WHEN e.event_type='email_sent' THEN 1 ELSE 0 END),
			SUM(CASE WHEN e.event_type='email_opened' THEN 1 ELSE 0 END),
			SUM(CASE WHEN e.event_type IN ('link_clicked','qr_scanned') THEN 1 ELSE 0 END),
			SUM(CASE WHEN e.event_type='form_submitted' THEN 1 ELSE 0 END)
			FROM campaign_events e INDEXED BY idx_perf_ce_day_rollup
			JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = ?
			WHERE e.created_at >= ? AND e.event_type IN ('email_sent','email_opened','link_clicked','qr_scanned','form_submitted') AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0
			GROUP BY e.created_date ORDER BY e.created_date`
		args = []any{countedState, sinceMs}
	} else {
		q, args = dayRollupSelect+` FROM campaign_events INDEXED BY idx_perf_ce_day_rollup`+dayRollupWhere+` GROUP BY created_date ORDER BY created_date`, []any{sinceMs}
	}
	out, err := queryAllCached(ctx, s, q, args, func(r rowScanner) (EventDayCount, error) {
		var d EventDayCount
		return d, r.Scan(&d.Date, &d.Sent, &d.Opened, &d.Clicked, &d.Submitted)
	})
	return out, wrapErr("count events by day", err)
}
func (s *Store) GetDashboardCampaignOverview(ctx context.Context) (DashboardCampaignOverview, error) {
	var ov DashboardCampaignOverview
	var err error
	if ov.TargetTotal, err = queryCount(ctx, s.cached(), `SELECT COUNT(*) FROM campaign_targets t JOIN campaigns c ON c.id = t.campaign_id WHERE t.status = ? AND c.archived_at = 0`, string(domaincampaign.DrillCountedTargetState)); err != nil {
		return DashboardCampaignOverview{}, fmt.Errorf("count campaign targets: %w", err)
	}
	buckets := map[string]*int{
		string(domaincampaign.StatusDraft): &ov.DraftCount, string(domaincampaign.StatusScheduled): &ov.ScheduledCount,
		string(domaincampaign.StatusRunning): &ov.RunningCount, string(domaincampaign.StatusPaused): &ov.PausedCount,
		string(domaincampaign.StatusCompleted): &ov.CompletedCount, string(domaincampaign.StatusCancelled): &ov.CancelledCount,
	}
	mapped := 0
	if err := forEachRow(ctx, s.cached(), `SELECT (archived_at > 0), status, COUNT(*) FROM campaigns GROUP BY (archived_at > 0), status`, nil, func(r rowScanner) error {
		var status string
		var count, archived int
		if err := r.Scan(&archived, &status, &count); err != nil {
			return err
		}
		if archived != 0 {
			ov.ArchivedCount += count
			return nil
		}
		ov.CampaignTotal += count
		if dst, ok := buckets[status]; ok {
			*dst = count
		} else {
			logutil.Warnf("dashboard: campaign status %q has no counter in the overview; the per-status numbers will not add up", status)
		}
		mapped += count
		return nil
	}); err != nil {
		return DashboardCampaignOverview{}, fmt.Errorf("count campaigns by status: %w", err)
	}
	if mapped != ov.CampaignTotal {
		logutil.Warnf("dashboard: per-status counts sum to %d but the campaigns table holds %d; a status is missing from the overview", mapped, ov.CampaignTotal)
	}
	return ov, nil
}
func (s *Store) GetLatestActiveCampaign(ctx context.Context) (Campaign, error) {
	c, err := getOneCached(ctx, s, `SELECT id, name, org_name, org_unit_id, status, starts_at, ends_at, scheduled_at, created_at, updated_at FROM campaigns WHERE archived_at = 0 AND status IN ('running', 'paused') ORDER BY CASE WHEN status = 'running' THEN 0 ELSE 1 END, created_at DESC, rowid DESC LIMIT 1`, nil, func(r rowScanner) (Campaign, error) {
		var c Campaign
		return c, r.Scan(&c.ID, &c.Name, &c.OrgName, &c.OrgUnitID, &c.Status, &c.StartsAt, &c.EndsAt, &c.ScheduledAt, &c.CreatedAt, &c.UpdatedAt)
	})
	return c, wrapErr("get latest active campaign", err)
}

func (s *Store) ListLiveCampaigns(ctx context.Context, limit int) ([]Campaign, error) {
	if limit <= 0 {
		limit = 3
	}
	out, err := queryAllCached(ctx, s, `SELECT id, name, org_name, org_unit_id, status, starts_at, ends_at, scheduled_at, created_at, updated_at
		FROM campaigns WHERE archived_at = 0 AND status = 'running'
		ORDER BY updated_at DESC, created_at DESC, rowid DESC LIMIT ?`, []any{limit}, func(r rowScanner) (Campaign, error) {
		var c Campaign
		return c, r.Scan(&c.ID, &c.Name, &c.OrgName, &c.OrgUnitID, &c.Status, &c.StartsAt, &c.EndsAt, &c.ScheduledAt, &c.CreatedAt, &c.UpdatedAt)
	})
	return out, wrapErr("list live campaigns", err)
}

func (s *Store) ListRecentHitEvents(ctx context.Context, campaignIDs []string, perCampaign int) (map[string][]domaindashboard.LiveHitEvent, error) {
	result := make(map[string][]domaindashboard.LiveHitEvent, len(campaignIDs))
	if len(campaignIDs) == 0 || perCampaign <= 0 {
		return result, nil
	}
	const hitTypes = `('form_submitted','file_downloaded','payload_executed','link_clicked','qr_scanned','email_opened')`
	scanHit := func(r rowScanner) (domaindashboard.LiveHitEvent, error) {
		var ev domaindashboard.LiveHitEvent
		var orgPath string
		if err := r.Scan(&ev.ID, &ev.CampaignID, &ev.EventType, &ev.TargetEmail, &ev.TargetName, &orgPath, &ev.CreatedAt); err != nil {
			return ev, err
		}
		comp, dept := splitOrgPath(orgPath)
		if dept != "" {
			ev.Department = dept
		} else {
			ev.Department = comp
		}
		return ev, nil
	}
	for _, cid := range campaignIDs {
		rows, err := queryAllCached(ctx, s, `SELECT e.id, e.campaign_id, e.event_type, COALESCE(t.address, ''), COALESCE(t.display_name, ''), COALESCE(t.org_path_snapshot, ''), e.created_at
			FROM campaign_events e
			JOIN campaign_targets t ON t.id = e.target_id AND t.status = ?
			WHERE e.campaign_id = ? AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0 AND e.event_type IN `+hitTypes+`
			ORDER BY e.created_at DESC, e.rowid DESC LIMIT ?`, []any{string(domaincampaign.DrillCountedTargetState), cid, perCampaign}, scanHit)
		if err != nil {
			return nil, wrapErr("list recent hit events", err)
		}
		result[cid] = rows
	}
	return result, nil
}

func roundRatePct(num, den int) float64 {
	if den <= 0 || num <= 0 {
		return 0
	}
	pct := math.Round((float64(num)/float64(den))*1000) / 10
	if pct > 100 {
		return 100
	}
	return pct
}

func (s *Store) GetTopRiskOrgUnits(ctx context.Context, recentCampaignLimit, topN int) ([]domaindashboard.RiskOrgUnit, error) {
	if recentCampaignLimit <= 0 {
		recentCampaignLimit = 12
	} else if recentCampaignLimit > 50 {
		recentCampaignLimit = 50
	}
	if topN <= 0 {
		topN = 3
	}
	campaignIDs, err := queryStrings(ctx, s.cached(), `SELECT id FROM campaigns
		WHERE archived_at = 0 AND status IN ('running', 'paused', 'completed')
		ORDER BY created_at DESC, rowid DESC LIMIT ?`, recentCampaignLimit)
	if err != nil {
		return nil, wrapErr("top risk org units campaigns", err)
	}
	if len(campaignIDs) == 0 {
		return []domaindashboard.RiskOrgUnit{}, nil
	}
	hasArchive, err := s.hasArchiveEventsForCampaigns(ctx, campaignIDs)
	if err != nil {
		return nil, wrapErr("top risk org units archive check", err)
	}
	ph := placeholders(len(campaignIDs))
	cArgs := toAnySlice(campaignIDs)
	evFrom, args := eventsSource("campaign_id, target_id, event_type", "idx_perf_ce_funnel", "idx_perf_cea_funnel",
		`campaign_id IN (`+ph+`) AND scanner_suspected = 0 AND invalid_token_suspected = 0 AND event_type IN `+funnelEventTypesSQL, hasArchive, cArgs)
	args = append(args, cArgs...)
	args = append(args, string(domaincampaign.DrillCountedTargetState))
	q := `WITH per_target AS (
			SELECT campaign_id, target_id,
				MAX(CASE WHEN event_type IN ('link_clicked','qr_scanned') THEN 1 ELSE 0 END) AS clicked,
				MAX(CASE WHEN event_type = 'form_submitted' THEN 1 ELSE 0 END) AS submitted
			FROM ` + evFrom + `
			GROUP BY campaign_id, target_id
		)
		SELECT t.org_unit_id, MAX(t.org_path_snapshot), COUNT(DISTINCT t.campaign_id),
			COALESCE(SUM(CASE WHEN t.send_status = 'sent' THEN 1 ELSE 0 END), 0) AS sent_cnt,
			COALESCE(SUM(COALESCE(e.clicked, 0)), 0) AS clicked_cnt,
			COALESCE(SUM(COALESCE(e.submitted, 0)), 0) AS submitted_cnt
		FROM campaign_targets t
		LEFT JOIN per_target e ON e.campaign_id = t.campaign_id AND e.target_id = t.id
		WHERE t.campaign_id IN (` + ph + `) AND t.status = ? AND (t.org_unit_id != '' OR t.org_path_snapshot != '')
		GROUP BY CASE WHEN t.org_unit_id != '' THEN 'id:' || t.org_unit_id ELSE 'path:' || t.org_path_snapshot END
		HAVING sent_cnt > 0`

	var (
		out     []domaindashboard.RiskOrgUnit
		snaps   []string
		needOrg bool
	)
	if err := forEachRow(ctx, s.reader(ctx), q, args, func(r rowScanner) error {
		var row domaindashboard.RiskOrgUnit
		var snap string
		if err := r.Scan(&row.OrgUnitID, &snap, &row.Campaigns, &row.Sent, &row.Clicked, &row.Submitted); err != nil {
			return err
		}
		row.ClickRate = roundRatePct(row.Clicked, row.Sent)
		row.SubmitRate = roundRatePct(row.Submitted, row.Sent)
		needOrg = needOrg || row.OrgUnitID != ""
		out, snaps = append(out, row), append(snaps, snap)
		return nil
	}); err != nil {
		return nil, wrapErr("top risk org units", err)
	}
	if len(out) == 0 {
		return []domaindashboard.RiskOrgUnit{}, nil
	}
	var names, paths map[string]string
	if needOrg {
		if names, paths, err = unitNameAndPathLookup(ctx, s.reader(ctx)); err != nil {
			return nil, err
		}
	}
	for i := range out {
		if idPath := paths[out[i].OrgUnitID]; idPath != "" {
			out[i].Path = namePathFromIDs(names, idPath)
		}
		out[i].Path = defaultStr(out[i].Path, snaps[i])
		out[i].Company, out[i].Department = splitOrgPath(out[i].Path)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SubmitRate != out[j].SubmitRate {
			return out[i].SubmitRate > out[j].SubmitRate
		}
		if out[i].ClickRate != out[j].ClickRate {
			return out[i].ClickRate > out[j].ClickRate
		}
		if out[i].Submitted != out[j].Submitted {
			return out[i].Submitted > out[j].Submitted
		}
		return out[i].Sent > out[j].Sent
	})
	if len(out) > topN {
		out = out[:topN]
	}
	return out, nil
}
