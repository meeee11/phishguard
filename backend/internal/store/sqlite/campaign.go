package sqlite

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	"phishguard/internal/secret"
	"phishguard/internal/store"
	"phishguard/pkg/i18n"
)

type Campaign = domaincampaign.Campaign
type CampaignTarget = domaincampaign.CampaignTarget
type CampaignSendLog = domaincampaign.CampaignSendLog

func campaignSelectSQL(targetCountExpr, summaryExpr, extraJoin string) string {
	return `SELECT c.id, c.code, c.name, c.org_name, c.org_unit_id, c.status, c.smtp_account_id, c.smtp_pool_id, c.email_template_id, c.build_recipe_id,
		c.site_service_id, c.notes, c.track_pixel, c.redact_passwords, c.send_batch_size, c.send_interval_seconds,
		c.send_per_email_interval_seconds, c.send_per_email_interval_max_seconds, c.batch_schedule,
		c.scheduled_at, c.created_at, c.updated_at,
		COALESCE(s.name,''), COALESCE(e.name,''), COALESCE(ss.name,''), COALESCE(ss.public_url,''),
		` + targetCountExpr + `, c.schedule_version, COALESCE(sp.name,''), c.archived_at, c.archive_size, ` + summaryExpr + `, c.custom_headers_json
		FROM campaigns c` + extraJoin + `
		LEFT JOIN smtp_accounts s ON s.id = c.smtp_account_id LEFT JOIN smtp_pools sp ON sp.id = c.smtp_pool_id
		LEFT JOIN email_templates e ON e.id = c.email_template_id LEFT JOIN site_services ss ON ss.id = c.site_service_id`
}

func scanCampaign(r rowScanner) (Campaign, error) {
	var c Campaign
	var headersJSON string
	err := r.Scan(&c.ID, &c.Code, &c.Name, &c.OrgName, &c.OrgUnitID, &c.Status, &c.SMTPAccountID, &c.SMTPPoolID, &c.EmailTemplateID, &c.BuildRecipeID,
		&c.SiteServiceID, &c.Notes, &c.TrackPixel, &c.RedactPasswords, &c.SendBatchSize, &c.SendIntervalSeconds,
		&c.SendPerEmailIntervalSeconds, &c.SendPerEmailIntervalMaxSeconds, &c.BatchSchedule,
		&c.ScheduledAt, &c.CreatedAt, &c.UpdatedAt, &c.SMTPAccountName, &c.EmailTemplateName,
		&c.SiteServiceName, &c.SitePublicURL, &c.TargetCount, &c.ScheduleVersion, &c.SMTPPoolName, &c.ArchivedAt, &c.ArchiveSize, &c.ArchiveSummary, &headersJSON)
	if err == nil {
		c.CustomHeaders = decodeCustomHeadersJSON(headersJSON)
		c.DrillType = domaincampaign.DeriveDrillType(c.BuildRecipeID, c.SiteServiceID)
	}
	return c, err
}

func nextCampaignCode(ctx context.Context, exec sqlExecutor, at doctime.Instant) (string, error) {
	t := at
	if !t.Valid() {
		t = doctime.Now()
	}
	year := t.In(doctime.Location()).Year()
	prefix := fmt.Sprintf("PG-%04d-", year)
	latest, err := queryScalar[string](ctx, exec,
		`SELECT COALESCE((SELECT code FROM campaigns WHERE code LIKE ? ORDER BY length(code) DESC, code DESC LIMIT 1), '')`,
		prefix+"%")
	if err != nil {
		return "", err
	}
	seq := 0
	if strings.HasPrefix(latest, prefix) {
		if n, perr := strconv.Atoi(strings.TrimPrefix(latest, prefix)); perr == nil && n > 0 {
			seq = n
		}
	}
	return fmt.Sprintf("%s%03d", prefix, seq+1), nil
}

func insertCampaignRow(ctx context.Context, exec sqlExecutor, c Campaign) error {
	_, err := exec.ExecContext(ctx, `INSERT INTO campaigns
		(id, code, name, org_name, org_unit_id, status, smtp_account_id, smtp_pool_id, email_template_id, build_recipe_id, site_service_id, scheduled_at, notes, track_pixel, redact_passwords, send_batch_size, send_interval_seconds, send_per_email_interval_seconds, send_per_email_interval_max_seconds, batch_schedule, schedule_version, custom_headers_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.Code, c.Name, c.OrgName, c.OrgUnitID, c.Status, c.SMTPAccountID, c.SMTPPoolID, c.EmailTemplateID, c.BuildRecipeID, c.SiteServiceID,
		c.ScheduledAt, c.Notes, c.TrackPixel, c.RedactPasswords, c.SendBatchSize, c.SendIntervalSeconds, c.SendPerEmailIntervalSeconds,
		c.SendPerEmailIntervalMaxSeconds, c.BatchSchedule, c.ScheduleVersion,
		encodeCustomHeadersJSON(c.CustomHeaders), c.CreatedAt, c.UpdatedAt)
	return err
}

func campaignIndex(list []Campaign) (map[string]int, []string) {
	idxByID, ids := make(map[string]int, len(list)), make([]string, len(list))
	for i := range list {
		idxByID[list[i].ID], ids[i] = i, list[i].ID
	}
	return idxByID, ids
}

func (s *Store) CountCampaignsByStatus(ctx context.Context) (map[string]int, error) {
	out, err := queryMap[string, int](ctx, s.reader(ctx), `SELECT status, COUNT(*) FROM campaigns GROUP BY status`)
	return out, wrapErr("count campaigns by status", err)
}

func (s *Store) ListCampaigns(ctx context.Context, search string, status string, page, pageSize int) ([]Campaign, int, error) {
	var w whereBuilder
	w.like(search, "c.name", "c.code", "c.org_name")
	if status == "archived" {
		w.add(`c.archived_at IS NOT NULL`)
	} else {
		w.add(`c.archived_at IS NULL`)
		w.eq("c.status", status)
	}
	switch store.CampaignTypeFromContext(ctx) {
	case domaincampaign.DrillTypeBeacon:
		w.add(`c.build_recipe_id != ''`)
	case domaincampaign.DrillTypeCredential:
		w.add(`c.build_recipe_id = '' AND c.site_service_id != ''`)
	case domaincampaign.DrillTypeClick:
		w.add(`c.build_recipe_id = '' AND c.site_service_id = ''`)
	}
	where := w.sql()
	orderBy := resolveOrderBy(ctx, map[string]string{
		"name": "c.name", "code": "c.code", "status": "c.status", "created_at": "c.created_at",
		"updated_at": "c.updated_at", "scheduled_at": "c.scheduled_at", "target_count": "COALESCE(tc.n, 0)",
	}, "c.rowid", "c.created_at DESC, c.rowid DESC")

	sortByTC := strings.Contains(orderBy, "tc.n")
	tcExpr, tcJoin := `0`, ``
	if sortByTC {
		tcExpr, tcJoin = `COALESCE(tc.n, 0)`, ` LEFT JOIN (SELECT campaign_id, COUNT(*) AS n FROM campaign_targets WHERE status = 'active' GROUP BY campaign_id) tc ON tc.campaign_id = c.id`
	}
	list, total, err := listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM campaigns c`+where,
		campaignSelectSQL(tcExpr, `c.archive_summary`, tcJoin)+where+` ORDER BY `+orderBy, w.args, page, pageSize, scanCampaign)
	if err != nil {
		return nil, 0, wrapErr("list campaigns", err)
	}
	if err := s.attachCampaignFunnelSummaries(ctx, list); err != nil {
		return nil, 0, err
	}
	if err := s.attachCampaignBeaconCounts(ctx, list); err != nil {
		return nil, 0, err
	}
	if err := s.attachCampaignSenderRoutes(ctx, list); err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// ListRecentCampaigns returns recent active (non-archived) campaigns with target counts
// but without attaching funnel summaries, for callers (like Dashboard Summary) that
// compute funnel metrics in a single combined batch.
func (s *Store) ListRecentCampaigns(ctx context.Context, limit int) ([]Campaign, error) {
	if limit <= 0 {
		limit = 10
	}
	list, err := queryAll(ctx, s.reader(ctx),
		campaignSelectSQL(`0`, `''`, ``)+` WHERE c.archived_at IS NULL ORDER BY c.created_at DESC, c.rowid DESC LIMIT ?`,
		[]any{limit}, scanCampaign)
	if err != nil {
		return nil, wrapErr("list recent campaigns", err)
	}
	if err := s.attachCampaignTargetCounts(ctx, list); err != nil {
		return nil, err
	}
	return list, nil
}

// SearchCampaigns performs a lightweight metadata search across both active and
// archived campaigns without computing target-count or funnel aggregations.
func (s *Store) SearchCampaigns(ctx context.Context, search string, limit int) ([]Campaign, error) {
	var w whereBuilder
	w.like(search, "c.name", "c.code", "c.org_name")
	args := append(append([]any{}, w.args...), defaultLimit(limit, 8))
	list, err := queryAll(ctx, s.reader(ctx),
		`SELECT c.id, c.code, c.name, c.org_name, c.status, c.archived_at FROM campaigns c`+w.sql()+` ORDER BY (c.archived_at IS NOT NULL) ASC, c.created_at DESC, c.rowid DESC LIMIT ?`,
		args, func(r rowScanner) (Campaign, error) {
			var c Campaign
			return c, r.Scan(&c.ID, &c.Code, &c.Name, &c.OrgName, &c.Status, &c.ArchivedAt)
		})
	return list, wrapErr("search campaigns", err)
}

func (s *Store) attachCampaignTargetCounts(ctx context.Context, list []Campaign) error {
	if len(list) == 0 {
		return nil
	}
	idxByID, ids := campaignIndex(list)
	return wrapErr("campaign target counts", forEachChunked(ctx, s.reader(ctx), ids, func(ph string) string {
		return `SELECT campaign_id, COUNT(*) FROM campaign_targets INDEXED BY idx_campaign_targets_campaign_status WHERE campaign_id IN (` + ph + `) AND status = 'active' GROUP BY campaign_id`
	}, nil, func(r rowScanner) error {
		var cid string
		var n int
		if err := r.Scan(&cid, &n); err != nil {
			return err
		}
		if idx, ok := idxByID[cid]; ok {
			list[idx].TargetCount = n
		}
		return nil
	}))
}

func (s *Store) attachCampaignFunnelSummaries(ctx context.Context, list []Campaign) error {
	if len(list) == 0 {
		return nil
	}
	idxByID, ids := campaignIndex(list)
	return chunkStrings(ids, addTargetsBatchSize, func(chunk []string) error {
		funnels, err := s.GetCampaignFunnels(ctx, chunk)
		if err != nil {
			return wrapErr("campaign funnel summaries", err)
		}
		for cid, f := range funnels {
			if idx, ok := idxByID[cid]; ok {
				list[idx].TargetCount = f.TargetTotal
				list[idx].SentCount = f.Sent
				list[idx].FailedCount = f.Failed
				list[idx].OpenedCount = f.Opened
				list[idx].ClickedCount = f.Clicked
				list[idx].DownloadedCount = f.Downloaded
				list[idx].SubmittedCount = f.Submitted
			}
		}
		return nil
	})
}

func (s *Store) attachCampaignBeaconCounts(ctx context.Context, list []Campaign) error {
	if len(list) == 0 {
		return nil
	}
	idxByID, ids := campaignIndex(list)
	return wrapErr("campaign beacon counts", forEachChunked(ctx, s.reader(ctx), ids, func(ph string) string {
		return `SELECT ip.campaign_id, COUNT(DISTINCT COALESCE(NULLIF(pr.host_id, ''), pr.payload_id))
			FROM issued_payloads ip
			JOIN payload_runs pr ON pr.payload_id = ip.payload_id
			WHERE ip.campaign_id IN (` + ph + `)
			  AND ip.source NOT IN ('campaign_canary', 'campaign_preview')
			GROUP BY ip.campaign_id`
	}, nil, func(r rowScanner) error {
		var cid string
		var n int
		if err := r.Scan(&cid, &n); err != nil {
			return err
		}
		if idx, ok := idxByID[cid]; ok {
			list[idx].BeaconCount = n
		}
		return nil
	}))
}

func (s *Store) attachCampaignSenderRoutes(ctx context.Context, list []Campaign) error {
	if len(list) == 0 {
		return nil
	}
	idxByID, ids := campaignIndex(list)
	return wrapErr("campaign sender routes", forEachChunked(ctx, s.reader(ctx), ids, func(ph string) string {
		return `SELECT r.campaign_id, r.org_unit_id, COALESCE(u.name, ''), r.smtp_account_id, COALESCE(a.name, '')
			FROM campaign_sender_routes r
			LEFT JOIN org_units u ON u.id = r.org_unit_id
			LEFT JOIN smtp_accounts a ON a.id = r.smtp_account_id
			WHERE r.campaign_id IN (` + ph + `)
			ORDER BY u.path ASC, r.org_unit_id ASC`
	}, nil, func(r rowScanner) error {
		var cid string
		var rt domaincampaign.SenderRoute
		if err := r.Scan(&cid, &rt.OrgUnitID, &rt.OrgUnitName, &rt.SMTPAccountID, &rt.SMTPAccountName); err != nil {
			return err
		}
		if idx, ok := idxByID[cid]; ok {
			list[idx].SenderRoutes = append(list[idx].SenderRoutes, rt)
		}
		return nil
	}))
}

func (s *Store) ListCampaignSenderRoutes(ctx context.Context, campaignID string) ([]domaincampaign.SenderRoute, error) {
	list, err := queryAll(ctx, s.reader(ctx),
		`SELECT r.org_unit_id, COALESCE(u.name, ''), r.smtp_account_id, COALESCE(a.name, '')
		FROM campaign_sender_routes r
		LEFT JOIN org_units u ON u.id = r.org_unit_id
		LEFT JOIN smtp_accounts a ON a.id = r.smtp_account_id
		WHERE r.campaign_id = ?
		ORDER BY u.path ASC, r.org_unit_id ASC`,
		[]any{campaignID}, func(r rowScanner) (domaincampaign.SenderRoute, error) {
			var rt domaincampaign.SenderRoute
			return rt, r.Scan(&rt.OrgUnitID, &rt.OrgUnitName, &rt.SMTPAccountID, &rt.SMTPAccountName)
		})
	return list, wrapErr("list campaign sender routes", err)
}

func writeCampaignSenderRoutes(ctx context.Context, exec sqlExecutor, campaignID string, routes []domaincampaign.SenderRoute) error {
	seen := make(map[string]bool, len(routes))
	for _, r := range routes {
		uid, aid := strings.TrimSpace(r.OrgUnitID), strings.TrimSpace(r.SMTPAccountID)
		if uid == "" || aid == "" || seen[uid] {
			continue
		}
		seen[uid] = true
		var acct, unit int
		if err := exec.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM smtp_accounts WHERE id = ?), (SELECT COUNT(*) FROM org_units WHERE id = ?)`, aid, uid).Scan(&acct, &unit); err != nil {
			return fmt.Errorf("check campaign sender route: %w", err)
		}
		if acct == 0 || unit == 0 {
			return ErrCampaignSenderRouteMissing
		}
		if err := execOp(ctx, exec, "insert campaign sender route",
			`INSERT INTO campaign_sender_routes (campaign_id, org_unit_id, smtp_account_id) VALUES (?, ?, ?)`,
			campaignID, uid, aid); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) GetCampaign(ctx context.Context, id string) (Campaign, error) {
	c, err := getOne(ctx, s.reader(ctx),
		campaignSelectSQL(`(SELECT COUNT(*) FROM campaign_targets ct WHERE ct.campaign_id = c.id AND ct.status = 'active')`, `c.archive_summary`, ``)+` WHERE c.id = ?`,
		[]any{id}, scanCampaign)
	if err != nil {
		return Campaign{}, wrapErr("get campaign", err)
	}
	routes, rerr := s.ListCampaignSenderRoutes(ctx, id)
	if rerr != nil {
		return Campaign{}, rerr
	}
	c.SenderRoutes = routes
	return c, nil
}

func (s *Store) GetCampaignStatus(ctx context.Context, id string) (string, error) {
	status, err := getOne(ctx, s.reader(ctx), `SELECT status FROM campaigns WHERE id = ?`, []any{id}, scanString)
	return status, wrapErr("get campaign status", err)
}

func (s *Store) CreateCampaign(ctx context.Context, c Campaign) (Campaign, error) {
	id, err := secret.Token(128)
	if err != nil {
		return Campaign{}, wrapErr("generate token", err)
	}
	now := doctime.Now()
	c.ID, c.CreatedAt, c.UpdatedAt, c.Status = id, now, now, defaultStr(c.Status, string(domaincampaign.StatusDraft))
	c.DrillType = domaincampaign.DeriveDrillType(c.BuildRecipeID, c.SiteServiceID)
	err = s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if strings.TrimSpace(c.Code) == "" {
			code, cerr := nextCampaignCode(txCtx, exec, now)
			if cerr != nil {
				return wrapErr("generate campaign code", cerr)
			}
			c.Code = code
		}
		if err := insertCampaignRow(txCtx, exec, c); err != nil {
			return wrapErr("create campaign", err)
		}
		if len(c.SenderRoutes) > 0 {
			if err := writeCampaignSenderRoutes(txCtx, exec, c.ID, c.SenderRoutes); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Campaign{}, err
	}
	if len(c.SenderRoutes) > 0 {
		if routes, rerr := s.ListCampaignSenderRoutes(ctx, c.ID); rerr == nil {
			c.SenderRoutes = routes
		}
	}
	return c, nil
}

func (s *Store) UpdateCampaign(ctx context.Context, c Campaign) (Campaign, error) {
	c.UpdatedAt = doctime.Now()
	statusVal := strings.TrimSpace(c.Status)
	if statusVal != "" && !domaincampaign.CampaignStatus(statusVal).Valid() {
		return Campaign{}, fmt.Errorf("invalid campaign status %q", statusVal)
	}
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if err := execMustAffect(txCtx, exec, `UPDATE campaigns SET name=?, org_name=?, org_unit_id=?,
			status=CASE WHEN status IN ('draft','scheduled') AND ? != '' THEN ? ELSE status END,
			smtp_account_id=?, smtp_pool_id=?, email_template_id=?, build_recipe_id=?, site_service_id=?, scheduled_at=?, notes=?, track_pixel=?, redact_passwords=?,
			send_batch_size=?, send_interval_seconds=?, send_per_email_interval_seconds=?, send_per_email_interval_max_seconds=?,
			batch_schedule=?,
			schedule_version=CASE WHEN ? > schedule_version THEN ? ELSE schedule_version END, custom_headers_json=?, updated_at=? WHERE id=? AND archived_at IS NULL`,
			c.Name, c.OrgName, c.OrgUnitID, statusVal, statusVal, c.SMTPAccountID, c.SMTPPoolID, c.EmailTemplateID, c.BuildRecipeID, c.SiteServiceID,
			c.ScheduledAt, c.Notes, c.TrackPixel, c.RedactPasswords, c.SendBatchSize, c.SendIntervalSeconds, c.SendPerEmailIntervalSeconds,
			c.SendPerEmailIntervalMaxSeconds, c.BatchSchedule, c.ScheduleVersion, c.ScheduleVersion,
			encodeCustomHeadersJSON(c.CustomHeaders), c.UpdatedAt, c.ID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				var archivedAt doctime.Instant
				if qerr := s.reader(txCtx).QueryRowContext(txCtx, `SELECT archived_at FROM campaigns WHERE id = ?`, c.ID).Scan(&archivedAt); qerr == nil && archivedAt.Valid() {
					return store.ErrCampaignAlreadyArchived
				}
			}
			return wrapErr("update campaign", err)
		}
		if c.SenderRoutes != nil {
			if err := execOp(txCtx, exec, "clear campaign sender routes", `DELETE FROM campaign_sender_routes WHERE campaign_id = ?`, c.ID); err != nil {
				return err
			}
			if err := writeCampaignSenderRoutes(txCtx, exec, c.ID, c.SenderRoutes); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Campaign{}, err
	}
	if routes, rerr := s.ListCampaignSenderRoutes(ctx, c.ID); rerr == nil {
		c.SenderRoutes = routes
	}
	return c, nil
}

func (s *Store) ClearCampaignSchedule(ctx context.Context, id string) error {
	_, err := s.executor(ctx).ExecContext(ctx, `UPDATE campaigns SET batch_schedule='', scheduled_at=NULL,
		status=CASE WHEN status='scheduled' THEN 'draft' ELSE status END, updated_at=?
		WHERE id=? AND status NOT IN ('completed','cancelled')`, doctime.Now(), id)
	return wrapErr("clear campaign schedule", err)
}

func (s *Store) BumpCampaignScheduleVersion(ctx context.Context, id string) (int, error) {
	v, err := getOne(ctx, s.executor(ctx),
		`UPDATE campaigns SET schedule_version = schedule_version + 1, updated_at=? WHERE id=? RETURNING schedule_version`,
		[]any{doctime.Now(), id}, scanInt)
	return v, wrapErr("bump campaign schedule version", err)
}

func (s *Store) CloneCampaign(ctx context.Context, id string) (Campaign, error) {
	newID, err := secret.Token(128)
	if err != nil {
		return Campaign{}, wrapErr("generate token", err)
	}
	src, err := s.GetCampaign(ctx, id)
	if err != nil {
		return Campaign{}, err
	}
	type cloneTarget struct {
		newID, address, name, personID, rosterVersionID, orgUnitID, orgPath, tags, status string
	}
	targets, err := queryAll(ctx, s.reader(ctx),
		`SELECT address, COALESCE(display_name, ''), person_id, roster_version_id, org_unit_id,
			COALESCE(org_path_snapshot, ''), COALESCE(tags, ''), status FROM campaign_targets WHERE campaign_id = ? AND status = 'active'`,
		[]any{id}, func(r rowScanner) (cloneTarget, error) {
			var t cloneTarget
			return t, r.Scan(&t.address, &t.name, &t.personID, &t.rosterVersionID, &t.orgUnitID, &t.orgPath, &t.tags, &t.status)
		})
	if err != nil {
		return Campaign{}, wrapErr("clone campaign: read targets", err)
	}
	for i := range targets {
		tid, terr := secret.Token(128)
		if terr != nil {
			return Campaign{}, wrapErr("generate token", terr)
		}
		targets[i].newID = tid
	}

	var clone Campaign
	err = RunInTx(ctx, s.db, func(ctx context.Context) error {
		now := doctime.Now()
		clone = src
		clone.ID, clone.Name, clone.Status = newID, cloneName(ctx, src.Name), string(domaincampaign.StatusDraft)
		clone.ScheduledAt, clone.BatchSchedule = doctime.Instant{}, ""
		clone.ScheduleVersion, clone.ArchivedAt, clone.ArchiveSize, clone.ArchiveSummary = 0, doctime.Instant{}, 0, ""
		clone.CreatedAt, clone.UpdatedAt = now, now

		exec := s.executor(ctx)
		code, cerr := nextCampaignCode(ctx, exec, now)
		if cerr != nil {
			return wrapErr("clone campaign: generate code", cerr)
		}
		clone.Code = code
		clone.DrillType = domaincampaign.DeriveDrillType(clone.BuildRecipeID, clone.SiteServiceID)
		if err := insertCampaignRow(ctx, exec, clone); err != nil {
			return wrapErr("clone campaign: insert", err)
		}
		if len(src.SenderRoutes) > 0 {
			if err := writeCampaignSenderRoutes(ctx, exec, newID, src.SenderRoutes); err != nil {
				return wrapErr("clone campaign: insert routes", err)
			}
		}
		for start := 0; start < len(targets); start += insertTargetsChunkSize {
			chunk := targets[start:min(start+insertTargetsChunkSize, len(targets))]
			var sb strings.Builder
			sb.WriteString(`INSERT INTO campaign_targets (id, campaign_id, person_id, roster_version_id, org_unit_id, address, display_name, org_path_snapshot, tags, status, send_status, send_error, created_at, updated_at) VALUES `)
			args := make([]any, 0, len(chunk)*12)
			for i, t := range chunk {
				if i > 0 {
					sb.WriteByte(',')
				}
				sb.WriteString(`(?,?,?,?,?,?,?,?,?,?,'pending','',?,?)`)
				args = append(args, t.newID, newID, t.personID, t.rosterVersionID, t.orgUnitID, t.address, t.name, t.orgPath, t.tags, t.status, now, now)
			}
			if _, err := exec.ExecContext(ctx, sb.String(), args...); err != nil {
				return wrapErr("clone campaign: insert targets", err)
			}
		}
		return nil
	})
	if err != nil {
		return Campaign{}, err
	}
	return clone, nil
}

func cloneName(ctx context.Context, name string) string {
	return strings.TrimSpace(name) + i18n.T(ctx, "campaign.clone_suffix")
}

func (s *Store) DeleteCampaign(ctx context.Context, id string) error {
	return s.RunInTx(ctx, func(ctx context.Context) error {
		exec := s.executor(ctx)
		siteID, _ := queryScalar[string](ctx, exec, `SELECT COALESCE(site_service_id, '') FROM campaigns WHERE id = ?`, id)
		// Decrement evidence blob references before deleting links.
		type linkRef struct {
			sha   string
			count int
		}
		refs, rerr := queryAll(ctx, exec, `SELECT blob_sha256, COUNT(*) FROM evidence_links WHERE campaign_id = ? GROUP BY blob_sha256`, []any{id}, func(r rowScanner) (linkRef, error) {
			var lr linkRef
			return lr, r.Scan(&lr.sha, &lr.count)
		})
		if rerr != nil {
			return fmt.Errorf("delete campaign: collect evidence blobs: %w", rerr)
		}
		for _, lr := range refs {
			if _, err := exec.ExecContext(ctx, `UPDATE evidence_blobs SET ref_count = MAX(0, ref_count - ?) WHERE sha256 = ?`, lr.count, lr.sha); err != nil {
				return fmt.Errorf("delete campaign: decrement evidence blob: %w", err)
			}
		}
		for _, table := range []string{
			"flow_sessions", "payload_runs", "payload_observations", "evidence_links",
			"payload_seq_windows", "host_payload_links", "build_records", "issued_payloads",
			"drop_events", "site_callback_captures",
		} {
			query := `DELETE FROM ` + table + ` WHERE campaign_id = ?`
			if table == "payload_runs" || table == "payload_observations" || table == "payload_seq_windows" {
				query = `DELETE FROM ` + table + ` WHERE payload_id IN (SELECT payload_id FROM issued_payloads WHERE campaign_id = ?)`
			}
			if _, err := exec.ExecContext(ctx, query, id); err != nil {
				return fmt.Errorf("delete campaign: clean %s: %w", table, err)
			}
		}
		if _, err := exec.ExecContext(ctx, `DELETE FROM campaigns WHERE id = ?`, id); err != nil {
			return wrapErr("delete campaign", err)
		}
		s.resyncSiteSubmissionCount(ctx, siteID)
		return nil
	})
}

func (s *Store) SetCampaignStatus(ctx context.Context, id, status string) error {
	if !domaincampaign.CampaignStatus(status).Valid() {
		return fmt.Errorf("invalid campaign status %q", status)
	}
	exec := s.executor(ctx)
	n, err := execAffected(ctx, exec, `UPDATE campaigns SET status=?, updated_at=? WHERE id=? AND archived_at IS NULL AND (status NOT IN ('completed','cancelled') OR status=?)`, status, doctime.Now(), id, status)
	if err != nil {
		return wrapErr("set campaign status", err)
	}
	if n == 0 {
		var current string
		var archivedAt doctime.Instant
		if err := exec.QueryRowContext(ctx, `SELECT status, archived_at FROM campaigns WHERE id=?`, id).Scan(&current, &archivedAt); err != nil {
			return wrapErr("get campaign status after rejected update", err)
		}
		if archivedAt.Valid() {
			return store.ErrCampaignAlreadyArchived
		}
		return fmt.Errorf("%w: %s -> %s", ErrCampaignTerminal, current, status)
	}
	return nil
}

func (s *Store) SetCampaignStatusIfCurrent(ctx context.Context, id, expected, status string) (bool, error) {
	n, err := execAffected(ctx, s.executor(ctx), `UPDATE campaigns SET status=?, updated_at=? WHERE id=? AND status=?`, status, doctime.Now(), id, expected)
	return n == 1, wrapErr("compare-and-set campaign status", err)
}
