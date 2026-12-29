package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"phishguard/internal/doctime"
	domainsmtp "phishguard/internal/domain/smtp"
)

type EmailBounce = domainsmtp.EmailBounce

const emailBounceCols = `email, reason, smtp_account_id, campaign_id, bounce_count, last_bounced_at, created_at`

func normalizeBounceEmail(raw string) string { return strings.ToLower(strings.TrimSpace(raw)) }
func scanEmailBounce(r rowScanner) (EmailBounce, error) {
	var b EmailBounce
	return b, r.Scan(&b.Email, &b.Reason, &b.SMTPAccountID, &b.CampaignID, &b.BounceCount, &b.LastBouncedAt, &b.CreatedAt)
}
func (s *Store) ListEmailBounces(ctx context.Context, search string, page, pageSize int) ([]EmailBounce, int, error) {
	return listLikePage(ctx, s.reader(ctx), "email_bounces", emailBounceCols, `last_bounced_at DESC, email ASC`, strings.TrimSpace(search), []string{"email", "reason"}, page, pageSize, scanEmailBounce)
}
func (s *Store) RecordEmailBounce(ctx context.Context, b EmailBounce) (EmailBounce, error) {
	addr := normalizeBounceEmail(b.Email)
	if addr == "" {
		return EmailBounce{}, fmt.Errorf("bounce email is required")
	}
	now, reason := doctime.Now(), strings.TrimSpace(b.Reason)
	if utf8.RuneCountInString(reason) > 512 {
		reason = string([]rune(reason)[:512])
	}
	if err := execOp(ctx, s.executor(ctx), "record email bounce",
		`INSERT INTO email_bounces (`+emailBounceCols+`) VALUES (?, ?, ?, ?, 1, ?, ?) ON CONFLICT(email) DO UPDATE SET reason = CASE WHEN excluded.reason != '' THEN excluded.reason ELSE email_bounces.reason END, smtp_account_id = CASE WHEN excluded.smtp_account_id != '' THEN excluded.smtp_account_id ELSE email_bounces.smtp_account_id END, campaign_id = CASE WHEN excluded.campaign_id != '' THEN excluded.campaign_id ELSE email_bounces.campaign_id END, bounce_count = email_bounces.bounce_count + 1, last_bounced_at = excluded.last_bounced_at`,
		addr, reason, b.SMTPAccountID, b.CampaignID, now, now); err != nil {
		return EmailBounce{}, err
	}
	out, err := getOne(ctx, s.reader(ctx), `SELECT `+emailBounceCols+` FROM email_bounces WHERE email = ?`, []any{addr}, scanEmailBounce)
	return out, wrapErr("read recorded email bounce", err)
}
func (s *Store) DeleteEmailBounce(ctx context.Context, email string) error {
	return wrapErr("delete email bounce", execMustAffect(ctx, s.executor(ctx), `DELETE FROM email_bounces WHERE email = ?`, normalizeBounceEmail(email)))
}
func (s *Store) IsEmailBounced(ctx context.Context, email string) (bool, string, error) {
	addr := normalizeBounceEmail(email)
	if addr == "" {
		return false, "", nil
	}
	reason, err := queryScalar[string](ctx, s.reader(ctx), `SELECT reason FROM email_bounces WHERE email = ?`, addr)
	if errors.Is(err, sql.ErrNoRows) {
		return false, "", nil
	}
	return err == nil, reason, wrapErr("check email bounce", err)
}

func (s *Store) ListBouncedEmails(ctx context.Context, emails []string) (map[string]string, error) {
	norm := make([]string, 0, len(emails))
	seen := make(map[string]struct{}, len(emails))
	for _, raw := range emails {
		if addr := normalizeBounceEmail(raw); addr != "" {
			if _, dup := seen[addr]; !dup {
				seen[addr] = struct{}{}
				norm = append(norm, addr)
			}
		}
	}
	out := make(map[string]string)
	if len(norm) == 0 {
		return out, nil
	}
	err := forEachChunked(ctx, s.reader(ctx), norm, func(ph string) string {
		return `SELECT email, reason FROM email_bounces WHERE email IN (` + ph + `)`
	}, nil, func(r rowScanner) error {
		var addr, reason string
		if err := r.Scan(&addr, &reason); err != nil {
			return err
		}
		out[addr] = reason
		return nil
	})
	return out, wrapErr("list bounced emails", err)
}
