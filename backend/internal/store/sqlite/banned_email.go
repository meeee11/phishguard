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

type (
	BannedEmail       = domainsmtp.BannedEmail
	BannedEmailCounts = domainsmtp.BannedEmailCounts
)

const bannedEmailCols = `email, source, reason, smtp_account_id, campaign_id, hit_count, last_hit_at, created_at`

func normalizeBannedEmail(raw string) string { return strings.ToLower(strings.TrimSpace(raw)) }

func normalizeBanSource(src string) string {
	if strings.EqualFold(strings.TrimSpace(src), domainsmtp.BanSourceAuto) {
		return domainsmtp.BanSourceAuto
	}
	return domainsmtp.BanSourceManual
}

func scanBannedEmail(r rowScanner) (BannedEmail, error) {
	var b BannedEmail
	return b, r.Scan(&b.Email, &b.Source, &b.Reason, &b.SMTPAccountID, &b.CampaignID, &b.HitCount, &b.LastHitAt, &b.CreatedAt)
}

func (s *Store) ListBannedEmails(ctx context.Context, search, source string, page, pageSize int) ([]BannedEmail, int, error) {
	var conds []string
	var args []any
	if src := strings.ToLower(strings.TrimSpace(source)); src == domainsmtp.BanSourceAuto || src == domainsmtp.BanSourceManual {
		conds = append(conds, `source = ?`)
		args = append(args, src)
	}
	if q := strings.TrimSpace(search); q != "" {
		like := "%" + escapeLike(q) + "%"
		conds = append(conds, `(email LIKE ? ESCAPE '\' OR reason LIKE ? ESCAPE '\')`)
		args = append(args, like, like)
	}
	where := ""
	if len(conds) > 0 {
		where = ` WHERE ` + strings.Join(conds, ` AND `)
	}
	countSQL := `SELECT COUNT(*) FROM banned_emails` + where
	dataSQL := `SELECT ` + bannedEmailCols + ` FROM banned_emails` + where + ` ORDER BY last_hit_at DESC, email ASC`
	return listPage(ctx, s.reader(ctx), countSQL, dataSQL, args, page, pageSize, scanBannedEmail)
}

func (s *Store) CountBannedEmails(ctx context.Context) (BannedEmailCounts, error) {
	var c BannedEmailCounts
	err := s.reader(ctx).QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(CASE WHEN source = 'auto' THEN 1 ELSE 0 END), 0), COALESCE(SUM(CASE WHEN source = 'manual' THEN 1 ELSE 0 END), 0) FROM banned_emails`,
	).Scan(&c.Total, &c.Auto, &c.Manual)
	return c, wrapErr("count banned emails", err)
}

func (s *Store) ListAllBannedEmailAddresses(ctx context.Context) ([]string, error) {
	rows, err := s.reader(ctx).QueryContext(ctx, `SELECT email FROM banned_emails`)
	if err != nil {
		return nil, wrapErr("list all banned email addresses", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var addr string
		if err := rows.Scan(&addr); err != nil {
			return nil, wrapErr("scan banned email address", err)
		}
		out = append(out, addr)
	}
	return out, wrapErr("iterate banned email addresses", rows.Err())
}

func (s *Store) UpsertBannedEmail(ctx context.Context, b BannedEmail) (BannedEmail, error) {
	addr := normalizeBannedEmail(b.Email)
	if addr == "" {
		return BannedEmail{}, fmt.Errorf("banned email is required")
	}
	now := doctime.Now()
	source := normalizeBanSource(b.Source)
	reason := strings.TrimSpace(b.Reason)
	if utf8.RuneCountInString(reason) > 512 {
		reason = string([]rune(reason)[:512])
	}
	if err := execOp(ctx, s.executor(ctx), "upsert banned email",
		`INSERT INTO banned_emails (`+bannedEmailCols+`) VALUES (?, ?, ?, ?, ?, 1, ?, ?)
		 ON CONFLICT(email) DO UPDATE SET
		   source = excluded.source,
		   reason = CASE WHEN excluded.reason != '' OR excluded.source = 'manual' THEN excluded.reason ELSE banned_emails.reason END,
		   smtp_account_id = CASE WHEN excluded.smtp_account_id != '' THEN excluded.smtp_account_id ELSE banned_emails.smtp_account_id END,
		   campaign_id = CASE WHEN excluded.campaign_id != '' THEN excluded.campaign_id ELSE banned_emails.campaign_id END,
		   hit_count = CASE WHEN excluded.source = 'auto' THEN banned_emails.hit_count + 1 ELSE banned_emails.hit_count END,
		   last_hit_at = excluded.last_hit_at`,
		addr, source, reason, b.SMTPAccountID, b.CampaignID, now, now); err != nil {
		return BannedEmail{}, err
	}
	out, err := getOne(ctx, s.reader(ctx), `SELECT `+bannedEmailCols+` FROM banned_emails WHERE email = ?`, []any{addr}, scanBannedEmail)
	return out, wrapErr("read banned email", err)
}

func (s *Store) DeleteBannedEmail(ctx context.Context, email string) error {
	return wrapErr("delete banned email", execMustAffect(ctx, s.executor(ctx), `DELETE FROM banned_emails WHERE email = ?`, normalizeBannedEmail(email)))
}

func (s *Store) IsEmailBanned(ctx context.Context, email string) (bool, string, error) {
	addr := normalizeBannedEmail(email)
	if addr == "" {
		return false, "", nil
	}
	reason, err := queryScalar[string](ctx, s.reader(ctx), `SELECT reason FROM banned_emails WHERE email = ?`, addr)
	if errors.Is(err, sql.ErrNoRows) {
		return false, "", nil
	}
	return err == nil, reason, wrapErr("check banned email", err)
}

func (s *Store) ListBannedEmailsByAddrs(ctx context.Context, emails []string) (map[string]string, error) {
	norm := make([]string, 0, len(emails))
	seen := make(map[string]struct{}, len(emails))
	for _, raw := range emails {
		if addr := normalizeBannedEmail(raw); addr != "" {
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
		return `SELECT email, reason FROM banned_emails WHERE email IN (` + ph + `)`
	}, nil, func(r rowScanner) error {
		var addr, reason string
		if err := r.Scan(&addr, &reason); err != nil {
			return err
		}
		out[addr] = reason
		return nil
	})
	return out, wrapErr("list banned emails by addrs", err)
}
