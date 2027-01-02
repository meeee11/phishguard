package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"

	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	"phishguard/internal/secret"
	"phishguard/internal/store"
)

type OrgUnitStat = domaincampaign.OrgUnitStat
type CampaignTargetOutcome = domaincampaign.TargetOutcome

const (
	addTargetsBatchSize    = 400
	insertTargetsChunkSize = 100
	maxTargetsPerEnroll    = 20000

	campaignTargetColumns = `id, campaign_id, person_id, roster_id, org_unit_id,
		address, display_name, org_path_snapshot, tags, status, send_status, send_error,
		claim_action, claim_at, claim_job_id, first_sent_at, last_sent_at, created_at, updated_at`
)

func forEachChunked(ctx context.Context, exec sqlExecutor, ids []string, q func(ph string) string, prefix []any, fn func(rowScanner) error) error {
	return chunkStrings(ids, addTargetsBatchSize, func(chunk []string) error {
		return forEachRow(ctx, exec, q(placeholders(len(chunk))), append(append([]any{}, prefix...), toAnySlice(chunk)...), fn)
	})
}

func scanCampaignTarget(r rowScanner) (CampaignTarget, error) {
	var t CampaignTarget
	err := r.Scan(&t.ID, &t.CampaignID, &t.PersonID, &t.RosterID, &t.OrgUnitID,
		&t.Email, &t.DisplayName, &t.OrgPathSnapshot, &t.Tags, &t.Status,
		&t.SendStatus, &t.SendError, &t.ClaimAction, &t.ClaimAt, &t.ClaimJobID,
		&t.FirstSentAt, &t.LastSentAt, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}

func (s *Store) ListTargets(ctx context.Context, campaignID string, page, pageSize int) ([]CampaignTarget, int, error) {
	return s.ListTargetsFiltered(ctx, campaignID, "", "", page, pageSize)
}

func (s *Store) ListTargetIdentities(ctx context.Context, campaignID string) (map[string]store.TargetIdentity, error) {
	out := make(map[string]store.TargetIdentity)
	err := forEachRow(ctx, s.reader(ctx),
		`SELECT id, address, display_name, COALESCE(org_path_snapshot,'') FROM campaign_targets WHERE campaign_id = ? AND status = 'active'`,
		[]any{campaignID}, func(r rowScanner) error {
			var id, email, displayName, orgPath string
			if err := r.Scan(&id, &email, &displayName, &orgPath); err != nil {
				return err
			}
			company, dept := splitOrgPath(orgPath)
			out[id] = store.TargetIdentity{TargetID: id, Email: email, DisplayName: displayName, Company: company, Department: dept}
			return nil
		})
	return out, wrapErr("list target identities", err)
}

func (s *Store) ListTargetsFiltered(ctx context.Context, campaignID string, search, sendStatus string, page, pageSize int) ([]CampaignTarget, int, error) {
	var w whereBuilder
	w.add(`campaign_id = ?`, campaignID)
	w.add(`status = 'active'`)
	w.like(strings.TrimSpace(search), "address", "display_name", "org_path_snapshot")
	w.eq("send_status", strings.TrimSpace(sendStatus))
	where := w.sql()
	list, total, err := listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM campaign_targets`+where,
		`SELECT `+campaignTargetColumns+` FROM campaign_targets`+where+` ORDER BY created_at, rowid`,
		w.args, page, pageSize, scanCampaignTarget)
	return list, total, wrapErr("list targets", err)
}

func (s *Store) ListPendingTargets(ctx context.Context, campaignID string, limit int) ([]CampaignTarget, error) {
	if limit <= 0 {
		return []CampaignTarget{}, nil
	}
	list, err := queryAll(ctx, s.reader(ctx),
		`SELECT `+campaignTargetColumns+` FROM campaign_targets t WHERE t.campaign_id = ? AND t.status = 'active' AND t.send_status = 'pending' ORDER BY t.created_at, t.rowid LIMIT ?`,
		[]any{campaignID, limit}, scanCampaignTarget)
	return list, wrapErr("list pending targets", err)
}

func (s *Store) ListPendingOrgUnitIDs(ctx context.Context, campaignID string) ([]string, error) {
	out, err := queryStrings(ctx, s.reader(ctx),
		`SELECT DISTINCT org_unit_id FROM campaign_targets WHERE campaign_id = ? AND status = 'active' AND send_status = 'pending' ORDER BY org_unit_id ASC`,
		campaignID)
	return out, wrapErr("list pending org unit ids", err)
}

func (s *Store) ListPendingTargetsByOrgUnits(ctx context.Context, campaignID string, orgUnitIDs []string, limit, offset int) ([]CampaignTarget, error) {
	if limit <= 0 || len(orgUnitIDs) == 0 {
		return []CampaignTarget{}, nil
	}
	if offset < 0 {
		offset = 0
	}
	if len(orgUnitIDs) <= addTargetsBatchSize {
		args := make([]any, 0, len(orgUnitIDs)+3)
		args = append(args, campaignID)
		args = append(args, toAnySlice(orgUnitIDs)...)
		args = append(args, limit, offset)
		list, err := queryAll(ctx, s.reader(ctx),
			`SELECT `+campaignTargetColumns+` FROM campaign_targets t WHERE t.campaign_id = ? AND t.status = 'active' AND t.send_status = 'pending' AND t.org_unit_id IN (`+placeholders(len(orgUnitIDs))+`) ORDER BY t.created_at, t.rowid LIMIT ? OFFSET ?`,
			args, scanCampaignTarget)
		return list, wrapErr("list pending targets by org units", err)
	}
	type rankedTarget struct {
		rowID  int64
		target CampaignTarget
	}
	fetchLimit := limit + offset
	var merged []rankedTarget
	err := chunkStrings(orgUnitIDs, addTargetsBatchSize, func(batch []string) error {
		args := make([]any, 0, len(batch)+2)
		args = append(args, campaignID)
		args = append(args, toAnySlice(batch)...)
		args = append(args, fetchLimit)
		return forEachRow(ctx, s.reader(ctx),
			`SELECT t.rowid, `+campaignTargetColumns+` FROM campaign_targets t WHERE t.campaign_id = ? AND t.status = 'active' AND t.send_status = 'pending' AND t.org_unit_id IN (`+placeholders(len(batch))+`) ORDER BY t.created_at, t.rowid LIMIT ?`,
			args, func(r rowScanner) error {
				var rt rankedTarget
				var t *CampaignTarget = &rt.target
				if err := r.Scan(&rt.rowID, &t.ID, &t.CampaignID, &t.PersonID, &t.RosterID, &t.OrgUnitID,
					&t.Email, &t.DisplayName, &t.OrgPathSnapshot, &t.Tags, &t.Status,
					&t.SendStatus, &t.SendError, &t.ClaimAction, &t.ClaimAt, &t.ClaimJobID,
					&t.FirstSentAt, &t.LastSentAt, &t.CreatedAt, &t.UpdatedAt); err != nil {
					return err
				}
				merged = append(merged, rt)
				return nil
			})
	})
	if err != nil {
		return nil, wrapErr("list pending targets by org units", err)
	}
	sort.Slice(merged, func(i, j int) bool {
		if !merged[i].target.CreatedAt.Time.Equal(merged[j].target.CreatedAt.Time) {
			return merged[i].target.CreatedAt.Time.Before(merged[j].target.CreatedAt.Time)
		}
		return merged[i].rowID < merged[j].rowID
	})
	if offset >= len(merged) {
		return []CampaignTarget{}, nil
	}
	merged = merged[offset:]
	if len(merged) > limit {
		merged = merged[:limit]
	}
	out := make([]CampaignTarget, len(merged))
	for i := range merged {
		out[i] = merged[i].target
	}
	return out, nil
}

func (s *Store) ListTargetsByIDs(ctx context.Context, campaignID string, ids []string) ([]CampaignTarget, error) {
	if len(ids) == 0 {
		return []CampaignTarget{}, nil
	}
	var list []CampaignTarget
	err := forEachChunked(ctx, s.reader(ctx), ids, func(ph string) string {
		return `SELECT ` + campaignTargetColumns + ` FROM campaign_targets WHERE campaign_id = ? AND status = 'active' AND id IN (` + ph + `) ORDER BY created_at, rowid`
	}, []any{campaignID}, func(r rowScanner) error {
		t, err := scanCampaignTarget(r)
		if err == nil {
			list = append(list, t)
		}
		return err
	})
	return list, wrapErr("list targets by ids", err)
}

func (s *Store) CountActiveTargets(ctx context.Context, campaignID string) (int, error) {
	n, err := queryCount(ctx, s.reader(ctx), `SELECT COUNT(*) FROM campaign_targets WHERE campaign_id = ? AND status = 'active'`, campaignID)
	return n, wrapErr("count targets", err)
}

func (s *Store) ListTargetDomains(ctx context.Context, campaignID string) ([]string, error) {
	out, err := queryStrings(ctx, s.reader(ctx),
		`SELECT DISTINCT substr(address, instr(address, '@') + 1) FROM campaign_targets WHERE campaign_id = ? AND status = 'active' AND instr(address, '@') > 1 AND length(address) > instr(address, '@')`,
		campaignID)
	return out, wrapErr("list target domains", err)
}

func (s *Store) GetTarget(ctx context.Context, campaignID, targetID string) (CampaignTarget, error) {
	t, err := getOne(ctx, s.reader(ctx),
		`SELECT `+campaignTargetColumns+` FROM campaign_targets WHERE campaign_id = ? AND id = ? AND status = 'active'`,
		[]any{campaignID, targetID}, scanCampaignTarget)
	return t, wrapErr("get target", err)
}

func parseTargetEmail(raw string) (string, string) {
	trimmed := strings.TrimSpace(raw)
	if open := strings.LastIndex(trimmed, "<"); open >= 0 && strings.HasSuffix(trimmed, ">") {
		if addr := strings.TrimSpace(trimmed[open+1 : len(trimmed)-1]); addr != "" {
			return strings.TrimSpace(trimmed[:open]), addr
		}
	}
	return "", trimmed
}

type targetCandidate struct{ PersonID, AddressID, Address, DisplayName string }
type targetSnapshot struct{ PersonID, AddressID, Address, DisplayName, OrgUnitID, OrgPath, Tags string }
type targetRow struct{ id, status, sendStatus string }

func (r targetRow) revivable() bool             { return r.status == "removed" && r.sendStatus == "sent" }
func normalizeAddressKey(address string) string { return strings.ToLower(strings.TrimSpace(address)) }

func (s *Store) AddTargets(ctx context.Context, campaignID string, addresses []string) (int, error) {
	return s.AddTargetsWithRoster(ctx, campaignID, addresses, "")
}

func (s *Store) AddTargetsWithRoster(ctx context.Context, campaignID string, addresses []string, rosterID string) (int, error) {
	candidates := make([]targetCandidate, 0, len(addresses))
	for _, raw := range addresses {
		if name, addr := parseTargetEmail(raw); strings.TrimSpace(addr) != "" {
			candidates = append(candidates, targetCandidate{Address: strings.TrimSpace(addr), DisplayName: name})
		}
	}
	added, _, err := s.addTargetCandidates(ctx, campaignID, strings.TrimSpace(rosterID), candidates)
	return added, err
}

func (s *Store) AddTargetsByPersonIDs(ctx context.Context, campaignID string, personIDs []string) (added, skipped int, err error) {
	candidates := make([]targetCandidate, 0, len(personIDs))
	for _, id := range personIDs {
		if pid := strings.TrimSpace(id); pid != "" {
			candidates = append(candidates, targetCandidate{PersonID: pid})
		}
	}
	return s.addTargetCandidates(ctx, campaignID, "", candidates)
}

func (s *Store) AddTargetsFromRoster(ctx context.Context, campaignID, rosterID string) (added, skipped int, err error) {
	exec := s.reader(ctx)
	if _, err := queryScalar[int](ctx, exec, `SELECT 1 FROM rosters WHERE id = ?`, rosterID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, 0, ErrNotFound
		}
		return 0, 0, wrapErr("check roster", err)
	}
	candidates, err := queryAll(ctx, exec,
		`SELECT person_id, address_id, COALESCE(address_snapshot, '') FROM roster_members WHERE roster_id = ? ORDER BY address_snapshot ASC, person_id ASC`,
		[]any{rosterID}, func(r rowScanner) (targetCandidate, error) {
			var c targetCandidate
			return c, r.Scan(&c.PersonID, &c.AddressID, &c.Address)
		})
	if err != nil {
		return 0, 0, wrapErr("read roster members", err)
	}
	return s.addTargetCandidates(ctx, campaignID, rosterID, candidates)
}

func (s *Store) AddTargetsFromOrgUnit(ctx context.Context, campaignID, orgUnitID string, includeDescendants bool) (added, skipped int, err error) {
	unit, err := s.GetUnit(ctx, orgUnitID)
	if err != nil {
		return 0, 0, err
	}
	var q string
	var args []any
	if includeDescendants {
		lo, hi := subtreePathRange(unit.Path)
		q = `SELECT DISTINCT p.id FROM persons p
			JOIN memberships m ON m.person_id = p.id AND ` + activeMembershipCond + `
			JOIN org_units u ON u.id = m.org_unit_id
			WHERE p.status = 'active' AND (u.id = ? OR (u.path >= ? AND u.path < ?))
			ORDER BY p.created_at ASC, p.id ASC LIMIT ?`
		args = []any{orgUnitID, lo, hi, maxTargetsPerEnroll + 1}
	} else {
		q = `SELECT DISTINCT p.id FROM persons p
			JOIN memberships m ON m.person_id = p.id AND ` + activeMembershipCond + `
			WHERE p.status = 'active' AND m.org_unit_id = ?
			ORDER BY p.created_at ASC, p.id ASC LIMIT ?`
		args = []any{orgUnitID, maxTargetsPerEnroll + 1}
	}
	personIDs, err := queryStrings(ctx, s.reader(ctx), q, args...)
	if err != nil {
		return 0, 0, wrapErr("list org unit target persons", err)
	}
	if len(personIDs) > maxTargetsPerEnroll {
		return 0, 0, ErrTooManyTargets
	}
	candidates := make([]targetCandidate, len(personIDs))
	for i, pid := range personIDs {
		candidates[i] = targetCandidate{PersonID: pid}
	}
	return s.addTargetCandidates(ctx, campaignID, "", candidates)
}

func (s *Store) addTargetCandidates(ctx context.Context, campaignID, rosterID string, candidates []targetCandidate) (added, skipped int, err error) {
	if len(candidates) == 0 {
		return 0, 0, nil
	}
	// Resolve read-only person/org snapshots and mint candidate IDs outside the
	// SQLite write transaction so large imports do not stall concurrent writers.
	snapshots, err := s.resolveTargetSnapshots(ctx, s.reader(ctx), candidates)
	if err != nil {
		return 0, 0, err
	}
	type pendingInsert struct {
		id   string
		snap targetSnapshot
	}
	preIDs := make([]string, len(snapshots))
	for i, snap := range snapshots {
		if snap.Address == "" {
			continue
		}
		id, terr := secret.Token(128)
		if terr != nil {
			return 0, 0, wrapErr("generate target token", terr)
		}
		preIDs[i] = id
	}

	err = RunInTx(ctx, s.db, func(ctx context.Context) error {
		added, skipped = 0, 0
		exec, now := s.executor(ctx), doctime.Now()
		hasExisting, herr := queryScalar[int](ctx, exec, `SELECT EXISTS(SELECT 1 FROM campaign_targets WHERE campaign_id = ? LIMIT 1)`, campaignID)
		if herr != nil {
			return wrapErr("check campaign has targets", herr)
		}
		existing := map[string]targetRow{}
		if hasExisting == 1 {
			if existing, herr = s.existingTargetRows(ctx, exec, campaignID, snapshots); herr != nil {
				return herr
			}
		}
		var reviveStmt *sql.Stmt
		defer func() {
			if reviveStmt != nil {
				_ = reviveStmt.Close()
			}
		}()

		toInsert := make([]pendingInsert, 0, len(snapshots))
		for i, snap := range snapshots {
			if snap.Address == "" {
				skipped++
				continue
			}
			key := normalizeAddressKey(snap.Address)
			if row, dup := existing[key]; dup {
				if !row.revivable() {
					skipped++
					continue
				}
				if reviveStmt == nil {
					var perr error
					reviveStmt, perr = exec.PrepareContext(ctx, `UPDATE campaign_targets
						SET status = 'active', send_status = 'pending', send_error = '', claim_action = '', claim_at = NULL, claim_job_id = '',
							first_sent_at = NULL, last_sent_at = NULL,
							sent_count = 0, open_count = 0, click_count = 0, qr_count = 0, page_link_count = 0, download_count = 0, submit_count = 0,
							first_opened_at = NULL, first_clicked_at = NULL, first_qr_at = NULL, first_interacted_at = NULL,
							first_downloaded_at = NULL, first_submitted_at = NULL, first_executed_at = NULL,
							last_opened_at = NULL, last_clicked_at = NULL, last_downloaded_at = NULL, last_submitted_at = NULL, last_event_at = NULL,
							dwell_ms = 0, fields_touched_count = 0, touched_keys = '',
							last_ua = '', last_ua_at = NULL, last_open_ua = '', last_open_ua_at = NULL,
							person_id = ?, roster_id = ?, org_unit_id = ?, display_name = ?,
							org_path_snapshot = ?, tags = ?, updated_at = ? WHERE id = ?`)
					if perr != nil {
						return wrapErr("prepare revive target", perr)
					}
				}
				if _, err := reviveStmt.ExecContext(ctx, snap.PersonID, rosterID, snap.OrgUnitID, snap.DisplayName, snap.OrgPath, snap.Tags, now, row.id); err != nil {
					return wrapErr("revive target", err)
				}
				// Clear historical event/session/token rows for the revived target so
				// campaign_events-backed analytics agree with the reset rollup columns.
				for _, cleanQ := range []string{
					`DELETE FROM campaign_events WHERE campaign_id = ? AND target_id = ?`,
					`DELETE FROM campaign_tracking_tokens WHERE campaign_id = ? AND target_id = ?`,
					`DELETE FROM flow_sessions WHERE campaign_id = ? AND target_id = ?`,
				} {
					if _, derr := exec.ExecContext(ctx, cleanQ, campaignID, row.id); derr != nil {
						return wrapErr("revive target cleanup", derr)
					}
				}
				existing[key] = targetRow{id: row.id, status: "active"}
				added++
				continue
			}
			id := preIDs[i]
			existing[key] = targetRow{id: id, status: "active"}
			toInsert = append(toInsert, pendingInsert{id: id, snap: snap})
		}

		for start := 0; start < len(toInsert); start += insertTargetsChunkSize {
			chunk := toInsert[start:min(start+insertTargetsChunkSize, len(toInsert))]
			var sb strings.Builder
			sb.WriteString(`INSERT INTO campaign_targets (id, campaign_id, person_id, roster_id, org_unit_id, address, display_name, org_path_snapshot, tags, status, send_status, send_error, created_at, updated_at) VALUES `)
			args := make([]any, 0, len(chunk)*11)
			for i, item := range chunk {
				if i > 0 {
					sb.WriteByte(',')
				}
				sb.WriteString(`(?,?,?,?,?,?,?,?,?,'active','pending','',?,?)`)
				args = append(args, item.id, campaignID, item.snap.PersonID, rosterID, item.snap.OrgUnitID, item.snap.Address, item.snap.DisplayName, item.snap.OrgPath, item.snap.Tags, now, now)
			}
			sb.WriteString(` ON CONFLICT DO NOTHING`)
			res, ierr := exec.ExecContext(ctx, sb.String(), args...)
			if ierr != nil {
				return wrapErr("add target", ierr)
			}
			n, _ := res.RowsAffected()
			added += int(n)
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return added, skipped, nil
}

func (s *Store) existingTargetRows(ctx context.Context, exec sqlExecutor, campaignID string, snapshots []targetSnapshot) (map[string]targetRow, error) {
	out, wanted := map[string]targetRow{}, make([]string, 0, len(snapshots))
	for _, snap := range snapshots {
		if snap.Address != "" {
			wanted = append(wanted, normalizeAddressKey(snap.Address))
		}
	}
	err := forEachChunked(ctx, exec, wanted, func(ph string) string {
		return `SELECT lower(trim(address)), id, status, send_status FROM campaign_targets WHERE campaign_id = ? AND lower(trim(address)) IN (` + ph + `) AND (status = 'active' OR send_status = 'sent')`
	}, []any{campaignID}, func(r rowScanner) error {
		var addr string
		var row targetRow
		if err := r.Scan(&addr, &row.id, &row.status, &row.sendStatus); err != nil {
			return err
		}
		out[addr] = row
		return nil
	})
	return out, wrapErr("check existing targets", err)
}

type primaryMem struct{ orgUnitID, orgPath, tags string }

func loadPrimaryMemberships(ctx context.Context, exec sqlExecutor, personIDs []string, names, unitPaths map[string]string) (map[string]primaryMem, error) {
	if len(personIDs) == 0 {
		return nil, nil
	}
	out := make(map[string]primaryMem, len(personIDs))
	err := forEachChunked(ctx, exec, personIDs, func(ph string) string {
		return `SELECT m.person_id, m.org_unit_id, m.tags FROM memberships m WHERE m.person_id IN (` + ph + `) AND ` + activeMembershipCond + ` ORDER BY m.person_id, m.is_primary DESC, m.valid_from ASC, m.id ASC`
	}, nil, func(r rowScanner) error {
		var pid, orgUnitID, tags string
		if err := r.Scan(&pid, &orgUnitID, &tags); err != nil {
			return err
		}
		if _, seen := out[pid]; seen {
			return nil
		}
		var orgPath string
		if idPath := unitPaths[orgUnitID]; idPath != "" {
			orgPath = namePathFromIDs(names, idPath)
		}
		out[pid] = primaryMem{orgUnitID: orgUnitID, orgPath: orgPath, tags: tags}
		return nil
	})
	return out, wrapErr("resolve target memberships", err)
}

func (s *Store) resolveTargetSnapshots(ctx context.Context, exec sqlExecutor, candidates []targetCandidate) ([]targetSnapshot, error) {
	names, unitPaths, err := unitNameAndPathLookup(ctx, exec)
	if err != nil {
		return nil, err
	}
	var personIDs, addresses []string
	seenPerson, seenAddr, needPrimary := map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{}
	for _, c := range candidates {
		if c.PersonID != "" {
			if c.AddressID == "" {
				needPrimary[c.PersonID] = struct{}{}
			}
			if _, dup := seenPerson[c.PersonID]; !dup {
				seenPerson[c.PersonID], personIDs = struct{}{}, append(personIDs, c.PersonID)
			}
		} else if key := normalizeAddressKey(c.Address); key != "" {
			if _, dup := seenAddr[key]; !dup {
				seenAddr[key], addresses = struct{}{}, append(addresses, key)
			}
		}
	}

	byID, activeSet := make(map[string]targetSnapshot, len(personIDs)), make(map[string]struct{}, len(personIDs))
	var activePersonIDs, fallbackPersonIDs []string
	if err := forEachChunked(ctx, exec, personIDs, func(ph string) string {
		return `SELECT id, display_name, status FROM persons WHERE id IN (` + ph + `)`
	}, nil, func(r rowScanner) error {
		var pid, displayName, status string
		if err := r.Scan(&pid, &displayName, &status); err != nil {
			return err
		}
		if status != "active" {
			byID[pid] = targetSnapshot{PersonID: pid}
			return nil
		}
		byID[pid] = targetSnapshot{PersonID: pid, DisplayName: displayName}
		activeSet[pid], activePersonIDs = struct{}{}, append(activePersonIDs, pid)
		if _, want := needPrimary[pid]; want {
			fallbackPersonIDs = append(fallbackPersonIDs, pid)
		}
		return nil
	}); err != nil {
		return nil, wrapErr("resolve target snapshots", err)
	}

	if err := forEachChunked(ctx, exec, fallbackPersonIDs, func(ph string) string {
		return `SELECT person_id, id, address FROM person_addresses WHERE person_id IN (` + ph + `) ORDER BY person_id, is_primary DESC, created_at ASC, id ASC`
	}, nil, func(r rowScanner) error {
		var pid, aid, addr string
		if err := r.Scan(&pid, &aid, &addr); err != nil {
			return err
		}
		if snap := byID[pid]; snap.Address == "" {
			snap.AddressID, snap.Address = aid, addr
			byID[pid] = snap
		}
		return nil
	}); err != nil {
		return nil, wrapErr("resolve target primary addresses", err)
	}

	mems, err := loadPrimaryMemberships(ctx, exec, activePersonIDs, names, unitPaths)
	if err != nil {
		return nil, err
	}
	for pid, m := range mems {
		snap := byID[pid]
		snap.OrgUnitID, snap.OrgPath, snap.Tags = m.orgUnitID, m.orgPath, m.tags
		byID[pid] = snap
	}

	byAddress, addrByPerson := make(map[string]targetSnapshot, len(addresses)), make(map[string][]string, len(addresses))
	var addrPersonIDs []string
	if err := forEachChunked(ctx, exec, addresses, func(ph string) string {
		return `SELECT lower(trim(a.address)), p.id, p.display_name FROM person_addresses a JOIN persons p ON p.id = a.person_id WHERE lower(trim(a.address)) IN (` + ph + `)`
	}, nil, func(r rowScanner) error {
		var addr, pid, displayName string
		if err := r.Scan(&addr, &pid, &displayName); err != nil {
			return err
		}
		byAddress[addr] = targetSnapshot{PersonID: pid, DisplayName: displayName, Address: addr}
		if _, seen := addrByPerson[pid]; !seen {
			addrPersonIDs = append(addrPersonIDs, pid)
		}
		addrByPerson[pid] = append(addrByPerson[pid], addr)
		return nil
	}); err != nil {
		return nil, wrapErr("resolve target snapshots", err)
	}
	if addrMems, err := loadPrimaryMemberships(ctx, exec, addrPersonIDs, names, unitPaths); err != nil {
		return nil, err
	} else {
		for pid, m := range addrMems {
			for _, addr := range addrByPerson[pid] {
				snap := byAddress[addr]
				snap.OrgUnitID, snap.OrgPath, snap.Tags = m.orgUnitID, m.orgPath, m.tags
				byAddress[addr] = snap
			}
		}
	}

	var pinnedIDs []string
	seenPinned := map[string]struct{}{}
	for _, c := range candidates {
		if _, active := activeSet[c.PersonID]; c.PersonID != "" && c.AddressID != "" && active && c.AddressID != byID[c.PersonID].AddressID {
			if _, dup := seenPinned[c.AddressID]; !dup {
				seenPinned[c.AddressID], pinnedIDs = struct{}{}, append(pinnedIDs, c.AddressID)
			}
		}
	}
	pinnedByKey := make(map[string]string, len(pinnedIDs))
	if err := forEachChunked(ctx, exec, pinnedIDs, func(ph string) string {
		return `SELECT id, person_id, address FROM person_addresses WHERE id IN (` + ph + `)`
	}, nil, func(r rowScanner) error {
		var aid, pid, addr string
		if err := r.Scan(&aid, &pid, &addr); err != nil {
			return err
		}
		pinnedByKey[aid+"|"+pid] = addr
		return nil
	}); err != nil {
		return nil, wrapErr("resolve pinned addresses", err)
	}

	out := make([]targetSnapshot, 0, len(candidates))
	for _, c := range candidates {
		if c.PersonID != "" {
			snap, ok := byID[c.PersonID]
			if _, active := activeSet[c.PersonID]; !ok || !active {
				out = append(out, targetSnapshot{PersonID: c.PersonID})
				continue
			}
			if c.AddressID != "" && c.AddressID != snap.AddressID {
				if pinned := pinnedByKey[c.AddressID+"|"+c.PersonID]; pinned != "" {
					snap.AddressID, snap.Address = c.AddressID, pinned
				} else if snapAddr := normalizeAddressKey(c.Address); snapAddr != "" {
					snap.AddressID, snap.Address = "", snapAddr
				} else if snap.Address == "" {
					out = append(out, targetSnapshot{PersonID: c.PersonID})
					continue
				}
			}
			out = append(out, snap)
			continue
		}
		addr := normalizeAddressKey(c.Address)
		if snap, ok := byAddress[addr]; ok {
			snap.DisplayName = defaultStr(snap.DisplayName, c.DisplayName)
			out = append(out, snap)
		} else {
			out = append(out, targetSnapshot{Address: addr, DisplayName: c.DisplayName})
		}
	}
	return out, nil
}

func unitNameAndPathLookup(ctx context.Context, exec sqlExecutor) (names, paths map[string]string, err error) {
	names, paths = map[string]string{}, map[string]string{}
	err = forEachRow(ctx, exec, `SELECT id, name, path FROM org_units`, nil, func(r rowScanner) error {
		var id, name, path string
		if err := r.Scan(&id, &name, &path); err != nil {
			return err
		}
		names[id], paths[id] = name, path
		return nil
	})
	return names, paths, wrapErr("org name lookup", err)
}

func namePathFromIDs(names map[string]string, idPath string) string {
	parts := []string{}
	for _, id := range strings.Split(strings.Trim(idPath, "/"), "/") {
		if name, ok := names[id]; ok {
			parts = append(parts, name)
		}
	}
	return strings.Join(parts, " / ")
}

func (s *Store) RemoveTargets(ctx context.Context, campaignID string, ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	now, removed := doctime.Now(), 0
	err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		removed = 0
		return chunkStrings(ids, addTargetsBatchSize, func(batch []string) error {
			n, err := execAffected(ctx, exec, `UPDATE campaign_targets
				SET status = 'removed',
					send_status = CASE WHEN send_status = 'claimed' THEN 'failed' ELSE send_status END,
					send_error = CASE WHEN send_status = 'claimed' THEN ? ELSE send_error END,
					claim_action = '', claim_at = NULL, claim_job_id = '', updated_at = ?
				WHERE campaign_id = ? AND status = 'active' AND id IN (`+placeholders(len(batch))+`)`,
				append([]any{domaincampaign.RemovedDuringSendMessage, now, campaignID}, toAnySlice(batch)...)...)
			if err != nil {
				return wrapErr("remove targets", err)
			}
			removed += int(n)
			_, err = revokeTargetLinks(ctx, exec, campaignID, batch, revokeReasonTargetRemoved)
			return err
		})
	})
	if err != nil {
		return 0, err
	}
	if removed > 0 {
		if siteID, serr := queryScalar[string](ctx, s.reader(ctx), `SELECT COALESCE(site_service_id, '') FROM campaigns WHERE id = ?`, campaignID); serr == nil && siteID != "" {
			s.resyncSiteSubmissionCount(ctx, siteID)
		}
	}
	return removed, nil
}

func (s *Store) GetCampaignOrgUnitStats(ctx context.Context, campaignID string) ([]OrgUnitStat, error) {
	const q = `SELECT t.org_unit_id, MAX(t.org_path_snapshot), COUNT(*),
			COALESCE(SUM(CASE WHEN t.send_status = 'sent' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN t.first_opened_at IS NOT NULL THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN t.first_clicked_at IS NOT NULL THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN t.first_submitted_at IS NOT NULL THEN 1 ELSE 0 END), 0)
		FROM campaign_targets t
		WHERE t.campaign_id = ? AND t.status = ?
		GROUP BY t.org_unit_id
		ORDER BY COUNT(*) DESC, t.org_unit_id ASC`

	out, snaps, needOrg := []OrgUnitStat{}, []string{}, false
	if err := forEachRow(ctx, s.reader(ctx), q, []any{campaignID, string(domaincampaign.DrillCountedTargetState)}, func(r rowScanner) error {
		var st OrgUnitStat
		var snap string
		if err := r.Scan(&st.OrgUnitID, &snap, &st.Targets, &st.Sent, &st.Opened, &st.Clicked, &st.Submitted); err != nil {
			return err
		}
		needOrg = needOrg || st.OrgUnitID != ""
		out, snaps = append(out, st), append(snaps, snap)
		return nil
	}); err != nil {
		return nil, wrapErr("campaign org unit stats", err)
	}
	var names, paths map[string]string
	if needOrg {
		var err error
		if names, paths, err = unitNameAndPathLookup(ctx, s.reader(ctx)); err != nil {
			return nil, err
		}
	}
	for i := range out {
		if idPath := paths[out[i].OrgUnitID]; idPath != "" {
			out[i].Path = namePathFromIDs(names, idPath)
		}
		out[i].Path = defaultStr(out[i].Path, snaps[i])
		out[i].Company, out[i].Department = splitOrgPath(out[i].Path)
	}
	return out, nil
}

func splitOrgPath(path string) (string, string) {
	segments := []string{}
	for _, part := range strings.Split(path, " / ") {
		if seg := strings.TrimSpace(part); seg != "" {
			segments = append(segments, seg)
		}
	}
	switch len(segments) {
	case 0:
		return "", ""
	case 1:
		return segments[0], ""
	default:
		return segments[0], strings.Join(segments[1:], " / ")
	}
}
