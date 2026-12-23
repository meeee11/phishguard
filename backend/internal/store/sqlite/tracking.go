package sqlite

import (
	"context"
	"strings"

	"fishtool/internal/doctime"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/secret"
)

type TrackingToken = domaintracking.TrackingToken
type CampaignEvent = domaintracking.CampaignEvent

const (
	campaignEventListColumns = `id, campaign_id, target_id, COALESCE(token_id,'') AS token_id, event_type,
		COALESCE(ip,'') AS ip, COALESCE(user_agent,'') AS user_agent, COALESCE(referer,'') AS referer,
		COALESCE(page_id,'') AS page_id, COALESCE(visible_state,'') AS visible_state, COALESCE(duration_ms,0) AS duration_ms,
		metadata_json, scanner_suspected, invalid_token_suspected, created_at, COALESCE(created_date,'') AS created_date`

	activeTargetEventFilter = `EXISTS (SELECT 1 FROM campaign_targets t WHERE t.id = campaign_events.target_id AND t.status = 'active')`
)

func scanCampaignEvent(r rowScanner) (CampaignEvent, error) {
	var e CampaignEvent
	err := r.Scan(&e.ID, &e.CampaignID, &e.TargetID, &e.TokenID, &e.EventType,
		&e.IP, &e.UserAgent, &e.Referer, &e.PageID, &e.VisibleState, &e.DurationMs,
		&e.MetadataJSON, &e.ScannerSuspected, &e.InvalidTokenSuspected, &e.CreatedAt, &e.CreatedDate)
	return e, err
}

func (s *Store) CreateTrackingToken(ctx context.Context, t TrackingToken) (TrackingToken, error) {
	id, err := secret.Token(128)
	if err != nil {
		return TrackingToken{}, err
	}
	now := doctime.Now()
	t.ID, t.CreatedAt, t.Status, t.TokenType = id, now, defaultStr(t.Status, "active"), defaultStr(t.TokenType, "open")
	if !t.ExpiresAt.Valid() {
		t.ExpiresAt = doctime.New(now.AddDate(0, 3, 0))
	}
	_, err = s.cachedExec(ctx, `INSERT INTO campaign_tracking_tokens
		(id, campaign_id, target_id, token_hash, token_type, parent_token_id, label, status, expires_at, created_at, secret_enc)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.CampaignID, t.TargetID, t.TokenHash, t.TokenType, nullIfEmpty(t.ParentTokenID), t.Label, t.Status, t.ExpiresAt, t.CreatedAt, nullIfEmpty(t.SecretEnc))
	return t, wrapErr("create tracking token", err)
}

func (s *Store) GetTrackingTokenByHash(ctx context.Context, hash string) (TrackingToken, error) {
	t, err := getOneCached(ctx, s, `SELECT id, campaign_id, target_id, token_hash, token_type, COALESCE(parent_token_id,''),
		label, status, expires_at, revoked_at, COALESCE(revoke_reason,''), first_seen_at, last_seen_at, created_at
		FROM campaign_tracking_tokens WHERE token_hash = ?`, []any{hash}, func(r rowScanner) (TrackingToken, error) {
		var t TrackingToken
		return t, r.Scan(&t.ID, &t.CampaignID, &t.TargetID, &t.TokenHash, &t.TokenType, &t.ParentTokenID, &t.Label,
			&t.Status, &t.ExpiresAt, &t.RevokedAt, &t.RevokeReason, &t.FirstSeenAt, &t.LastSeenAt, &t.CreatedAt)
	})
	return t, wrapErr("get tracking token", err)
}

func (s *Store) MarkTokenSeen(ctx context.Context, id string) (bool, error) {
	now := doctime.Now()
	n, err := execAffected(ctx, s.cached(), `UPDATE campaign_tracking_tokens SET first_seen_at = ?, last_seen_at = ? WHERE id = ? AND first_seen_at IS NULL`, now, now, id)
	if err != nil || n == 1 {
		return n == 1, err
	}
	_, err = s.cachedExec(ctx, `UPDATE campaign_tracking_tokens SET last_seen_at = ? WHERE id = ?`, now, id)
	return false, err
}

func (s *Store) TouchTokenSeen(ctx context.Context, id string) error {
	now := doctime.Now()
	_, err := s.cachedExec(ctx, `UPDATE campaign_tracking_tokens SET first_seen_at = COALESCE(first_seen_at, ?), last_seen_at = ? WHERE id = ?`, now, now, id)
	return wrapErr("touch token seen", err)
}

func (s *Store) WriteCampaignEvent(ctx context.Context, e CampaignEvent) error {
	id, err := secret.Token(128)
	if err != nil {
		return err
	}
	e.ID = id
	if !e.CreatedAt.Valid() {
		e.CreatedAt = doctime.Now()
	}
	e.CreatedDate, e.MetadataJSON = e.CreatedAt.Date(), defaultStr(e.MetadataJSON, "{}")
	_, err = s.cachedExec(ctx, `INSERT INTO campaign_events
		(id, campaign_id, target_id, token_id, event_type, ip, user_agent, referer, page_id, visible_state, duration_ms, metadata_json, scanner_suspected, invalid_token_suspected, created_at, created_date)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.CampaignID, e.TargetID, nullIfEmpty(e.TokenID), e.EventType, e.IP, e.UserAgent, e.Referer,
		nullIfEmpty(e.PageID), nullIfEmpty(e.VisibleState), e.DurationMs, e.MetadataJSON,
		e.ScannerSuspected, e.InvalidTokenSuspected, e.CreatedAt, e.CreatedDate)
	return wrapErr("write campaign event", err)
}

func (s *Store) ListCampaignEvents(ctx context.Context, campaignID string, page, pageSize int) ([]CampaignEvent, int, error) {
	return s.listCampaignEvents(ctx, campaignID, "", page, pageSize)
}

func (s *Store) ListCampaignEventsByType(ctx context.Context, campaignID, eventType string, page, pageSize int) ([]CampaignEvent, int, error) {
	return s.listCampaignEvents(ctx, campaignID, eventType, page, pageSize)
}

func (s *Store) listCampaignEvents(ctx context.Context, campaignID, eventType string, page, pageSize int) ([]CampaignEvent, int, error) {
	where, args := `campaign_id = ? AND `+activeTargetEventFilter, []any{campaignID}
	if eventType != "" {
		where += ` AND event_type = ?`
		args = append(args, eventType)
	}
	return listPage(ctx, s.cached(), `SELECT COUNT(*) FROM campaign_events WHERE `+where,
		`SELECT `+campaignEventListColumns+` FROM campaign_events WHERE `+where+` ORDER BY created_at DESC, rowid DESC`,
		args, page, pageSize, scanCampaignEvent)
}

func (s *Store) ListTargetEvents(ctx context.Context, campaignID, targetID string, page, pageSize int) ([]CampaignEvent, int, error) {
	return s.ListTargetEventsFiltered(ctx, campaignID, targetID, page, pageSize, nil)
}

func (s *Store) ListTargetEventsFiltered(ctx context.Context, campaignID, targetID string, page, pageSize int, userAgentFilters []string) ([]CampaignEvent, int, error) {
	where, args := `campaign_id = ? AND target_id = ? AND `+activeTargetEventFilter, []any{campaignID, targetID}
	var uaConds []string
	for _, p := range userAgentFilters {
		if p = strings.TrimSpace(p); p != "" {
			uaConds = append(uaConds, `COALESCE(user_agent, '') NOT LIKE ? ESCAPE '\'`)
			args = append(args, "%"+escapeLike(p)+"%")
		}
	}
	if len(uaConds) > 0 {
		where += ` AND (` + strings.Join(uaConds, ` AND `) + `)`
	}
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM campaign_events WHERE `+where,
		`SELECT `+campaignEventListColumns+` FROM campaign_events WHERE `+where+` ORDER BY created_at DESC, rowid DESC`,
		args, page, pageSize, scanCampaignEvent)
}

func escapeLike(value string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(value)
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Store) ListWarRoomLiveFeed(ctx context.Context, campaignID string, limit int) ([]CampaignEvent, error) {
	if limit <= 0 {
		limit = 50
	}
	const feedTypes = `('email_opened','link_clicked','qr_scanned','page_link_clicked','file_downloaded','form_submitted','flow_completed','payload_executed')`
	q := `SELECT ` + campaignEventListColumns + ` FROM campaign_events
		WHERE campaign_id = ? AND invalid_token_suspected = 0 AND event_type IN ` + feedTypes + ` AND ` + activeTargetEventFilter + `
		ORDER BY created_at DESC, rowid DESC LIMIT ?`
	return queryAll(ctx, s.cached(), q, []any{campaignID, limit}, scanCampaignEvent)
}
