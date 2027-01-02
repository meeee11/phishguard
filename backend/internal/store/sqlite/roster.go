package sqlite

import (
	"context"
	"fmt"
	"strings"

	"phishguard/internal/doctime"
	domainroster "phishguard/internal/domain/roster"
)

type (
	Roster          = domainroster.Roster
	RosterUsage     = domainroster.Usage
	RosterMember    = domainroster.Member
	PersonRosterRef = domainroster.PersonRef
)

const (
	rosterSelectSQL = `SELECT r.id, r.org_unit_id, r.name, r.notes, COALESCE(u.name, ''), r.created_at, r.updated_at,
		(SELECT COUNT(*) FROM roster_members m WHERE m.roster_id = r.id),
		(SELECT COUNT(DISTINCT ct.campaign_id) FROM campaign_targets ct WHERE ct.roster_id = r.id)
		FROM rosters r LEFT JOIN org_units u ON u.id = r.org_unit_id`
	rosterMemberAddrExpr = `rm.address_snapshot`
	rosterMemberFromSQL  = ` FROM roster_members rm JOIN persons p ON p.id = rm.person_id`
)

func scanRoster(r rowScanner) (Roster, error) {
	var v Roster
	return v, r.Scan(&v.ID, &v.OrgUnitID, &v.Name, &v.Notes, &v.OrgUnitName, &v.CreatedAt, &v.UpdatedAt, &v.MemberCount, &v.UsageCount)
}

func scanRosterMember(r rowScanner) (RosterMember, error) {
	var m RosterMember
	return m, r.Scan(&m.RosterID, &m.PersonID, &m.AddressID, &m.Address, &m.DisplayName, &m.Status)
}

func (s *Store) CreateRoster(ctx context.Context, r Roster) (Roster, error) {
	name := strings.TrimSpace(r.Name)
	if name == "" {
		return Roster{}, fmt.Errorf("roster name is required")
	}
	var id string
	if err := ensureID(&id); err != nil {
		return Roster{}, fmt.Errorf("generate token: %w", err)
	}
	now := doctime.Now()
	if _, err := s.executor(ctx).ExecContext(ctx,
		`INSERT INTO rosters (id, org_unit_id, name, notes, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, r.OrgUnitID, name, r.Notes, now, now); err != nil {
		if isUniqueViolation(err) {
			return Roster{}, ErrRosterNameExists
		}
		return Roster{}, fmt.Errorf("create roster: %w", err)
	}
	return s.GetRoster(ctx, id)
}

func (s *Store) GetRoster(ctx context.Context, id string) (Roster, error) {
	r, err := getOne(ctx, s.reader(ctx), rosterSelectSQL+` WHERE r.id = ?`, []any{id}, scanRoster)
	return r, wrapErr("get roster", err)
}

func (s *Store) ListRosters(ctx context.Context, orgUnitID string, includeDescendants bool, search string, page, pageSize int) ([]Roster, int, error) {
	exec := s.reader(ctx)
	var wb whereBuilder
	if unit := strings.TrimSpace(orgUnitID); unit != "" {
		if includeDescendants {
			unitPath, exists, err := unitPathIfExists(ctx, exec, unit)
			if err != nil {
				return nil, 0, err
			}
			if !exists {
				return []Roster{}, 0, nil
			}
			lo, hi := subtreePathRange(unitPath)
			wb.add(`(r.org_unit_id = ? OR r.org_unit_id IN (SELECT u.id FROM org_units u WHERE u.path >= ? AND u.path < ?))`, unit, lo, hi)
		} else {
			wb.eq("r.org_unit_id", unit)
		}
	}
	wb.like(strings.TrimSpace(search), "r.name", "r.notes")
	where := wb.sql()
	list, total, err := listPage(ctx, exec, `SELECT COUNT(*) FROM rosters r`+where,
		rosterSelectSQL+where+` ORDER BY r.updated_at DESC, r.id DESC`, wb.args, page, pageSize, scanRoster)
	return list, total, wrapErr("list rosters", err)
}

func (s *Store) UpdateRoster(ctx context.Context, r Roster) (Roster, error) {
	err := execMustAffect(ctx, s.executor(ctx),
		`UPDATE rosters SET name = ?, notes = ?, org_unit_id = ?, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(r.Name), r.Notes, r.OrgUnitID, doctime.Now(), r.ID)
	if err != nil {
		if isUniqueViolation(err) {
			return Roster{}, ErrRosterNameExists
		}
		return Roster{}, wrapErr("update roster", err)
	}
	return s.GetRoster(ctx, r.ID)
}

func (s *Store) DeleteRoster(ctx context.Context, id string) error {
	return RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		if err := wrapErr("delete roster", deleteByID(ctx, exec, "rosters", id)); err != nil {
			return err
		}
		if _, err := exec.ExecContext(ctx, `UPDATE campaign_targets SET roster_id = '' WHERE roster_id = ?`, id); err != nil {
			return fmt.Errorf("detach campaign targets from roster: %w", err)
		}
		if _, err := exec.ExecContext(ctx, `UPDATE memberships SET roster_id = '' WHERE roster_id = ?`, id); err != nil {
			return fmt.Errorf("detach memberships from roster: %w", err)
		}
		return nil
	})
}

func insertRosterMembers(ctx context.Context, exec sqlExecutor, rosterID string, members []RosterMember, now doctime.Instant) (int, error) {
	return insertRosterMembersWithKnownPrimary(ctx, exec, rosterID, members, nil, now)
}

func insertRosterMembersWithKnownPrimary(ctx context.Context, exec sqlExecutor, rosterID string, members []RosterMember, knownPrimary map[string]resolvedAddressInfo, now doctime.Instant) (int, error) {
	held, err := queryCount(ctx, exec, `SELECT COUNT(*) FROM roster_members WHERE roster_id = ?`, rosterID)
	if err != nil {
		return 0, fmt.Errorf("count roster members: %w", err)
	}
	seen := map[string]struct{}{}
	unique := make([]RosterMember, 0, len(members))
	var fallbackPersons []string
	pinned := map[string]string{}
	for _, m := range members {
		if m.PersonID == "" {
			continue
		}
		if _, dup := seen[m.PersonID]; dup {
			continue
		}
		seen[m.PersonID] = struct{}{}
		unique = append(unique, m)
		if m.AddressID == "" {
			if _, ok := knownPrimary[m.PersonID]; !ok {
				fallbackPersons = append(fallbackPersons, m.PersonID)
			}
		} else {
			pinned[m.AddressID] = m.PersonID
		}
	}

	var primaryAddr, pinnedInfo map[string]resolvedAddressInfo
	if len(fallbackPersons) > 0 {
		if primaryAddr, err = primaryAddressesByPerson(ctx, exec, fallbackPersons); err != nil {
			return 0, err
		}
	}
	if len(pinned) > 0 {
		if pinnedInfo, err = addressOwners(ctx, exec, pinned); err != nil {
			return 0, err
		}
	}

	type resolvedMember struct{ personID, addressID, snapshot string }
	toInsert := make([]resolvedMember, 0, len(unique))
	for _, m := range unique {
		addressID := m.AddressID
		var snapshot string
		if addressID == "" {
			info, ok := knownPrimary[m.PersonID]
			if !ok {
				info, ok = primaryAddr[m.PersonID]
			}
			if !ok {
				continue
			}
			addressID, snapshot = info.id, info.address
		} else {
			info, ok := pinnedInfo[addressID]
			if !ok || info.personID != m.PersonID {
				return 0, ErrAddressNotOwned
			}
			snapshot = info.address
		}
		toInsert = append(toInsert, resolvedMember{m.PersonID, addressID, snapshot})
	}
	if len(toInsert) == 0 {
		return 0, nil
	}

	stmt, err := exec.PrepareContext(ctx,
		`INSERT INTO roster_members (roster_id, person_id, address_id, address_snapshot, added_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`)
	if err != nil {
		return 0, fmt.Errorf("prepare insert roster member: %w", err)
	}
	defer stmt.Close()

	written := 0
	for _, rm := range toInsert {
		res, err := stmt.ExecContext(ctx, rosterID, rm.personID, rm.addressID, rm.snapshot, now)
		if err != nil {
			return written, fmt.Errorf("insert roster member: %w", err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			written += int(n)
			if held+written > MaxRosterMembers {
				return written, ErrRosterFull
			}
		}
	}
	return written, nil
}

type resolvedAddressInfo struct{ id, personID, address string }

func primaryAddressesByPerson(ctx context.Context, exec sqlExecutor, personIDs []string) (map[string]resolvedAddressInfo, error) {
	out := make(map[string]resolvedAddressInfo, len(personIDs))
	err := chunked(personIDs, func(chunk []string) error {
		return forEachRow(ctx, exec,
			`SELECT person_id, id, address FROM person_addresses WHERE person_id IN (`+placeholders(len(chunk))+`) ORDER BY person_id, is_primary DESC, created_at ASC, id ASC`,
			toAnySlice(chunk), func(r rowScanner) error {
				var info resolvedAddressInfo
				if err := r.Scan(&info.personID, &info.id, &info.address); err != nil {
					return err
				}
				if _, exists := out[info.personID]; !exists {
					out[info.personID] = info
				}
				return nil
			})
	})
	return out, wrapErr("roster member addresses", err)
}

func addressOwners(ctx context.Context, exec sqlExecutor, wanted map[string]string) (map[string]resolvedAddressInfo, error) {
	ids := make([]string, 0, len(wanted))
	for id := range wanted {
		ids = append(ids, id)
	}
	out := make(map[string]resolvedAddressInfo, len(ids))
	err := chunked(ids, func(chunk []string) error {
		return forEachRow(ctx, exec,
			`SELECT id, person_id, address FROM person_addresses WHERE id IN (`+placeholders(len(chunk))+`)`,
			toAnySlice(chunk), func(r rowScanner) error {
				var info resolvedAddressInfo
				if err := r.Scan(&info.id, &info.personID, &info.address); err != nil {
					return err
				}
				out[info.id] = info
				return nil
			})
	})
	return out, wrapErr("roster member address owners", err)
}

func ensureRowExists(ctx context.Context, exec sqlExecutor, table, id, op string) error {
	var one int
	if err := exec.QueryRowContext(ctx, `SELECT 1 FROM `+table+` WHERE id = ?`, id).Scan(&one); err != nil {
		return wrapErr(op, err)
	}
	return nil
}

func (s *Store) ListPersonRosters(ctx context.Context, personID string) ([]PersonRosterRef, error) {
	if err := ensureRowExists(ctx, s.reader(ctx), "persons", personID, "get person"); err != nil {
		return nil, err
	}
	list, err := queryAll(ctx, s.reader(ctx), `
		SELECT r.id, r.name,
			(SELECT COUNT(*) FROM roster_members m2 WHERE m2.roster_id = r.id),
			CASE WHEN rm.added_at > 0 THEN rm.added_at ELSE r.updated_at END AS last_added_at
		FROM rosters r JOIN roster_members rm ON rm.roster_id = r.id
		WHERE rm.person_id = ?
		ORDER BY last_added_at DESC, r.name ASC`, []any{personID},
		func(r rowScanner) (PersonRosterRef, error) {
			var ref PersonRosterRef
			return ref, r.Scan(&ref.RosterID, &ref.RosterName, &ref.MemberCount, &ref.LastAddedAt)
		})
	return list, wrapErr("list person rosters", err)
}

func (s *Store) ListRosterMembersPage(ctx context.Context, rosterID, search string, page, pageSize int) ([]RosterMember, int, error) {
	if err := ensureRowExists(ctx, s.reader(ctx), "rosters", rosterID, "get roster"); err != nil {
		return nil, 0, err
	}
	var wb whereBuilder
	wb.add(`rm.roster_id = ?`, rosterID)
	wb.like(strings.TrimSpace(search), `COALESCE(p.display_name, '')`, rosterMemberAddrExpr)
	where := wb.sql()
	list, total, err := listPage(ctx, s.reader(ctx),
		`SELECT COUNT(*)`+rosterMemberFromSQL+where,
		`SELECT rm.roster_id, rm.person_id, rm.address_id, `+rosterMemberAddrExpr+`, COALESCE(p.display_name, ''), COALESCE(p.status, '')`+
			rosterMemberFromSQL+where+` ORDER BY `+rosterMemberAddrExpr+` ASC, p.id ASC`,
		wb.args, page, pageSize, scanRosterMember)
	return list, total, wrapErr("list roster members page", err)
}

func (s *Store) AddRosterMembers(ctx context.Context, rosterID string, members []RosterMember) (int, error) {
	added := 0
	err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		if err := ensureRowExists(ctx, s.executor(ctx), "rosters", rosterID, "get roster"); err != nil {
			return err
		}
		exec, now := s.executor(ctx), doctime.Now()
		var err error
		added, err = insertRosterMembers(ctx, exec, rosterID, members, now)
		if err != nil {
			return err
		}
		if added > 0 {
			_, err = exec.ExecContext(ctx, `UPDATE rosters SET updated_at = ? WHERE id = ?`, now, rosterID)
		}
		return wrapErr("touch roster updated_at", err)
	})
	return added, err
}

func (s *Store) RemoveRosterMember(ctx context.Context, rosterID, personID string) error {
	return RunInTx(ctx, s.db, func(ctx context.Context) error {
		if err := ensureRowExists(ctx, s.executor(ctx), "rosters", rosterID, "get roster"); err != nil {
			return err
		}
		exec := s.executor(ctx)
		if err := wrapErr("remove roster member", execMustAffect(ctx, exec,
			`DELETE FROM roster_members WHERE roster_id = ? AND person_id = ?`, rosterID, personID)); err != nil {
			return err
		}
		_, err := exec.ExecContext(ctx, `UPDATE rosters SET updated_at = ? WHERE id = ?`, doctime.Now(), rosterID)
		return wrapErr("touch roster updated_at", err)
	})
}

func (s *Store) ListCampaignsByRoster(ctx context.Context, rosterID string) ([]RosterUsage, error) {
	if err := ensureRowExists(ctx, s.reader(ctx), "rosters", rosterID, "get roster"); err != nil {
		return nil, err
	}
	list, err := queryAll(ctx, s.reader(ctx), `
		SELECT c.id, c.name, c.status, COUNT(ct.id)
		FROM campaign_targets ct JOIN campaigns c ON c.id = ct.campaign_id
		WHERE ct.roster_id = ? GROUP BY c.id, c.name, c.status ORDER BY c.created_at DESC`,
		[]any{rosterID}, func(r rowScanner) (RosterUsage, error) {
			var u RosterUsage
			return u, r.Scan(&u.CampaignID, &u.CampaignName, &u.Status, &u.TargetCount)
		})
	return list, wrapErr("list campaigns by roster", err)
}
