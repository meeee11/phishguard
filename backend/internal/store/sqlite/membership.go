package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"fishtool/internal/doctime"
	domainorg "fishtool/internal/domain/org"
	"fishtool/internal/store"
)

type Membership = domainorg.Membership

const (
	sqliteNowMillis      = `CAST(unixepoch('subsec') * 1000 AS INTEGER)`
	activeMembershipCond = `(m.valid_to IS NULL OR m.valid_to > ` + sqliteNowMillis + ` + 50) AND m.valid_from <= ` + sqliteNowMillis + ` + 50`
	membershipAtCond     = `m.valid_from <= ? AND (m.valid_to IS NULL OR m.valid_to > ?)`
	primaryFirst         = ` ORDER BY m.is_primary DESC, m.valid_from ASC, m.id ASC LIMIT 1)`
	primaryOrgUnitIDSQL  = `(SELECT m.org_unit_id FROM memberships m WHERE m.person_id = p.id AND ` + activeMembershipCond + primaryFirst
	primaryTagsSQL       = `(SELECT m.tags FROM memberships m WHERE m.person_id = p.id AND ` + activeMembershipCond + primaryFirst
	primaryOrgPathSQL    = `(SELECT u.path FROM memberships m JOIN org_units u ON u.id = m.org_unit_id WHERE m.person_id = p.id AND ` + activeMembershipCond + primaryFirst
	membershipBaseCols   = `m.id, m.person_id, m.org_unit_id, m.title, m.tags, m.source, m.roster_version_id, m.valid_from, m.valid_to, m.is_primary, m.created_at, m.updated_at`
)

func membershipAtCondFor(t int64) string {
	v := strconv.FormatInt(t, 10)
	return `m.valid_from <= ` + v + ` AND (m.valid_to IS NULL OR m.valid_to > ` + v + `)`
}

func membershipScopeCond(f PersonFilter) (string, []any) {
	if f.AsOf > 0 {
		return membershipAtCond, []any{f.AsOf, f.AsOf}
	}
	return activeMembershipCond, nil
}

func membershipScopeCondSQL(f PersonFilter) string {
	if f.AsOf > 0 {
		return membershipAtCondFor(f.AsOf)
	}
	return activeMembershipCond
}

func scanMembership(r rowScanner, withUnit, withPerson bool) (Membership, error) {
	var m Membership
	dest := []any{&m.ID, &m.PersonID, &m.OrgUnitID, &m.Title, &m.Tags, &m.Source, &m.RosterVersionID,
		&m.ValidFrom, &m.ValidTo, &m.IsPrimary, &m.CreatedAt, &m.UpdatedAt}
	if withPerson {
		dest = append(dest, &m.PersonName)
	}
	if withUnit {
		dest = append(dest, &m.UnitName, &m.UnitPath)
	}
	if withPerson {
		dest = append(dest, &m.PrimaryAddr)
	}
	return m, r.Scan(dest...)
}

func (s *Store) AssignMembership(ctx context.Context, m Membership) (Membership, error) {
	m.Source = defaultStr(m.Source, domainorg.SourceManual)
	if !domainorg.ValidSource(m.Source) {
		return Membership{}, fmt.Errorf("invalid membership source %q", m.Source)
	}
	now := doctime.Now()
	validFrom := m.ValidFrom
	if !validFrom.Valid() {
		validFrom = now
	}
	if m.ValidTo.Valid() && m.ValidTo.UnixMilli() < validFrom.UnixMilli() {
		return Membership{}, ErrMembershipWindowInvalid
	}
	if m.IsPrimary && ((m.ValidTo.Valid() && m.ValidTo.UnixMilli() <= now.UnixMilli()) || validFrom.UnixMilli() > now.UnixMilli()) {
		return Membership{}, ErrMembershipEnded
	}
	var id string
	if err := ensureID(&id); err != nil {
		return Membership{}, fmt.Errorf("generate token: %w", err)
	}
	err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		if err := refuseOverlappingMembership(ctx, exec, m, validFrom); err != nil {
			return err
		}
		if m.IsPrimary {
			if _, err := exec.ExecContext(ctx,
				`UPDATE memberships SET is_primary = 0, updated_at = ? WHERE person_id = ? AND is_primary = 1`,
				now, m.PersonID); err != nil {
				return fmt.Errorf("demote primary placement: %w", err)
			}
		}
		_, err := exec.ExecContext(ctx,
			`INSERT INTO memberships (id, person_id, org_unit_id, title, tags, source, roster_version_id, valid_from, valid_to, is_primary, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, m.PersonID, m.OrgUnitID, strings.TrimSpace(m.Title), normalizeTagsString(m.Tags),
			m.Source, m.RosterVersionID, validFrom, m.ValidTo, boolToInt(m.IsPrimary), now, now)
		if err != nil {
			if isUniqueViolation(err) {
				return ErrMembershipExists
			}
			return fmt.Errorf("assign membership: %w", err)
		}
		return nil
	})
	if err != nil {
		return Membership{}, err
	}
	return s.GetMembership(ctx, id)
}

func refuseOverlappingMembership(ctx context.Context, exec sqlExecutor, m Membership, validFrom doctime.Instant) error {
	newTo := int64(1<<62 - 1)
	if m.ValidTo.Valid() {
		newTo = m.ValidTo.UnixMilli()
	}
	var openOverlaps, windowOverlaps int
	if err := exec.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM memberships m WHERE m.person_id = ? AND m.org_unit_id = ? AND m.valid_to IS NULL),
			(SELECT COUNT(*) FROM memberships m WHERE m.person_id = ? AND m.org_unit_id = ? AND (m.valid_to IS NULL OR m.valid_to > ?) AND m.valid_from < ?)`,
		m.PersonID, m.OrgUnitID, m.PersonID, m.OrgUnitID, validFrom.UnixMilli(), newTo).Scan(&openOverlaps, &windowOverlaps); err != nil {
		return fmt.Errorf("check overlapping membership: %w", err)
	}
	if windowOverlaps == 0 {
		return nil
	}
	if openOverlaps > 0 && !m.ValidTo.Valid() {
		return ErrMembershipExists
	}
	return ErrMembershipOverlap
}

func (s *Store) GetMembership(ctx context.Context, id string) (Membership, error) {
	m, err := getOne(ctx, s.reader(ctx),
		`SELECT `+membershipBaseCols+` FROM memberships m WHERE m.id = ?`, []any{id},
		func(r rowScanner) (Membership, error) { return scanMembership(r, false, false) })
	return m, wrapErr("get membership", err)
}

func (s *Store) EndMembership(ctx context.Context, id string) error {
	now := doctime.Now()
	n, err := execAffected(ctx, s.executor(ctx),
		`UPDATE memberships SET valid_to = MAX(valid_from, ?), updated_at = ? WHERE id = ? AND (valid_to IS NULL OR valid_to > MAX(valid_from, ?))`, now, now, id, now)
	if err != nil {
		return fmt.Errorf("end membership: %w", err)
	}
	if n > 0 {
		return nil
	}
	validTo, err := queryScalar[doctime.Instant](ctx, s.reader(ctx), `SELECT valid_to FROM memberships WHERE id = ?`, id)
	if err == nil && validTo.Valid() {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("end membership: %w", err)
	}
	return ErrNotFound
}

func (s *Store) PromoteMembership(ctx context.Context, unitID, id string) (Membership, error) {
	now := doctime.Now()
	err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		var personID string
		var validFrom, validTo doctime.Instant
		err := exec.QueryRowContext(ctx, `SELECT person_id, valid_from, valid_to FROM memberships WHERE id = ? AND org_unit_id = ?`, id, unitID).
			Scan(&personID, &validFrom, &validTo)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("promote membership: %w", err)
		}
		if (validTo.Valid() && validTo.UnixMilli() <= now.UnixMilli()) || validFrom.UnixMilli() > now.UnixMilli() {
			return ErrMembershipEnded
		}
		if _, err := exec.ExecContext(ctx, `UPDATE memberships SET is_primary = 0, updated_at = ? WHERE person_id = ? AND is_primary = 1`, now, personID); err != nil {
			return fmt.Errorf("demote primary placement: %w", err)
		}
		return wrapErr("promote membership", execMustAffect(ctx, exec, `UPDATE memberships SET is_primary = 1, updated_at = ? WHERE id = ?`, now, id))
	})
	if err != nil {
		return Membership{}, err
	}
	return s.GetMembership(ctx, id)
}

func resolveMembershipUnitPaths(ctx context.Context, exec sqlExecutor, list []Membership) error {
	if len(list) == 0 {
		return nil
	}
	names, _, err := unitNameAndPathLookup(ctx, exec)
	if err != nil {
		return err
	}
	for i := range list {
		if list[i].UnitPath != "" {
			if resolved := namePathFromIDs(names, list[i].UnitPath); resolved != "" {
				list[i].UnitPath = resolved
			}
		}
	}
	return nil
}

func (s *Store) ListPersonMemberships(ctx context.Context, personID string, includeEnded bool) ([]Membership, error) {
	exec := s.reader(ctx)
	q := `SELECT ` + membershipBaseCols + `, u.name, u.path FROM memberships m JOIN org_units u ON u.id = m.org_unit_id WHERE m.person_id = ?`
	if !includeEnded {
		q += ` AND ` + activeMembershipCond
	}
	q += ` ORDER BY m.valid_from DESC, m.id DESC`
	list, err := queryAll(ctx, exec, q, []any{personID},
		func(r rowScanner) (Membership, error) { return scanMembership(r, true, false) })
	if err != nil {
		return nil, wrapErr("list person memberships", err)
	}
	if err := resolveMembershipUnitPaths(ctx, exec, list); err != nil {
		return nil, wrapErr("list person memberships", err)
	}
	return list, nil
}

func (s *Store) ListUnitMembers(ctx context.Context, unitID string, includeDescendants bool, search string, asOf int64, page, pageSize int) ([]Person, int, error) {
	return s.ListPersons(ctx, PersonFilter{Search: search, OrgUnitID: unitID, IncludeDescendants: includeDescendants, AsOf: asOf}, page, pageSize)
}

func (s *Store) ListUnitMemberships(ctx context.Context, unitID string, includeDescendants, includeEnded bool, asOf int64, page, pageSize int) ([]Membership, int, error) {
	exec := s.reader(ctx)
	var wb whereBuilder
	if includeDescendants {
		ids, err := subtreeIDs(ctx, exec, unitID)
		if err != nil {
			return nil, 0, err
		}
		if len(ids) == 0 {
			return []Membership{}, 0, nil
		}
		wb.in("m.org_unit_id", ids)
	} else {
		wb.eq("m.org_unit_id", unitID)
	}
	if !includeEnded {
		if asOf > 0 {
			wb.add(membershipAtCond, asOf, asOf)
		} else {
			wb.add(activeMembershipCond)
		}
	}
	if q := store.SearchFilterFromContext(ctx); q != "" {
		pat := `%` + escapeLike(q) + `%`
		wb.add(`(p.display_name LIKE ? ESCAPE '\' OR u.name LIKE ? ESCAPE '\' OR m.title LIKE ? ESCAPE '\' OR m.tags LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM person_addresses a WHERE a.person_id = p.id AND a.address LIKE ? ESCAPE '\'))`,
			pat, pat, pat, pat, pat)
	}
	const joins = ` FROM memberships m JOIN persons p ON p.id = m.person_id JOIN org_units u ON u.id = m.org_unit_id`
	where := wb.sql()
	list, total, err := listPage(ctx, exec,
		`SELECT COUNT(*)`+joins+where,
		`SELECT `+membershipBaseCols+`, p.display_name, u.name, u.path, COALESCE((SELECT a.address FROM person_addresses a WHERE a.person_id = p.id ORDER BY a.is_primary DESC, a.created_at ASC, a.id ASC LIMIT 1), '')`+
			joins+where+` ORDER BY p.display_name ASC, m.valid_from DESC, m.id ASC`,
		wb.args, page, pageSize,
		func(r rowScanner) (Membership, error) { return scanMembership(r, true, true) })
	if err != nil {
		return nil, 0, wrapErr("list memberships", err)
	}
	if err := resolveMembershipUnitPaths(ctx, exec, list); err != nil {
		return nil, 0, wrapErr("list memberships", err)
	}
	return list, total, nil
}
