package sqlite

import (
	"context"
	"fmt"

	"fishtool/internal/doctime"
	domaincampaign "fishtool/internal/domain/campaign"
)

func (s *Store) CampaignEventExtents(ctx context.Context, campaignID string) (map[string]EventExtent, error) {
	out := map[string]EventExtent{}
	if err := s.mergeTableEventExtents(ctx, "campaign_events", campaignID, out); err != nil {
		return nil, err
	}
	hasArchive, err := s.hasArchiveEventsForCampaign(ctx, campaignID)
	if err != nil {
		return nil, wrapErr("campaign event extents: check archive", err)
	}
	if hasArchive {
		if err := s.mergeTableEventExtents(ctx, "campaign_events_archive", campaignID, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) mergeTableEventExtents(ctx context.Context, table, campaignID string, out map[string]EventExtent) error {
	countedState := string(domaincampaign.DrillCountedTargetState)
	mergeExtent := func(et string, ext EventExtent) {
		if prev, ok := out[et]; ok {
			if ext.First.Valid() && (!prev.First.Valid() || ext.First.Before(prev.First)) {
				prev.First = ext.First
			}
			if ext.Last.Valid() && (!prev.Last.Valid() || ext.Last.After(prev.Last)) {
				prev.Last = ext.Last
			}
			prev.Count += ext.Count
			out[et] = prev
		} else {
			out[et] = ext
		}
	}

	if err := forEachRow(ctx, s.cached(),
		`SELECT e.event_type, MIN(e.created_at), MAX(e.created_at), COUNT(*)
		 FROM `+table+` e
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
				mergeExtent(et, ext)
			}
			return nil
		}); err != nil {
		return fmt.Errorf("campaign event extents (%s): %w", table, err)
	}
	return nil
}

func (s *Store) CampaignFirstTouchByDay(ctx context.Context, campaignID string) ([]StageDayCount, error) {
	hasArchive, err := s.hasArchiveEventsForCampaign(ctx, campaignID)
	if err != nil {
		return nil, wrapErr("campaign first touch by day", err)
	}
	countedState := string(domaincampaign.DrillCountedTargetState)
	const cond = `campaign_id = ? AND scanner_suspected = 0 AND invalid_token_suspected = 0 AND event_type IN ('email_sent', 'email_opened', 'link_clicked', 'qr_scanned', 'form_submitted')`
	evFrom, args := eventsSource("target_id, event_type, created_date", "", "", cond, hasArchive, []any{campaignID})
	args = append(args, countedState)
	out, err := queryAllCached(ctx, s,
		`WITH firsts AS (
			SELECT e.target_id,
				CASE WHEN e.event_type IN ('link_clicked', 'qr_scanned') THEN 'link_clicked' ELSE e.event_type END AS stage,
				MIN(e.created_date) AS day
			FROM `+evFrom+` e
			JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = ?
			GROUP BY e.target_id, stage
		)
		SELECT day, stage, COUNT(*) FROM firsts GROUP BY day, stage ORDER BY day, stage`,
		args, func(r rowScanner) (StageDayCount, error) {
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
	c, err := getOneCached(ctx, s,
		`SELECT id, name, org_name, status, created_at FROM campaigns WHERE status = 'completed' AND archived_at = 0 AND id != ? AND created_at < ? ORDER BY created_at DESC LIMIT 1`,
		[]any{campaignID, cutoff}, func(r rowScanner) (Campaign, error) {
			var c Campaign
			return c, r.Scan(&c.ID, &c.Name, &c.OrgName, &c.Status, &c.CreatedAt)
		})
	return c, wrapErr("previous completed campaign", err)
}
