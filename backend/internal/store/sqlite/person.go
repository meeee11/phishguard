package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"sort"
	"strings"

	"fishtool/internal/doctime"
	domainorg "fishtool/internal/domain/org"
	domainperson "fishtool/internal/domain/person"
	"fishtool/internal/store"
)

type (
	Person               = domainperson.Person
	PersonAddress        = domainperson.Address
	PersonRiskProfile    = domainperson.PersonRiskProfile
	PersonCampaignRisk   = domainperson.PersonCampaignRisk
	PersonFormSubmission = domainperson.PersonFormSubmission
)

func personSelectAt(scope string) string {
	return `
	SELECT p.id, p.display_name, p.status, p.notes, p.created_at, p.updated_at,
		COALESCE((SELECT a.address FROM person_addresses a WHERE a.person_id = p.id ORDER BY a.is_primary DESC, a.created_at ASC, a.id ASC LIMIT 1), ''),
		COALESCE((SELECT m.org_unit_id FROM memberships m WHERE m.person_id = p.id AND ` + scope + primaryFirst + `, ''),
		COALESCE((SELECT m.tags FROM memberships m WHERE m.person_id = p.id AND ` + scope + primaryFirst + `, ''),
		COALESCE((SELECT u.path FROM org_units u JOIN memberships m ON u.id = m.org_unit_id WHERE m.person_id = p.id AND ` + scope + primaryFirst + `, ''),
		(SELECT COUNT(*) FROM person_addresses a WHERE a.person_id = p.id),
		(SELECT COUNT(*) FROM memberships m WHERE m.person_id = p.id AND ` + scope + `)
	FROM persons p`
}

var personSelectSQL = personSelectAt(activeMembershipCond)

func scanPersonWithDisplay(r rowScanner) (Person, error) {
	var p Person
	var tags, idPath string
	if err := r.Scan(&p.ID, &p.DisplayName, &p.Status, &p.Notes, &p.CreatedAt, &p.UpdatedAt,
		&p.PrimaryAddress, &p.OrgUnitID, &tags, &idPath, &p.AddressCount, &p.PlacementCount); err != nil {
		return Person{}, fmt.Errorf("scan person: %w", err)
	}
	p.Tags, p.OrgPath = splitTags(tags), idPath
	return p, nil
}

func (s *Store) resolveOrgPaths(ctx context.Context, people []Person) error {
	need := false
	for _, p := range people {
		if p.OrgPath != "" {
			need = true
			break
		}
	}
	if !need {
		return nil
	}
	names, err := queryMap[string, string](ctx, s.reader(ctx), `SELECT id, name FROM org_units`)
	if err != nil {
		return fmt.Errorf("resolve org paths: %w", err)
	}
	for i := range people {
		if people[i].OrgPath != "" {
			people[i].OrgPath = namePathFromIDs(names, people[i].OrgPath)
		}
	}
	return nil
}

func (s *Store) attachAddresses(ctx context.Context, people []Person) error {
	if len(people) == 0 {
		return nil
	}
	ids := make([]string, len(people))
	index := make(map[string]int, len(people))
	for i, p := range people {
		ids[i], index[p.ID] = p.ID, i
	}
	exec := s.reader(ctx)
	return wrapErr("attach addresses", chunkStrings(ids, defaultChunkSize, func(chunk []string) error {
		return forEachRow(ctx, exec,
			`SELECT id, person_id, address, kind, is_primary, created_at, updated_at FROM person_addresses WHERE person_id IN (`+placeholders(len(chunk))+`) ORDER BY is_primary DESC, created_at ASC, id ASC`,
			toAnySlice(chunk), func(r rowScanner) error {
				var a PersonAddress
				if err := r.Scan(&a.ID, &a.PersonID, &a.Address, &a.Kind, &a.IsPrimary, &a.CreatedAt, &a.UpdatedAt); err != nil {
					return err
				}
				if i, ok := index[a.PersonID]; ok {
					people[i].Addresses = append(people[i].Addresses, a)
				}
				return nil
			})
	}))
}

func splitTags(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	out := []string{}
	seen := map[string]struct{}{}
	for _, part := range strings.Split(raw, ",") {
		if tag := strings.TrimSpace(part); tag != "" {
			if _, dup := seen[tag]; !dup {
				seen[tag] = struct{}{}
				out = append(out, tag)
			}
		}
	}
	return out
}

func normalizeTagsString(raw string) string { return strings.Join(splitTags(raw), ",") }

func buildPersonFilter(f PersonFilter, orgPath string, memberMode bool) ([]string, []any) {
	var wb whereBuilder
	addP := func(cond string, args ...any) {
		if memberMode {
			wb.add(`EXISTS (SELECT 1 FROM persons p WHERE p.id = m.person_id AND (`+cond+`))`, args...)
		} else {
			wb.add(cond, args...)
		}
	}
	if q := strings.TrimSpace(f.Search); q != "" {
		pat := "%" + escapeLike(q) + "%"
		addP(`(p.display_name LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM person_addresses a WHERE a.person_id = p.id AND a.address LIKE ? ESCAPE '\'))`, pat, pat)
	}
	if a := strings.TrimSpace(f.Address); a != "" {
		addP(`EXISTS (SELECT 1 FROM person_addresses a WHERE a.person_id = p.id AND lower(trim(a.address)) = ?)`, strings.ToLower(a))
	}
	if st := strings.TrimSpace(f.Status); st != "" {
		addP(`p.status = ?`, st)
	}
	if rv := strings.TrimSpace(f.RosterVersionID); rv != "" {
		col := "p.id"
		if memberMode {
			col = "m.person_id"
		}
		wb.add(`EXISTS (SELECT 1 FROM roster_members rm WHERE rm.version_id = ? AND rm.person_id = `+col+`)`, rv)
	}
	if unit := strings.TrimSpace(f.OrgUnitID); unit != "" {
		if memberMode {
			if f.IncludeDescendants {
				wb.add(`EXISTS (SELECT 1 FROM org_units u WHERE u.id = m.org_unit_id AND (u.id = ? OR u.path LIKE ? ESCAPE '\'))`, unit, subtreePathPattern(orgPath))
			} else {
				wb.add(`m.org_unit_id = ?`, unit)
			}
		} else {
			mc, margs := membershipScopeCond(f)
			if f.IncludeDescendants {
				wb.add(`EXISTS (SELECT 1 FROM memberships m JOIN org_units u ON u.id = m.org_unit_id WHERE m.person_id = p.id AND `+mc+` AND (u.id = ? OR u.path LIKE ? ESCAPE '\'))`, append(margs, unit, subtreePathPattern(orgPath))...)
			} else {
				wb.add(`EXISTS (SELECT 1 FROM memberships m WHERE m.person_id = p.id AND `+mc+` AND m.org_unit_id = ?)`, append(margs, unit)...)
			}
		}
	}
	if !memberMode {
		if tg := strings.TrimSpace(f.Tag); tg != "" {
			mc, margs := membershipScopeCond(f)
			wb.add(`EXISTS (SELECT 1 FROM memberships m WHERE m.person_id = p.id AND `+mc+` AND (',' || m.tags || ',') LIKE ? ESCAPE '\')`, append(margs, "%,"+escapeLike(tg)+",%")...)
		}
		if f.Unplaced {
			mc, margs := membershipScopeCond(f)
			wb.add(`NOT EXISTS (SELECT 1 FROM memberships m WHERE m.person_id = p.id AND `+mc+`)`, margs...)
		}
	}
	return wb.conds, wb.args
}

func personFilterSQL(f PersonFilter, orgPath string) (string, []any) {
	conds, args := buildPersonFilter(f, orgPath, false)
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

func (s *Store) resolveFilterOrgPath(ctx context.Context, f PersonFilter) (string, bool, error) {
	if unit := strings.TrimSpace(f.OrgUnitID); unit != "" && f.IncludeDescendants {
		return unitPathIfExists(ctx, s.reader(ctx), unit)
	}
	return "", true, nil
}

func (s *Store) ListPersons(ctx context.Context, f PersonFilter, page, pageSize int) ([]Person, int, error) {
	orgPath, ok, err := s.resolveFilterOrgPath(ctx, f)
	if err != nil || !ok {
		return []Person{}, 0, err
	}
	exec := s.reader(ctx)
	where, args := personFilterSQL(f, orgPath)
	orderBy := resolveOrderBy(ctx, map[string]string{
		"display_name":    "p.display_name",
		"primary_address": "(SELECT a.address FROM person_addresses a WHERE a.person_id = p.id ORDER BY a.is_primary DESC, a.created_at ASC, a.id ASC LIMIT 1)",
		"status":          "p.status",
		"created_at":      "p.created_at",
		"updated_at":      "p.updated_at",
	}, "p.id", "p.display_name ASC, p.id ASC")
	scope := membershipScopeCondSQL(f)
	if !strings.Contains(orderBy, "person_addresses") {
		list, total, err := listPage(ctx, exec,
			`SELECT COUNT(*) FROM persons p`+where,
			`SELECT p.id, p.display_name, p.status, p.notes, p.created_at, p.updated_at FROM persons p`+where+` ORDER BY `+orderBy,
			args, page, pageSize, func(r rowScanner) (Person, error) {
				var p Person
				return p, wrapErr("scan person", r.Scan(&p.ID, &p.DisplayName, &p.Status, &p.Notes, &p.CreatedAt, &p.UpdatedAt))
			})
		if err != nil {
			return nil, 0, fmt.Errorf("list persons: %w", err)
		}
		if err := s.attachPersonSummaries(ctx, list, scope); err != nil {
			return nil, 0, err
		}
		return list, total, nil
	}
	list, total, err := listPage(ctx, exec, `SELECT COUNT(*) FROM persons p`+where,
		personSelectAt(scope)+where+` ORDER BY `+orderBy, args, page, pageSize, scanPersonWithDisplay)
	if err != nil {
		return nil, 0, fmt.Errorf("list persons: %w", err)
	}
	return list, total, s.resolveOrgPaths(ctx, list)
}

// attachPersonSummaries decorates a page of persons via 2 ordered covering-index queries.
func (s *Store) attachPersonSummaries(ctx context.Context, people []Person, scope string) error {
	if len(people) == 0 {
		return nil
	}
	exec := s.reader(ctx)
	idxByID := make(map[string]int, len(people))
	ids := make([]string, len(people))
	for i := range people {
		idxByID[people[i].ID], ids[i] = i, people[i].ID
	}
	needOrgPaths := false
	err := chunked(ids, func(chunk []string) error {
		chunkArgs, ph := toAnySlice(chunk), placeholders(len(chunk))
		if err := forEachRow(ctx, exec,
			`SELECT person_id, address FROM person_addresses WHERE person_id IN (`+ph+`) ORDER BY person_id, is_primary DESC, created_at ASC, id ASC`,
			chunkArgs, func(r rowScanner) error {
				var pid, addr string
				if err := r.Scan(&pid, &addr); err != nil {
					return err
				}
				if idx, ok := idxByID[pid]; ok {
					if people[idx].AddressCount == 0 {
						people[idx].PrimaryAddress = addr
					}
					people[idx].AddressCount++
				}
				return nil
			}); err != nil {
			return fmt.Errorf("attach person primary addresses: %w", err)
		}
		return wrapErr("attach person memberships", forEachRow(ctx, exec,
			`SELECT m.person_id, m.org_unit_id, m.tags FROM memberships m WHERE m.person_id IN (`+ph+`) AND `+scope+` ORDER BY m.person_id, m.is_primary DESC, m.valid_from ASC, m.id ASC`,
			chunkArgs, func(r rowScanner) error {
				var pid, orgUnitID, tags string
				if err := r.Scan(&pid, &orgUnitID, &tags); err != nil {
					return err
				}
				if idx, ok := idxByID[pid]; ok {
					if people[idx].PlacementCount == 0 {
						people[idx].OrgUnitID, people[idx].Tags = orgUnitID, splitTags(tags)
						if orgUnitID != "" {
							needOrgPaths = true
						}
					}
					people[idx].PlacementCount++
				}
				return nil
			}))
	})
	if err != nil || !needOrgPaths {
		return err
	}
	names, paths, err := unitNameAndPathLookup(ctx, exec)
	if err != nil {
		return err
	}
	for i := range people {
		if idPath := paths[people[i].OrgUnitID]; idPath != "" {
			people[i].OrgPath = namePathFromIDs(names, idPath)
		}
	}
	return nil
}

func (s *Store) GetPerson(ctx context.Context, id string) (Person, error) {
	p, err := getOne(ctx, s.reader(ctx), personSelectSQL+` WHERE p.id = ?`, []any{id}, scanPersonWithDisplay)
	if err != nil {
		return Person{}, err
	}
	list := []Person{p}
	if err := s.attachAddresses(ctx, list); err != nil {
		return Person{}, err
	}
	if err := s.resolveOrgPaths(ctx, list); err != nil {
		return Person{}, err
	}
	return list[0], nil
}

func (s *Store) ListPersonsByAddresses(ctx context.Context, addresses []string) ([]Person, error) {
	wanted := make([]string, 0, len(addresses))
	for _, raw := range addresses {
		if key := normalizeMailbox(raw); key != "" {
			wanted = append(wanted, key)
		}
	}
	wanted = dedupeStrings(wanted)
	if len(wanted) == 0 {
		return []Person{}, nil
	}
	exec := s.reader(ctx)
	var personIDs []string
	if err := chunkStrings(wanted, addTargetsBatchSize, func(chunk []string) error {
		ids, err := queryStrings(ctx, exec,
			`SELECT DISTINCT a.person_id FROM person_addresses a JOIN persons p ON p.id = a.person_id WHERE lower(trim(a.address)) IN (`+placeholders(len(chunk))+`) ORDER BY a.person_id`,
			toAnySlice(chunk)...)
		personIDs = append(personIDs, ids...)
		return wrapErr("resolve addresses", err)
	}); err != nil {
		return nil, err
	}
	personIDs = dedupeStrings(personIDs)
	if len(personIDs) == 0 {
		return []Person{}, nil
	}
	people := make([]Person, 0, len(personIDs))
	if err := chunkStrings(personIDs, addTargetsBatchSize, func(chunk []string) error {
		batch, err := queryAll(ctx, exec, personSelectSQL+` WHERE p.id IN (`+placeholders(len(chunk))+`) ORDER BY p.display_name, p.id`,
			toAnySlice(chunk), scanPersonWithDisplay)
		people = append(people, batch...)
		return wrapErr("resolve addresses: load persons", err)
	}); err != nil {
		return nil, err
	}
	if err := s.attachAddresses(ctx, people); err != nil {
		return nil, err
	}
	return people, s.resolveOrgPaths(ctx, people)
}

func (s *Store) CreatePerson(ctx context.Context, p Person) (Person, error) {
	p.Status = defaultStr(p.Status, domainperson.StatusActive)
	addresses, err := normalizeAddresses(p.Addresses)
	if err != nil {
		return Person{}, err
	}
	var id string
	if err := ensureID(&id); err != nil {
		return Person{}, fmt.Errorf("generate token: %w", err)
	}
	now := doctime.Now()
	if err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		if _, err := exec.ExecContext(ctx,
			`INSERT INTO persons (id, display_name, status, notes, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
			id, strings.TrimSpace(p.DisplayName), p.Status, p.Notes, now, now); err != nil {
			return fmt.Errorf("create person: %w", err)
		}
		return insertAddresses(ctx, exec, id, addresses, now)
	}); err != nil {
		return Person{}, err
	}
	return s.GetPerson(ctx, id)
}

func (s *Store) UpdatePerson(ctx context.Context, p Person) (Person, error) {
	now := doctime.Now()
	var replaceAddresses []PersonAddress
	if p.Addresses != nil {
		var err error
		if replaceAddresses, err = normalizeAddresses(p.Addresses); err != nil {
			return Person{}, err
		}
	}
	if err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		if err := wrapErr("update person", execMustAffect(ctx, exec,
			`UPDATE persons SET display_name = ?, status = ?, notes = ?, updated_at = ? WHERE id = ?`,
			strings.TrimSpace(p.DisplayName), defaultStr(p.Status, domainperson.StatusActive), p.Notes, now, p.ID)); err != nil {
			return err
		}
		if replaceAddresses == nil {
			return nil
		}
		return syncAddresses(ctx, exec, p.ID, replaceAddresses, now)
	}); err != nil {
		return Person{}, err
	}
	return s.GetPerson(ctx, p.ID)
}

func (s *Store) DeletePerson(ctx context.Context, id string) error {
	return RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		if pinned, err := queryCount(ctx, exec,
			`SELECT COUNT(*) FROM roster_members rm JOIN roster_versions rv ON rv.id = rm.version_id WHERE rm.person_id = ? AND rv.status = 'published'`, id); err != nil {
			return fmt.Errorf("delete person: %w", err)
		} else if pinned > 0 {
			return ErrPersonInPublishedRoster
		}
		if err := wrapErr("delete person", deleteByID(ctx, exec, "persons", id)); err != nil {
			return err
		}
		if _, err := exec.ExecContext(ctx, `UPDATE campaign_targets SET person_id = '', updated_at = ? WHERE person_id = ?`, doctime.Now(), id); err != nil {
			return fmt.Errorf("detach campaign targets: %w", err)
		}
		_, err := exec.ExecContext(ctx, `UPDATE site_visit_logs SET person_id = '' WHERE person_id = ?`, id)
		return wrapErr("detach visit logs", err)
	})
}

func (s *Store) ListPersonTags(ctx context.Context, f PersonFilter) ([]string, error) {
	if f.Unplaced {
		return []string{}, nil
	}
	orgPath, ok, err := s.resolveFilterOrgPath(ctx, f)
	if err != nil || !ok {
		return []string{}, err
	}
	conds, args := buildPersonFilter(f, orgPath, true)
	query := `SELECT tags FROM memberships m WHERE ` + membershipScopeCondSQL(f) + ` AND m.tags != ''`
	for _, cond := range conds {
		query += " AND " + cond
	}
	seen := map[string]struct{}{}
	out := []string{}
	if err := forEachRow(ctx, s.reader(ctx), query, args, func(r rowScanner) error {
		var raw string
		if err := r.Scan(&raw); err != nil {
			return err
		}
		for _, tag := range splitTags(raw) {
			if _, dup := seen[tag]; !dup {
				seen[tag] = struct{}{}
				out = append(out, tag)
			}
		}
		return nil
	}); err != nil {
		return nil, wrapErr("list person tags", err)
	}
	sort.Strings(out)
	return out, nil
}

func (s *Store) GetPersonRiskProfile(ctx context.Context, personID string) (PersonRiskProfile, error) {
	profile := PersonRiskProfile{PersonID: personID, Campaigns: []PersonCampaignRisk{}}
	addr, err := getOne(ctx, s.cached(),
		`SELECT COALESCE((SELECT a.address FROM person_addresses a WHERE a.person_id = p.id ORDER BY a.is_primary DESC, a.created_at ASC, a.id ASC LIMIT 1), '') FROM persons p WHERE p.id = ?`,
		[]any{personID}, scanString)
	if err != nil {
		return PersonRiskProfile{}, wrapErr("person risk", err)
	}
	profile.PrimaryAddress = addr

	hasArchive, err := s.hasAnyArchiveEvents(ctx)
	if err != nil {
		return PersonRiskProfile{}, fmt.Errorf("person risk check archive: %w", err)
	}
	const ptCTE = `WITH pt AS (SELECT t.id, t.campaign_id, t.first_sent_at, c.name AS campaign_name, c.status AS campaign_status FROM campaign_targets t JOIN campaigns c ON c.id = t.campaign_id WHERE t.person_id = ? AND t.status = 'active' AND c.status != 'draft' AND c.archived_at = 0)`
	const aggCols = `SELECT pt.campaign_id, pt.campaign_name, pt.campaign_status, MIN(pt.first_sent_at),
		COALESCE(SUM(CASE WHEN e.event_type = 'email_opened' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN e.event_type IN ('link_clicked', 'qr_scanned') THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN e.event_type = 'form_submitted' THEN 1 ELSE 0 END), 0),
		MAX(e.created_at),
		MAX(CASE WHEN e.event_type IN ('link_clicked', 'qr_scanned', 'form_submitted') THEN e.created_at END)`
	q := ptCTE + ` ` + aggCols + ` FROM pt LEFT JOIN campaign_events e ON e.target_id = pt.id AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0 GROUP BY pt.campaign_id ORDER BY MIN(pt.first_sent_at) DESC, pt.campaign_id DESC`
	if hasArchive {
		q = ptCTE + `, pe AS (SELECT target_id, event_type, created_at FROM campaign_events WHERE target_id IN (SELECT id FROM pt) AND scanner_suspected = 0 AND invalid_token_suspected = 0 UNION ALL SELECT target_id, event_type, created_at FROM campaign_events_archive WHERE target_id IN (SELECT id FROM pt) AND scanner_suspected = 0 AND invalid_token_suspected = 0) ` +
			aggCols + ` FROM pt LEFT JOIN pe e ON e.target_id = pt.id GROUP BY pt.campaign_id ORDER BY MIN(pt.first_sent_at) DESC, pt.campaign_id DESC`
	}
	if err := forEachRow(ctx, s.cached(), q, []any{personID}, func(r rowScanner) error {
		var rec PersonCampaignRisk
		var anyAt, compAt doctime.Instant
		if err := r.Scan(&rec.CampaignID, &rec.CampaignName, &rec.CampaignStatus, &rec.SentAt, &rec.Opens, &rec.Clicks, &rec.Submits, &anyAt, &compAt); err != nil {
			return err
		}
		rec.LastEventAt = anyAt
		profile.Campaigns = append(profile.Campaigns, rec)
		profile.TotalOpens += rec.Opens
		profile.TotalClicks += rec.Clicks
		profile.TotalSubmits += rec.Submits
		if compAt.Valid() && compAt.After(profile.LastCompromiseAt) {
			profile.LastCompromiseAt = compAt
		}
		return nil
	}); err != nil {
		return PersonRiskProfile{}, fmt.Errorf("person risk: %w", err)
	}
	if profile.ExcludedCampaigns, err = queryCount(ctx, s.cached(),
		`SELECT COUNT(DISTINCT c.id) FROM campaign_targets t JOIN campaigns c ON c.id = t.campaign_id
		WHERE t.person_id = ? AND (c.status = 'draft' OR c.archived_at > 0 OR (t.status != 'active' AND NOT EXISTS (
			SELECT 1 FROM campaign_targets t2 WHERE t2.person_id = ? AND t2.campaign_id = c.id AND t2.status = 'active'
		)))`,
		personID, personID); err != nil {
		return PersonRiskProfile{}, fmt.Errorf("person risk excluded: %w", err)
	}
	profile.TotalCampaigns = len(profile.Campaigns)
	profile.Grade()
	return profile, nil
}

func (s *Store) ListPersonFormSubmissions(ctx context.Context, personID string, page, pageSize int) ([]PersonFormSubmission, int, error) {
	if _, err := getOne(ctx, s.cached(), `SELECT 1 FROM persons WHERE id = ?`, []any{personID}, scanInt); err != nil {
		return nil, 0, wrapErr("person submissions lookup", err)
	}
	hasArchive, err := s.hasAnyArchiveEvents(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("person submissions check archive: %w", err)
	}
	const ptCTE = `WITH pt AS (SELECT t.id, t.address, c.id AS campaign_id, c.name AS campaign_name, c.status AS campaign_status FROM campaign_targets t JOIN campaigns c ON c.id = t.campaign_id WHERE t.person_id = ? AND t.status = 'active' AND c.status != 'draft')`
	const subCols = `SELECT e.id, pt.campaign_id, pt.campaign_name, pt.campaign_status, pt.id, COALESCE(pt.address, ''), COALESCE(e.page_id, ''), COALESCE(sp.path, ''), COALESCE(sp.title, ''), COALESCE(e.ip, ''), COALESCE(e.user_agent, ''), COALESCE(e.metadata_json, '{}'), e.created_at`
	countSQL := ptCTE + ` SELECT COUNT(*) FROM pt JOIN campaign_events e ON e.target_id = pt.id WHERE +e.event_type = 'form_submitted' AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0`
	dataSQL := ptCTE + ` ` + subCols + ` FROM pt JOIN campaign_events e ON e.target_id = pt.id AND +e.event_type = 'form_submitted' AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0 LEFT JOIN scenario_pages sp ON sp.id = e.page_id ORDER BY e.created_at DESC, e.id DESC`
	if hasArchive {
		countSQL = ptCTE + ` SELECT (SELECT COUNT(*) FROM campaign_events e WHERE e.target_id IN (SELECT id FROM pt) AND +e.event_type = 'form_submitted' AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0) + (SELECT COUNT(*) FROM campaign_events_archive e WHERE e.target_id IN (SELECT id FROM pt) AND +e.event_type = 'form_submitted' AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0)`
		dataSQL = ptCTE + `, pe AS (SELECT id, target_id, page_id, ip, user_agent, metadata_json, created_at FROM campaign_events WHERE target_id IN (SELECT id FROM pt) AND +event_type = 'form_submitted' AND scanner_suspected = 0 AND invalid_token_suspected = 0 UNION ALL SELECT id, target_id, page_id, ip, user_agent, metadata_json, created_at FROM campaign_events_archive WHERE target_id IN (SELECT id FROM pt) AND +event_type = 'form_submitted' AND scanner_suspected = 0 AND invalid_token_suspected = 0) ` +
			subCols + ` FROM pe e JOIN pt ON pt.id = e.target_id LEFT JOIN scenario_pages sp ON sp.id = e.page_id ORDER BY e.created_at DESC, e.id DESC`
	}
	out, total, err := listPage(ctx, s.cached(), countSQL, dataSQL, []any{personID}, page, pageSize, func(r rowScanner) (PersonFormSubmission, error) {
		var item PersonFormSubmission
		return item, r.Scan(&item.EventID, &item.CampaignID, &item.CampaignName, &item.CampaignStatus,
			&item.TargetID, &item.Email, &item.PageID, &item.PagePath, &item.PageTitle,
			&item.IP, &item.UserAgent, &item.MetadataJSON, &item.CreatedAt)
	})
	return out, total, wrapErr("person submissions", err)
}

func normalizeMailbox(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if parsed, err := mail.ParseAddress(trimmed); err == nil && parsed.Address != "" {
		return strings.ToLower(strings.TrimSpace(parsed.Address))
	}
	return strings.ToLower(trimmed)
}

func normalizeAddresses(in []PersonAddress) ([]PersonAddress, error) {
	return normalizeAddressesOpts(in, true)
}

func normalizeAddressesOpts(in []PersonAddress, defaultFirstPrimary bool) ([]PersonAddress, error) {
	out := make([]PersonAddress, 0, len(in))
	seen := map[string]struct{}{}
	primarySet := false
	for _, a := range in {
		addr := normalizeMailbox(a.Address)
		if addr == "" {
			continue
		}
		if !strings.Contains(addr, "@") {
			return nil, fmt.Errorf("%w: %q", ErrInvalidAddress, a.Address)
		}
		if _, dup := seen[addr]; dup {
			continue
		}
		seen[addr] = struct{}{}
		kind := a.Kind
		if !domainperson.ValidAddressKind(kind) {
			kind = domainperson.AddressKindWork
		}
		if a.IsPrimary {
			if primarySet {
				return nil, ErrMultiplePrimaryAddresses
			}
			primarySet = true
		}
		out = append(out, PersonAddress{Address: addr, Kind: kind, IsPrimary: a.IsPrimary})
	}
	if len(out) == 0 {
		return nil, ErrNoAddress
	}
	if defaultFirstPrimary && !primarySet {
		out[0].IsPrimary = true
	}
	return out, nil
}

func ensureHasPrimary(addrs []PersonAddress) []PersonAddress {
	for _, a := range addrs {
		if a.IsPrimary {
			return addrs
		}
	}
	if len(addrs) == 0 {
		return addrs
	}
	cp := make([]PersonAddress, len(addrs))
	copy(cp, addrs)
	cp[0].IsPrimary = true
	return cp
}

func promoteExistingAddress(ctx context.Context, exec sqlExecutor, personID, address string, now doctime.Instant) error {
	rowID, err := queryScalar[string](ctx, exec,
		`SELECT id FROM person_addresses WHERE person_id = ? AND lower(trim(address)) = ?`, personID, normalizeAddressKey(address))
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %s", ErrPersonExists, address)
	}
	if err != nil {
		return fmt.Errorf("promote imported primary: %w", err)
	}
	if _, err := exec.ExecContext(ctx,
		`UPDATE person_addresses SET is_primary = 0, updated_at = ? WHERE person_id = ? AND is_primary = 1 AND id != ?`, now, personID, rowID); err != nil {
		return fmt.Errorf("demote imported primary: %w", err)
	}
	_, err = exec.ExecContext(ctx, `UPDATE person_addresses SET is_primary = 1, updated_at = ? WHERE id = ?`, now, rowID)
	return wrapErr("raise imported primary", err)
}

func insertAddresses(ctx context.Context, exec sqlExecutor, personID string, addresses []PersonAddress, now doctime.Instant) error {
	return insertAddressesOpts(ctx, exec, personID, addresses, now, true)
}

func insertAddressesOpts(ctx context.Context, exec sqlExecutor, personID string, addresses []PersonAddress, now doctime.Instant, backLinkTargets bool) error {
	for _, a := range addresses {
		var id string
		if err := ensureID(&id); err != nil {
			return fmt.Errorf("generate token: %w", err)
		}
		if _, err := exec.ExecContext(ctx,
			`INSERT INTO person_addresses (id, person_id, address, kind, is_primary, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, personID, a.Address, a.Kind, a.IsPrimary, now, now); err != nil {
			if isUniqueViolation(err) {
				return ErrPersonExists
			}
			return fmt.Errorf("insert address: %w", err)
		}
		if backLinkTargets {
			if _, err := exec.ExecContext(ctx,
				`UPDATE campaign_targets SET person_id = ? WHERE person_id = '' AND lower(trim(address)) = ?`, personID, a.Address); err != nil {
				return fmt.Errorf("back-link targets for %s: %w", a.Address, err)
			}
		}
	}
	return nil
}

func syncAddresses(ctx context.Context, exec sqlExecutor, personID string, addresses []PersonAddress, now doctime.Instant) error {
	present := map[string]string{}
	if err := forEachRow(ctx, exec, `SELECT id, lower(trim(address)) FROM person_addresses WHERE person_id = ?`, []any{personID}, func(r rowScanner) error {
		var id, key string
		if err := r.Scan(&id, &key); err != nil {
			return err
		}
		present[key] = id
		return nil
	}); err != nil {
		return fmt.Errorf("read addresses: %w", err)
	}
	for _, a := range addresses {
		if a.IsPrimary {
			if _, err := exec.ExecContext(ctx, `UPDATE person_addresses SET is_primary = 0, updated_at = ? WHERE person_id = ? AND is_primary = 1`, now, personID); err != nil {
				return fmt.Errorf("demote primary before sync: %w", err)
			}
			break
		}
	}
	for _, a := range addresses {
		key := normalizeAddressKey(a.Address)
		if id, ok := present[key]; ok {
			if _, err := exec.ExecContext(ctx,
				`UPDATE person_addresses SET address = ?, kind = ?, is_primary = ?, updated_at = ? WHERE id = ?`,
				a.Address, a.Kind, a.IsPrimary, now, id); err != nil {
				return fmt.Errorf("update address: %w", err)
			}
			delete(present, key)
			continue
		}
		if err := insertAddresses(ctx, exec, personID, []PersonAddress{a}, now); err != nil {
			return err
		}
	}
	for _, id := range present {
		if _, err := exec.ExecContext(ctx, `DELETE FROM person_addresses WHERE id = ?`, id); err != nil {
			return fmt.Errorf("drop removed address: %w", err)
		}
	}
	return nil
}

func (s *Store) CountUnplacedPersons(ctx context.Context) (int, error) {
	n, err := queryCount(ctx, s.reader(ctx),
		`SELECT COUNT(*) FROM persons p WHERE NOT EXISTS (SELECT 1 FROM memberships m WHERE m.person_id = p.id AND `+activeMembershipCond+`)`)
	return n, wrapErr("count unplaced persons", err)
}

func (s *Store) ImportPersons(ctx context.Context, rows []PersonImportRow, rosterID, rosterName, note, source, placementMode string) (PersonImportResult, error) {
	var result PersonImportResult
	err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		result = PersonImportResult{PersonIDs: make([]string, 0, len(rows))}
		exec := s.executor(ctx)
		now := doctime.Now()

		targetRosterID, err := resolveImportRoster(ctx, exec, rosterID, rosterName, now)
		if err != nil {
			return err
		}
		versionID, versionNo, err := reserveRosterVersion(ctx, exec, targetRosterID, note, now)
		if err != nil {
			return err
		}
		result.RosterID, result.VersionID, result.VersionNo = targetRosterID, versionID, versionNo
		if len(rows) == 0 {
			return nil
		}

		normAddrs := make([][]PersonAddress, len(rows))
		allAddrKeys := make([]string, 0, len(rows))
		for i, row := range rows {
			addresses, aerr := normalizeAddressesOpts(row.Addresses, false)
			if aerr != nil {
				return fmt.Errorf("import row %q: %w", row.DisplayName, aerr)
			}
			normAddrs[i] = addresses
			for _, a := range addresses {
				allAddrKeys = append(allAddrKeys, normalizeAddressKey(a.Address))
			}
		}
		allAddrKeys = dedupeStrings(allAddrKeys)

		knownAddrOwner := make(map[string]string, len(allAddrKeys))
		if err := chunked(allAddrKeys, func(chunk []string) error {
			return forEachRow(ctx, exec,
				`SELECT lower(trim(address)), person_id FROM person_addresses WHERE lower(trim(address)) IN (`+placeholders(len(chunk))+`)`,
				toAnySlice(chunk), func(r rowScanner) error {
					var k, pid string
					if err := r.Scan(&k, &pid); err != nil {
						return err
					}
					knownAddrOwner[k] = pid
					return nil
				})
		}); err != nil {
			return fmt.Errorf("preload imported addresses: %w", err)
		}

		var hasOrphanTargets, hasOrphanVisits int
		if err := exec.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM campaign_targets WHERE person_id = '' LIMIT 1), EXISTS(SELECT 1 FROM site_visit_logs WHERE person_id = '' AND target_email != '' LIMIT 1)`).
			Scan(&hasOrphanTargets, &hasOrphanVisits); err != nil {
			return fmt.Errorf("check import reclaim orphans: %w", err)
		}

		var insertPersonStmt, insertAddrStmt, insertMemStmt *sql.Stmt
		lazyPrep := func(slot **sql.Stmt, q string) (*sql.Stmt, error) {
			if *slot == nil {
				st, err := exec.PrepareContext(ctx, q)
				if err != nil {
					return nil, err
				}
				*slot = st
			}
			return *slot, nil
		}
		defer func() {
			for _, st := range []*sql.Stmt{insertPersonStmt, insertAddrStmt, insertMemStmt} {
				if st != nil {
					_ = st.Close()
				}
			}
		}()

		effectiveSource := defaultStr(source, domainorg.SourceImport)
		knownPrimary := make(map[string]resolvedAddressInfo, len(rows))
		createdIDs := make(map[string]bool, len(rows))
		updatedIDs := make(map[string]bool, len(rows))
		unplacedNewIDs := make(map[string]bool)
		unplacedCheckIDs := make(map[string]bool)
		type reclaimPair struct{ addr, personID string }
		var reclaims []reclaimPair
		if hasOrphanTargets == 1 || hasOrphanVisits == 1 {
			reclaims = make([]reclaimPair, 0, len(rows))
		}

		for i, row := range rows {
			addresses := normAddrs[i]
			allNew := true
			for _, a := range addresses {
				if _, exists := knownAddrOwner[normalizeAddressKey(a.Address)]; exists {
					allNew = false
					break
				}
			}
			if allNew {
				var pid string
				if err := ensureID(&pid); err != nil {
					return fmt.Errorf("generate token: %w", err)
				}
				ps, err := lazyPrep(&insertPersonStmt, `INSERT INTO persons (id, display_name, status, notes, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`)
				if err != nil {
					return fmt.Errorf("prepare create imported person: %w", err)
				}
				if _, err := ps.ExecContext(ctx, pid, strings.TrimSpace(row.DisplayName), defaultStr(row.Status, domainperson.StatusActive), row.Notes, now, now); err != nil {
					return fmt.Errorf("create imported person: %w", err)
				}
				as, err := lazyPrep(&insertAddrStmt, `INSERT INTO person_addresses (id, person_id, address, kind, is_primary, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`)
				if err != nil {
					return fmt.Errorf("prepare insert imported address: %w", err)
				}
				newAddrs := ensureHasPrimary(addresses)
				for _, a := range newAddrs {
					var aid string
					if err := ensureID(&aid); err != nil {
						return fmt.Errorf("generate token: %w", err)
					}
					if _, err := as.ExecContext(ctx, aid, pid, a.Address, a.Kind, a.IsPrimary, now, now); err != nil {
						if isUniqueViolation(err) {
							return ErrPersonExists
						}
						return fmt.Errorf("insert imported address: %w", err)
					}
					knownAddrOwner[normalizeAddressKey(a.Address)] = pid
					if a.IsPrimary {
						knownPrimary[pid] = resolvedAddressInfo{id: aid, personID: pid, address: a.Address}
					}
					if reclaims != nil {
						reclaims = append(reclaims, reclaimPair{a.Address, pid})
					}
				}
				createdIDs[pid] = true
				result.Created++
				result.PersonIDs = append(result.PersonIDs, pid)
				if row.OrgUnitID == "" {
					unplacedNewIDs[pid] = true
				} else {
					delete(unplacedNewIDs, pid)
					delete(unplacedCheckIDs, pid)
					var mid string
					if err := ensureID(&mid); err != nil {
						return fmt.Errorf("generate token: %w", err)
					}
					ms, err := lazyPrep(&insertMemStmt, `INSERT INTO memberships (id, person_id, org_unit_id, title, tags, source, roster_version_id, valid_from, valid_to, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL, ?, ?)`)
					if err != nil {
						return fmt.Errorf("prepare assign imported membership: %w", err)
					}
					if _, err := ms.ExecContext(ctx, mid, pid, row.OrgUnitID, strings.TrimSpace(row.Title), normalizeTagsString(row.Tags), effectiveSource, versionID, now, now, now); err != nil {
						return fmt.Errorf("assign imported membership: %w", err)
					}
				}
				continue
			}

			personID, created, err := upsertPersonRow(ctx, exec, row, addresses, now, false)
			if err != nil {
				return fmt.Errorf("导入第 %d 行（%s）失败: %w", i+1, strings.Join(rowMailboxes(addresses), ", "), err)
			}
			delete(knownPrimary, personID)
			for _, a := range addresses {
				k := normalizeAddressKey(a.Address)
				if _, ok := knownAddrOwner[k]; !ok {
					knownAddrOwner[k] = personID
				}
				if reclaims != nil {
					reclaims = append(reclaims, reclaimPair{a.Address, personID})
				}
			}
			if created {
				if !createdIDs[personID] {
					createdIDs[personID] = true
					result.Created++
				}
			} else if !createdIDs[personID] && !updatedIDs[personID] {
				updatedIDs[personID] = true
				result.Updated++
			}
			result.PersonIDs = append(result.PersonIDs, personID)
			if row.OrgUnitID == "" {
				if created {
					unplacedNewIDs[personID] = true
				} else if !unplacedNewIDs[personID] {
					unplacedCheckIDs[personID] = true
				}
				continue
			}
			delete(unplacedNewIDs, personID)
			delete(unplacedCheckIDs, personID)
			closed, err := movePersonToUnitTx(ctx, exec, personID, row.OrgUnitID, row.Title, row.Tags, source, versionID, placementMode != domainperson.ImportModeAdd, now)
			if err != nil {
				return err
			}
			result.ClosedPlacements += closed
		}

		result.Unplaced = len(unplacedNewIDs)
		if len(unplacedCheckIDs) > 0 {
			checkList := make([]string, 0, len(unplacedCheckIDs))
			for pid := range unplacedCheckIDs {
				checkList = append(checkList, pid)
			}
			placed := make(map[string]struct{}, len(checkList))
			if err := chunked(checkList, func(chunk []string) error {
				return forEachRow(ctx, exec,
					`SELECT DISTINCT m.person_id FROM memberships m WHERE m.person_id IN (`+placeholders(len(chunk))+`) AND `+activeMembershipCond,
					toAnySlice(chunk), func(r rowScanner) error {
						var pid string
						if err := r.Scan(&pid); err != nil {
							return err
						}
						placed[pid] = struct{}{}
						return nil
					})
			}); err != nil {
				return fmt.Errorf("check unplaced imported persons: %w", err)
			}
			for _, pid := range checkList {
				if _, ok := placed[pid]; !ok {
					result.Unplaced++
				}
			}
		}

		reclaimLoop := func(label, q string, argsFn func(reclaimPair) []any) error {
			stmt, err := exec.PrepareContext(ctx, q)
			if err != nil {
				return fmt.Errorf("prepare %s: %w", label, err)
			}
			defer stmt.Close()
			for _, rc := range reclaims {
				if _, err := stmt.ExecContext(ctx, argsFn(rc)...); err != nil {
					return fmt.Errorf("%s for %s: %w", label, rc.addr, err)
				}
			}
			return nil
		}
		if hasOrphanTargets == 1 && len(reclaims) > 0 {
			if err := reclaimLoop("reclaim campaign targets",
				`UPDATE campaign_targets SET person_id = ?, updated_at = ? WHERE person_id = '' AND lower(trim(address)) = ?`,
				func(rc reclaimPair) []any { return []any{rc.personID, now, normalizeAddressKey(rc.addr)} }); err != nil {
				return err
			}
		}
		if hasOrphanVisits == 1 && len(reclaims) > 0 {
			if err := reclaimLoop("reclaim visit logs",
				`UPDATE site_visit_logs SET person_id = ? WHERE person_id = '' AND target_email != '' AND lower(trim(target_email)) = ?`,
				func(rc reclaimPair) []any { return []any{rc.personID, normalizeAddressKey(rc.addr)} }); err != nil {
				return err
			}
		}
		if versionID != "" {
			if err := insertRosterMembersForVersion(ctx, exec, versionID, result.PersonIDs, knownPrimary); err != nil {
				return err
			}
			result.MemberCount = len(dedupeStrings(result.PersonIDs))
		}
		return nil
	})
	if err != nil {
		return PersonImportResult{}, err
	}
	return result, nil
}

func upsertPersonRow(ctx context.Context, exec sqlExecutor, row PersonImportRow, addresses []PersonAddress, now doctime.Instant, backLinkTargets bool) (string, bool, error) {
	var personID string
	for _, a := range addresses {
		owner, err := queryScalar[string](ctx, exec,
			`SELECT person_id FROM person_addresses WHERE lower(trim(address)) = ?`, normalizeAddressKey(a.Address))
		switch {
		case err == nil:
			if personID != "" && personID != owner {
				return "", false, fmt.Errorf("%w: %s", ErrPersonExists, a.Address)
			}
			personID = owner
		case !errors.Is(err, sql.ErrNoRows):
			return "", false, fmt.Errorf("lookup imported address: %w", err)
		}
	}
	if personID != "" {
		name, notes, status := strings.TrimSpace(row.DisplayName), row.Notes, row.Status
		if _, err := exec.ExecContext(ctx,
			`UPDATE persons SET display_name = CASE WHEN ? = '' THEN display_name ELSE ? END, notes = CASE WHEN ? = '' THEN notes ELSE ? END, status = CASE WHEN ? = '' THEN status ELSE ? END, updated_at = ? WHERE id = ?`,
			name, name, notes, notes, status, status, now, personID); err != nil {
			return "", false, fmt.Errorf("update imported person: %w", err)
		}
		for _, a := range addresses {
			owner, err := queryScalar[string](ctx, exec,
				`SELECT person_id FROM person_addresses WHERE lower(trim(address)) = ?`, normalizeAddressKey(a.Address))
			switch {
			case err == nil && owner == personID:
				if a.IsPrimary {
					if err := promoteExistingAddress(ctx, exec, personID, a.Address, now); err != nil {
						return "", false, err
					}
				}
				continue
			case err == nil:
				return "", false, fmt.Errorf("%w: %s", ErrPersonExists, a.Address)
			case !errors.Is(err, sql.ErrNoRows):
				return "", false, fmt.Errorf("check imported address: %w", err)
			}
			if a.IsPrimary {
				if _, err := exec.ExecContext(ctx, `UPDATE person_addresses SET is_primary = 0, updated_at = ? WHERE person_id = ? AND is_primary = 1`, now, personID); err != nil {
					return "", false, fmt.Errorf("demote imported primary: %w", err)
				}
			}
			if err := insertAddressesOpts(ctx, exec, personID, []PersonAddress{a}, now, backLinkTargets); err != nil {
				return "", false, err
			}
		}
		return personID, false, nil
	}
	var id string
	if err := ensureID(&id); err != nil {
		return "", false, fmt.Errorf("generate token: %w", err)
	}
	if _, err := exec.ExecContext(ctx,
		`INSERT INTO persons (id, display_name, status, notes, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, strings.TrimSpace(row.DisplayName), defaultStr(row.Status, domainperson.StatusActive), row.Notes, now, now); err != nil {
		return "", false, fmt.Errorf("create imported person: %w", err)
	}
	return id, true, insertAddressesOpts(ctx, exec, id, ensureHasPrimary(addresses), now, backLinkTargets)
}

func rowMailboxes(addresses []PersonAddress) []string {
	out := make([]string, len(addresses))
	for i, a := range addresses {
		out[i] = a.Address
	}
	return out
}

func resolveImportRoster(ctx context.Context, exec sqlExecutor, rosterID, rosterName string, now doctime.Instant) (string, error) {
	if id := strings.TrimSpace(rosterID); id != "" {
		if exists, err := queryCount(ctx, exec, `SELECT COUNT(*) FROM rosters WHERE id = ?`, id); err != nil {
			return "", fmt.Errorf("resolve import roster: %w", err)
		} else if exists == 0 {
			return "", ErrNotFound
		}
		return id, nil
	}
	name := strings.TrimSpace(rosterName)
	if name == "" {
		return "", nil
	}
	if matches, err := queryCount(ctx, exec, `SELECT COUNT(*) FROM rosters WHERE name = ?`, name); err != nil {
		return "", fmt.Errorf("resolve import roster: %w", err)
	} else if matches > 1 {
		return "", ErrRosterNameAmbiguous
	}
	if id, err := queryScalar[string](ctx, exec, `SELECT id FROM rosters WHERE name = ?`, name); err == nil {
		return id, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("resolve import roster: %w", err)
	}
	var newID string
	if err := ensureID(&newID); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	_, err := exec.ExecContext(ctx, `INSERT INTO rosters (id, org_unit_id, name, notes, created_at, updated_at) VALUES (?, '', ?, '', ?, ?)`, newID, name, now, now)
	return newID, wrapErr("create import roster", err)
}

func reserveRosterVersion(ctx context.Context, exec sqlExecutor, rosterID, note string, now doctime.Instant) (string, int, error) {
	if rosterID == "" {
		return "", 0, nil
	}
	next, err := queryCount(ctx, exec, `SELECT COALESCE(MAX(version_no), 0) + 1 FROM roster_versions WHERE roster_id = ?`, rosterID)
	if err != nil {
		return "", 0, fmt.Errorf("reserve roster version: %w", err)
	}
	var id string
	if err := ensureID(&id); err != nil {
		return "", 0, fmt.Errorf("generate token: %w", err)
	}
	_, err = exec.ExecContext(ctx,
		`INSERT INTO roster_versions (id, roster_id, version_no, status, note, created_at) VALUES (?, ?, ?, 'draft', ?, ?)`,
		id, rosterID, next, strings.TrimSpace(note), now)
	return id, next, wrapErr("reserve roster version", err)
}

func insertRosterMembersForVersion(ctx context.Context, exec sqlExecutor, versionID string, personIDs []string, knownPrimary map[string]resolvedAddressInfo) error {
	members := make([]RosterMember, len(personIDs))
	for i, id := range personIDs {
		members[i] = RosterMember{PersonID: id}
	}
	_, err := insertRosterMembersWithKnownPrimary(ctx, exec, versionID, members, knownPrimary)
	return err
}

func movePersonToUnitTx(ctx context.Context, exec sqlExecutor, personID, orgUnitID, title, tags, source, rosterVersionID string, exclusive bool, now doctime.Instant) (int, error) {
	source = defaultStr(source, domainorg.SourceImport)
	title, tags = strings.TrimSpace(title), normalizeTagsString(tags)
	currentID, err := queryScalar[string](ctx, exec,
		`SELECT m.id FROM memberships m WHERE m.person_id = ? AND m.org_unit_id = ? AND m.valid_from <= ? AND (m.valid_to IS NULL OR m.valid_to > ?) ORDER BY m.valid_from ASC, m.id ASC LIMIT 1`,
		personID, orgUnitID, now, now)
	switch {
	case err == nil:
		if _, err := exec.ExecContext(ctx,
			`UPDATE memberships SET title = CASE WHEN ? = '' THEN title ELSE ? END, tags = CASE WHEN ? = '' THEN tags ELSE ? END, source = ?, roster_version_id = ?, updated_at = ? WHERE id = ?`,
			title, title, tags, tags, source, rosterVersionID, now, currentID); err != nil {
			return 0, fmt.Errorf("refresh imported membership: %w", err)
		}
	case errors.Is(err, sql.ErrNoRows):
		var validTo any
		nextFutureFrom, ferr := queryScalar[doctime.Instant](ctx, exec,
			`SELECT m.valid_from FROM memberships m WHERE m.person_id = ? AND m.org_unit_id = ? AND m.valid_from > ? AND (m.valid_to IS NULL OR m.valid_to > m.valid_from) ORDER BY m.valid_from ASC, m.id ASC LIMIT 1`,
			personID, orgUnitID, now)
		if ferr != nil && !errors.Is(ferr, sql.ErrNoRows) {
			return 0, fmt.Errorf("look up future membership: %w", ferr)
		}
		if ferr == nil && nextFutureFrom.Valid() {
			// Cap the newly inserted active placement right at the next future window so we
			// never overlap future scheduled placements or violate ux_memberships_active_person_unit.
			validTo = nextFutureFrom
		}
		var id string
		if err := ensureID(&id); err != nil {
			return 0, fmt.Errorf("generate token: %w", err)
		}
		if _, err := exec.ExecContext(ctx,
			`INSERT INTO memberships (id, person_id, org_unit_id, title, tags, source, roster_version_id, valid_from, valid_to, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, personID, orgUnitID, title, tags, source, rosterVersionID, now, validTo, now, now); err != nil {
			return 0, fmt.Errorf("assign imported membership: %w", err)
		}
	default:
		return 0, fmt.Errorf("look up current membership: %w", err)
	}
	if !exclusive {
		return 0, nil
	}
	closed, err := execAffected(ctx, exec,
		`UPDATE memberships SET valid_to = MAX(valid_from, ?), updated_at = ? WHERE id IN (SELECT m.id FROM memberships m WHERE m.person_id = ? AND m.org_unit_id <> ? AND `+activeMembershipCond+`)`,
		now, now, personID, orgUnitID)
	return int(closed), wrapErr("close previous memberships", err)
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if _, dup := seen[v]; !dup {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out
}

func (s *Store) SearchPersons(ctx context.Context, search string, limit int) ([]store.PersonSearchRow, error) {
	pat := "%" + escapeLike(search) + "%"
	out, err := queryAll(ctx, s.reader(ctx), `
		SELECT p.id, p.display_name, p.status,
			COALESCE((SELECT a.address FROM person_addresses a WHERE a.person_id = p.id ORDER BY a.is_primary DESC, a.created_at ASC, a.id ASC LIMIT 1), '')
		FROM persons p
		WHERE p.display_name LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM person_addresses a WHERE a.person_id = p.id AND a.address LIKE ? ESCAPE '\')
		ORDER BY p.display_name ASC, p.id ASC LIMIT ?`,
		[]any{pat, pat, defaultLimit(limit, 10)}, func(r rowScanner) (store.PersonSearchRow, error) {
			var row store.PersonSearchRow
			return row, r.Scan(&row.ID, &row.DisplayName, &row.Status, &row.PrimaryAddress)
		})
	return out, wrapErr("search persons", err)
}

func (s *Store) SearchRosters(ctx context.Context, search string, limit int) ([]Roster, error) {
	out, err := queryAll(ctx, s.reader(ctx),
		rosterSelectSQL+` WHERE r.name LIKE ? ESCAPE '\' ORDER BY r.created_at DESC, r.rowid DESC LIMIT ?`,
		[]any{"%" + escapeLike(search) + "%", defaultLimit(limit, 10)}, scanRoster)
	return out, wrapErr("search rosters", err)
}
