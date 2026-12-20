package sqlite

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"fishtool/internal/doctime"
	domaincampaign "fishtool/internal/domain/campaign"
	"fishtool/internal/secret"
	"fishtool/internal/store"
	"fishtool/pkg/i18n"
)

type Campaign = domaincampaign.Campaign
type CampaignTarget = domaincampaign.CampaignTarget
type CampaignSendLog = domaincampaign.CampaignSendLog

const campaignSummaryEventTypesSQL = `('email_sent','email_opened','link_clicked','qr_scanned','page_visited','form_submitted')`

func campaignSelectSQL(targetCountExpr, summaryExpr, extraJoin string) string {
	return `SELECT c.id, c.name, c.org_name, c.org_unit_id, c.status, c.smtp_account_id, c.smtp_pool_id, c.email_template_id,
		c.site_service_id, c.notes, c.track_pixel, c.redact_passwords, c.send_batch_size, c.send_interval_seconds,
		c.send_per_email_interval_seconds, c.send_per_email_interval_max_seconds, c.batch_schedule,
		c.scheduled_at, c.starts_at, c.ends_at, c.created_at, c.updated_at,
		COALESCE(s.name,''), COALESCE(e.name,''), COALESCE(ss.name,''),
		` + targetCountExpr + `, c.schedule_version, COALESCE(sp.name,''), c.archived_at, c.archive_size, ` + summaryExpr + `, c.custom_headers_json
		FROM campaigns c` + extraJoin + `
		LEFT JOIN smtp_accounts s ON s.id = c.smtp_account_id LEFT JOIN smtp_pools sp ON sp.id = c.smtp_pool_id
		LEFT JOIN email_templates e ON e.id = c.email_template_id LEFT JOIN site_services ss ON ss.id = c.site_service_id`
}

func scanCampaign(r rowScanner) (Campaign, error) {
	var c Campaign
	var headersJSON string
	err := r.Scan(&c.ID, &c.Name, &c.OrgName, &c.OrgUnitID, &c.Status, &c.SMTPAccountID, &c.SMTPPoolID, &c.EmailTemplateID,
		&c.SiteServiceID, &c.Notes, &c.TrackPixel, &c.RedactPasswords, &c.SendBatchSize, &c.SendIntervalSeconds,
		&c.SendPerEmailIntervalSeconds, &c.SendPerEmailIntervalMaxSeconds, &c.BatchSchedule,
		&c.ScheduledAt, &c.StartsAt, &c.EndsAt, &c.CreatedAt, &c.UpdatedAt, &c.SMTPAccountName, &c.EmailTemplateName,
		&c.SiteServiceName, &c.TargetCount, &c.ScheduleVersion, &c.SMTPPoolName, &c.ArchivedAt, &c.ArchiveSize, &c.ArchiveSummary, &headersJSON)
	if err == nil {
		c.CustomHeaders = decodeCustomHeadersJSON(headersJSON)
	}
	return c, err
}

func insertCampaignRow(ctx context.Context, exec sqlExecutor, c Campaign) error {
	_, err := exec.ExecContext(ctx, `INSERT INTO campaigns
		(id, name, org_name, org_unit_id, status, smtp_account_id, smtp_pool_id, email_template_id, site_service_id, scheduled_at, notes, track_pixel, redact_passwords, send_batch_size, send_interval_seconds, send_per_email_interval_seconds, send_per_email_interval_max_seconds, batch_schedule, starts_at, ends_at, schedule_version, custom_headers_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.Name, c.OrgName, c.OrgUnitID, c.Status, c.SMTPAccountID, c.SMTPPoolID, c.EmailTemplateID, c.SiteServiceID,
		c.ScheduledAt, c.Notes, c.TrackPixel, c.RedactPasswords, c.SendBatchSize, c.SendIntervalSeconds, c.SendPerEmailIntervalSeconds,
		c.SendPerEmailIntervalMaxSeconds, c.BatchSchedule, c.StartsAt, c.EndsAt, c.ScheduleVersion,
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
	w.like(search, "c.name")
	if status == "archived" {
		w.add(`c.archived_at > 0`)
	} else {
		w.add(`c.archived_at = 0`)
		w.eq("c.status", status)
	}
	where := w.sql()
	orderBy := resolveOrderBy(ctx, map[string]string{
		"name": "c.name", "status": "c.status", "created_at": "c.created_at",
		"updated_at": "c.updated_at", "scheduled_at": "c.scheduled_at", "target_count": "COALESCE(tc.n, 0)",
	}, "c.rowid", "c.created_at DESC, c.rowid DESC")

	sortByTC := strings.Contains(orderBy, "tc.n")
	tcExpr, tcJoin := `0`, ``
	if sortByTC {
		tcExpr, tcJoin = `COALESCE(tc.n, 0)`, ` LEFT JOIN (SELECT campaign_id, COUNT(*) AS n FROM campaign_targets WHERE status != 'removed' GROUP BY campaign_id) tc ON tc.campaign_id = c.id`
	}
	list, total, err := listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM campaigns c`+where,
		campaignSelectSQL(tcExpr, `''`, tcJoin)+where+` ORDER BY `+orderBy, w.args, page, pageSize, scanCampaign)
	if err != nil {
		return nil, 0, wrapErr("list campaigns", err)
	}
	if !sortByTC {
		if err := s.attachCampaignTargetCounts(ctx, list); err != nil {
			return nil, 0, err
		}
	}
	if err := s.attachCampaignFunnelSummaries(ctx, list); err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

func (s *Store) attachCampaignTargetCounts(ctx context.Context, list []Campaign) error {
	if len(list) == 0 {
		return nil
	}
	idxByID, ids := campaignIndex(list)
	return wrapErr("campaign target counts", forEachChunked(ctx, s.reader(ctx), ids, func(ph string) string {
		return `SELECT campaign_id, COUNT(*) FROM campaign_targets INDEXED BY idx_campaign_targets_campaign_status WHERE campaign_id IN (` + ph + `) AND status IN ('active', 'excluded') GROUP BY campaign_id`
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
	hasArchive, err := s.hasArchiveEventsForCampaigns(ctx, ids)
	if err != nil {
		return wrapErr("campaign funnel summaries check archive", err)
	}
	hasNonActive, err := s.hasNonActiveTargets(ctx)
	if err != nil {
		return wrapErr("campaign funnel summaries check active", err)
	}
	outerJoin := ``
	if hasArchive || hasNonActive {
		outerJoin = ` JOIN campaign_targets t ON t.id = pt.target_id AND t.status = 'active'`
	}
	exec := s.reader(ctx)
	return chunkStrings(ids, addTargetsBatchSize, func(chunk []string) error {
		evFrom, qArgs := eventsSource("campaign_id, target_id, event_type", "", "",
			`campaign_id IN (`+placeholders(len(chunk))+`) AND scanner_suspected = 0 AND event_type IN `+campaignSummaryEventTypesSQL, hasArchive, toAnySlice(chunk))
		q := `WITH per_target AS (SELECT campaign_id, target_id,
				MAX(CASE WHEN event_type = 'email_sent' THEN 1 ELSE 0 END) AS sent,
				MAX(CASE WHEN event_type IN ('email_opened','link_clicked','qr_scanned','page_visited','form_submitted') THEN 1 ELSE 0 END) AS opened,
				MAX(CASE WHEN event_type IN ('link_clicked','qr_scanned','page_visited','form_submitted') THEN 1 ELSE 0 END) AS clicked,
				MAX(CASE WHEN event_type = 'form_submitted' THEN 1 ELSE 0 END) AS submitted
			FROM ` + evFrom + ` GROUP BY campaign_id, target_id)
			SELECT pt.campaign_id, SUM(pt.sent), SUM(pt.opened), SUM(pt.clicked), SUM(pt.submitted)
			FROM per_target pt` + outerJoin + ` GROUP BY pt.campaign_id`
		return wrapErr("campaign funnel summaries", forEachRow(ctx, exec, q, qArgs, func(r rowScanner) error {
			var cid string
			var sent, opened, clicked, submitted int
			if err := r.Scan(&cid, &sent, &opened, &clicked, &submitted); err != nil {
				return err
			}
			if idx, ok := idxByID[cid]; ok {
				list[idx].SentCount, list[idx].OpenedCount, list[idx].ClickedCount, list[idx].SubmittedCount = sent, opened, clicked, submitted
			}
			return nil
		}))
	})
}

func (s *Store) GetCampaign(ctx context.Context, id string) (Campaign, error) {
	c, err := getOneCached(ctx, s,
		campaignSelectSQL(`(SELECT COUNT(*) FROM campaign_targets ct WHERE ct.campaign_id = c.id AND ct.status != 'removed')`, `c.archive_summary`, ``)+` WHERE c.id = ?`,
		[]any{id}, scanCampaign)
	return c, wrapErr("get campaign", err)
}

func (s *Store) GetCampaignStatus(ctx context.Context, id string) (string, error) {
	status, err := getOneCached(ctx, s, `SELECT status FROM campaigns WHERE id = ?`, []any{id}, scanString)
	return status, wrapErr("get campaign status", err)
}

func (s *Store) CreateCampaign(ctx context.Context, c Campaign) (Campaign, error) {
	id, err := secret.Token(128)
	if err != nil {
		return Campaign{}, wrapErr("generate token", err)
	}
	now := doctime.Now()
	c.ID, c.CreatedAt, c.UpdatedAt, c.Status = id, now, now, defaultStr(c.Status, string(domaincampaign.StatusDraft))
	return c, wrapErr("create campaign", insertCampaignRow(ctx, s.executor(ctx), c))
}

func (s *Store) UpdateCampaign(ctx context.Context, c Campaign) (Campaign, error) {
	c.UpdatedAt = doctime.Now()
	statusVal := strings.TrimSpace(c.Status)
	if statusVal != "" && !domaincampaign.CampaignStatus(statusVal).Valid() {
		return Campaign{}, fmt.Errorf("invalid campaign status %q", statusVal)
	}
	err := execMustAffect(ctx, s.executor(ctx), `UPDATE campaigns SET name=?, org_name=?, org_unit_id=?,
		status=CASE WHEN status IN ('draft','scheduled') AND ? != '' THEN ? ELSE status END,
		smtp_account_id=?, smtp_pool_id=?, email_template_id=?, site_service_id=?, scheduled_at=?, notes=?, track_pixel=?, redact_passwords=?,
		send_batch_size=?, send_interval_seconds=?, send_per_email_interval_seconds=?, send_per_email_interval_max_seconds=?,
		batch_schedule=?, starts_at=?, ends_at=?,
		schedule_version=CASE WHEN ? > schedule_version THEN ? ELSE schedule_version END, custom_headers_json=?, updated_at=? WHERE id=? AND archived_at = 0`,
		c.Name, c.OrgName, c.OrgUnitID, statusVal, statusVal, c.SMTPAccountID, c.SMTPPoolID, c.EmailTemplateID, c.SiteServiceID,
		c.ScheduledAt, c.Notes, c.TrackPixel, c.RedactPasswords, c.SendBatchSize, c.SendIntervalSeconds, c.SendPerEmailIntervalSeconds,
		c.SendPerEmailIntervalMaxSeconds, c.BatchSchedule, c.StartsAt, c.EndsAt, c.ScheduleVersion, c.ScheduleVersion,
		encodeCustomHeadersJSON(c.CustomHeaders), c.UpdatedAt, c.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			if archivedMS, qerr := queryScalar[int64](ctx, s.reader(ctx), `SELECT archived_at FROM campaigns WHERE id = ?`, c.ID); qerr == nil && archivedMS > 0 {
				return Campaign{}, store.ErrCampaignAlreadyArchived
			}
		}
		return Campaign{}, wrapErr("update campaign", err)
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
	var clone Campaign
	err = RunInTx(ctx, s.db, func(ctx context.Context) error {
		src, err := s.GetCampaign(ctx, id)
		if err != nil {
			return err
		}
		now := doctime.Now()
		clone = src
		clone.ID, clone.Name, clone.Status = newID, cloneName(ctx, src.Name), string(domaincampaign.StatusDraft)
		clone.ScheduledAt, clone.BatchSchedule, clone.StartsAt, clone.EndsAt = doctime.Instant{}, "", doctime.Instant{}, doctime.Instant{}
		clone.ScheduleVersion, clone.ArchivedAt, clone.ArchiveSize, clone.ArchiveSummary = 0, doctime.Instant{}, 0, ""
		clone.CreatedAt, clone.UpdatedAt = now, now

		exec := s.executor(ctx)
		if err := insertCampaignRow(ctx, exec, clone); err != nil {
			return wrapErr("clone campaign: insert", err)
		}
		type cloneTarget struct{ address, name, personID, rosterVersionID, orgUnitID, orgPath, tags, status string }
		targets, err := queryAll(ctx, exec,
			`SELECT address, COALESCE(display_name, ''), person_id, roster_version_id, org_unit_id,
				COALESCE(org_path_snapshot, ''), COALESCE(tags, ''), status FROM campaign_targets WHERE campaign_id = ? AND status != 'removed'`,
			[]any{id}, func(r rowScanner) (cloneTarget, error) {
				var t cloneTarget
				return t, r.Scan(&t.address, &t.name, &t.personID, &t.rosterVersionID, &t.orgUnitID, &t.orgPath, &t.tags, &t.status)
			})
		if err != nil || len(targets) == 0 {
			return wrapErr("clone campaign: read targets", err)
		}
		stmt, err := exec.PrepareContext(ctx, `INSERT INTO campaign_targets
			(id, campaign_id, person_id, roster_version_id, org_unit_id, address, display_name, org_path_snapshot, tags, status, send_status, send_error, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', '', ?, ?)`)
		if err != nil {
			return wrapErr("clone campaign: prepare insert target", err)
		}
		defer stmt.Close()
		for _, t := range targets {
			tid, err := secret.Token(128)
			if err != nil {
				return wrapErr("generate token", err)
			}
			if _, err := stmt.ExecContext(ctx, tid, newID, t.personID, t.rosterVersionID, t.orgUnitID, t.address, t.name, t.orgPath, t.tags, t.status, now, now); err != nil {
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
	return RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		for _, table := range []string{"flow_sessions", "build_audits", "beacon_victims", "drop_events", "site_callback_captures"} {
			if _, err := exec.ExecContext(ctx, `DELETE FROM `+table+` WHERE campaign_id = ?`, id); err != nil {
				return fmt.Errorf("delete campaign: clean %s: %w", table, err)
			}
		}
		_, err := exec.ExecContext(ctx, `DELETE FROM campaigns WHERE id = ?`, id)
		return wrapErr("delete campaign", err)
	})
}

func (s *Store) SetCampaignStatus(ctx context.Context, id, status string) error {
	if !domaincampaign.CampaignStatus(status).Valid() {
		return fmt.Errorf("invalid campaign status %q", status)
	}
	exec := s.executor(ctx)
	n, err := execAffected(ctx, exec, `UPDATE campaigns SET status=?, updated_at=? WHERE id=? AND archived_at = 0 AND (status NOT IN ('completed','cancelled') OR status=?)`, status, doctime.Now(), id, status)
	if err != nil {
		return wrapErr("set campaign status", err)
	}
	if n == 0 {
		var current string
		var archivedMS int64
		if err := exec.QueryRowContext(ctx, `SELECT status, archived_at FROM campaigns WHERE id=?`, id).Scan(&current, &archivedMS); err != nil {
			return wrapErr("get campaign status after rejected update", err)
		}
		if archivedMS > 0 {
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
