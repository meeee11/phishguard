package sqlite

import (
	"context"
	"fmt"
	"strings"

	"phishguard/internal/doctime"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/secret"
	"phishguard/internal/store"
)

type TargetLinkStatus = domaintracking.TargetLinkStatus

const (
	revokeReasonOperator      = "operator_revoked"
	revokeReasonTargetRemoved = "target_removed"
)

func trimNonEmpty(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}
func (s *Store) CreateDistributionTokens(ctx context.Context, tokens []TrackingToken, markSent bool) error {
	if len(tokens) == 0 {
		return nil
	}
	return RunInTx(ctx, s.db, func(txctx context.Context) error {
		exec, now := s.executor(txctx), doctime.Now()
		defaultExpiry := doctime.New(now.AddDate(0, 3, 0))
		stmt, err := exec.PrepareContext(txctx,
			`INSERT INTO campaign_tracking_tokens (id, campaign_id, target_id, token_hash, token_type, parent_token_id, label, status, expires_at, created_at, secret_enc) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return fmt.Errorf("prepare distribution tokens: %w", err)
		}
		defer stmt.Close()
		ids := make([]string, len(tokens))
		for i, t := range tokens {
			id, err := secret.Token(128)
			if err != nil {
				return err
			}
			if !t.ExpiresAt.Valid() {
				t.ExpiresAt = defaultExpiry
			}
			if _, err := stmt.ExecContext(txctx, id, t.CampaignID, t.TargetID, t.TokenHash,
				defaultStr(t.TokenType, "open"), nullIfEmpty(t.ParentTokenID), t.Label,
				defaultStr(t.Status, "active"), t.ExpiresAt, now, nullIfEmpty(t.SecretEnc)); err != nil {
				return fmt.Errorf("create distribution tokens: %w", err)
			}
			ids[i] = t.TargetID
		}
		if !markSent {
			return nil
		}
		return markTargetsDeliveredExternallyInCampaign(txctx, exec, tokens[0].CampaignID, ids)
	})
}
func (s *Store) GetLatestActiveClickTokens(ctx context.Context, campaignID string, targetIDs []string) ([]TrackingToken, error) {
	ids := trimNonEmpty(targetIDs)
	if len(ids) == 0 {
		return nil, nil
	}
	now := doctime.Now()
	var out []TrackingToken
	err := chunkStrings(ids, 400, func(chunk []string) error {
		return forEachRow(ctx, s.reader(ctx),
			`SELECT target_id, secret_enc, expires_at FROM (SELECT t.target_id, COALESCE(t.secret_enc, '') AS secret_enc, t.expires_at, ROW_NUMBER() OVER (PARTITION BY t.target_id ORDER BY t.rowid DESC) AS rn FROM campaign_tracking_tokens t WHERE t.campaign_id = ? AND t.token_type = 'click' AND t.status = 'active' AND t.label = '' AND t.secret_enc IS NOT NULL AND t.secret_enc != '' AND t.expires_at > ? AND t.target_id IN (`+placeholders(len(chunk))+`)) WHERE rn = 1 ORDER BY target_id`,
			append([]any{campaignID, now}, toAnySlice(chunk)...), func(r rowScanner) error {
				var t TrackingToken
				if err := r.Scan(&t.TargetID, &t.SecretEnc, &t.ExpiresAt); err != nil {
					return err
				}
				out = append(out, t)
				return nil
			})
	})
	return out, wrapErr("latest click tokens", err)
}
func (s *Store) GetTargetLinkStatuses(ctx context.Context, campaignID, search string, page, pageSize int) ([]TargetLinkStatus, int, error) {
	exec := s.reader(ctx)
	var w whereBuilder
	w.add(`t.campaign_id = ? AND t.status = 'active'`, campaignID)
	w.like(search, "t.address", "t.display_name", "t.org_path_snapshot")
	where := w.sql()
	limit, offset, paged := pageLimitOffset(page, pageSize)
	skipCount := paged && store.SkipCountFromContext(ctx)
	total := 0
	if paged && !skipCount {
		var err error
		total, err = countIfPaged(ctx, exec, `SELECT COUNT(*) FROM campaign_targets t`+where, w.args, pageSize)
		if err != nil {
			return nil, 0, fmt.Errorf("target link statuses: %w", err)
		}
		if total == 0 || offset >= total {
			return []TargetLinkStatus{}, total, nil
		}
	}
	targetPage, qArgs := `SELECT t.id, t.address, COALESCE(t.display_name, '') AS display_name, t.send_status, t.created_at, t.rowid AS target_rowid FROM campaign_targets t`+where+` ORDER BY t.created_at, t.rowid`, append([]any{}, w.args...)
	if paged {
		targetPage, qArgs = targetPage+` LIMIT ? OFFSET ?`, append(qArgs, limit, offset)
	}
	now := doctime.Now()
	out, err := queryAll(ctx, exec,
		`WITH target_page AS (`+targetPage+`) SELECT tp.id, tp.address, tp.display_name, tp.send_status, COALESCE(SUM(CASE WHEN tt.token_type = 'click' AND tt.label = '' AND tt.status = 'active' AND tt.expires_at > ? THEN 1 ELSE 0 END), 0), COALESCE(SUM(CASE WHEN tt.token_type = 'click' AND tt.label = '' AND tt.status = 'revoked' THEN 1 ELSE 0 END), 0), MAX(CASE WHEN tt.token_type = 'click' AND tt.label = '' THEN tt.created_at END) FROM target_page tp LEFT JOIN campaign_tracking_tokens tt ON tt.campaign_id = ? AND tt.target_id = tp.id GROUP BY tp.id, tp.address, tp.display_name, tp.send_status, tp.created_at, tp.target_rowid ORDER BY tp.created_at, tp.target_rowid`,
		append(qArgs, now, campaignID), func(r rowScanner) (TargetLinkStatus, error) {
			var item TargetLinkStatus
			return item, r.Scan(&item.TargetID, &item.Email, &item.DisplayName, &item.SendStatus, &item.ActiveLinks, &item.RevokedLinks, &item.LastTokenAt)
		})
	if err != nil {
		return nil, 0, fmt.Errorf("target link statuses: %w", err)
	}
	if !paged || skipCount {
		total = len(out)
	}
	return out, total, nil
}
func revokeTargetLinks(ctx context.Context, exec sqlExecutor, campaignID string, targetIDs []string, reason string) (int64, error) {
	ids := trimNonEmpty(targetIDs)
	if len(ids) == 0 {
		return 0, nil
	}
	types := []any{string(domaintracking.TokenClick), string(domaintracking.TokenQR), string(domaintracking.TokenOpen), string(domaintracking.TokenPage)}
	now, total := doctime.Now(), int64(0)
	err := chunkStrings(ids, 400, func(chunk []string) error {
		n, err := execAffected(ctx, exec,
			`UPDATE campaign_tracking_tokens SET status = 'revoked', revoked_at = ?, revoke_reason = ? WHERE campaign_id = ? AND status = 'active' AND token_type IN (`+placeholders(len(types))+`) AND target_id IN (`+placeholders(len(chunk))+`)`,
			append(append([]any{now, reason, campaignID}, types...), toAnySlice(chunk)...)...)
		total += n
		return err
	})
	return total, wrapErr("revoke target links", err)
}
func (s *Store) RevokeTargetLinks(ctx context.Context, campaignID string, targetIDs []string) (int64, error) {
	return revokeTargetLinks(ctx, s.executor(ctx), campaignID, targetIDs, revokeReasonOperator)
}
func (s *Store) MarkTargetsDeliveredExternally(ctx context.Context, campaignID string, targetIDs []string) error {
	if len(targetIDs) == 0 {
		return nil
	}
	return RunInTx(ctx, s.db, func(txctx context.Context) error {
		return markTargetsDeliveredExternallyInCampaign(txctx, s.executor(txctx), campaignID, targetIDs)
	})
}
func markTargetsDeliveredExternallyInCampaign(ctx context.Context, exec sqlExecutor, campaignID string, targetIDs []string) error {
	if len(targetIDs) == 0 {
		return nil
	}
	now := doctime.Now()
	return chunkStrings(targetIDs, addTargetsBatchSize, func(chunk []string) error {
		ph := placeholders(len(chunk))
		qArgs := append([]any{campaignID}, toAnySlice(chunk)...)
		newlySent, err := queryAll(ctx, exec,
			`SELECT id FROM campaign_targets WHERE status='active' AND send_status NOT IN ('sent','claimed') AND campaign_id=? AND id IN (`+ph+`)`,
			qArgs, func(r rowScanner) (string, error) {
				var id string
				return id, r.Scan(&id)
			})
		if err != nil {
			return wrapErr("list externally delivered targets", err)
		}
		if err := execOp(ctx, exec, "mark targets delivered externally",
			`UPDATE campaign_targets SET send_status='sent', send_error='', first_sent_at=COALESCE(first_sent_at, ?), last_sent_at=?, sent_count=sent_count+CASE WHEN send_status != 'sent' THEN 1 ELSE 0 END, last_event_at=CASE WHEN last_event_at IS NULL OR ? > last_event_at THEN ? ELSE last_event_at END, updated_at=? WHERE status='active' AND send_status != 'claimed' AND campaign_id=? AND id IN (`+ph+`)`,
			append([]any{now, now, now, now, now, campaignID}, toAnySlice(chunk)...)...); err != nil {
			return err
		}
		if len(newlySent) > 0 {
			evStmt, err := exec.PrepareContext(ctx,
				`INSERT INTO campaign_events (id, campaign_id, target_id, event_type, metadata_json, created_at, created_date) VALUES (?,?,?,'email_sent','{"channel":"external"}',?,?)`)
			if err != nil {
				return wrapErr("prepare external email_sent event", err)
			}
			defer evStmt.Close()
			dateStr := now.Date()
			for _, tid := range newlySent {
				evID, err := secret.OrderedToken()
				if err != nil {
					return err
				}
				if _, err := evStmt.ExecContext(ctx, evID, campaignID, tid, now, dateStr); err != nil {
					return wrapErr("record external email_sent event", err)
				}
			}
		}
		return nil
	})
}
