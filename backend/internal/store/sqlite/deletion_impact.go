package sqlite

import "context"

func (s *Store) CampaignDeletionImpact(ctx context.Context, campaignID string) (CampaignDeletionImpact, error) {
	var out CampaignDeletionImpact
	err := s.reader(ctx).QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM campaign_targets WHERE campaign_id = ?),
		(SELECT COUNT(DISTINCT target_id) FROM (
			SELECT target_id FROM campaign_events WHERE campaign_id = ? AND event_type = 'form_submitted'
			UNION ALL SELECT target_id FROM campaign_events_archive WHERE campaign_id = ? AND event_type = 'form_submitted')),
		(SELECT COUNT(*) FROM (
			SELECT id FROM campaign_events WHERE campaign_id = ?
			UNION ALL SELECT id FROM campaign_events_archive WHERE campaign_id = ?)),
		(SELECT COUNT(*) FROM campaign_send_logs WHERE campaign_id = ?),
		(SELECT COUNT(*) FROM campaign_send_jobs WHERE campaign_id = ?),
		(SELECT COUNT(*) FROM campaign_tracking_tokens WHERE campaign_id = ?),
		(SELECT COUNT(*) FROM flow_sessions WHERE campaign_id = ? AND target_id NOT LIKE 'canary\_%' ESCAPE '\'),
		(SELECT COUNT(*) FROM build_audits WHERE campaign_id = ?),
		(SELECT COUNT(*) FROM beacon_victims WHERE campaign_id = ?)`,
		campaignID, campaignID, campaignID, campaignID, campaignID, campaignID, campaignID, campaignID, campaignID, campaignID, campaignID,
	).Scan(&out.Targets, &out.TargetsWithCredentials, &out.Events, &out.SendLogs,
		&out.SendJobs, &out.TrackingTokens, &out.FlowSessions, &out.BuildAudits, &out.BeaconVictims)
	return out, wrapErr("campaign deletion impact", err)
}

func (s *Store) SiteDeletionImpact(ctx context.Context, siteID string) (SiteDeletionImpact, error) {
	var out SiteDeletionImpact
	err := s.reader(ctx).QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM site_visit_logs WHERE site_service_id = ?),
		(SELECT COUNT(*) FROM site_assets WHERE site_id = ?),
		(SELECT COALESCE(SUM(size_bytes), 0) FROM site_assets WHERE site_id = ?),
		(SELECT COUNT(*) FROM campaigns WHERE site_service_id = ?),
		(SELECT COUNT(*) FROM site_callback_captures WHERE site_service_id = ?)`,
		siteID, siteID, siteID, siteID, siteID,
	).Scan(&out.VisitLogs, &out.Assets, &out.AssetBytes, &out.CampaignsBound, &out.CallbackCaptures)
	return out, wrapErr("site deletion impact", err)
}
