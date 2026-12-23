package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"fishtool/internal/doctime"
	domainroster "fishtool/internal/domain/roster"
)

type (
	Roster             = domainroster.Roster
	RosterVersion      = domainroster.Version
	RosterVersionUsage = domainroster.VersionUsage
	RosterMember       = domainroster.Member
	PersonRosterRef    = domainroster.PersonRef
	RosterDiff         = domainroster.Diff
)

const (
	rosterSelectSQL = `SELECT r.id, r.org_unit_id, r.name, r.notes, COALESCE(u.name, ''), r.created_at, r.updated_at,
		(SELECT COUNT(*) FROM roster_versions v WHERE v.roster_id = r.id),
		COALESCE((SELECT MAX(v.version_no) FROM roster_versions v WHERE v.roster_id = r.id), 0)
		FROM rosters r LEFT JOIN org_units u ON u.id = r.org_unit_id`
	rosterVersionSelectSQL = `SELECT v.id, v.roster_id, v.version_no, v.status, v.note, v.created_at, r.name,
		(SELECT COUNT(*) FROM roster_members m WHERE m.version_id = v.id),
		(SELECT COUNT(*) FROM campaign_targets ct WHERE ct.roster_version_id = v.id)
		FROM roster_versions v JOIN rosters r ON r.id = v.roster_id`
	rosterMemberAddrExpr = `CASE WHEN rm.address_snapshot != '' THEN rm.address_snapshot ELSE COALESCE(a.address, '') END`
	rosterMemberFromSQL  = ` FROM roster_members rm JOIN persons p ON p.id = rm.person_id LEFT JOIN person_addresses a ON a.id = rm.address_id`
)

func scanRoster(r rowScanner) (Roster, error) {
	var v Roster
	return v, r.Scan(&v.ID, &v.OrgUnitID, &v.Name, &v.Notes, &v.OrgUnitName, &v.CreatedAt, &v.UpdatedAt, &v.VersionCount, &v.LatestVersionNo)
}

func scanRosterVersion(r rowScanner) (RosterVersion, error) {
	var v RosterVersion
	return v, r.Scan(&v.ID, &v.RosterID, &v.VersionNo, &v.Status, &v.Note, &v.CreatedAt, &v.RosterName, &v.MemberCount, &v.UsageCount)
}

func scanRosterMember(r rowScanner) (RosterMember, error) {
	var m RosterMember
	return m, r.Scan(&m.VersionID, &m.PersonID, &m.AddressID, &m.Address, &m.DisplayName, &m.Status)
}

func (s *Store) CreateRoster(ctx context.Context, r Roster) (Roster, error) {
	name := strings.TrimSpace(r.Name)
	if name == "" {
		return Roster{}, fmt.Errorf("roster name is required")
	}
	dup, err := queryCount(ctx, s.reader(ctx), `SELECT COUNT(*) FROM rosters WHERE name = ?`, name)
	if err != nil {
		return Roster{}, fmt.Errorf("create roster: %w", err)
	}
	if dup > 0 {
		return Roster{}, ErrRosterNameExists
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
		if n, err := queryCount(ctx, exec, `SELECT COUNT(*) FROM roster_versions WHERE roster_id = ? AND status = ?`, id, domainroster.StatusPublished); err != nil {
			return fmt.Errorf("delete roster: count published versions: %w", err)
		} else if n > 0 {
			return ErrRosterHasPublishedVersion
		}
		if n, err := queryCount(ctx, exec, `SELECT COUNT(*) FROM campaign_targets ct JOIN roster_versions rv ON rv.id = ct.roster_version_id WHERE rv.roster_id = ?`, id); err != nil {
			return fmt.Errorf("delete roster: count campaign references: %w", err)
		} else if n > 0 {
			return ErrRosterInUse
		}
		return wrapErr("delete roster", deleteByID(ctx, exec, "rosters", id))
	})
}

func (s *Store) CreateRosterVersion(ctx context.Context, rosterID, note string, members []RosterMember) (RosterVersion, error) {
	var version RosterVersion
	err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		if exists, err := queryCount(ctx, exec, `SELECT COUNT(*) FROM rosters WHERE id = ?`, rosterID); err != nil {
			return fmt.Errorf("create roster version: %w", err)
		} else if exists == 0 {
			return ErrNotFound
		}
		next, err := queryCount(ctx, exec, `SELECT COALESCE(MAX(version_no), 0) + 1 FROM roster_versions WHERE roster_id = ?`, rosterID)
		if err != nil {
			return fmt.Errorf("create roster version: %w", err)
		}
		var id string
		if err := ensureID(&id); err != nil {
			return fmt.Errorf("generate token: %w", err)
		}
		now := doctime.Now()
		trimmedNote := strings.TrimSpace(note)
		if _, err := exec.ExecContext(ctx,
			`INSERT INTO roster_versions (id, roster_id, version_no, status, note, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			id, rosterID, next, domainroster.StatusDraft, trimmedNote, now); err != nil {
			return fmt.Errorf("create roster version: %w", err)
		}
		written, err := insertRosterMembers(ctx, exec, id, members)
		if err != nil {
			return err
		}
		version = RosterVersion{ID: id, RosterID: rosterID, VersionNo: next, Status: domainroster.StatusDraft, Note: trimmedNote, MemberCount: written, CreatedAt: now}
		return nil
	})
	return version, err
}

func insertRosterMembers(ctx context.Context, exec sqlExecutor, versionID string, members []RosterMember) (int, error) {
	return insertRosterMembersWithKnownPrimary(ctx, exec, versionID, members, nil)
}

func insertRosterMembersWithKnownPrimary(ctx context.Context, exec sqlExecutor, versionID string, members []RosterMember, knownPrimary map[string]resolvedAddressInfo) (int, error) {
	held, err := queryCount(ctx, exec, `SELECT COUNT(*) FROM roster_members WHERE version_id = ?`, versionID)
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
		`INSERT INTO roster_members (version_id, person_id, address_id, address_snapshot) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`)
	if err != nil {
		return 0, fmt.Errorf("prepare insert roster member: %w", err)
	}
	defer stmt.Close()

	written := 0
	for _, rm := range toInsert {
		res, err := stmt.ExecContext(ctx, versionID, rm.personID, rm.addressID, rm.snapshot)
		if err != nil {
			return written, fmt.Errorf("insert roster member: %w", err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			written += int(n)
			if held+written > MaxRosterMembersPerVersion {
				return written, ErrRosterVersionFull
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

func (s *Store) ListRosterVersions(ctx context.Context, rosterID string) ([]RosterVersion, error) {
	list, err := queryAll(ctx, s.reader(ctx), rosterVersionSelectSQL+` WHERE v.roster_id = ? ORDER BY v.version_no DESC`, []any{rosterID}, scanRosterVersion)
	return list, wrapErr("list roster versions", err)
}

func (s *Store) GetRosterVersion(ctx context.Context, id string) (RosterVersion, error) {
	v, err := getOne(ctx, s.reader(ctx), rosterVersionSelectSQL+` WHERE v.id = ?`, []any{id}, scanRosterVersion)
	return v, wrapErr("get roster version", err)
}

func (s *Store) ListPersonRosters(ctx context.Context, personID string) ([]PersonRosterRef, error) {
	if _, err := s.GetPerson(ctx, personID); err != nil {
		return nil, err
	}
	list, err := queryAll(ctx, s.reader(ctx), `
		SELECT r.id, r.name,
			(SELECT rv2.id FROM roster_versions rv2 JOIN roster_members rm2 ON rm2.version_id = rv2.id WHERE rv2.roster_id = r.id AND rm2.person_id = ? ORDER BY rv2.version_no DESC LIMIT 1),
			MAX(rv.version_no), COUNT(DISTINCT rv.id), MAX(rv.created_at) AS last_added_at
		FROM rosters r JOIN roster_versions rv ON rv.roster_id = r.id JOIN roster_members rm ON rm.version_id = rv.id
		WHERE rm.person_id = ?
		GROUP BY r.id, r.name ORDER BY last_added_at DESC, r.name ASC`, []any{personID, personID},
		func(r rowScanner) (PersonRosterRef, error) {
			var ref PersonRosterRef
			return ref, r.Scan(&ref.RosterID, &ref.RosterName, &ref.LatestVersionID, &ref.LatestVersionNo, &ref.VersionCount, &ref.LastAddedAt)
		})
	return list, wrapErr("list person rosters", err)
}

func (s *Store) ListRosterMembers(ctx context.Context, versionID string) ([]RosterMember, error) {
	if _, err := s.GetRosterVersion(ctx, versionID); err != nil {
		return nil, err
	}
	list, err := queryAll(ctx, s.reader(ctx),
		`SELECT rm.version_id, rm.person_id, rm.address_id, `+rosterMemberAddrExpr+`, COALESCE(p.display_name, ''), COALESCE(p.status, '')`+
			rosterMemberFromSQL+` WHERE rm.version_id = ? ORDER BY `+rosterMemberAddrExpr+` ASC, p.id ASC`,
		[]any{versionID}, scanRosterMember)
	return list, wrapErr("list roster members", err)
}

func (s *Store) ListRosterMembersPage(ctx context.Context, versionID, search string, page, pageSize int) ([]RosterMember, int, error) {
	if _, err := s.GetRosterVersion(ctx, versionID); err != nil {
		return nil, 0, err
	}
	var wb whereBuilder
	wb.add(`rm.version_id = ?`, versionID)
	wb.like(strings.TrimSpace(search), `COALESCE(p.display_name, '')`, rosterMemberAddrExpr)
	where := wb.sql()
	list, total, err := listPage(ctx, s.reader(ctx),
		`SELECT COUNT(*)`+rosterMemberFromSQL+where,
		`SELECT rm.version_id, rm.person_id, rm.address_id, `+rosterMemberAddrExpr+`, COALESCE(p.display_name, ''), COALESCE(p.status, '')`+
			rosterMemberFromSQL+where+` ORDER BY `+rosterMemberAddrExpr+` ASC, p.id ASC`,
		wb.args, page, pageSize, scanRosterMember)
	return list, total, wrapErr("list roster members page", err)
}

func (s *Store) AddRosterMembers(ctx context.Context, versionID string, members []RosterMember) (int, error) {
	added := 0
	err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		version, err := s.GetRosterVersion(ctx, versionID)
		if err != nil {
			return err
		}
		if !version.Editable() {
			return ErrRosterVersionFrozen
		}
		added, err = insertRosterMembers(ctx, s.executor(ctx), versionID, members)
		return err
	})
	return added, err
}

func (s *Store) RemoveRosterMember(ctx context.Context, versionID, personID string) error {
	return RunInTx(ctx, s.db, func(ctx context.Context) error {
		version, err := s.GetRosterVersion(ctx, versionID)
		if err != nil {
			return err
		}
		if !version.Editable() {
			return ErrRosterVersionFrozen
		}
		return wrapErr("remove roster member", execMustAffect(ctx, s.executor(ctx),
			`DELETE FROM roster_members WHERE version_id = ? AND person_id = ?`, versionID, personID))
	})
}

func (s *Store) PublishRosterVersion(ctx context.Context, versionID string) (RosterVersion, error) {
	n, err := execAffected(ctx, s.executor(ctx),
		`UPDATE roster_versions SET status = ? WHERE id = ? AND status = ?`,
		domainroster.StatusPublished, versionID, domainroster.StatusDraft)
	if err != nil {
		return RosterVersion{}, fmt.Errorf("publish roster version: %w", err)
	}
	if n == 0 {
		if _, err := s.GetRosterVersion(ctx, versionID); err != nil {
			return RosterVersion{}, err
		}
	}
	return s.GetRosterVersion(ctx, versionID)
}

func (s *Store) DeleteRosterVersion(ctx context.Context, versionID string) error {
	return RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		status, err := queryScalar[string](ctx, exec, `SELECT status FROM roster_versions WHERE id = ?`, versionID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("delete roster version: %w", err)
		}
		if status == domainroster.StatusPublished {
			return ErrRosterVersionPublished
		}
		if refs, err := queryCount(ctx, exec, `SELECT COUNT(*) FROM campaign_targets WHERE roster_version_id = ?`, versionID); err != nil {
			return fmt.Errorf("delete roster version: %w", err)
		} else if refs > 0 {
			return ErrRosterVersionInUse
		}
		return wrapErr("delete roster version", deleteByID(ctx, exec, "roster_versions", versionID))
	})
}

func (s *Store) CountRosterVersionUsages(ctx context.Context, versionID string) (int, error) {
	return queryCount(ctx, s.reader(ctx), `SELECT COUNT(*) FROM campaign_targets WHERE roster_version_id = ?`, versionID)
}

func (s *Store) ListCampaignsByRosterVersion(ctx context.Context, versionID string) ([]RosterVersionUsage, error) {
	if _, err := s.GetRosterVersion(ctx, versionID); err != nil {
		return nil, err
	}
	list, err := queryAll(ctx, s.reader(ctx), `
		SELECT c.id, c.name, c.status, COUNT(ct.id)
		FROM campaign_targets ct JOIN campaigns c ON c.id = ct.campaign_id
		WHERE ct.roster_version_id = ? GROUP BY c.id, c.name, c.status ORDER BY c.created_at DESC`,
		[]any{versionID}, func(r rowScanner) (RosterVersionUsage, error) {
			var u RosterVersionUsage
			return u, r.Scan(&u.CampaignID, &u.CampaignName, &u.Status, &u.TargetCount)
		})
	return list, wrapErr("list campaigns by roster version", err)
}

func (s *Store) DiffRosterVersions(ctx context.Context, fromVersionID, toVersionID string) (RosterDiff, error) {
	diff := RosterDiff{Added: []RosterMember{}, Removed: []RosterMember{}}
	from, err := s.GetRosterVersion(ctx, fromVersionID)
	if err != nil {
		return diff, err
	}
	to, err := s.GetRosterVersion(ctx, toVersionID)
	if err != nil {
		return diff, err
	}
	if from.RosterID != to.RosterID {
		return diff, ErrRosterDiffCrossRoster
	}
	if from.VersionNo > to.VersionNo {
		return diff, ErrRosterDiffOrder
	}
	arm := func(label string) string {
		return `SELECT '` + label + `', rm.version_id, rm.person_id, rm.address_id, ` + rosterMemberAddrExpr + `, COALESCE(p.display_name, ''), COALESCE(p.status, '')` +
			rosterMemberFromSQL + ` WHERE rm.version_id = ? AND NOT EXISTS (SELECT 1 FROM roster_members o WHERE o.version_id = ? AND o.person_id = rm.person_id AND o.address_id = rm.address_id)`
	}
	err = forEachRow(ctx, s.reader(ctx), arm("added")+` UNION ALL `+arm("removed")+` ORDER BY 1, 5`,
		[]any{toVersionID, fromVersionID, fromVersionID, toVersionID}, func(r rowScanner) error {
			var side string
			var m RosterMember
			if err := r.Scan(&side, &m.VersionID, &m.PersonID, &m.AddressID, &m.Address, &m.DisplayName, &m.Status); err != nil {
				return err
			}
			if side == "added" {
				diff.Added = append(diff.Added, m)
			} else {
				diff.Removed = append(diff.Removed, m)
			}
			return nil
		})
	return diff, wrapErr("diff roster versions", err)
}
