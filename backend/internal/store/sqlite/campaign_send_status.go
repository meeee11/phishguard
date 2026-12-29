package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	"phishguard/internal/secret"
	"phishguard/internal/store"
	"phishguard/internal/util"
)

const (
	interruptedSendMessage   = domaincampaign.InterruptedSendMessage
	campaignSendableStatuses = `('scheduled','running')`

	sendLogSelectSQL = `SELECT l.id, l.campaign_id, l.target_id, l.email, COALESCE(l.smtp_account_id,''), COALESCE(sa.name,''),
		l.action, l.status, l.message, COALESCE(l.open_token_id,''), COALESCE(l.click_token_id,''), COALESCE(l.click_token_hash,''), l.created_at
		FROM campaign_send_logs l LEFT JOIN smtp_accounts sa ON sa.id = l.smtp_account_id`
)

func scanSendLog(r rowScanner) (CampaignSendLog, error) {
	var l CampaignSendLog
	err := r.Scan(&l.ID, &l.CampaignID, &l.TargetID, &l.Email, &l.SMTPAccountID, &l.SMTPAccountName,
		&l.Action, &l.Status, &l.Message, &l.OpenTokenID, &l.ClickTokenID, &l.ClickTokenHash, &l.CreatedAt)
	return l, err
}

func (s *Store) ClaimTargetSend(ctx context.Context, targetID, jobID string) (bool, error) {
	now := doctime.Now()
	n, err := execAffected(ctx, s.executor(ctx), `UPDATE campaign_targets SET send_status=?, claim_action=?, claim_at=?, claim_job_id=?, updated_at=?
		WHERE id=? AND status='active' AND send_status=? AND EXISTS (SELECT 1 FROM campaigns c WHERE c.id = campaign_targets.campaign_id AND c.status IN `+campaignSendableStatuses+`)
		AND (? = '' OR NOT EXISTS (SELECT 1 FROM campaign_send_jobs j WHERE j.id = ? AND j.status != 'running'))`,
		domaincampaign.SendClaimed, domaincampaign.ClaimSend, now, jobID, now, targetID, domaincampaign.SendPending, jobID, jobID)
	return n == 1, wrapErr("claim target send", err)
}

func (s *Store) ClaimManualResend(ctx context.Context, targetID, jobID string) (bool, error) {
	now := doctime.Now()
	n, err := execAffected(ctx, s.executor(ctx), `UPDATE campaign_targets SET send_status=?, claim_action=?, claim_at=?, claim_job_id=?, updated_at=?
		WHERE id=? AND status='active' AND send_status IN (?,?)`,
		domaincampaign.SendClaimed, domaincampaign.ClaimResend, now, jobID, now, targetID, domaincampaign.SendSent, domaincampaign.SendFailed)
	return n == 1, wrapErr("claim manual resend", err)
}

func (s *Store) TouchTargetClaim(ctx context.Context, targetID, jobID string) error {
	n, err := execAffected(ctx, s.executor(ctx), `UPDATE campaign_targets SET claim_at = ? WHERE id = ? AND send_status = 'claimed' AND claim_job_id = ?`, doctime.Now(), targetID, jobID)
	if err != nil {
		return wrapErr("touch target claim", err)
	}
	if n == 0 {
		return store.ErrTargetClaimLost
	}
	return nil
}

func (s *Store) RecordTargetOutcome(ctx context.Context, in CampaignTargetOutcome) (bool, error) {
	if in.TargetID == "" {
		return false, fmt.Errorf("record target outcome: target id is empty")
	}
	if in.Status != domaincampaign.SendSent && in.Status != domaincampaign.SendFailed {
		return false, fmt.Errorf("record target outcome: %q is not an outcome", in.Status)
	}
	action, now, recorded, claimLost := defaultStr(in.Action, "send"), doctime.Now(), false, false
	err := s.RunInTx(ctx, func(txctx context.Context) error {
		n, err := execAffected(txctx, s.executor(txctx), `UPDATE campaign_targets
			SET send_status=CASE WHEN ?=? THEN ? WHEN first_sent_at IS NOT NULL THEN ? ELSE ? END,
				send_error=CASE WHEN ?=? THEN '' ELSE ? END, claim_action='', claim_at=NULL, claim_job_id='',
				first_sent_at=CASE WHEN ?=? THEN COALESCE(first_sent_at, ?) ELSE first_sent_at END,
				last_sent_at=CASE WHEN ?=? THEN ? ELSE last_sent_at END, updated_at=?
			WHERE id=? AND status='active' AND send_status=? AND claim_job_id=?`,
			in.Status, domaincampaign.SendSent, domaincampaign.SendSent, domaincampaign.SendSent, in.Status,
			in.Status, domaincampaign.SendSent, in.Message, in.Status, domaincampaign.SendSent, now,
			in.Status, domaincampaign.SendSent, now, now, in.TargetID, domaincampaign.SendClaimed, in.ClaimJobID)
		if err != nil {
			return wrapErr("record target outcome", err)
		}
		if n == 0 {
			status, err := queryScalar[string](txctx, s.reader(txctx), `SELECT status FROM campaign_targets WHERE id = ?`, in.TargetID)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && status != "active") {
				return nil
			}
			if err != nil {
				return wrapErr("record target outcome: classify", err)
			}
			claimLost = true
			return nil
		}
		recorded = true
		if err := s.writeSendLog(txctx, CampaignSendLog{
			CampaignID: in.CampaignID, TargetID: in.TargetID, Email: in.Email, SMTPAccountID: in.SMTPAccountID,
			Action: action, Status: string(in.Status), Message: in.Message,
			OpenTokenID: in.OpenTokenID, ClickTokenID: in.ClickTokenID, ClickTokenHash: in.ClickTokenHash,
		}); err != nil || in.EventType == "" {
			return err
		}
		return s.WriteCampaignEvent(txctx, CampaignEvent{CampaignID: in.CampaignID, TargetID: in.TargetID, EventType: in.EventType})
	})
	if err != nil {
		return false, err
	}
	if claimLost {
		return false, store.ErrTargetClaimLost
	}
	return recorded, nil
}

func (s *Store) ListFailedTargetIDs(ctx context.Context, campaignID string) ([]string, error) {
	ids, err := queryStrings(ctx, s.reader(ctx),
		`SELECT id FROM campaign_targets WHERE campaign_id = ? AND status = 'active' AND send_status = ? ORDER BY rowid ASC`,
		campaignID, domaincampaign.SendFailed)
	return ids, wrapErr("list failed target ids", err)
}

func (s *Store) ReleaseTargetClaim(ctx context.Context, targetID, jobID string) error {
	_, err := s.executor(ctx).ExecContext(ctx,
		`UPDATE campaign_targets SET send_status = CASE WHEN claim_action = ? THEN CASE WHEN first_sent_at IS NOT NULL THEN ? ELSE ? END ELSE ? END, claim_action='', claim_at=NULL, claim_job_id='', updated_at=? WHERE id=? AND status='active' AND send_status=? AND claim_job_id=?`,
		domaincampaign.ClaimResend, domaincampaign.SendSent, domaincampaign.SendFailed, domaincampaign.SendPending, doctime.Now(), targetID, domaincampaign.SendClaimed, jobID)
	return wrapErr("release target claim", err)
}

func (s *Store) ReconcileClaimedTargets(ctx context.Context, message string) (int, error) {
	n, err := execAffected(ctx, s.executor(ctx), `UPDATE campaign_targets SET send_status=CASE WHEN first_sent_at IS NOT NULL THEN ? ELSE ? END, send_error=?, claim_action='', claim_at=NULL, claim_job_id='', updated_at=? WHERE send_status=? AND status='active'`,
		domaincampaign.SendSent, domaincampaign.SendFailed, defaultStr(message, interruptedSendMessage), doctime.Now(), domaincampaign.SendClaimed)
	return int(n), wrapErr("reconcile claimed targets", err)
}

func (s *Store) ReapAbandonedTargetClaims(ctx context.Context, minAge time.Duration, message string) (int, error) {
	now := util.Now()
	n, err := execAffected(ctx, s.executor(ctx), `UPDATE campaign_targets SET send_status=CASE WHEN first_sent_at IS NOT NULL THEN ? ELSE ? END, send_error=?, claim_action='', claim_at=NULL, claim_job_id='', updated_at=? WHERE status='active' AND send_status=? AND (claim_at IS NULL OR claim_at <= ?)`,
		domaincampaign.SendSent, domaincampaign.SendFailed, defaultStr(message, interruptedSendMessage), doctime.New(now), domaincampaign.SendClaimed, doctime.New(now.Add(-minAge)))
	return int(n), wrapErr("reap abandoned target claims", err)
}

func (s *Store) ResetFailedTargets(ctx context.Context, campaignID string) (int, error) {
	n, err := execAffected(ctx, s.executor(ctx), `UPDATE campaign_targets SET send_status=?, send_error='', updated_at=? WHERE campaign_id=? AND status='active' AND send_status=?`,
		domaincampaign.SendPending, doctime.Now(), campaignID, domaincampaign.SendFailed)
	return int(n), wrapErr("reset failed targets", err)
}

func (s *Store) writeSendLog(ctx context.Context, log CampaignSendLog) error {
	id, err := secret.Token(128)
	if err != nil {
		return wrapErr("generate token", err)
	}
	log.ID, log.CreatedAt = id, doctime.Now()
	_, err = s.executor(ctx).ExecContext(ctx, `INSERT INTO campaign_send_logs (id, campaign_id, target_id, email, smtp_account_id, action, status, message, open_token_id, click_token_id, click_token_hash, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		log.ID, log.CampaignID, log.TargetID, log.Email, log.SMTPAccountID, log.Action, log.Status, log.Message, log.OpenTokenID, log.ClickTokenID, log.ClickTokenHash, log.CreatedAt)
	return wrapErr("write send log", err)
}

func (s *Store) ListSendLogsFiltered(ctx context.Context, campaignID, search, status string, page, pageSize int) ([]CampaignSendLog, int, error) {
	var w whereBuilder
	w.add(`l.campaign_id = ?`, campaignID)
	w.like(strings.TrimSpace(search), "l.email", "l.message", "l.action", "COALESCE(sa.name,'')")
	w.eq("l.status", strings.TrimSpace(status))
	where := w.sql()
	list, total, err := listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM campaign_send_logs l LEFT JOIN smtp_accounts sa ON sa.id = l.smtp_account_id`+where,
		sendLogSelectSQL+where+` ORDER BY l.created_at DESC, l.rowid DESC`, w.args, page, pageSize, scanSendLog)
	return list, total, wrapErr("list send logs", err)
}

func (s *Store) ListSendLogsInWindow(ctx context.Context, campaignID string, from, to doctime.Instant, action string, limit int) ([]CampaignSendLog, error) {
	var w whereBuilder
	w.add(`l.campaign_id = ?`, campaignID)
	if from.Valid() {
		w.add(`l.created_at >= ?`, from)
	}
	if to.Valid() {
		w.add(`l.created_at <= ?`, to)
	}
	w.eq("l.action", strings.TrimSpace(action))
	list, err := queryAll(ctx, s.reader(ctx), sendLogSelectSQL+w.sql()+` ORDER BY l.created_at ASC, l.rowid ASC LIMIT ?`, append(w.args, defaultLimit(limit, 500)), scanSendLog)
	return list, wrapErr("list send logs in window", err)
}
