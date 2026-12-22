package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"fishtool/internal/doctime"
	domainorg "fishtool/internal/domain/org"
	"fishtool/internal/util"
)

type (
	OrgUnit           = domainorg.Unit
	OrgDeletionImpact = domainorg.DeletionImpact
)

const (
	orgUnitBaseCols = `u.id, u.parent_id, u.kind, u.name, u.path, u.code, u.industry, u.notes, u.created_at, u.updated_at`
	chunkSize       = 400
)

func scanOrgUnitBase(r rowScanner) (OrgUnit, error) {
	var u OrgUnit
	return u, r.Scan(&u.ID, &u.ParentID, &u.Kind, &u.Name, &u.Path, &u.Code, &u.Industry, &u.Notes, &u.CreatedAt, &u.UpdatedAt)
}

func scanOrgUnitWithCounts(r rowScanner) (OrgUnit, error) {
	var u OrgUnit
	return u, r.Scan(&u.ID, &u.ParentID, &u.Kind, &u.Name, &u.Path, &u.Code, &u.Industry, &u.Notes, &u.CreatedAt, &u.UpdatedAt, &u.ChildCount, &u.MemberCount)
}

func (s *Store) ListUnits(ctx context.Context) ([]OrgUnit, error) {
	return s.ListUnitsAt(ctx, 0)
}

func (s *Store) ListUnitsAt(ctx context.Context, asOf int64) ([]OrgUnit, error) {
	cond, args := activeMembershipCond, []any(nil)
	exec := s.cached()
	if asOf > 0 {
		cond, args = membershipAtCond, []any{asOf, asOf}
		exec = s.reader(ctx)
	}
	list, err := queryAll(ctx, exec, `
		SELECT `+orgUnitBaseCols+`, COALESCE(ch.cnt, 0), COALESCE(mb.cnt, 0)
		FROM org_units u
		LEFT JOIN (SELECT parent_id, COUNT(*) AS cnt FROM org_units GROUP BY parent_id) ch ON ch.parent_id = u.id
		LEFT JOIN (SELECT m.org_unit_id, COUNT(DISTINCT m.person_id) AS cnt FROM memberships m WHERE `+cond+` GROUP BY m.org_unit_id) mb ON mb.org_unit_id = u.id
		ORDER BY u.path ASC, u.name ASC`, args, scanOrgUnitWithCounts)
	if err != nil {
		return nil, fmt.Errorf("list org units: %w", err)
	}
	assignUnitDisplay(list)
	return list, nil
}

func (s *Store) SearchOrgUnits(ctx context.Context, search string, limit int) ([]OrgUnit, error) {
	q := strings.ToLower(strings.TrimSpace(search))
	if q == "" {
		return []OrgUnit{}, nil
	}
	limit = defaultLimit(limit, 8)
	all, err := s.ListUnits(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]OrgUnit, 0, limit)
	for _, u := range all {
		if strings.Contains(strings.ToLower(u.Name), q) ||
			strings.Contains(strings.ToLower(u.NamePath), q) ||
			strings.Contains(strings.ToLower(u.Code), q) ||
			strings.Contains(strings.ToLower(u.Industry), q) {
			out = append(out, u)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func assignUnitDisplay(list []OrgUnit) {
	byID := make(map[string]string, len(list))
	for _, u := range list {
		byID[u.ID] = u.Name
	}
	for i := range list {
		names := []string{}
		for _, id := range splitOrgPathSegments(list[i].Path) {
			if name, ok := byID[id]; ok {
				names = append(names, name)
			}
		}
		list[i].NamePath = strings.Join(names, " / ")
		list[i].Depth = max(0, len(names)-1)
	}
}

func (s *Store) GetUnit(ctx context.Context, id string) (OrgUnit, error) {
	u, err := getOne(ctx, s.reader(ctx), `
		SELECT `+orgUnitBaseCols+`,
			(SELECT COUNT(*) FROM org_units c WHERE c.parent_id = u.id),
			(SELECT COUNT(DISTINCT m.person_id) FROM memberships m WHERE m.org_unit_id = u.id AND `+activeMembershipCond+`)
		FROM org_units u WHERE u.id = ?`, []any{id}, scanOrgUnitWithCounts)
	if err != nil {
		return OrgUnit{}, wrapErr("get org unit", err)
	}
	if u.NamePath, err = s.unitNamePath(ctx, u); err != nil {
		return OrgUnit{}, err
	}
	u.Depth = max(0, len(splitOrgPathSegments(u.Path))-1)
	return u, nil
}

func (s *Store) unitNamePath(ctx context.Context, u OrgUnit) (string, error) {
	ids := splitOrgPathSegments(u.Path)
	if len(ids) == 0 {
		return u.Name, nil
	}
	names, err := queryMap[string, string](ctx, s.reader(ctx),
		`SELECT id, name FROM org_units WHERE id IN (`+placeholders(len(ids))+`)`, toAnySlice(ids)...)
	if err != nil {
		return "", fmt.Errorf("org unit path: %w", err)
	}
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		if name, ok := names[id]; ok {
			parts = append(parts, name)
		}
	}
	if len(parts) == 0 {
		return u.Name, nil
	}
	return strings.Join(parts, " / "), nil
}

func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "unique constraint failed")
}

func placeholders(n int) string {
	if n <= 0 {
		return "NULL"
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func (s *Store) groupCountBy(ctx context.Context, query string, args ...any) (map[string]int64, error) {
	return queryMap[string, int64](ctx, s.reader(ctx), query, args...)
}

func toAnySlice[T any](ids []T) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

func chunked[T any](ids []T, fn func(chunk []T) error) error {
	for start := 0; start < len(ids); start += chunkSize {
		if err := fn(ids[start:min(start+chunkSize, len(ids))]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) CreateUnit(ctx context.Context, u OrgUnit) (OrgUnit, error) {
	u.Name = strings.TrimSpace(u.Name)
	if u.Name == "" {
		return OrgUnit{}, fmt.Errorf("org unit name is required")
	}
	if u.Kind == "" {
		if u.ParentID == "" {
			u.Kind = domainorg.KindCompany
		} else {
			u.Kind = domainorg.KindDepartment
		}
	}
	if !domainorg.ValidKind(u.Kind) {
		return OrgUnit{}, fmt.Errorf("invalid org unit kind %q", u.Kind)
	}
	var id string
	if err := ensureID(&id); err != nil {
		return OrgUnit{}, fmt.Errorf("generate token: %w", err)
	}
	now := doctime.Now()
	err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		path := "/" + id
		if u.ParentID != "" {
			parent, perr := getUnitRow(ctx, exec, u.ParentID)
			if perr != nil {
				return perr
			}
			if u.Kind == domainorg.KindCompany {
				return ErrOrgUnitKind
			}
			path = parent.Path + "/" + id
		} else if u.Kind != domainorg.KindCompany {
			return ErrOrgUnitKind
		}
		_, err := exec.ExecContext(ctx,
			`INSERT INTO org_units (id, parent_id, kind, name, path, code, industry, notes, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, u.ParentID, u.Kind, u.Name, path, strings.TrimSpace(u.Code), strings.TrimSpace(u.Industry), u.Notes, now, now)
		if isUniqueViolation(err) {
			return ErrOrgUnitExists
		}
		return wrapErr("create org unit", err)
	})
	if err != nil {
		return OrgUnit{}, err
	}
	return s.GetUnit(ctx, id)
}

func (s *Store) UpdateUnit(ctx context.Context, u OrgUnit) (OrgUnit, error) {
	err := execMustAffect(ctx, s.executor(ctx),
		`UPDATE org_units SET name = ?, code = ?, industry = ?, notes = ?, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(u.Name), strings.TrimSpace(u.Code), strings.TrimSpace(u.Industry), u.Notes, doctime.Now(), u.ID)
	if err != nil {
		if isUniqueViolation(err) {
			return OrgUnit{}, ErrOrgUnitExists
		}
		return OrgUnit{}, wrapErr("update org unit", err)
	}
	return s.GetUnit(ctx, u.ID)
}

func (s *Store) MoveUnit(ctx context.Context, id, newParentID string) (OrgUnit, error) {
	err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		unit, err := getUnitRow(ctx, exec, id)
		if err != nil {
			return err
		}
		newPath := "/" + id
		if newParentID != "" {
			if newParentID == id {
				return ErrOrgUnitCycle
			}
			parent, perr := getUnitRow(ctx, exec, newParentID)
			if perr != nil {
				return perr
			}
			if strings.HasPrefix(parent.Path, unit.Path+"/") || parent.Path == unit.Path {
				return ErrOrgUnitCycle
			}
			if unit.Kind == domainorg.KindCompany {
				return ErrOrgUnitKind
			}
			newPath = parent.Path + "/" + id
		} else if unit.Kind != domainorg.KindCompany {
			return ErrOrgUnitKind
		}
		now := doctime.Now()
		if _, err := exec.ExecContext(ctx,
			`UPDATE org_units SET parent_id = ?, path = ?, updated_at = ? WHERE id = ?`, newParentID, newPath, now, id); err != nil {
			if isUniqueViolation(err) {
				return ErrOrgUnitExists
			}
			return fmt.Errorf("move org unit: %w", err)
		}
		_, err = exec.ExecContext(ctx,
			`UPDATE org_units SET path = ? || substr(path, ?), updated_at = ? WHERE path LIKE ? ESCAPE '\'`,
			newPath, len(unit.Path)+1, now, subtreePathPattern(unit.Path))
		return wrapErr("move org subtree", err)
	})
	if err != nil {
		return OrgUnit{}, err
	}
	return s.GetUnit(ctx, id)
}

func (s *Store) DeleteUnit(ctx context.Context, id string, purgeHistory bool) error {
	return RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		if _, err := getUnitRow(ctx, exec, id); err != nil {
			return err
		}
		now := doctime.Now()
		var children, active, ended, rostersHere, campaignsHere int
		if err := exec.QueryRowContext(ctx, `
			SELECT
				(SELECT COUNT(*) FROM org_units WHERE parent_id = ?),
				(SELECT COUNT(*) FROM memberships WHERE org_unit_id = ? AND (valid_to IS NULL OR valid_to > ?)),
				(SELECT COUNT(*) FROM memberships WHERE org_unit_id = ? AND valid_to IS NOT NULL AND valid_to <= ?),
				(SELECT COUNT(*) FROM rosters WHERE org_unit_id = ?),
				(SELECT COUNT(*) FROM campaigns WHERE org_unit_id = ?)`,
			id, id, now, id, now, id, id).Scan(&children, &active, &ended, &rostersHere, &campaignsHere); err != nil {
			return fmt.Errorf("delete org unit: %w", err)
		}
		if children > 0 || active > 0 {
			return ErrOrgUnitInUse
		}
		if (ended > 0 || rostersHere > 0 || campaignsHere > 0) && !purgeHistory {
			return ErrOrgUnitHasHistory
		}
		if ended > 0 {
			if _, err := exec.ExecContext(ctx, `DELETE FROM memberships WHERE org_unit_id = ?`, id); err != nil {
				return fmt.Errorf("delete org unit history: %w", err)
			}
		}
		if rostersHere > 0 {
			if _, err := exec.ExecContext(ctx, `UPDATE rosters SET org_unit_id = '', updated_at = ? WHERE org_unit_id = ?`, now, id); err != nil {
				return fmt.Errorf("detach rosters from unit: %w", err)
			}
		}
		if campaignsHere > 0 {
			if _, err := exec.ExecContext(ctx, `UPDATE campaigns SET org_unit_id = '', updated_at = ? WHERE org_unit_id = ?`, now, id); err != nil {
				return fmt.Errorf("detach campaigns from unit: %w", err)
			}
		}
		if _, err := exec.ExecContext(ctx, `DELETE FROM smtp_pool_routes WHERE org_unit_id = ?`, id); err != nil {
			return fmt.Errorf("delete org unit smtp pool routes: %w", err)
		}
		return wrapErr("delete org unit", deleteByID(ctx, exec, "org_units", id))
	})
}

func (s *Store) GetOrgStats(ctx context.Context, month string, asOf int64) (domainorg.Stats, error) {
	start, end, ok := monthMillisRange(month)
	if !ok {
		return domainorg.Stats{}, fmt.Errorf("org stats: month %q is not YYYY-MM", month)
	}
	cond := activeMembershipCond
	var args []any
	if asOf > 0 {
		cond = membershipAtCond
		args = []any{asOf, asOf}
	}
	args = append(args, start, end, start, end, start, end)
	var st domainorg.Stats
	err := s.reader(ctx).QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM org_units),
			(SELECT COUNT(*) FROM org_units WHERE kind = 'company'),
			(SELECT COUNT(*) FROM org_units WHERE kind = 'department'),
			(SELECT COUNT(DISTINCT m.person_id) FROM memberships m WHERE `+cond+`),
			(SELECT COUNT(*) FROM rosters),
			(SELECT COUNT(*) FROM org_units WHERE created_at >= ? AND created_at < ?),
			(SELECT COUNT(*) FROM persons WHERE created_at >= ? AND created_at < ?),
			(SELECT COUNT(*) FROM rosters WHERE created_at >= ? AND created_at < ?)`,
		args...).Scan(&st.Units, &st.Companies, &st.Departments, &st.PeopleAssigned, &st.Rosters, &st.NewUnits, &st.NewPeople, &st.NewRosters)
	return st, wrapErr("org stats", err)
}

func (s *Store) GetOrgUnitDeletionImpact(ctx context.Context, id string) (OrgDeletionImpact, error) {
	now := doctime.Now()
	var imp OrgDeletionImpact
	err := s.reader(ctx).QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM org_units WHERE parent_id = ?),
			(SELECT COUNT(*) FROM memberships WHERE org_unit_id = ? AND (valid_to IS NULL OR valid_to > ?)),
			(SELECT COUNT(*) FROM memberships WHERE org_unit_id = ? AND valid_to IS NOT NULL AND valid_to <= ?),
			(SELECT COUNT(*) FROM rosters WHERE org_unit_id = ?),
			(SELECT COUNT(*) FROM campaigns WHERE org_unit_id = ?)`,
		id, id, now, id, now, id, id).Scan(&imp.Children, &imp.ActiveMemberships, &imp.EndedMemberships, &imp.RostersScoped, &imp.CampaignsScoped)
	return imp, wrapErr("org unit deletion impact", err)
}

func getUnitRow(ctx context.Context, exec sqlExecutor, id string) (OrgUnit, error) {
	u, err := getOne(ctx, exec, `SELECT `+orgUnitBaseCols+` FROM org_units u WHERE u.id = ?`, []any{id}, scanOrgUnitBase)
	return u, wrapErr("get org unit", err)
}

func subtreePathPattern(path string) string { return escapeLike(path) + "/%" }

func (s *Store) UnitPathByID(ctx context.Context, id string) (string, bool, error) {
	return unitPathIfExists(ctx, s.reader(ctx), id)
}

func unitPathIfExists(ctx context.Context, exec sqlExecutor, id string) (string, bool, error) {
	unit, err := getUnitRow(ctx, exec, id)
	if errors.Is(err, ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return unit.Path, true, nil
}

func subtreeIDs(ctx context.Context, exec sqlExecutor, id string) ([]string, error) {
	if strings.TrimSpace(id) == "" {
		return queryStrings(ctx, exec, `SELECT id FROM org_units`)
	}
	unit, err := getUnitRow(ctx, exec, id)
	if err != nil {
		return nil, err
	}
	ids, err := queryStrings(ctx, exec, `SELECT id FROM org_units WHERE path = ? OR path LIKE ? ESCAPE '\'`, unit.Path, subtreePathPattern(unit.Path))
	if err != nil {
		return nil, wrapErr("scan ids", err)
	}
	sort.Strings(ids)
	return ids, nil
}

func (s *Store) ResolveOrgPath(ctx context.Context, path string) (string, error) {
	segments := splitOrgPathSegments(path)
	if len(segments) == 0 {
		return "", nil
	}
	for _, seg := range segments {
		if utf8.RuneCountInString(seg) > 120 {
			return "", fmt.Errorf("org path segment exceeds 120 characters: %q", seg)
		}
	}
	var unitID string
	err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		parentID := ""
		for i, name := range segments {
			kind := domainorg.KindDepartment
			if i == 0 {
				kind = domainorg.KindCompany
			}
			id, err := findOrCreateUnitTx(ctx, s.executor(ctx), parentID, kind, name)
			if err != nil {
				return err
			}
			unitID, parentID = id, id
		}
		return nil
	})
	return unitID, err
}

func findOrCreateUnitTx(ctx context.Context, exec sqlExecutor, parentID, kind, name string) (string, error) {
	id, err := queryScalar[string](ctx, exec, `SELECT id FROM org_units WHERE parent_id = ? AND name = ?`, parentID, name)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("resolve org path: %w", err)
	}
	var newID string
	if err := ensureID(&newID); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	path := "/" + newID
	if parentID != "" {
		parent, err := getUnitRow(ctx, exec, parentID)
		if err != nil {
			return "", err
		}
		path = parent.Path + "/" + newID
	}
	now := doctime.Now()
	if _, err := exec.ExecContext(ctx,
		`INSERT INTO org_units (id, parent_id, kind, name, path, code, industry, notes, created_at, updated_at) VALUES (?, ?, ?, ?, ?, '', '', '', ?, ?)`,
		newID, parentID, kind, name, path, now, now); err != nil {
		if isUniqueViolation(err) {
			if existing, qerr := queryScalar[string](ctx, exec, `SELECT id FROM org_units WHERE parent_id = ? AND name = ?`, parentID, name); qerr == nil {
				return existing, nil
			}
		}
		return "", fmt.Errorf("create org unit %q: %w", name, err)
	}
	return newID, nil
}

func splitOrgPathSegments(path string) []string {
	out := []string{}
	for _, part := range strings.Split(strings.ReplaceAll(path, "\\", "/"), "/") {
		if seg := strings.TrimSpace(part); seg != "" {
			out = append(out, seg)
		}
	}
	return out
}

func monthMillisRange(month string) (start, end int64, ok bool) {
	t, err := time.ParseInLocation("2006-01", strings.TrimSpace(month), util.Location())
	if err != nil {
		return 0, 0, false
	}
	startMs, ok1 := doctime.New(t).Encode()
	endMs, ok2 := doctime.New(t.AddDate(0, 1, 0)).Encode()
	return startMs, endMs, ok1 && ok2
}

func (s *Store) GetOrgUnitRiskTrend(ctx context.Context, unitID string, includeDescendants bool) ([]domainorg.RiskTrendPoint, error) {
	exec := s.reader(ctx)
	var unitIDs []string
	if includeDescendants {
		var err error
		if unitIDs, err = subtreeIDs(ctx, exec, unitID); err != nil {
			return nil, err
		}
		if len(unitIDs) == 0 {
			return []domainorg.RiskTrendPoint{}, nil
		}
	} else {
		if _, err := getUnitRow(ctx, exec, unitID); err != nil {
			return nil, err
		}
		unitIDs = []string{unitID}
	}

	hasArchive, err := s.hasAnyArchiveEvents(ctx)
	if err != nil {
		return nil, fmt.Errorf("org unit risk trend check archive: %w", err)
	}

	const trendEventTypesSQL = `('email_opened','link_clicked','qr_scanned','form_submitted')`
	evFrom := `campaign_events WHERE target_id IN (SELECT id FROM matched_targets) AND scanner_suspected = 0 AND invalid_token_suspected = 0 AND +event_type IN ` + trendEventTypesSQL
	if hasArchive {
		evFrom = `(SELECT target_id, event_type FROM campaign_events WHERE target_id IN (SELECT id FROM matched_targets) AND scanner_suspected = 0 AND invalid_token_suspected = 0 AND +event_type IN ` + trendEventTypesSQL +
			` UNION ALL SELECT target_id, event_type FROM campaign_events_archive WHERE target_id IN (SELECT id FROM matched_targets) AND scanner_suspected = 0 AND invalid_token_suspected = 0 AND +event_type IN ` + trendEventTypesSQL + `)`
	}
	query := `
		WITH matched_targets AS (SELECT id, campaign_id, send_status FROM campaign_targets WHERE status = 'active' AND org_unit_id IN (` + placeholders(len(unitIDs)) + `)),
		ev_agg AS (
			SELECT target_id,
				MAX(CASE WHEN event_type = 'email_opened' THEN 1 ELSE 0 END) AS opened,
				MAX(CASE WHEN event_type IN ('link_clicked','qr_scanned') THEN 1 ELSE 0 END) AS clicked,
				MAX(CASE WHEN event_type = 'form_submitted' THEN 1 ELSE 0 END) AS submitted
			FROM ` + evFrom + ` GROUP BY target_id
		)
		SELECT c.id, c.name, c.created_at, COUNT(*) AS targets,
			COALESCE(SUM(CASE WHEN t.send_status = 'sent' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(COALESCE(e.opened, 0)), 0),
			COALESCE(SUM(COALESCE(e.clicked, 0)), 0),
			COALESCE(SUM(COALESCE(e.submitted, 0)), 0)
		FROM matched_targets t JOIN campaigns c ON c.id = t.campaign_id LEFT JOIN ev_agg e ON e.target_id = t.id
		WHERE c.archived_at = 0 AND c.status != 'draft'
		GROUP BY c.id, c.name, c.created_at ORDER BY c.created_at ASC, c.id ASC`

	points, err := queryAll(ctx, exec, query, toAnySlice(unitIDs), func(r rowScanner) (domainorg.RiskTrendPoint, error) {
		var pt domainorg.RiskTrendPoint
		if err := r.Scan(&pt.CampaignID, &pt.CampaignName, &pt.CreatedAt, &pt.Targets, &pt.Sent, &pt.Opened, &pt.Clicked, &pt.Submitted); err != nil {
			return pt, err
		}
		denom := pt.Sent
		if denom <= 0 {
			denom = pt.Targets
		}
		if denom > 0 {
			pt.OpenRate = roundRatePct(pt.Opened, denom)
			pt.ClickRate = roundRatePct(pt.Clicked, denom)
			pt.SubmitRate = roundRatePct(pt.Submitted, denom)
		}
		return pt, nil
	})
	return points, wrapErr("org unit risk trend", err)
}
