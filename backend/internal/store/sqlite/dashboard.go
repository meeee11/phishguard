package sqlite

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	domaindashboard "phishguard/internal/domain/dashboard"
	"phishguard/internal/logutil"
)

type (
	DashboardCampaignOverview = domaindashboard.CampaignOverview
	EventDayCount             = domaindashboard.EventDayCount
)

func (s *Store) CountEventsByDay(ctx context.Context, since doctime.Instant) ([]EventDayCount, error) {
	sinceMs, ok := since.Encode()
	if !ok {
		return nil, fmt.Errorf("count events by day: since %v is not a representable instant", since)
	}
	countedState := string(domaincampaign.DrillCountedTargetState)
	const q = `SELECT e.created_date,
		SUM(CASE WHEN e.event_type='email_sent' THEN 1 ELSE 0 END),
		SUM(CASE WHEN e.event_type='email_opened' THEN 1 ELSE 0 END),
		SUM(CASE WHEN e.event_type IN ('link_clicked','qr_scanned') THEN 1 ELSE 0 END),
		SUM(CASE WHEN e.event_type='form_submitted' THEN 1 ELSE 0 END)
		FROM campaign_events e INDEXED BY idx_perf_ce_day_rollup
		JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = ?
		WHERE e.created_at >= ? AND e.event_type IN ('email_sent','email_opened','link_clicked','qr_scanned','form_submitted') AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0
		GROUP BY e.created_date ORDER BY e.created_date`
	out, err := queryAll(ctx, s.reader(ctx), q, []any{countedState, sinceMs}, func(r rowScanner) (EventDayCount, error) {
		var d EventDayCount
		return d, r.Scan(&d.Date, &d.Sent, &d.Opened, &d.Clicked, &d.Submitted)
	})
	return out, wrapErr("count events by day", err)
}
func (s *Store) GetDashboardCampaignOverview(ctx context.Context) (DashboardCampaignOverview, error) {
	var ov DashboardCampaignOverview
	countedState := string(domaincampaign.DrillCountedTargetState)
	if err := s.reader(ctx).QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM campaign_targets t JOIN campaigns c ON c.id = t.campaign_id WHERE t.status = ? AND c.archived_at IS NULL),
		(SELECT COUNT(DISTINCT CASE WHEN t.person_id != '' THEN t.person_id ELSE LOWER(t.address) END) FROM campaign_targets t JOIN campaigns c ON c.id = t.campaign_id WHERE t.status = ? AND c.archived_at IS NULL),
		(SELECT COUNT(*) FROM persons),
		(SELECT COUNT(*) FROM smtp_accounts),
		(SELECT COUNT(*) FROM smtp_pools),
		(SELECT COUNT(*) FROM beacon_hosts),
		(SELECT COUNT(DISTINCT COALESCE(NULLIF(pr.host_id, ''), pr.payload_id)) FROM payload_runs pr JOIN issued_payloads ip ON ip.payload_id = pr.payload_id JOIN campaigns c ON c.id = ip.campaign_id WHERE c.archived_at IS NULL AND ip.source NOT IN ('campaign_canary', 'campaign_preview')),
		(SELECT COUNT(*) FROM campaign_send_jobs WHERE status = 'pending'),
		(SELECT COUNT(*) FROM campaign_send_jobs WHERE status = 'running'),
		(SELECT MIN(scheduled_at) FROM campaigns WHERE archived_at IS NULL AND status = 'scheduled' AND scheduled_at IS NOT NULL)`,
		countedState, countedState).Scan(
		&ov.TargetTotal, &ov.UniqueTargetsCovered, &ov.OrgPeopleTotal,
		&ov.SmtpAccountTotal, &ov.SmtpPoolTotal, &ov.BeaconHostTotal, &ov.CampaignBeaconHits,
		&ov.PendingJobs, &ov.RunningJobs, &ov.NextScheduledAt); err != nil {
		return DashboardCampaignOverview{}, fmt.Errorf("dashboard overview counters: %w", err)
	}
	buckets := map[string]*int{
		string(domaincampaign.StatusDraft): &ov.DraftCount, string(domaincampaign.StatusScheduled): &ov.ScheduledCount,
		string(domaincampaign.StatusRunning): &ov.RunningCount, string(domaincampaign.StatusPaused): &ov.PausedCount,
		string(domaincampaign.StatusCompleted): &ov.CompletedCount, string(domaincampaign.StatusCancelled): &ov.CancelledCount,
	}
	if err := forEachRow(ctx, s.reader(ctx), `SELECT (archived_at IS NOT NULL), status, COUNT(*) FROM campaigns GROUP BY (archived_at IS NOT NULL), status`, nil, func(r rowScanner) error {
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
		return nil
	}); err != nil {
		return DashboardCampaignOverview{}, fmt.Errorf("count campaigns by status: %w", err)
	}
	return ov, nil
}
func (s *Store) GetLatestActiveCampaign(ctx context.Context) (Campaign, error) {
	c, err := getOne(ctx, s.reader(ctx), `SELECT id, name, org_name, org_unit_id, status, scheduled_at, created_at, updated_at FROM campaigns WHERE archived_at IS NULL AND status IN ('running', 'paused') ORDER BY CASE WHEN status = 'running' THEN 0 ELSE 1 END, created_at DESC, rowid DESC LIMIT 1`, nil, func(r rowScanner) (Campaign, error) {
		var c Campaign
		return c, r.Scan(&c.ID, &c.Name, &c.OrgName, &c.OrgUnitID, &c.Status, &c.ScheduledAt, &c.CreatedAt, &c.UpdatedAt)
	})
	return c, wrapErr("get latest active campaign", err)
}

func (s *Store) ListLiveCampaigns(ctx context.Context, limit int) ([]Campaign, error) {
	if limit <= 0 {
		limit = 3
	}
	out, err := queryAll(ctx, s.reader(ctx), `SELECT id, name, org_name, org_unit_id, status, scheduled_at, created_at, updated_at
		FROM campaigns WHERE archived_at IS NULL AND status = 'running'
		ORDER BY updated_at DESC, created_at DESC, rowid DESC LIMIT ?`, []any{limit}, func(r rowScanner) (Campaign, error) {
		var c Campaign
		return c, r.Scan(&c.ID, &c.Name, &c.OrgName, &c.OrgUnitID, &c.Status, &c.ScheduledAt, &c.CreatedAt, &c.UpdatedAt)
	})
	return out, wrapErr("list live campaigns", err)
}

func (s *Store) ListRecentHitEvents(ctx context.Context, campaignIDs []string, perCampaign int) (map[string][]domaindashboard.LiveHitEvent, error) {
	result := make(map[string][]domaindashboard.LiveHitEvent, len(campaignIDs))
	if len(campaignIDs) == 0 || perCampaign <= 0 {
		return result, nil
	}
	const hitTypes = `('form_submitted','file_downloaded','payload_executed','link_clicked','qr_scanned','email_opened')`
	const armSQL = `SELECT * FROM (SELECT e.id, e.campaign_id, e.event_type, COALESCE(t.address, ''), COALESCE(t.display_name, ''), COALESCE(t.org_path_snapshot, ''), e.created_at
		FROM campaign_events e INDEXED BY idx_perf_ce_recent_hits
		JOIN campaign_targets t ON t.id = e.target_id AND t.status = ?
		WHERE e.campaign_id = ? AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0 AND e.event_type IN ` + hitTypes + `
		ORDER BY e.created_at DESC, e.rowid DESC LIMIT ?)`
	countedState := string(domaincampaign.DrillCountedTargetState)
	arms := make([]string, len(campaignIDs))
	args := make([]any, 0, len(campaignIDs)*3)
	for i, cid := range campaignIDs {
		result[cid] = []domaindashboard.LiveHitEvent{}
		arms[i] = armSQL
		args = append(args, countedState, cid, perCampaign)
	}
	err := forEachRow(ctx, s.reader(ctx), strings.Join(arms, ` UNION ALL `), args, func(r rowScanner) error {
		var ev domaindashboard.LiveHitEvent
		var orgPath string
		if err := r.Scan(&ev.ID, &ev.CampaignID, &ev.EventType, &ev.TargetEmail, &ev.TargetName, &orgPath, &ev.CreatedAt); err != nil {
			return err
		}
		comp, dept := splitOrgPath(orgPath)
		if dept != "" {
			ev.Department = dept
		} else {
			ev.Department = comp
		}
		result[ev.CampaignID] = append(result[ev.CampaignID], ev)
		return nil
	})
	return result, wrapErr("list recent hit events", err)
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
	campaignIDs, err := queryStrings(ctx, s.reader(ctx), `SELECT id FROM campaigns
		WHERE archived_at IS NULL AND status IN ('running', 'paused', 'completed')
		ORDER BY created_at DESC, rowid DESC LIMIT ?`, recentCampaignLimit)
	if err != nil {
		return nil, wrapErr("top risk org units campaigns", err)
	}
	if len(campaignIDs) == 0 {
		return []domaindashboard.RiskOrgUnit{}, nil
	}
	ph := placeholders(len(campaignIDs))
	cArgs := toAnySlice(campaignIDs)
	args := make([]any, 0, len(cArgs)+1)
	args = append(args, cArgs...)
	args = append(args, string(domaincampaign.DrillCountedTargetState))
	q := `SELECT t.org_unit_id, MAX(t.org_path_snapshot), COUNT(DISTINCT t.campaign_id),
			COALESCE(SUM(CASE WHEN t.send_status = 'sent' THEN 1 ELSE 0 END), 0) AS sent_cnt,
			COALESCE(SUM(CASE WHEN t.first_clicked_at IS NOT NULL THEN 1 ELSE 0 END), 0) AS clicked_cnt,
			COALESCE(SUM(CASE WHEN t.first_submitted_at IS NOT NULL THEN 1 ELSE 0 END), 0) AS submitted_cnt
		FROM campaign_targets t
		WHERE t.campaign_id IN (` + ph + `) AND t.status = ? AND t.org_unit_id != ''
		GROUP BY t.org_unit_id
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
