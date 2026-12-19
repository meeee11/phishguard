package sqlite

import (
	"context"
	"fmt"

	domainoperations "fishtool/internal/domain/operations"
)

func (s *Store) GetOperationalStats(ctx context.Context) (domainoperations.Stats, error) {
	var stats domainoperations.Stats
	exec := s.reader(ctx)
	pageCount, err := queryScalar[int64](ctx, exec, `PRAGMA page_count`)
	if err != nil {
		return stats, fmt.Errorf("operations page count: %w", err)
	}
	pageSize, err := queryScalar[int64](ctx, exec, `PRAGMA page_size`)
	if err != nil {
		return stats, fmt.Errorf("operations page size: %w", err)
	}
	stats.DatabaseAllocatedBytes = pageCount * pageSize
	e, q := &stats.Entities, &stats.Queue
	if err := exec.QueryRowContext(ctx,
		`SELECT (SELECT COUNT(*) FROM campaigns), (SELECT COUNT(*) FROM email_templates), (SELECT COUNT(*) FROM smtp_accounts), (SELECT COUNT(*) FROM smtp_accounts WHERE status = 'active'), (SELECT COUNT(*) FROM site_services), (SELECT COUNT(*) FROM site_services WHERE status = 'running'), (SELECT COUNT(*) FROM scenarios WHERE status <> 'deleted'), (SELECT COUNT(*) FROM attachments), (SELECT COUNT(*) FROM beacon_listeners), (SELECT COUNT(*) FROM beacon_listeners WHERE status = 'running'), (SELECT COUNT(*) FROM beacon_victims), (SELECT COUNT(*) FROM campaign_targets WHERE status = 'active' AND send_status = 'pending'), (SELECT COUNT(*) FROM campaign_send_jobs WHERE status = 'pending'), (SELECT COUNT(*) FROM campaign_send_jobs WHERE status = 'running'), (SELECT COUNT(*) FROM campaign_send_jobs WHERE status = 'failed'), (SELECT finished_at FROM campaign_send_jobs WHERE status = 'failed' AND finished_at IS NOT NULL ORDER BY finished_at DESC, rowid DESC LIMIT 1)`).Scan(
		&e.Campaigns, &e.EmailTemplates, &e.SMTPAccounts, &e.ActiveSMTP, &e.SiteServices, &e.RunningSites, &e.Scenarios, &e.Attachments, &e.BeaconListeners, &e.RunningListeners, &e.BeaconVictims, &q.PendingTargets, &q.PendingJobs, &q.RunningJobs, &q.FailedJobs, &q.LastFailureAt); err != nil {
		return domainoperations.Stats{}, fmt.Errorf("operations aggregate stats: %w", err)
	}
	return stats, nil
}
func (s *Store) GetReadinessSnapshot(ctx context.Context) (domainoperations.ReadinessSnapshot, error) {
	var snap domainoperations.ReadinessSnapshot
	var f [7]int
	if err := s.cachedQueryRow(ctx,
		`SELECT (SELECT COUNT(*) FROM campaigns), EXISTS(SELECT 1 FROM org_units), EXISTS(SELECT 1 FROM persons), EXISTS(SELECT 1 FROM smtp_accounts), EXISTS(SELECT 1 FROM email_templates), EXISTS(SELECT 1 FROM scenarios WHERE status <> 'deleted'), EXISTS(SELECT 1 FROM site_services), EXISTS(SELECT 1 FROM site_services WHERE status = 'running')`).Scan(
		&snap.Campaigns, &f[0], &f[1], &f[2], &f[3], &f[4], &f[5], &f[6]); err != nil {
		return domainoperations.ReadinessSnapshot{}, fmt.Errorf("readiness snapshot: %w", err)
	}
	snap.HasOrgUnits, snap.HasPersons, snap.HasSMTP, snap.HasTemplates, snap.HasScenarios, snap.HasSites, snap.HasRunningSite = f[0] != 0, f[1] != 0, f[2] != 0, f[3] != 0, f[4] != 0, f[5] != 0, f[6] != 0
	return snap, nil
}
