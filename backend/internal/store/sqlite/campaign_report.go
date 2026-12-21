package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"fishtool/internal/doctime"
)

func (s *Store) CampaignEventExtents(ctx context.Context, campaignID string) (map[string]EventExtent, error) {
	out := map[string]EventExtent{}
	if err := s.mergeTableEventExtents(ctx, "campaign_events", "idx_campaign_events_campaign_type_created", "idx_perf_ce_scanner_flag", campaignID, out); err != nil {
		return nil, err
	}
	hasArchive, err := s.hasArchiveEventsForCampaign(ctx, campaignID)
	if err != nil {
		return nil, wrapErr("campaign event extents: check archive", err)
	}
	if hasArchive {
		if err := s.mergeTableEventExtents(ctx, "campaign_events_archive", "idx_campaign_events_archive_type", "idx_perf_cea_scanner_flag", campaignID, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) mergeTableEventExtents(ctx context.Context, table, typeIdx, scannerIdx, campaignID string, out map[string]EventExtent) error {
	scanners := map[string]EventExtent{}
	if err := forEachRow(ctx, s.cached(),
		`SELECT event_type, MIN(created_at), MAX(created_at), COUNT(*) FROM `+table+` INDEXED BY `+scannerIdx+` WHERE campaign_id = ? AND scanner_suspected = 1 GROUP BY event_type`,
		[]any{campaignID}, func(r rowScanner) error {
			var et string
			var ext EventExtent
			if err := r.Scan(&et, &ext.First, &ext.Last, &ext.Count); err != nil {
				return err
			}
			scanners[et] = ext
			return nil
		}); err != nil {
		return fmt.Errorf("campaign event extents (%s scanners): %w", table, err)
	}

	type boundaryFix struct {
		eventType           string
		needFirst, needLast bool
		ext                 EventExtent
	}
	var fixes []boundaryFix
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
		`SELECT event_type, MIN(created_at), MAX(created_at), COUNT(*) FROM `+table+` INDEXED BY `+typeIdx+` WHERE campaign_id = ? GROUP BY event_type`,
		[]any{campaignID}, func(r rowScanner) error {
			var et string
			var ext EventExtent
			if err := r.Scan(&et, &ext.First, &ext.Last, &ext.Count); err != nil {
				return err
			}
			if sc, ok := scanners[et]; ok {
				ext.Count -= sc.Count
				if ext.Count <= 0 {
					return nil
				}
				if needFirst, needLast := sc.First.Valid() && !ext.First.Before(sc.First), sc.Last.Valid() && !ext.Last.After(sc.Last); needFirst || needLast {
					fixes = append(fixes, boundaryFix{eventType: et, needFirst: needFirst, needLast: needLast, ext: ext})
					return nil
				}
			}
			mergeExtent(et, ext)
			return nil
		}); err != nil {
		return fmt.Errorf("campaign event extents (%s): %w", table, err)
	}

	for _, f := range fixes {
		keep := true
		for _, b := range []struct {
			need     bool
			dir, tag string
			dst      *doctime.Instant
		}{{f.needFirst, "ASC", "first", &f.ext.First}, {f.needLast, "DESC", "last", &f.ext.Last}} {
			if !b.need {
				continue
			}
			err := s.cachedQueryRow(ctx,
				`SELECT created_at FROM `+table+` INDEXED BY `+typeIdx+` WHERE campaign_id = ? AND event_type = ? AND scanner_suspected = 0 ORDER BY created_at `+b.dir+` LIMIT 1`,
				campaignID, f.eventType).Scan(b.dst)
			if errors.Is(err, sql.ErrNoRows) {
				keep = false
				break
			}
			if err != nil {
				return fmt.Errorf("campaign event extents (%s %s): %w", table, b.tag, err)
			}
		}
		if keep {
			mergeExtent(f.eventType, f.ext)
		}
	}
	return nil
}

func (s *Store) CampaignFirstTouchByDay(ctx context.Context, campaignID string) ([]StageDayCount, error) {
	hasArchive, err := s.hasArchiveEventsForCampaign(ctx, campaignID)
	if err != nil {
		return nil, wrapErr("campaign first touch by day", err)
	}
	const cond = `campaign_id = ? AND scanner_suspected = 0 AND event_type IN ` + funnelEventTypesSQL +
		` AND +event_type IN ('email_opened', 'link_clicked', 'qr_scanned', 'form_submitted')`
	evFrom, args := eventsSource("target_id, event_type, created_date", "idx_perf_ce_funnel", "idx_perf_cea_funnel", cond, hasArchive, []any{campaignID})
	out, err := queryAllCached(ctx, s,
		`WITH firsts AS (SELECT target_id, event_type, MIN(created_date) AS day FROM `+evFrom+` GROUP BY target_id, event_type)
		SELECT day, event_type, COUNT(*) FROM firsts GROUP BY day, event_type ORDER BY day, event_type`,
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
