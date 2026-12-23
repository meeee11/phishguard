package sqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"fishtool/internal/doctime"
	domainsmtp "fishtool/internal/domain/smtp"
	"fishtool/internal/secret"
)

type SMTPAccount = domainsmtp.SMTPAccount

const (
	smtpAccountColumns = `id, name, host, port, COALESCE(username, ''), COALESCE(password_encrypted, ''), from_name, from_address, tls_mode, mode, ehlo_name, status, is_default, last_test_at, last_test_ok, dkim_enabled, dkim_domain, dkim_selector, dkim_private_key_enc, custom_headers_json, warmup_enabled, warmup_start_cap, warmup_daily_step, warmup_started_at, min_interval_sec, daily_cap, hourly_cap, created_at, updated_at`
	smtpHealthyCond    = `(last_test_at IS NOT NULL AND last_test_ok = 1)`
)

func scanSMTPAccount(r rowScanner) (SMTPAccount, error) {
	var a SMTPAccount
	var headersJSON string
	err := r.Scan(&a.ID, &a.Name, &a.Host, &a.Port, &a.Username, &a.PasswordEncrypted, &a.FromName, &a.FromAddress,
		&a.TLSMode, &a.Mode, &a.EHLOName, &a.Status, &a.IsDefault, &a.LastTestAt, &a.LastTestOK,
		&a.DKIMEnabled, &a.DKIMDomain, &a.DKIMSelector, &a.DKIMPrivateKeyEnc, &headersJSON,
		&a.WarmupEnabled, &a.WarmupStartCap, &a.WarmupDailyStep, &a.WarmupStartedAt, &a.MinIntervalSec, &a.DailyCap, &a.HourlyCap, &a.CreatedAt, &a.UpdatedAt)
	if err == nil {
		a.CustomHeaders = decodeCustomHeadersJSON(headersJSON)
	}
	return a, err
}
func encodeCustomHeadersJSON(headers map[string]string) string {
	cleaned := make(map[string]string, len(headers))
	for k, v := range headers {
		if nk, nv := strings.TrimSpace(k), strings.TrimSpace(v); nk != "" && nv != "" {
			cleaned[nk] = nv
		}
	}
	if len(cleaned) == 0 {
		return ""
	}
	if raw, err := json.Marshal(cleaned); err == nil {
		return string(raw)
	}
	return ""
}
func decodeCustomHeadersJSON(raw string) map[string]string {
	trimmed := strings.TrimSpace(raw)
	var m map[string]string
	if trimmed == "" || trimmed == "{}" || json.Unmarshal([]byte(trimmed), &m) != nil || len(m) == 0 {
		return nil
	}
	return m
}
func (s *Store) ListSMTPAccounts(ctx context.Context, search, health string, page, pageSize int) ([]SMTPAccount, int, error) {
	var w whereBuilder
	w.like(strings.TrimSpace(search), "name", "host", "from_address")
	switch health {
	case "healthy":
		w.add(smtpHealthyCond)
	case "unhealthy":
		w.add("NOT " + smtpHealthyCond)
	case "untested":
		w.add(`last_test_at IS NULL`)
	case "failed":
		w.add(`(last_test_at IS NOT NULL AND last_test_ok = 0)`)
	}
	where := w.sql()
	accounts, total, err := listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM smtp_accounts`+where,
		`SELECT `+smtpAccountColumns+` FROM smtp_accounts`+where+` ORDER BY is_default DESC, created_at DESC, rowid DESC`,
		w.args, page, pageSize, scanSMTPAccount)
	if err != nil {
		return nil, 0, err
	}
	return accounts, total, s.fillSMTPSendStats(ctx, accounts)
}
func (s *Store) fillSMTPSendStats(ctx context.Context, accounts []SMTPAccount) error {
	if len(accounts) == 0 {
		return nil
	}
	ids := make([]any, len(accounts))
	for i := range accounts {
		ids[i] = accounts[i].ID
	}
	ph := placeholders(len(ids))
	q := `SELECT smtp_account_id, SUM(CASE WHEN status = 'sent' THEN 1 ELSE 0 END), SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END) FROM campaign_send_logs WHERE smtp_account_id IN (` + ph + `) AND action IN ('send', 'resend') GROUP BY smtp_account_id`
	sentByID := make(map[string][2]int64, len(accounts))
	if err := forEachRow(ctx, s.reader(ctx), q, ids, func(r rowScanner) error {
		var id string
		var c [2]int64
		if err := r.Scan(&id, &c[0], &c[1]); err != nil {
			return err
		}
		sentByID[id] = c
		return nil
	}); err != nil {
		return fmt.Errorf("smtp send stats: %w", err)
	}
	for i := range accounts {
		if c, ok := sentByID[accounts[i].ID]; ok {
			accounts[i].SentCount, accounts[i].FailedCount = c[0], c[1]
		}
	}
	return nil
}
func (s *Store) SearchSMTPAccounts(ctx context.Context, search string, limit int) ([]SMTPAccount, error) {
	return searchLike(ctx, s.reader(ctx), "smtp_accounts", smtpAccountColumns, `created_at DESC, rowid DESC`, search, []string{"name", "host", "from_address"}, limit, scanSMTPAccount)
}
func (s *Store) GetSMTPAccount(ctx context.Context, id string) (SMTPAccount, error) {
	a, err := getOneCached(ctx, s, `SELECT `+smtpAccountColumns+` FROM smtp_accounts WHERE id = ?`, []any{id}, scanSMTPAccount)
	return a, wrapErr("get smtp account", err)
}
func smtpWriteArgs(a SMTPAccount) []any {
	return []any{
		a.Name, a.Host, a.Port, a.Username, a.PasswordEncrypted, a.FromName, a.FromAddress,
		a.TLSMode, a.Mode, a.EHLOName, a.Status, boolToInt(a.IsDefault), a.LastTestAt, boolToInt(a.LastTestOK),
		boolToInt(a.DKIMEnabled), a.DKIMDomain, a.DKIMSelector, a.DKIMPrivateKeyEnc, encodeCustomHeadersJSON(a.CustomHeaders),
		boolToInt(a.WarmupEnabled), a.WarmupStartCap, a.WarmupDailyStep, a.WarmupStartedAt, a.MinIntervalSec, a.DailyCap, a.HourlyCap,
	}
}
func (s *Store) CreateSMTPAccount(ctx context.Context, a SMTPAccount) (SMTPAccount, error) {
	id, err := secret.Token(128)
	if err != nil {
		return SMTPAccount{}, err
	}
	now := doctime.Now()
	a.ID, a.CreatedAt, a.UpdatedAt, a.Status = id, now, now, defaultStr(a.Status, "active")
	args := append(append([]any{a.ID}, smtpWriteArgs(a)...), a.CreatedAt, a.UpdatedAt)
	return execRet(ctx, s.executor(ctx), a, "create smtp account",
		`INSERT INTO smtp_accounts (id, name, host, port, username, password_encrypted, from_name, from_address, tls_mode, mode, ehlo_name, status, is_default, last_test_at, last_test_ok, dkim_enabled, dkim_domain, dkim_selector, dkim_private_key_enc, custom_headers_json, warmup_enabled, warmup_start_cap, warmup_daily_step, warmup_started_at, min_interval_sec, daily_cap, hourly_cap, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, args...)
}
func (s *Store) UpdateSMTPAccount(ctx context.Context, a SMTPAccount) (SMTPAccount, error) {
	a.UpdatedAt = doctime.Now()
	args := append(smtpWriteArgs(a), a.UpdatedAt, a.ID)
	return execMustRet(ctx, s.executor(ctx), a, "update smtp account",
		`UPDATE smtp_accounts SET name=?, host=?, port=?, username=?, password_encrypted=?, from_name=?, from_address=?, tls_mode=?, mode=?, ehlo_name=?, status=?, is_default=?, last_test_at=?, last_test_ok=?, dkim_enabled=?, dkim_domain=?, dkim_selector=?, dkim_private_key_enc=?, custom_headers_json=?, warmup_enabled=?, warmup_start_cap=?, warmup_daily_step=?, warmup_started_at=?, min_interval_sec=?, daily_cap=?, hourly_cap=?, updated_at=? WHERE id=?`, args...)
}
func (s *Store) DeleteSMTPAccount(ctx context.Context, id string) error {
	n, err := execAffected(ctx, s.executor(ctx),
		`DELETE FROM smtp_accounts WHERE id = ? AND NOT EXISTS (SELECT 1 FROM campaigns c WHERE c.smtp_account_id = smtp_accounts.id) AND NOT EXISTS (SELECT 1 FROM smtp_pool_members m WHERE m.smtp_account_id = smtp_accounts.id) AND NOT EXISTS (SELECT 1 FROM smtp_pool_routes rt WHERE rt.smtp_account_id = smtp_accounts.id)`, id)
	if err != nil {
		return fmt.Errorf("delete smtp account: %w", err)
	}
	if n > 0 {
		return nil
	}
	var campaigns, pools, routes int
	if err := s.reader(ctx).QueryRowContext(ctx,
		`SELECT (SELECT COUNT(*) FROM campaigns WHERE smtp_account_id = ?), (SELECT COUNT(*) FROM smtp_pool_members WHERE smtp_account_id = ?), (SELECT COUNT(*) FROM smtp_pool_routes WHERE smtp_account_id = ?)`,
		id, id, id).Scan(&campaigns, &pools, &routes); err != nil {
		return fmt.Errorf("delete smtp account: %w", err)
	}
	if campaigns > 0 {
		return ErrSMTPAccountInUse
	}
	if pools > 0 || routes > 0 {
		return ErrSmtpPoolInUse
	}
	return ErrNotFound
}
func (s *Store) SetSMTPDefault(ctx context.Context, id string) error {
	return RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		if err := execOp(ctx, exec, "set smtp default", `UPDATE smtp_accounts SET is_default = 0 WHERE is_default = 1`); err != nil {
			return err
		}
		return wrapErr("set smtp default", execMustAffect(ctx, exec, `UPDATE smtp_accounts SET is_default = 1, updated_at = ? WHERE id = ?`, doctime.Now(), id))
	})
}
func (s *Store) ClearSMTPDefault(ctx context.Context, id string) error {
	return execOp(ctx, s.executor(ctx), "clear smtp default", `UPDATE smtp_accounts SET is_default = 0, updated_at = ? WHERE id = ? AND is_default = 1`, doctime.Now(), id)
}
func (s *Store) RecordSMTPTestResult(ctx context.Context, id string, ok bool) error {
	now := doctime.Now()
	return execOp(ctx, s.executor(ctx), "record smtp test result", `UPDATE smtp_accounts SET last_test_at = ?, last_test_ok = ?, updated_at = ? WHERE id = ?`, now, boolToInt(ok), now, id)
}
func (s *Store) GetSMTPStats(ctx context.Context, month string) (domainsmtp.Stats, error) {
	start, end, ok := monthMillisRange(month)
	if !ok {
		return domainsmtp.Stats{}, fmt.Errorf("smtp stats: month %q is not YYYY-MM", month)
	}
	var st domainsmtp.Stats
	if err := s.reader(ctx).QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(CASE WHEN `+smtpHealthyCond+` THEN 1 ELSE 0 END), 0) FROM smtp_accounts`).Scan(&st.Accounts, &st.Healthy); err != nil {
		return domainsmtp.Stats{}, wrapErr("smtp stats accounts", err)
	}
	err := s.reader(ctx).QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(CASE WHEN created_at >= ? AND created_at < ? THEN 1 ELSE 0 END), 0)
		FROM campaign_send_logs
		WHERE status = 'sent' AND action IN ('send', 'resend') AND smtp_account_id != ''`,
		start, end).Scan(&st.SentTotal, &st.SentMonth)
	return st, wrapErr("smtp stats", err)
}
func (s *Store) CountCampaignsUsingSMTPAccount(ctx context.Context, id string) (int, error) {
	return queryCount(ctx, s.reader(ctx),
		`SELECT COUNT(*) FROM campaigns WHERE smtp_account_id = ? OR smtp_pool_id IN (SELECT pool_id FROM smtp_pool_members WHERE smtp_account_id = ?)`,
		id, id)
}
func (s *Store) CountSentTodayBySMTPAccount(ctx context.Context, since doctime.Instant) (map[string]int, error) {
	sinceMs, ok := since.Encode()
	if !ok {
		return nil, fmt.Errorf("count sent today by smtp account: invalid since instant %v", since)
	}
	counts, err := queryMap[string, int](ctx, s.reader(ctx),
		`SELECT smtp_account_id, COUNT(*) FROM campaign_send_logs WHERE action IN ('send', 'resend') AND status = 'sent' AND created_at >= ? AND smtp_account_id != '' GROUP BY smtp_account_id`, sinceMs)
	return counts, wrapErr("count sent today by smtp account", err)
}
