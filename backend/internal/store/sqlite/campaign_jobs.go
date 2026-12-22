package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"fishtool/internal/doctime"
	domaincampaign "fishtool/internal/domain/campaign"
	"fishtool/internal/secret"
	"fishtool/internal/store"
	"fishtool/internal/util"
)

type CampaignSendJob = domaincampaign.CampaignSendJob

const campaignSendJobSelectSQL = `SELECT j.id, j.campaign_id, j.kind, j.batch_no, j.batch_size, j.run_at,
	j.status, j.attempts, j.locked_at, j.started_at, j.finished_at, j.sent_count, j.failed_count,
	j.last_error, j.schedule_version, j.target_ids_json, j.created_at, j.updated_at FROM campaign_send_jobs j`

func dueBound(now doctime.Instant) int64 {
	if ms, ok := now.Encode(); ok {
		return ms
	}
	return math.MaxInt64
}

func scanCampaignSendJob(r rowScanner) (CampaignSendJob, error) {
	var j CampaignSendJob
	err := r.Scan(&j.ID, &j.CampaignID, &j.Kind, &j.BatchNo, &j.BatchSize, &j.RunAt, &j.Status, &j.Attempts,
		&j.LockedAt, &j.StartedAt, &j.FinishedAt, &j.SentCount, &j.FailedCount, &j.LastError,
		&j.ScheduleVersion, &j.TargetIDsJSON, &j.CreatedAt, &j.UpdatedAt)
	return j, err
}

func (s *Store) CreateCampaignSendJob(ctx context.Context, job CampaignSendJob) (CampaignSendJob, error) {
	id, err := secret.Token(128)
	if err != nil {
		return CampaignSendJob{}, wrapErr("generate token", err)
	}
	now := doctime.Now()
	job.ID, job.CreatedAt, job.UpdatedAt = id, now, now
	job.Kind, job.Status = defaultStr(job.Kind, string(domaincampaign.JobScheduled)), defaultStr(job.Status, "pending")
	if !job.RunAt.Valid() {
		job.RunAt = now
	}
	_, err = s.executor(ctx).ExecContext(ctx, `INSERT INTO campaign_send_jobs
		(id, campaign_id, kind, batch_no, batch_size, run_at, status, attempts, locked_at, started_at, finished_at, sent_count, failed_count, last_error, schedule_version, target_ids_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		job.ID, job.CampaignID, job.Kind, job.BatchNo, job.BatchSize, job.RunAt, job.Status, job.Attempts,
		job.LockedAt, job.StartedAt, job.FinishedAt, job.SentCount, job.FailedCount, job.LastError, job.ScheduleVersion, job.TargetIDsJSON, job.CreatedAt, job.UpdatedAt)
	return job, wrapErr("create campaign send job", err)
}

func (s *Store) GetCampaignSendJob(ctx context.Context, id string) (CampaignSendJob, error) {
	job, err := getOne(ctx, s.reader(ctx), campaignSendJobSelectSQL+` WHERE j.id = ?`, []any{id}, scanCampaignSendJob)
	return job, wrapErr("get campaign send job", err)
}

func (s *Store) ListCampaignSendJobs(ctx context.Context, campaignID string, page, pageSize int) ([]CampaignSendJob, int, error) {
	list, total, err := listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM campaign_send_jobs WHERE campaign_id = ?`,
		campaignSendJobSelectSQL+` WHERE j.campaign_id = ? ORDER BY j.run_at DESC, j.created_at DESC, j.rowid DESC`,
		[]any{campaignID}, page, pageSize, scanCampaignSendJob)
	return list, total, wrapErr("list campaign send jobs", err)
}

func (s *Store) GetCampaignSendJobSummary(ctx context.Context, campaignID string) (store.CampaignSendJobSummary, error) {
	var out store.CampaignSendJobSummary
	err := s.cachedQueryRow(ctx, `SELECT
		COUNT(*),
		COALESCE(SUM(CASE WHEN status = 'running' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN status = 'pending' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN status = 'succeeded' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END), 0),
		MIN(CASE WHEN status = 'pending' AND run_at > 0 THEN run_at END),
		MIN(CASE WHEN started_at > 0 THEN started_at END)
		FROM campaign_send_jobs WHERE campaign_id = ?`, campaignID).
		Scan(&out.Total, &out.Running, &out.Pending, &out.Succeeded, &out.Failed, &out.NextRunAt, &out.EarliestStartedAt)
	return out, wrapErr("campaign send job summary", err)
}

func (s *Store) ListPendingCampaignSendJobs(ctx context.Context, campaignID string) ([]CampaignSendJob, error) {
	jobs, err := queryAll(ctx, s.reader(ctx), campaignSendJobSelectSQL+` WHERE j.campaign_id = ? AND j.status = 'pending' ORDER BY j.run_at ASC, j.created_at ASC, j.id ASC`,
		[]any{campaignID}, scanCampaignSendJob)
	return jobs, wrapErr("list pending campaign send jobs", err)
}

func (s *Store) CountCampaignSendJobs(ctx context.Context, campaignID string) (int, error) {
	n, err := queryCount(ctx, s.reader(ctx), `SELECT COUNT(*) FROM campaign_send_jobs WHERE campaign_id = ? AND status IN ('pending', 'running')`, campaignID)
	return n, wrapErr("count campaign send jobs", err)
}

func (s *Store) CountAllCampaignSendJobs(ctx context.Context, campaignID string) (int, error) {
	n, err := queryCount(ctx, s.reader(ctx), `SELECT COUNT(*) FROM campaign_send_jobs WHERE campaign_id = ?`, campaignID)
	return n, wrapErr("count all campaign send jobs", err)
}

func (s *Store) CancelPendingCampaignSendJobs(ctx context.Context, campaignID string) error {
	now := doctime.Now()
	_, err := s.executor(ctx).ExecContext(ctx, `UPDATE campaign_send_jobs SET status='cancelled', finished_at=?, updated_at=? WHERE campaign_id=? AND status IN ('pending','running')`, now, now, campaignID)
	return wrapErr("cancel pending campaign send jobs", err)
}

func (s *Store) listDueCampaignSendJobs(ctx context.Context, campaignID string, now doctime.Instant, limit int) ([]CampaignSendJob, error) {
	cond, args := `j.status='pending' AND j.run_at <= ? AND c.status IN `+campaignSendableStatuses, []any{dueBound(now)}
	if campaignID != "" {
		cond, args = cond+` AND j.campaign_id = ?`, append(args, campaignID)
	}
	return queryAll(ctx, s.reader(ctx),
		campaignSendJobSelectSQL+` JOIN campaigns c ON c.id = j.campaign_id WHERE `+cond+` ORDER BY j.run_at, j.created_at, j.id LIMIT ?`,
		append(args, defaultLimit(limit, 10)), scanCampaignSendJob)
}

func (s *Store) ListDueCampaignSendJobs(ctx context.Context, now doctime.Instant, limit int) ([]CampaignSendJob, error) {
	jobs, err := s.listDueCampaignSendJobs(ctx, "", now, limit)
	return jobs, wrapErr("list due campaign send jobs", err)
}

func (s *Store) ListDueCampaignIDs(ctx context.Context, now doctime.Instant, limit int) ([]string, error) {
	ids, err := queryStrings(ctx, s.reader(ctx),
		`SELECT j.campaign_id FROM campaign_send_jobs j JOIN campaigns c ON c.id = j.campaign_id
		WHERE j.status='pending' AND j.run_at <= ? AND c.status IN `+campaignSendableStatuses+`
		GROUP BY j.campaign_id ORDER BY MIN(j.run_at) ASC, j.campaign_id ASC LIMIT ?`,
		dueBound(now), defaultLimit(limit, 50))
	return ids, wrapErr("list due campaign ids", err)
}

func (s *Store) ListDueCampaignSendJobsForCampaign(ctx context.Context, campaignID string, now doctime.Instant, limit int) ([]CampaignSendJob, error) {
	jobs, err := s.listDueCampaignSendJobs(ctx, campaignID, now, limit)
	return jobs, wrapErr("list due campaign send jobs for campaign", err)
}

func (s *Store) TouchCampaignSendJob(ctx context.Context, id string) error {
	now := doctime.Now()
	_, err := s.executor(ctx).ExecContext(ctx, `UPDATE campaign_send_jobs SET locked_at=?, updated_at=? WHERE id=? AND status='running'`, now, now, id)
	return wrapErr("touch campaign send job", err)
}

func (s *Store) ListAbandonedCampaignSendJobs(ctx context.Context, minAge time.Duration) ([]CampaignSendJob, error) {
	now := util.Now()
	var jobs []CampaignSendJob
	err := forEachRow(ctx, s.reader(ctx), campaignSendJobSelectSQL+` WHERE j.status='running' AND j.locked_at IS NOT NULL`, nil, func(r rowScanner) error {
		job, err := scanCampaignSendJob(r)
		if err == nil && (!job.LockedAt.Valid() || now.Sub(job.LockedAt.Time) > minAge) {
			jobs = append(jobs, job)
		}
		return err
	})
	return jobs, wrapErr("list abandoned campaign send jobs", err)
}

func (s *Store) NextPendingCampaignSendJobTime(ctx context.Context) (doctime.Instant, bool, error) {
	runAt, err := queryScalar[doctime.Instant](ctx, s.reader(ctx),
		`SELECT j.run_at FROM campaign_send_jobs j JOIN campaigns c ON c.id = j.campaign_id WHERE j.status='pending' AND c.status IN `+campaignSendableStatuses+` ORDER BY j.run_at LIMIT 1`)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !runAt.Valid()) {
		return doctime.Instant{}, false, nil
	}
	return runAt, err == nil, wrapErr("next pending campaign send job time", err)
}

func (s *Store) ClaimCampaignSendJob(ctx context.Context, id string) (bool, error) {
	now := doctime.Now()
	n, err := execAffected(ctx, s.executor(ctx), `UPDATE campaign_send_jobs
		SET status='running', attempts=attempts+1, locked_at=?, started_at=COALESCE(started_at, ?), updated_at=?
		WHERE id=? AND status='pending' AND EXISTS (SELECT 1 FROM campaigns c WHERE c.id = campaign_send_jobs.campaign_id AND c.status IN `+campaignSendableStatuses+`)`,
		now, now, now, id)
	return n == 1, wrapErr("claim campaign send job", err)
}

func (s *Store) CompleteCampaignSendJob(ctx context.Context, id string, sent, failed int) error {
	now := doctime.Now()
	_, err := s.executor(ctx).ExecContext(ctx, `UPDATE campaign_send_jobs SET status='succeeded', locked_at=NULL, finished_at=?, sent_count=?, failed_count=?, last_error='', updated_at=? WHERE id=? AND status IN ('pending','running')`, now, sent, failed, now, id)
	return wrapErr("complete campaign send job", err)
}

func (s *Store) FailCampaignSendJob(ctx context.Context, id, message string) error {
	now := doctime.Now()
	_, err := s.executor(ctx).ExecContext(ctx, `UPDATE campaign_send_jobs SET status='failed', locked_at=NULL, finished_at=?, last_error=?, updated_at=? WHERE id=? AND status IN ('pending','running')`, now, message, now, id)
	return wrapErr("fail campaign send job", err)
}

func (s *Store) FailCampaignSendJobWithCounts(ctx context.Context, id, message string, sent, failed int) error {
	now := doctime.Now()
	_, err := s.executor(ctx).ExecContext(ctx, `UPDATE campaign_send_jobs SET status='failed', locked_at=NULL, finished_at=?, sent_count=?, failed_count=?, last_error=?, updated_at=? WHERE id=? AND status IN ('pending','running')`, now, sent, failed, message, now, id)
	return wrapErr("fail campaign send job", err)
}

func (s *Store) RecordCampaignSendJobCounts(ctx context.Context, id string, sent, failed int) error {
	if sent == 0 && failed == 0 {
		return nil
	}
	now := doctime.Now()
	_, err := s.executor(ctx).ExecContext(ctx, `UPDATE campaign_send_jobs SET sent_count=?, failed_count=?, updated_at=? WHERE id=?`, sent, failed, now, id)
	return wrapErr("record campaign send job counts", err)
}

func (s *Store) RequeueCampaignSendJob(ctx context.Context, id string, sent, failed int) error {
	now := doctime.Now()
	_, err := s.executor(ctx).ExecContext(ctx, `UPDATE campaign_send_jobs SET status='pending', locked_at=NULL, sent_count=?, failed_count=?, updated_at=? WHERE id=? AND status='running'`, sent, failed, now, id)
	return wrapErr("requeue campaign send job", err)
}

func (s *Store) CountPendingTargets(ctx context.Context, campaignID string) (int, error) {
	n, err := queryCount(ctx, s.reader(ctx), `SELECT COUNT(*) FROM campaign_targets t WHERE t.campaign_id = ? AND t.status = 'active' AND t.send_status = 'pending'`, campaignID)
	return n, wrapErr("count pending targets", err)
}

func (s *Store) ListSucceededBatchNumbers(ctx context.Context, campaignID string, version int) ([]int, error) {
	nums, err := queryAll(ctx, s.reader(ctx), `SELECT batch_no FROM campaign_send_jobs WHERE campaign_id = ? AND schedule_version = ? AND kind = 'batch_schedule' AND status = 'succeeded' AND batch_no > 0 ORDER BY batch_no`, []any{campaignID, version}, scanInt)
	return nums, wrapErr("list succeeded batch numbers", err)
}

func (s *Store) CarryForwardSucceededBatchJobs(ctx context.Context, campaignID string, fromVersion, toVersion int, batchNos []int) error {
	if len(batchNos) == 0 || fromVersion == toVersion {
		return nil
	}
	args := make([]any, 0, len(batchNos)+4)
	args = append(args, toVersion, doctime.Now(), campaignID, fromVersion)
	for _, n := range batchNos {
		args = append(args, n)
	}
	_, err := s.executor(ctx).ExecContext(ctx,
		`UPDATE campaign_send_jobs SET schedule_version = ?, updated_at = ? WHERE campaign_id = ? AND schedule_version = ? AND kind = 'batch_schedule' AND status = 'succeeded' AND batch_no IN (`+placeholders(len(batchNos))+`)`,
		args...)
	return wrapErr("carry forward succeeded batch jobs", err)
}

func (s *Store) ListInterruptedCampaignIDs(ctx context.Context) ([]string, error) {
	ids, err := queryStrings(ctx, s.reader(ctx), `SELECT id FROM campaigns
		WHERE (status = 'running' AND (
			EXISTS (SELECT 1 FROM campaign_targets t WHERE t.campaign_id = campaigns.id AND t.status = 'active' AND t.send_status = 'pending')
			OR EXISTS (SELECT 1 FROM campaign_send_jobs j WHERE j.campaign_id = campaigns.id AND j.status IN ('pending', 'running'))
		)) OR (status = 'scheduled' AND EXISTS (SELECT 1 FROM campaign_send_jobs j WHERE j.campaign_id = campaigns.id AND j.status = 'running'))
		ORDER BY created_at`)
	return ids, wrapErr("list interrupted campaigns", err)
}
