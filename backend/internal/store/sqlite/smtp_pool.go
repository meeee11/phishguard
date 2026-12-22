package sqlite

import (
	"context"
	"fmt"
	"strings"

	"fishtool/internal/doctime"
	domainsmtp "fishtool/internal/domain/smtp"
	"fishtool/internal/secret"
)

type (
	SmtpPool       = domainsmtp.Pool
	SmtpPoolMember = domainsmtp.PoolMember
	SmtpPoolRoute  = domainsmtp.PoolRoute
)

const smtpPoolColumns = `p.id, p.name, p.strategy, p.notes, p.created_at, p.updated_at`

func scanSmtpPool(r rowScanner) (SmtpPool, error) {
	var p SmtpPool
	return p, r.Scan(&p.ID, &p.Name, &p.Strategy, &p.Notes, &p.CreatedAt, &p.UpdatedAt)
}
func (s *Store) CreateSmtpPool(ctx context.Context, p SmtpPool) (SmtpPool, error) {
	if p.Name = strings.TrimSpace(p.Name); p.Name == "" {
		return SmtpPool{}, fmt.Errorf("pool name is required")
	}
	if p.Strategy = defaultStr(p.Strategy, domainsmtp.PoolRoundRobin); !domainsmtp.ValidPoolStrategy(p.Strategy) {
		return SmtpPool{}, fmt.Errorf("invalid pool strategy %q", p.Strategy)
	}
	id, err := secret.Token(128)
	if err != nil {
		return SmtpPool{}, fmt.Errorf("generate token: %w", err)
	}
	now := doctime.Now()
	if err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		if _, err := exec.ExecContext(ctx, `INSERT INTO smtp_pools (id, name, strategy, notes, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`, id, p.Name, p.Strategy, p.Notes, now, now); err != nil {
			if isUniqueViolation(err) {
				return ErrSmtpPoolNameExists
			}
			return fmt.Errorf("insert pool: %w", err)
		}
		return writePoolChildren(ctx, exec, id, p.Members, p.Routes)
	}); err != nil {
		return SmtpPool{}, err
	}
	return s.GetSmtpPool(ctx, id)
}
func writePoolChildren(ctx context.Context, exec sqlExecutor, poolID string, members []SmtpPoolMember, routes []SmtpPoolRoute) error {
	seen := map[string]bool{}
	for _, m := range members {
		if m.SMTPAccountID == "" || seen[m.SMTPAccountID] {
			continue
		}
		seen[m.SMTPAccountID] = true
		if exists, err := queryCount(ctx, exec, `SELECT COUNT(*) FROM smtp_accounts WHERE id = ?`, m.SMTPAccountID); err != nil {
			return fmt.Errorf("check pool member: %w", err)
		} else if exists == 0 {
			return ErrSmtpPoolMemberMissing
		}
		if err := execOp(ctx, exec, "insert pool member", `INSERT INTO smtp_pool_members (pool_id, smtp_account_id, priority, weight, daily_cap, hourly_cap, min_interval_sec) VALUES (?, ?, ?, ?, ?, ?, ?)`, poolID, m.SMTPAccountID, m.Priority, defaultLimit(m.Weight, 1), m.DailyCap, m.HourlyCap, m.MinIntervalSec); err != nil {
			return err
		}
	}
	seenRoute := map[string]bool{}
	for _, r := range routes {
		if r.OrgUnitID == "" || r.SMTPAccountID == "" || seenRoute[r.OrgUnitID] {
			continue
		}
		if !seen[r.SMTPAccountID] {
			return ErrSmtpPoolRouteMissing
		}
		seenRoute[r.OrgUnitID] = true
		var acct, unit int
		if err := exec.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM smtp_accounts WHERE id = ?), (SELECT COUNT(*) FROM org_units WHERE id = ?)`, r.SMTPAccountID, r.OrgUnitID).Scan(&acct, &unit); err != nil {
			return fmt.Errorf("check pool route: %w", err)
		}
		if acct == 0 || unit == 0 {
			return ErrSmtpPoolRouteMissing
		}
		if err := execOp(ctx, exec, "insert pool route", `INSERT INTO smtp_pool_routes (pool_id, org_unit_id, smtp_account_id) VALUES (?, ?, ?)`, poolID, r.OrgUnitID, r.SMTPAccountID); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) GetSmtpPool(ctx context.Context, id string) (SmtpPool, error) {
	p, err := getOne(ctx, s.reader(ctx), `SELECT `+smtpPoolColumns+` FROM smtp_pools p WHERE p.id = ?`, []any{id}, scanSmtpPool)
	if err != nil {
		return SmtpPool{}, wrapErr("get pool", err)
	}
	batch := []SmtpPool{p}
	return batch[0], s.loadPoolChildrenBatch(ctx, batch)
}
func (s *Store) ListSmtpPools(ctx context.Context) ([]SmtpPool, error) {
	list, err := queryAll(ctx, s.reader(ctx), `SELECT `+smtpPoolColumns+` FROM smtp_pools p ORDER BY p.name ASC`, nil, scanSmtpPool)
	if err != nil || len(list) == 0 {
		return list, wrapErr("list pools", err)
	}
	return list, s.loadPoolChildrenBatch(ctx, list)
}
func (s *Store) loadPoolChildrenBatch(ctx context.Context, pools []SmtpPool) error {
	exec, byID, args := s.reader(ctx), make(map[string]*SmtpPool, len(pools)), make([]any, len(pools))
	for i := range pools {
		pools[i].Members, pools[i].Routes, byID[pools[i].ID], args[i] = []SmtpPoolMember{}, []SmtpPoolRoute{}, &pools[i], pools[i].ID
	}
	ph := placeholders(len(args))
	if err := forEachRow(ctx, exec,
		`SELECT m.pool_id, m.smtp_account_id, m.priority, m.weight, m.daily_cap, m.hourly_cap, m.min_interval_sec, COALESCE(a.name, ''), COALESCE(a.from_address, '') FROM smtp_pool_members m LEFT JOIN smtp_accounts a ON a.id = m.smtp_account_id WHERE m.pool_id IN (`+ph+`) ORDER BY m.priority ASC, m.smtp_account_id ASC`,
		args, func(r rowScanner) error {
			var poolID string
			var m SmtpPoolMember
			if err := r.Scan(&poolID, &m.SMTPAccountID, &m.Priority, &m.Weight, &m.DailyCap, &m.HourlyCap, &m.MinIntervalSec, &m.AccountName, &m.FromAddress); err != nil {
				return err
			}
			if p := byID[poolID]; p != nil {
				p.Members = append(p.Members, m)
			}
			return nil
		}); err != nil {
		return fmt.Errorf("batch load pool members: %w", err)
	}
	return wrapErr("batch load pool routes", forEachRow(ctx, exec,
		`SELECT r.pool_id, r.org_unit_id, r.smtp_account_id, COALESCE(u.name, ''), COALESCE(a.name, '') FROM smtp_pool_routes r LEFT JOIN org_units u ON u.id = r.org_unit_id LEFT JOIN smtp_accounts a ON a.id = r.smtp_account_id WHERE r.pool_id IN (`+ph+`) ORDER BY u.path ASC`,
		args, func(r rowScanner) error {
			var poolID string
			var rt SmtpPoolRoute
			if err := r.Scan(&poolID, &rt.OrgUnitID, &rt.SMTPAccountID, &rt.UnitName, &rt.AccountName); err != nil {
				return err
			}
			if p := byID[poolID]; p != nil {
				p.Routes = append(p.Routes, rt)
			}
			return nil
		}))
}
func (s *Store) UpdateSmtpPool(ctx context.Context, p SmtpPool) (SmtpPool, error) {
	if p.Name = strings.TrimSpace(p.Name); !domainsmtp.ValidPoolStrategy(p.Strategy) {
		return SmtpPool{}, fmt.Errorf("invalid pool strategy %q", p.Strategy)
	}
	if err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		if err := execMustAffect(ctx, exec, `UPDATE smtp_pools SET name = ?, strategy = ?, notes = ?, updated_at = ? WHERE id = ?`, p.Name, p.Strategy, p.Notes, doctime.Now(), p.ID); err != nil {
			if isUniqueViolation(err) {
				return ErrSmtpPoolNameExists
			}
			return wrapErr("update pool", err)
		}
		if err := execOp(ctx, exec, "clear pool members", `DELETE FROM smtp_pool_members WHERE pool_id = ?`, p.ID); err != nil {
			return err
		}
		if err := execOp(ctx, exec, "clear pool routes", `DELETE FROM smtp_pool_routes WHERE pool_id = ?`, p.ID); err != nil {
			return err
		}
		return writePoolChildren(ctx, exec, p.ID, p.Members, p.Routes)
	}); err != nil {
		return SmtpPool{}, err
	}
	return s.GetSmtpPool(ctx, p.ID)
}
func (s *Store) DeleteSmtpPool(ctx context.Context, id string) error {
	return RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		if inUse, err := queryCount(ctx, exec, `SELECT COUNT(*) FROM campaigns WHERE smtp_pool_id = ?`, id); err != nil {
			return fmt.Errorf("delete pool: %w", err)
		} else if inUse > 0 {
			return ErrSmtpPoolInUse
		}
		return wrapErr("delete pool", deleteByID(ctx, exec, "smtp_pools", id))
	})
}
func (s *Store) SearchSmtpPools(ctx context.Context, search string, limit int) ([]SmtpPool, error) {
	out, err := searchLike(ctx, s.reader(ctx), "smtp_pools p", smtpPoolColumns, `p.created_at DESC, p.rowid DESC`, search, []string{"p.name"}, limit, scanSmtpPool)
	return out, wrapErr("search smtp pools", err)
}
