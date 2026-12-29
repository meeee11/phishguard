package sqlite

import (
	"context"
	"fmt"

	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
)

func (s *Store) CampaignEventExtents(ctx context.Context, campaignID string) (map[string]EventExtent, error) {
	out := map[string]EventExtent{}
	countedState := string(domaincampaign.DrillCountedTargetState)
	if err := forEachRow(ctx, s.reader(ctx),
		`SELECT e.event_type, MIN(e.created_at), MAX(e.created_at), COUNT(*)
		 FROM campaign_events e
		 JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = ?
		 WHERE e.campaign_id = ? AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0
		 GROUP BY e.event_type`,
		[]any{countedState, campaignID}, func(r rowScanner) error {
			var et string
			var ext EventExtent
			if err := r.Scan(&et, &ext.First, &ext.Last, &ext.Count); err != nil {
				return err
			}
			if ext.Count > 0 {
				out[et] = ext
			}
			return nil
		}); err != nil {
		return nil, fmt.Errorf("campaign event extents: %w", err)
	}
	return out, nil
}

func (s *Store) CampaignFirstTouchByDay(ctx context.Context, campaignID string) ([]StageDayCount, error) {
	countedState := string(domaincampaign.DrillCountedTargetState)
	out, err := queryAll(ctx, s.reader(ctx),
		`WITH firsts AS (
			SELECT e.target_id,
				CASE WHEN e.event_type IN ('link_clicked', 'qr_scanned') THEN 'link_clicked' ELSE e.event_type END AS stage,
				MIN(e.created_date) AS day
			FROM campaign_events e
			JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = ?
			WHERE e.campaign_id = ? AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0
			  AND e.event_type IN ('email_sent', 'email_opened', 'link_clicked', 'qr_scanned', 'form_submitted')
			GROUP BY e.target_id, stage
		)
		SELECT day, stage, COUNT(*) FROM firsts GROUP BY day, stage ORDER BY day, stage`,
		[]any{countedState, campaignID}, func(r rowScanner) (StageDayCount, error) {
			var row StageDayCount
			return row, r.Scan(&row.Day, &row.Stage, &row.Count)
		})
	return out, wrapErr("campaign first touch by day", err)
}

func (s *Store) PreviousCompletedCampaign(ctx context.Context, campaignID string, createdAt doctime.Instant) (Campaign, error) {
	cutoff, ok := createdAt.Encode()
	if !ok {
		return Campaign{}, ErrNotFound
	}
	c, err := getOne(ctx, s.reader(ctx),
		`SELECT id, name, org_name, status, created_at FROM campaigns WHERE status = 'completed' AND archived_at IS NULL AND id != ? AND created_at < ? ORDER BY created_at DESC LIMIT 1`,
		[]any{campaignID, cutoff}, func(r rowScanner) (Campaign, error) {
			var c Campaign
			return c, r.Scan(&c.ID, &c.Name, &c.OrgName, &c.Status, &c.CreatedAt)
		})
	return c, wrapErr("previous completed campaign", err)
}
