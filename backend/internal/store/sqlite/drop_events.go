package sqlite

import (
	"context"
	"fmt"
	"time"

	"phishguard/internal/doctime"
	"phishguard/internal/secret"
	"phishguard/internal/util"
)

const (
	maxDropEvents      = 2000
	dropThrottleWindow = time.Minute
)

func (s *Store) dropThrottled(key string, now time.Time) bool {
	s.dropThrottleMu.Lock()
	defer s.dropThrottleMu.Unlock()
	if s.dropThrottleLast == nil {
		s.dropThrottleLast = make(map[string]time.Time, 64)
	}
	if len(s.dropThrottleLast) >= 4096 {
		for k, ts := range s.dropThrottleLast {
			if now.Sub(ts) >= dropThrottleWindow {
				delete(s.dropThrottleLast, k)
			}
		}
		if len(s.dropThrottleLast) >= 4096 {
			clear(s.dropThrottleLast)
		}
	}
	if last, ok := s.dropThrottleLast[key]; ok && now.Sub(last) < dropThrottleWindow {
		return true
	}
	s.dropThrottleLast[key] = now
	return false
}

func (s *Store) WriteDropEvent(ctx context.Context, e DropEvent) error {
	if e.Kind == "" {
		return fmt.Errorf("drop event: kind is required")
	}
	if !e.CreatedAt.Valid() {
		now := util.Now()
		if s.dropThrottled(e.Kind+"|"+e.CampaignID+"|"+e.TargetID+"|"+e.Email, now) {
			return nil
		}
		e.CreatedAt = doctime.New(now)
	}
	id, err := secret.Token(128)
	if err != nil {
		return wrapErr("drop event: generate id", err)
	}
	exec := s.executor(ctx)
	if _, err := exec.ExecContext(ctx, `INSERT INTO drop_events (id, kind, stored, campaign_id, target_id, email, channel, detail, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, e.Kind, boolToInt(e.Stored), e.CampaignID, e.TargetID, e.Email, e.Channel, e.Detail, e.CreatedAt); err != nil {
		return wrapErr("write drop event", err)
	}
	if s.dropWrites.Add(1)%64 == 0 {
		if _, err := exec.ExecContext(ctx, `DELETE FROM drop_events WHERE id IN (SELECT id FROM drop_events ORDER BY created_at DESC, rowid DESC LIMIT -1 OFFSET ?)`, maxDropEvents); err != nil {
			return wrapErr("prune drop events", err)
		}
	}
	if s.onDropEvent != nil {
		s.onDropEvent()
	}
	return nil
}

func dropEventFilter(campaignID, kind string) (string, []any) {
	var w whereBuilder
	w.eq("campaign_id", campaignID)
	w.eq("kind", kind)
	return w.sql(), w.args
}

func (s *Store) ListDropEvents(ctx context.Context, campaignID, kind string, page, pageSize int) ([]DropEvent, int, error) {
	where, args := dropEventFilter(campaignID, kind)
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM drop_events`+where,
		`SELECT id, kind, stored, campaign_id, target_id, email, channel, detail, created_at,
		COALESCE((SELECT name FROM campaigns WHERE campaigns.id = drop_events.campaign_id),''),
		COALESCE((SELECT COALESCE(NULLIF(display_name,''), address) FROM campaign_targets WHERE campaign_targets.id = drop_events.target_id),'')
		FROM drop_events`+where+` ORDER BY created_at DESC, rowid DESC`,
		args, page, pageSize, func(r rowScanner) (DropEvent, error) {
			var e DropEvent
			var stored int
			err := r.Scan(&e.ID, &e.Kind, &stored, &e.CampaignID, &e.TargetID, &e.Email, &e.Channel, &e.Detail, &e.CreatedAt, &e.CampaignName, &e.TargetName)
			e.Stored = stored != 0
			return e, err
		})
}

func (s *Store) CountDropEventsByKind(ctx context.Context, campaignID string) (map[string]int, error) {
	where, args := dropEventFilter(campaignID, "")
	out, err := queryMap[string, int](ctx, s.reader(ctx), `SELECT kind, COUNT(*) FROM drop_events`+where+` GROUP BY kind`, args...)
	return out, wrapErr("count drop events", err)
}
