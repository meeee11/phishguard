package sqlite

import (
	"context"
	"fmt"
	"strings"
	"time"

	"phishguard/internal/doctime"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/secret"
	"phishguard/internal/store"
)

const (
	canaryTargetCols = `id, campaign_id, email, display_name, smtp_account_id, smtp_account_name,
		send_status, send_error, sent_at, opened_at, clicked_at, qr_scanned_at, visited_at,
		downloaded_at, submitted_at, callback_at, last_event_type, last_event_at, last_ip, created_at, updated_at`
	canaryTokenCols = `id, campaign_id, canary_target_id, token_hash, token_type,
		COALESCE(parent_token_id,''), label, expires_at, first_seen_at, last_seen_at, created_at`
)

func scanCanaryTarget(r rowScanner) (store.CanaryTarget, error) {
	var t store.CanaryTarget
	err := r.Scan(
		&t.ID, &t.CampaignID, &t.Email, &t.DisplayName, &t.SMTPAccountID, &t.SMTPAccountName,
		&t.SendStatus, &t.SendError, &t.SentAt, &t.OpenedAt, &t.ClickedAt, &t.QRScannedAt,
		&t.VisitedAt, &t.DownloadedAt, &t.SubmittedAt, &t.CallbackAt,
		&t.LastEventType, &t.LastEventAt, &t.LastIP, &t.CreatedAt, &t.UpdatedAt,
	)
	return t, err
}

func scanCanaryToken(r rowScanner) (store.CanaryToken, error) {
	var tok store.CanaryToken
	err := r.Scan(
		&tok.ID, &tok.CampaignID, &tok.CanaryTargetID, &tok.TokenHash, &tok.TokenType,
		&tok.ParentTokenID, &tok.Label, &tok.ExpiresAt, &tok.FirstSeenAt, &tok.LastSeenAt, &tok.CreatedAt,
	)
	return tok, err
}

func (s *Store) CreateCanaryTarget(ctx context.Context, t store.CanaryTarget) (store.CanaryTarget, error) {
	raw, err := secret.Token(128)
	if err != nil {
		return store.CanaryTarget{}, err
	}
	now := doctime.Now()
	t.ID = domaintracking.CanaryTargetIDPrefix + raw
	t.SendStatus = defaultStr(t.SendStatus, "pending")
	t.CreatedAt, t.UpdatedAt = now, now
	_, err = s.executor(ctx).ExecContext(ctx, `INSERT INTO campaign_canary_targets
		(id, campaign_id, email, display_name, smtp_account_id, smtp_account_name, send_status, send_error, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.CampaignID, t.Email, t.DisplayName, t.SMTPAccountID, t.SMTPAccountName,
		t.SendStatus, t.SendError, t.CreatedAt, t.UpdatedAt)
	return t, wrapErr("create canary target", err)
}

func (s *Store) GetCanaryTarget(ctx context.Context, campaignID, canaryTargetID string) (store.CanaryTarget, error) {
	t, err := getOne(ctx, s.reader(ctx), `SELECT `+canaryTargetCols+` FROM campaign_canary_targets WHERE campaign_id = ? AND id = ?`,
		[]any{campaignID, canaryTargetID}, scanCanaryTarget)
	return t, wrapErr("get canary target", err)
}

func (s *Store) ListCanaryTargets(ctx context.Context, campaignID string) ([]store.CanaryTarget, error) {
	list, err := queryAll(ctx, s.reader(ctx), `SELECT `+canaryTargetCols+` FROM campaign_canary_targets WHERE campaign_id = ? ORDER BY created_at DESC, id DESC`,
		[]any{campaignID}, scanCanaryTarget)
	return list, wrapErr("list canary targets", err)
}

func (s *Store) UpdateCanaryTargetSendResult(ctx context.Context, id, smtpAccountID, smtpAccountName, sendStatus, sendError string, sentAt doctime.Instant) error {
	now := doctime.Now()
	evType := "email_sent"
	if sendStatus == "failed" {
		evType = "email_failed"
	}
	_, err := s.executor(ctx).ExecContext(ctx, `UPDATE campaign_canary_targets
		SET smtp_account_id = ?, smtp_account_name = ?, send_status = ?, send_error = ?,
		    sent_at = CASE WHEN ? != 0 THEN ? ELSE sent_at END,
		    last_event_type = ?, last_event_at = ?, updated_at = ?
		WHERE id = ?`,
		smtpAccountID, smtpAccountName, sendStatus, sendError,
		boolToInt(sentAt.Valid()), sentAt, evType, now, now, id)
	return wrapErr("update canary target send result", err)
}

func (s *Store) CreateCanaryToken(ctx context.Context, tok store.CanaryToken) (store.CanaryToken, error) {
	id, err := secret.Token(128)
	if err != nil {
		return store.CanaryToken{}, err
	}
	now := doctime.Now()
	tok.ID, tok.CreatedAt = id, now
	tok.TokenType = defaultStr(tok.TokenType, string(domaintracking.TokenOpen))
	if !tok.ExpiresAt.Valid() {
		tok.ExpiresAt = doctime.New(now.Add(72 * time.Hour))
	}
	_, err = s.executor(ctx).ExecContext(ctx, `INSERT INTO campaign_canary_tokens
		(id, campaign_id, canary_target_id, token_hash, token_type, parent_token_id, label, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		tok.ID, tok.CampaignID, tok.CanaryTargetID, tok.TokenHash, tok.TokenType,
		nullIfEmpty(tok.ParentTokenID), tok.Label, tok.ExpiresAt, tok.CreatedAt)
	return tok, wrapErr("create canary token", err)
}

func (s *Store) GetCanaryTokenByHash(ctx context.Context, hash string) (store.CanaryToken, error) {
	tok, err := getOne(ctx, s.reader(ctx), `SELECT `+canaryTokenCols+` FROM campaign_canary_tokens WHERE token_hash = ?`,
		[]any{hash}, scanCanaryToken)
	return tok, wrapErr("get canary token", err)
}

func (s *Store) MarkCanaryTokenSeen(ctx context.Context, id string) error {
	now := doctime.Now()
	_, err := s.executor(ctx).ExecContext(ctx, `UPDATE campaign_canary_tokens SET first_seen_at = COALESCE(first_seen_at, ?), last_seen_at = ? WHERE id = ?`, now, now, id)
	return wrapErr("mark canary token seen", err)
}

func (s *Store) RecordCanaryEvent(ctx context.Context, ev store.CanaryEvent) (store.CanaryEvent, error) {
	id, err := secret.Token(128)
	if err != nil {
		return store.CanaryEvent{}, err
	}
	ev.ID = id
	if !ev.CreatedAt.Valid() {
		ev.CreatedAt = doctime.Now()
	}
	ev.MetadataJSON = defaultStr(strings.TrimSpace(ev.MetadataJSON), "{}")
	err = RunInTx(ctx, s.db, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if _, err := exec.ExecContext(txCtx, `INSERT INTO campaign_canary_events
			(id, campaign_id, canary_target_id, token_id, event_type, page_id, ip, user_agent, metadata_json, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			ev.ID, ev.CampaignID, ev.CanaryTargetID, nullIfEmpty(ev.TokenID), ev.EventType,
			ev.PageID, ev.IP, ev.UserAgent, ev.MetadataJSON, ev.CreatedAt); err != nil {
			return wrapErr("insert canary event", err)
		}
		var setCols []string
		var args []any
		addMilestone := func(col string) {
			setCols = append(setCols, col+` = COALESCE(`+col+`, ?)`)
			args = append(args, ev.CreatedAt)
		}
		switch ev.EventType {
		case "email_opened":
			addMilestone("opened_at")
		case "link_clicked":
			addMilestone("clicked_at")
		case "qr_scanned":
			addMilestone("qr_scanned_at")
			addMilestone("clicked_at")
		case "page_visited":
			addMilestone("visited_at")
		case "file_downloaded":
			addMilestone("downloaded_at")
		case "form_submitted":
			addMilestone("submitted_at")
		case "callback_captured":
			addMilestone("callback_at")
		}
		setCols = append(setCols, `last_event_type = ?`, `last_event_at = ?`, `updated_at = ?`)
		args = append(args, ev.EventType, ev.CreatedAt, ev.CreatedAt)
		if strings.TrimSpace(ev.IP) != "" {
			setCols = append(setCols, `last_ip = ?`)
			args = append(args, ev.IP)
		}
		args = append(args, ev.CanaryTargetID, ev.CampaignID)
		q := `UPDATE campaign_canary_targets SET ` + strings.Join(setCols, ", ") + ` WHERE id = ? AND campaign_id = ?`
		if _, err := exec.ExecContext(txCtx, q, args...); err != nil {
			return wrapErr("update canary target milestone", err)
		}
		return nil
	})
	return ev, err
}

func (s *Store) ListCanaryEvents(ctx context.Context, campaignID string, limit int) ([]store.CanaryEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	list, err := queryAll(ctx, s.reader(ctx), `SELECT e.id, e.campaign_id, e.canary_target_id, COALESCE(t.email,''), COALESCE(e.token_id,''),
		e.event_type, e.page_id, e.ip, e.user_agent, e.metadata_json, e.created_at
		FROM campaign_canary_events e
		LEFT JOIN campaign_canary_targets t ON t.id = e.canary_target_id
		WHERE e.campaign_id = ?
		ORDER BY e.created_at DESC, e.id DESC
		LIMIT ?`, []any{campaignID, limit}, func(r rowScanner) (store.CanaryEvent, error) {
		var ev store.CanaryEvent
		err := r.Scan(&ev.ID, &ev.CampaignID, &ev.CanaryTargetID, &ev.TargetEmail, &ev.TokenID,
			&ev.EventType, &ev.PageID, &ev.IP, &ev.UserAgent, &ev.MetadataJSON, &ev.CreatedAt)
		return ev, err
	})
	return list, wrapErr("list canary events", err)
}

func (s *Store) ListCanarySessionHashes(ctx context.Context, campaignID string) ([]string, error) {
	canaryLike := escapeLike(domaintracking.CanaryTargetIDPrefix) + "%"
	hashes, err := queryStrings(ctx, s.reader(ctx), `SELECT page_token_hash FROM flow_sessions WHERE campaign_id = ? AND target_id LIKE ? ESCAPE '\'`, campaignID, canaryLike)
	return hashes, wrapErr("list canary session hashes", err)
}

func (s *Store) ClearCanaryData(ctx context.Context, campaignID string) (int64, []string, error) {
	var deleted int64
	var hashes []string
	err := RunInTx(ctx, s.db, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		var err error
		canaryLike := escapeLike(domaintracking.CanaryTargetIDPrefix) + "%"
		hashes, err = queryStrings(txCtx, exec, `SELECT page_token_hash FROM flow_sessions WHERE campaign_id = ? AND target_id LIKE ? ESCAPE '\'`,
			campaignID, canaryLike)
		if err != nil {
			return fmt.Errorf("clear canary: list sessions: %w", err)
		}
		if _, err := exec.ExecContext(txCtx, `DELETE FROM flow_sessions WHERE campaign_id = ? AND target_id LIKE ? ESCAPE '\'`,
			campaignID, canaryLike); err != nil {
			return fmt.Errorf("clear canary: delete sessions: %w", err)
		}
		if _, err := exec.ExecContext(txCtx, `DELETE FROM campaign_canary_events WHERE campaign_id = ?`, campaignID); err != nil {
			return fmt.Errorf("clear canary: delete events: %w", err)
		}
		if _, err := exec.ExecContext(txCtx, `DELETE FROM campaign_canary_tokens WHERE campaign_id = ?`, campaignID); err != nil {
			return fmt.Errorf("clear canary: delete tokens: %w", err)
		}
		canaryPayloadIDs, perr := queryStrings(txCtx, exec, `SELECT payload_id FROM issued_payloads WHERE campaign_id = ? AND source = 'campaign_canary'`, campaignID)
		if perr != nil {
			return fmt.Errorf("clear canary: list payloads: %w", perr)
		}
		if len(canaryPayloadIDs) > 0 {
			type blobRef struct {
				sha   string
				count int
			}
			var refs []blobRef
			if err := forEachChunked(txCtx, exec, canaryPayloadIDs, func(ph string) string {
				return `SELECT blob_sha256, COUNT(*) FROM evidence_links WHERE payload_id IN (` + ph + `) GROUP BY blob_sha256`
			}, nil, func(r rowScanner) error {
				var br blobRef
				if err := r.Scan(&br.sha, &br.count); err != nil {
					return err
				}
				refs = append(refs, br)
				return nil
			}); err != nil {
				return fmt.Errorf("clear canary: read evidence refs: %w", err)
			}
			for _, table := range []string{"payload_observations", "payload_runs", "payload_seq_windows", "host_payload_links", "evidence_links", "build_records"} {
				if err := chunkStrings(canaryPayloadIDs, 400, func(chunk []string) error {
					_, derr := exec.ExecContext(txCtx, `DELETE FROM `+table+` WHERE payload_id IN (`+placeholders(len(chunk))+`)`, toAnySlice(chunk)...)
					return derr
				}); err != nil {
					return fmt.Errorf("clear canary: delete %s: %w", table, err)
				}
			}
			for _, br := range refs {
				if _, uerr := exec.ExecContext(txCtx, `UPDATE evidence_blobs SET ref_count = MAX(0, ref_count - ?) WHERE sha256 = ?`, br.count, br.sha); uerr != nil {
					return fmt.Errorf("clear canary: decrement evidence blob: %w", uerr)
				}
			}
			if _, err := exec.ExecContext(txCtx, `DELETE FROM issued_payloads WHERE campaign_id = ? AND source = 'campaign_canary'`, campaignID); err != nil {
				return fmt.Errorf("clear canary: delete issued payloads: %w", err)
			}
		}
		deleted, err = execAffected(txCtx, exec, `DELETE FROM campaign_canary_targets WHERE campaign_id = ?`, campaignID)
		return wrapErr("clear canary: delete targets", err)
	})
	return deleted, hashes, err
}
