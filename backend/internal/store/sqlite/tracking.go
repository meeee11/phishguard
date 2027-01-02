package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"phishguard/internal/doctime"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/secret"
)

type TrackingToken = domaintracking.TrackingToken
type CampaignEvent = domaintracking.CampaignEvent

const (
	campaignEventListColumns = `id, campaign_id, target_id, COALESCE(token_id,'') AS token_id, event_type,
		COALESCE(ip,'') AS ip, COALESCE(user_agent,'') AS user_agent, COALESCE(referer,'') AS referer,
		COALESCE(page_id,'') AS page_id, COALESCE(duration_ms,0) AS duration_ms,
		metadata_json, scanner_suspected, invalid_token_suspected, created_at, COALESCE(created_date,'') AS created_date`

	activeTargetEventFilter = `EXISTS (SELECT 1 FROM campaign_targets t WHERE t.id = campaign_events.target_id AND t.status = 'active')`
)

func scanCampaignEvent(r rowScanner) (CampaignEvent, error) {
	var e CampaignEvent
	err := r.Scan(&e.ID, &e.CampaignID, &e.TargetID, &e.TokenID, &e.EventType,
		&e.IP, &e.UserAgent, &e.Referer, &e.PageID, &e.DurationMs,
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
	_, err = s.executor(ctx).ExecContext(ctx, `INSERT INTO campaign_tracking_tokens
		(id, campaign_id, target_id, token_hash, token_type, parent_token_id, label, status, expires_at, created_at, secret_enc)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.CampaignID, t.TargetID, t.TokenHash, t.TokenType, nullIfEmpty(t.ParentTokenID), t.Label, t.Status, t.ExpiresAt, t.CreatedAt, nullIfEmpty(t.SecretEnc))
	return t, wrapErr("create tracking token", err)
}

func (s *Store) GetTrackingTokenByHash(ctx context.Context, hash string) (TrackingToken, error) {
	t, err := getOne(ctx, s.reader(ctx), `SELECT id, campaign_id, target_id, token_hash, token_type, COALESCE(parent_token_id,''),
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
	n, err := execAffected(ctx, s.executor(ctx), `UPDATE campaign_tracking_tokens SET first_seen_at = ?, last_seen_at = ? WHERE id = ? AND first_seen_at IS NULL`, now, now, id)
	if err != nil || n == 1 {
		return n == 1, err
	}
	_, err = s.executor(ctx).ExecContext(ctx, `UPDATE campaign_tracking_tokens SET last_seen_at = ? WHERE id = ?`, now, id)
	return false, err
}

func (s *Store) TouchTokenSeen(ctx context.Context, id string) error {
	now := doctime.Now()
	_, err := s.executor(ctx).ExecContext(ctx, `UPDATE campaign_tracking_tokens SET first_seen_at = COALESCE(first_seen_at, ?), last_seen_at = ? WHERE id = ?`, now, now, id)
	return wrapErr("touch token seen", err)
}

func extractEventMetaPathAndField(metaJSON, eventType string) (path, fieldKey string) {
	trimmed := strings.TrimSpace(metaJSON)
	if trimmed != "" && trimmed != "{}" && trimmed != "null" {
		var m struct {
			Path     string `json:"path"`
			FromPath string `json:"from_path"`
			PagePath string `json:"page_path"`
			Field    string `json:"field"`
			Href     string `json:"href"`
		}
		if json.Unmarshal([]byte(trimmed), &m) == nil {
			if m.Path != "" {
				path = m.Path
			} else if m.FromPath != "" {
				path = m.FromPath
			} else if m.PagePath != "" {
				path = m.PagePath
			}
			if m.Field != "" {
				fieldKey = m.Field
			} else if m.Href != "" {
				fieldKey = m.Href
			}
		}
	}
	if fieldKey == "" {
		switch eventType {
		case "input_focused", "input_blurred", "input_typed", "button_clicked", "page_link_clicked", "file_downloaded":
			fieldKey = eventType
		}
	}
	return path, fieldKey
}

func (s *Store) WriteCampaignEvent(ctx context.Context, e CampaignEvent) error {
	id, err := secret.OrderedToken()
	if err != nil {
		return err
	}
	e.ID = id
	if !e.CreatedAt.Valid() {
		e.CreatedAt = doctime.Now()
	}
	e.CreatedDate, e.MetadataJSON = e.CreatedAt.Date(), defaultStr(e.MetadataJSON, "{}")
	evPath, fieldKey := extractEventMetaPathAndField(e.MetadataJSON, e.EventType)
	return s.RunInTx(ctx, func(txCtx context.Context) error {
		if _, err := s.executor(txCtx).ExecContext(txCtx, `INSERT INTO campaign_events
			(id, campaign_id, target_id, token_id, event_type, ip, user_agent, referer, page_id, duration_ms, path, metadata_json, scanner_suspected, invalid_token_suspected, created_at, created_date)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			e.ID, e.CampaignID, e.TargetID, nullIfEmpty(e.TokenID), e.EventType, e.IP, e.UserAgent, e.Referer,
			nullIfEmpty(e.PageID), e.DurationMs, evPath, e.MetadataJSON,
			e.ScannerSuspected, e.InvalidTokenSuspected, e.CreatedAt, e.CreatedDate); err != nil {
			return wrapErr("write campaign event", err)
		}
		if e.TargetID != "" && e.ScannerSuspected == 0 && e.InvalidTokenSuspected == 0 {
			return s.rollupCampaignTargetEvent(txCtx, e, fieldKey)
		}
		return nil
	})
}

func (s *Store) rollupCampaignTargetEvent(ctx context.Context, e CampaignEvent, fieldKey string) error {
	ts := e.CreatedAt
	isSent := boolToInt(e.EventType == "email_sent")
	isOpen := boolToInt(e.EventType == "email_opened")
	isClick := boolToInt(e.EventType == "link_clicked" || e.EventType == "qr_scanned")
	isQR := boolToInt(e.EventType == "qr_scanned")
	isInteract := boolToInt(e.EventType == "input_focused" || e.EventType == "input_blurred" || e.EventType == "input_typed" ||
		e.EventType == "button_clicked" || e.EventType == "page_link_clicked" || e.EventType == "file_downloaded")
	isPageLink := boolToInt(e.EventType == "page_link_clicked")
	isDownload := boolToInt(e.EventType == "file_downloaded")
	isSubmit := boolToInt(e.EventType == "form_submitted")
	isExec := boolToInt(e.EventType == "payload_executed")
	isNonOpenSignal := boolToInt(isClick == 1 || isPageLink == 1 || isDownload == 1 || isSubmit == 1 || isExec == 1 || e.EventType == "flow_completed")

	touchToken := ""
	if isInteract == 1 && fieldKey != "" {
		touchToken = "|" + strings.ReplaceAll(fieldKey, "|", "_") + "|"
	}
	ua := strings.TrimSpace(e.UserAgent)

	const q = `UPDATE campaign_targets SET
		sent_count = sent_count + ?,
		first_sent_at = CASE WHEN ? = 1 AND (first_sent_at IS NULL OR ? < first_sent_at) THEN ? ELSE first_sent_at END,
		open_count = open_count + ?,
		first_opened_at = CASE WHEN ? = 1 AND (first_opened_at IS NULL OR ? < first_opened_at) THEN ? ELSE first_opened_at END,
		last_opened_at = CASE WHEN ? = 1 AND (last_opened_at IS NULL OR ? > last_opened_at) THEN ? ELSE last_opened_at END,
		click_count = click_count + ?,
		first_clicked_at = CASE WHEN ? = 1 AND (first_clicked_at IS NULL OR ? < first_clicked_at) THEN ? ELSE first_clicked_at END,
		last_clicked_at = CASE WHEN ? = 1 AND (last_clicked_at IS NULL OR ? > last_clicked_at) THEN ? ELSE last_clicked_at END,
		qr_count = qr_count + ?,
		first_qr_at = CASE WHEN ? = 1 AND (first_qr_at IS NULL OR ? < first_qr_at) THEN ? ELSE first_qr_at END,
		first_interacted_at = CASE WHEN ? = 1 AND (first_interacted_at IS NULL OR ? < first_interacted_at) THEN ? ELSE first_interacted_at END,
		touched_keys = CASE WHEN ? != '' AND instr(touched_keys, ?) = 0 THEN touched_keys || ? ELSE touched_keys END,
		fields_touched_count = CASE WHEN ? != '' AND instr(touched_keys, ?) = 0 THEN fields_touched_count + 1 ELSE fields_touched_count END,
		page_link_count = page_link_count + ?,
		download_count = download_count + ?,
		first_downloaded_at = CASE WHEN ? = 1 AND (first_downloaded_at IS NULL OR ? < first_downloaded_at) THEN ? ELSE first_downloaded_at END,
		last_downloaded_at = CASE WHEN ? = 1 AND (last_downloaded_at IS NULL OR ? > last_downloaded_at) THEN ? ELSE last_downloaded_at END,
		submit_count = submit_count + ?,
		first_submitted_at = CASE WHEN ? = 1 AND (first_submitted_at IS NULL OR ? < first_submitted_at) THEN ? ELSE first_submitted_at END,
		last_submitted_at = CASE WHEN ? = 1 AND (last_submitted_at IS NULL OR ? > last_submitted_at) THEN ? ELSE last_submitted_at END,
		first_executed_at = CASE WHEN ? = 1 AND (first_executed_at IS NULL OR ? < first_executed_at) THEN ? ELSE first_executed_at END,
		last_event_at = CASE WHEN last_event_at IS NULL OR ? > last_event_at THEN ? ELSE last_event_at END,
		dwell_ms = CASE WHEN ? > dwell_ms THEN ? ELSE dwell_ms END,
		last_ua = CASE WHEN ? = 1 AND ? != '' AND (last_ua_at IS NULL OR ? >= last_ua_at) THEN ? ELSE last_ua END,
		last_ua_at = CASE WHEN ? = 1 AND ? != '' AND (last_ua_at IS NULL OR ? >= last_ua_at) THEN ? ELSE last_ua_at END,
		last_open_ua = CASE WHEN ? = 1 AND ? != '' AND (last_open_ua_at IS NULL OR ? >= last_open_ua_at) THEN ? ELSE last_open_ua END,
		last_open_ua_at = CASE WHEN ? = 1 AND ? != '' AND (last_open_ua_at IS NULL OR ? >= last_open_ua_at) THEN ? ELSE last_open_ua_at END
	WHERE id = ?`
	if _, err := s.executor(ctx).ExecContext(ctx, q,
		isSent, isSent, ts, ts,
		isOpen, isOpen, ts, ts, isOpen, ts, ts,
		isClick, isClick, ts, ts, isClick, ts, ts,
		isQR, isQR, ts, ts,
		isInteract, ts, ts,
		touchToken, touchToken, touchToken,
		touchToken, touchToken,
		isPageLink,
		isDownload, isDownload, ts, ts, isDownload, ts, ts,
		isSubmit, isSubmit, ts, ts, isSubmit, ts, ts,
		isExec, ts, ts,
		ts, ts,
		e.DurationMs, e.DurationMs,
		isNonOpenSignal, ua, ts, ua,
		isNonOpenSignal, ua, ts, ts,
		isOpen, ua, ts, ua,
		isOpen, ua, ts, ts,
		e.TargetID,
	); err != nil {
		return wrapErr("rollup campaign target event", err)
	}
	if isSubmit == 1 {
		_, _ = s.executor(ctx).ExecContext(ctx, `UPDATE site_services SET submission_count = submission_count + 1
			WHERE id = (SELECT site_service_id FROM campaigns WHERE id = ? AND site_service_id != '')
			  AND EXISTS (SELECT 1 FROM campaign_targets WHERE id = ? AND status = 'active')`,
			e.CampaignID, e.TargetID)
	}
	return nil
}

// RecordTargetDwell folds high-frequency heartbeat/leave/focus dwell metrics directly
// onto campaign_targets without inserting noise rows into campaign_events.
func (s *Store) RecordTargetDwell(ctx context.Context, targetID string, dwellMs int64, touchedFields []string, at doctime.Instant) error {
	if targetID == "" {
		return nil
	}
	if !at.Valid() {
		at = doctime.Now()
	}
	var tokens []string
	if len(touchedFields) > 0 {
		seen := make(map[string]struct{}, len(touchedFields))
		for _, fk := range touchedFields {
			trimmed := strings.TrimSpace(fk)
			if trimmed == "" {
				continue
			}
			tok := "|" + strings.ReplaceAll(trimmed, "|", "_") + "|"
			if _, dup := seen[tok]; dup {
				continue
			}
			seen[tok] = struct{}{}
			tokens = append(tokens, tok)
		}
	}
	if len(tokens) == 0 {
		_, err := s.executor(ctx).ExecContext(ctx, `UPDATE campaign_targets SET
			dwell_ms = CASE WHEN ? > dwell_ms THEN ? ELSE dwell_ms END,
			last_event_at = CASE WHEN last_event_at IS NULL OR ? > last_event_at THEN ? ELSE last_event_at END
			WHERE id = ?`, dwellMs, dwellMs, at, at, targetID)
		return wrapErr("record target dwell", err)
	}
	return s.RunInTx(ctx, func(txCtx context.Context) error {
		var existing string
		err := s.reader(txCtx).QueryRowContext(txCtx, `SELECT touched_keys FROM campaign_targets WHERE id = ?`, targetID).Scan(&existing)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return wrapErr("read target touched keys", err)
		}
		var sb strings.Builder
		sb.WriteString(existing)
		added := 0
		for _, tok := range tokens {
			if !strings.Contains(existing, tok) {
				sb.WriteString(tok)
				added++
			}
		}
		_, err = s.executor(txCtx).ExecContext(txCtx, `UPDATE campaign_targets SET
			dwell_ms = CASE WHEN ? > dwell_ms THEN ? ELSE dwell_ms END,
			first_interacted_at = CASE WHEN first_interacted_at IS NULL OR ? < first_interacted_at THEN ? ELSE first_interacted_at END,
			touched_keys = ?,
			fields_touched_count = fields_touched_count + ?,
			last_event_at = CASE WHEN last_event_at IS NULL OR ? > last_event_at THEN ? ELSE last_event_at END
			WHERE id = ?`, dwellMs, dwellMs, at, at, sb.String(), added, at, at, targetID)
		return wrapErr("record target dwell fields", err)
	})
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
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM campaign_events WHERE `+where,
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
	const feedTypes = `('form_submitted','file_downloaded','payload_executed','link_clicked','qr_scanned','email_opened','page_link_clicked','flow_completed')`
	q := `SELECT ` + campaignEventListColumns + ` FROM campaign_events
		WHERE campaign_id = ? AND invalid_token_suspected = 0 AND event_type IN ` + feedTypes + ` AND ` + activeTargetEventFilter + `
		ORDER BY created_at DESC, rowid DESC LIMIT ?`
	return queryAll(ctx, s.reader(ctx), q, []any{campaignID, limit}, scanCampaignEvent)
}
