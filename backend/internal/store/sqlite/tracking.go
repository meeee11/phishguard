package sqlite

import (
	"context"
	"fmt"
	"strings"

	"fishtool/internal/doctime"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/secret"
)

type TrackingToken = domaintracking.TrackingToken
type CampaignEvent = domaintracking.CampaignEvent

const (
	archiveEventBatch = 5000

	campaignEventListColumns = `id, campaign_id, target_id, COALESCE(token_id,'') AS token_id, event_type,
		COALESCE(ip,'') AS ip, COALESCE(user_agent,'') AS user_agent, COALESCE(referer,'') AS referer,
		COALESCE(page_id,'') AS page_id, COALESCE(visible_state,'') AS visible_state, COALESCE(duration_ms,0) AS duration_ms,
		metadata_json, scanner_suspected, invalid_token_suspected, created_at, COALESCE(created_date,'') AS created_date`

	campaignEventOuterColumns = `id, campaign_id, target_id, token_id, event_type, ip, user_agent, referer,
		page_id, visible_state, duration_ms, metadata_json, scanner_suspected, invalid_token_suspected, created_at, created_date`

	campaignEventMoveColumns = `id, campaign_id, target_id, token_id, event_type, ip, user_agent, referer,
		page_id, visible_state, duration_ms, metadata_json, scanner_suspected,
		invalid_token_suspected, forward_suspected, created_at, created_date`

	campaignEventsReadBoth             = `SELECT ` + campaignEventListColumns + `, rowid AS _rowid FROM campaign_events WHERE `
	campaignEventsReadCloseThenArchive = ` UNION ALL SELECT ` + campaignEventListColumns + `, 0 AS _rowid FROM campaign_events_archive WHERE `
)

var activeTargetEventFilter = activeTargetEventFilterOn("campaign_events")

func activeTargetEventFilterOn(table string) string {
	return `EXISTS (SELECT 1 FROM campaign_targets t WHERE t.id = ` + table + `.target_id AND t.status = 'active')`
}

// eventsSource returns a parenthesized derived-table subquery over campaign_events
// (or a live+archive UNION ALL subquery, doubling args when archived) so callers
// can safely attach aliases, JOINs, WHERE filters, or GROUP BY clauses regardless
// of whether archive rows exist.
func eventsSource(cols, liveIdx, archIdx, cond string, hasArchive bool, args []any) (string, []any) {
	idx := func(name string) string {
		if name == "" {
			return ""
		}
		return ` INDEXED BY ` + name
	}
	if !hasArchive {
		return `(SELECT ` + cols + ` FROM campaign_events` + idx(liveIdx) + ` WHERE ` + cond + `)`, args
	}
	src := `(SELECT ` + cols + ` FROM campaign_events` + idx(liveIdx) + ` WHERE ` + cond +
		` UNION ALL SELECT ` + cols + ` FROM campaign_events_archive` + idx(archIdx) + ` WHERE ` + cond + `)`
	return src, append(append([]any{}, args...), args...)
}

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

func (s *Store) existsCached(ctx context.Context, q string, args ...any) (bool, error) {
	n, err := queryScalar[int](ctx, s.cached(), q, args...)
	return n == 1, err
}

func (s *Store) hasArchiveEventsForCampaign(ctx context.Context, campaignID string) (bool, error) {
	return s.existsCached(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_events_archive WHERE campaign_id = ? LIMIT 1)`, campaignID)
}

func (s *Store) hasAnyArchiveEvents(ctx context.Context) (bool, error) {
	return s.existsCached(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_events_archive LIMIT 1)`)
}

func (s *Store) hasNonActiveTargets(ctx context.Context) (bool, error) {
	return s.existsCached(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_targets WHERE status IN ('excluded','removed') LIMIT 1)`)
}

func (s *Store) hasArchiveEventsForCampaigns(ctx context.Context, campaignIDs []string) (bool, error) {
	if len(campaignIDs) == 0 {
		return false, nil
	}
	if len(campaignIDs) == 1 {
		return s.hasArchiveEventsForCampaign(ctx, campaignIDs[0])
	}
	exec, found := s.reader(ctx), false
	err := chunkStrings(campaignIDs, addTargetsBatchSize, func(chunk []string) error {
		if found {
			return nil
		}
		n, err := queryScalar[int](ctx, exec, `SELECT EXISTS(SELECT 1 FROM campaign_events_archive WHERE campaign_id IN (`+placeholders(len(chunk))+`) LIMIT 1)`, toAnySlice(chunk)...)
		found = n == 1
		return err
	})
	return found, err
}

func (s *Store) campaignEventFlags(ctx context.Context, campaignID string) (hasArchive, hasNonActive bool, err error) {
	var arch, nonAct int
	err = s.cachedQueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_events_archive WHERE campaign_id = ? LIMIT 1),
		EXISTS(SELECT 1 FROM campaign_targets WHERE status IN ('excluded','removed') LIMIT 1)`, campaignID).Scan(&arch, &nonAct)
	return arch == 1, nonAct == 1, err
}

func (s *Store) ListCampaignEvents(ctx context.Context, campaignID string, page, pageSize int) ([]CampaignEvent, int, error) {
	return s.listCampaignEvents(ctx, campaignID, "", page, pageSize)
}

func (s *Store) ListCampaignEventsByType(ctx context.Context, campaignID, eventType string, page, pageSize int) ([]CampaignEvent, int, error) {
	return s.listCampaignEvents(ctx, campaignID, eventType, page, pageSize)
}

func (s *Store) listCampaignEvents(ctx context.Context, campaignID, eventType string, page, pageSize int) ([]CampaignEvent, int, error) {
	hasArchive, hasNonActive, err := s.campaignEventFlags(ctx, campaignID)
	if err != nil {
		return nil, 0, err
	}
	liveWhere, args := `campaign_id = ?`, []any{campaignID}
	if eventType != "" {
		liveWhere += ` AND event_type = ?`
		args = append(args, eventType)
	}
	if hasNonActive {
		liveWhere += ` AND ` + activeTargetEventFilter
	}
	if !hasArchive {
		return listPage(ctx, s.cached(), `SELECT COUNT(*) FROM campaign_events WHERE `+liveWhere,
			`SELECT `+campaignEventListColumns+` FROM campaign_events WHERE `+liveWhere+` ORDER BY created_at DESC, rowid DESC`,
			args, page, pageSize, scanCampaignEvent)
	}
	exec := s.reader(ctx)
	archiveWhere := `campaign_id = ? AND ` + activeTargetEventFilterOn("campaign_events_archive") + ` AND EXISTS (SELECT 1 FROM campaigns c WHERE c.id = campaign_events_archive.campaign_id)`
	if eventType != "" {
		archiveWhere += ` AND event_type = ?`
	}
	doubleArgs := append(append([]any{}, args...), args...)
	if limit, offset, paged := pageLimitOffset(page, pageSize); paged {
		total, err := queryCount(ctx, exec,
			`SELECT (SELECT COUNT(*) FROM campaign_events WHERE `+liveWhere+`) + (SELECT COUNT(*) FROM campaign_events_archive WHERE `+archiveWhere+`)`,
			doubleArgs...)
		if err != nil {
			return nil, 0, err
		}
		if total == 0 || offset >= total {
			return []CampaignEvent{}, total, nil
		}
		topK := limit + offset
		q := `SELECT ` + campaignEventOuterColumns + ` FROM (
			SELECT * FROM (` + campaignEventsReadBoth + liveWhere + ` ORDER BY created_at DESC, rowid DESC, id DESC LIMIT ?)
			UNION ALL
			SELECT * FROM (SELECT ` + campaignEventListColumns + `, 0 AS _rowid FROM campaign_events_archive WHERE ` + archiveWhere + ` ORDER BY created_at DESC, id DESC LIMIT ?)
		) ORDER BY created_at DESC, _rowid DESC, id DESC LIMIT ? OFFSET ?`
		qArgs := append(append(append(append([]any{}, args...), topK), args...), topK, limit, offset)
		out, err := queryAll(ctx, exec, q, qArgs, scanCampaignEvent)
		return out, total, err
	}
	read := campaignEventsReadBoth + liveWhere + campaignEventsReadCloseThenArchive + archiveWhere
	out, err := queryAll(ctx, exec, `SELECT `+campaignEventOuterColumns+` FROM (`+read+`) ORDER BY created_at DESC, _rowid DESC, id DESC`, doubleArgs, scanCampaignEvent)
	return out, len(out), err
}

func (s *Store) ListTargetEvents(ctx context.Context, campaignID, targetID string, page, pageSize int) ([]CampaignEvent, int, error) {
	return s.ListTargetEventsFiltered(ctx, campaignID, targetID, page, pageSize, nil)
}

func (s *Store) ListTargetEventsFiltered(ctx context.Context, campaignID, targetID string, page, pageSize int, userAgentFilters []string) ([]CampaignEvent, int, error) {
	exec := s.reader(ctx)
	hasArchive, err := s.hasArchiveEventsForCampaign(ctx, campaignID)
	if err != nil {
		return nil, 0, err
	}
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
	if !hasArchive {
		return listPage(ctx, exec, `SELECT COUNT(*) FROM campaign_events WHERE `+where,
			`SELECT `+campaignEventListColumns+` FROM campaign_events WHERE `+where+` ORDER BY created_at DESC, rowid DESC`,
			args, page, pageSize, scanCampaignEvent)
	}
	doubleArgs := append(append([]any{}, args...), args...)
	archiveWhere := strings.Replace(where, activeTargetEventFilter, activeTargetEventFilterOn("campaign_events_archive"), 1) +
		` AND EXISTS (SELECT 1 FROM campaigns c WHERE c.id = campaign_events_archive.campaign_id)`
	read := campaignEventsReadBoth + where + campaignEventsReadCloseThenArchive + archiveWhere
	return listPage(ctx, exec,
		`SELECT (SELECT COUNT(*) FROM campaign_events WHERE `+where+`) + (SELECT COUNT(*) FROM campaign_events_archive WHERE `+archiveWhere+`)`,
		`SELECT `+campaignEventOuterColumns+` FROM (`+read+`) ORDER BY created_at DESC, _rowid DESC`,
		doubleArgs, page, pageSize, scanCampaignEvent)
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

func (s *Store) ArchiveEndedCampaignEvents(ctx context.Context, endedBefore doctime.Instant) (int64, error) {
	ids, err := queryStrings(ctx, s.reader(ctx), `SELECT c.id FROM campaigns c
		WHERE c.status IN ('completed','cancelled') AND c.updated_at < ?
		  AND EXISTS (SELECT 1 FROM campaign_events e WHERE e.campaign_id = c.id)
		ORDER BY c.updated_at ASC LIMIT 20`, endedBefore)
	if err != nil {
		return 0, wrapErr("archive ended campaign events: candidates", err)
	}
	var moved int64
	for _, id := range ids {
		n, err := s.archiveOneCampaign(ctx, id)
		if err != nil {
			return moved, err
		}
		moved += n
	}
	return moved, nil
}

func (s *Store) ListRecentCampaignEventsByType(ctx context.Context, campaignID, eventType string, limit int) ([]CampaignEvent, error) {
	if limit <= 0 {
		limit = 5000
	}
	hasArchive, err := s.hasArchiveEventsForCampaign(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	liveWhere, args := `campaign_id = ? AND `+activeTargetEventFilter, []any{campaignID}
	if eventType != "" {
		liveWhere += ` AND event_type = ?`
		args = append(args, eventType)
	}
	if !hasArchive {
		qArgs := append(append([]any{}, args...), limit)
		return queryAll(ctx, s.cached(), `SELECT `+campaignEventListColumns+` FROM campaign_events WHERE `+liveWhere+` ORDER BY created_at DESC, rowid DESC LIMIT ?`, qArgs, scanCampaignEvent)
	}
	archiveWhere := `campaign_id = ? AND ` + activeTargetEventFilterOn("campaign_events_archive") + ` AND EXISTS (SELECT 1 FROM campaigns c WHERE c.id = campaign_events_archive.campaign_id)`
	if eventType != "" {
		archiveWhere += ` AND event_type = ?`
	}
	q := `SELECT ` + campaignEventOuterColumns + ` FROM (
		SELECT * FROM (` + campaignEventsReadBoth + liveWhere + ` ORDER BY created_at DESC, rowid DESC LIMIT ?)
		UNION ALL
		SELECT * FROM (SELECT ` + campaignEventListColumns + `, 0 AS _rowid FROM campaign_events_archive WHERE ` + archiveWhere + ` ORDER BY created_at DESC LIMIT ?)
	) ORDER BY created_at DESC, _rowid DESC LIMIT ?`
	qArgs := append(append(append(append([]any{}, args...), limit), args...), limit, limit)
	return queryAll(ctx, s.reader(ctx), q, qArgs, scanCampaignEvent)
}

func (s *Store) archiveOneCampaign(ctx context.Context, campaignID string) (int64, error) {
	ids, err := queryStrings(ctx, s.reader(ctx),
		`SELECT id FROM campaign_events WHERE campaign_id = ? ORDER BY created_at ASC, rowid ASC LIMIT ?`,
		campaignID, archiveEventBatch)
	if err != nil {
		return 0, fmt.Errorf("archive campaign events (select %s): %w", campaignID, err)
	}
	if len(ids) == 0 {
		return 0, nil
	}
	var moved int64
	err = RunInTx(ctx, s.db, func(txctx context.Context) error {
		exec := s.executor(txctx)
		return chunkStrings(ids, addTargetsBatchSize, func(chunk []string) error {
			ph := placeholders(len(chunk))
			qArgs := make([]any, 0, len(chunk)+1)
			qArgs = append(qArgs, campaignID)
			for _, id := range chunk {
				qArgs = append(qArgs, id)
			}
			if _, err := exec.ExecContext(txctx,
				`INSERT OR IGNORE INTO campaign_events_archive (`+campaignEventMoveColumns+`)
				SELECT `+campaignEventMoveColumns+` FROM campaign_events
				WHERE campaign_id = ? AND id IN (`+ph+`)`, qArgs...); err != nil {
				return fmt.Errorf("archive campaign events (insert %s): %w", campaignID, err)
			}
			n, err := execAffected(txctx, exec,
				`DELETE FROM campaign_events WHERE campaign_id = ? AND id IN (`+ph+`)`, qArgs...)
			if err != nil {
				return fmt.Errorf("archive campaign events (delete %s): %w", campaignID, err)
			}
			moved += n
			return nil
		})
	})
	return moved, err
}
