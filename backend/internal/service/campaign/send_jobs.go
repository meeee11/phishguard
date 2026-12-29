package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	"phishguard/internal/logutil"
	"phishguard/internal/service/notification"
	"phishguard/internal/store"
	"phishguard/internal/util"
)

func (s *Service) RunSendJob(ctx context.Context, jobID string) {
	job, err := s.store.GetCampaignSendJob(ctx, jobID)
	if err != nil {
		logutil.Errorf("scheduler: get job %s: %v", jobID, err)
		return
	}
	failJobWithCounts := func(msg, pauseReason string, sent, failed int) {
		persistCtx, cancelPersist := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancelPersist()
		_ = s.store.FailCampaignSendJobWithCounts(persistCtx, job.ID, msg, sent, failed)
		if pauseReason != "" {
			s.pauseCampaignIfStalled(persistCtx, job.CampaignID, pauseReason)
		}
	}
	failJob := func(msg, pauseReason string) {
		failJobWithCounts(msg, pauseReason, 0, 0)
	}
	recordCancelledCounts := func(sent, failed int) {
		if sent == 0 && failed == 0 {
			return
		}
		persistCtx, cancelPersist := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancelPersist()
		_ = s.store.RecordCampaignSendJobCounts(persistCtx, job.ID, sent, failed)
	}
	campaign, err := s.store.GetCampaign(ctx, job.CampaignID)
	if err != nil {
		failJob(err.Error(), "")
		return
	}
	if campaign.Status != string(store.StatusScheduled) && campaign.Status != string(store.StatusRunning) {
		failJob("campaign is not running", "")
		return
	}
	if job.ScheduleVersion > 0 && campaign.ScheduleVersion > 0 && job.ScheduleVersion != campaign.ScheduleVersion {
		failJob("schedule version superseded", "")
		return
	}
	if pendingBefore, err := s.store.CountPendingTargets(ctx, campaign.ID); err != nil {
		failJob(err.Error(), "")
		return
	} else if pendingBefore == 0 {
		if ok, err := s.store.CompleteCampaignSendJob(ctx, job.ID, 0, 0); err == nil && ok {
			s.handleEmptyPendingTargets(ctx, campaign)
		}
		return
	}
	if job.Kind == string(store.JobInterval) && campaign.Status == string(store.StatusRunning) {
		if msg, ok := s.checkIntervalBatchReady(ctx, campaign); !ok {
			failJob(msg, "precheck not ready: "+msg)
			return
		}
	} else if precheck, err := s.BuildPrecheck(ctx, campaign.ID); err != nil {
		failJob(err.Error(), "precheck error: "+err.Error())
		return
	} else if !precheck.Ready {
		msg := defaultString(precheck.Error, "campaign precheck failed")
		failJob(msg, "precheck not ready: "+msg)
		return
	}
	if campaign.Status == string(store.StatusDraft) || campaign.Status == string(store.StatusScheduled) {
		if ok, err := s.store.SetCampaignStatusIfCurrent(ctx, campaign.ID, campaign.Status, string(store.StatusRunning)); err != nil {
			failJob(err.Error(), "")
			return
		} else if ok {
			campaign.Status = string(store.StatusRunning)
			if s.campaignSiteInvalidated != nil {
				s.campaignSiteInvalidated(campaign.ID)
			}
		} else if cur, rerr := s.store.GetCampaign(ctx, campaign.ID); rerr != nil {
			failJob(rerr.Error(), "")
			return
		} else if cur.Status != string(store.StatusRunning) {
			failJob("campaign state changed before send", "")
			return
		} else {
			campaign = cur
		}
	}

	batchSize := job.BatchSize
	if batchSize <= 0 {
		batchSize = BatchSizeForCampaign(campaign)
	}
	var batchTargetIDs []string
	if job.Kind == string(store.JobBatchSchedule) {
		entries, perr := domaincampaign.ParseBatchSchedule(campaign.BatchSchedule)
		if perr != nil {
			msg := "批次排程解析失败：" + perr.Error()
			failJob(msg, msg)
			return
		}
		if job.BatchNo < 1 || int(job.BatchNo) > len(entries) {
			msg := fmt.Sprintf("批次 %d 已不在排程计划内（当前计划共 %d 批），本次发送已跳过", job.BatchNo, len(entries))
			failJob(msg, msg)
			return
		}
		batchTargetIDs = entries[job.BatchNo-1].TargetIDs
	} else if rawIDs := strings.TrimSpace(job.TargetIDsJSON); rawIDs != "" {
		if perr := json.Unmarshal([]byte(rawIDs), &batchTargetIDs); perr != nil {
			failJob("目标列表解析失败："+perr.Error(), "")
			return
		}
	}

	sent, failed, err := s.SendCampaignBatch(ctx, campaign, batchSize, job.ID, batchTargetIDs)
	if s.metrics != nil {
		s.metrics.RecordJobProcessed()
		s.metrics.RecordEmails(sent, failed)
	}
	s.publishProgress(campaign.ID)

	if err != nil {
		if errors.Is(err, ErrSendStopped) || errors.Is(err, context.Canceled) {
			checkCtx, cancelCheck := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancelCheck()
			if s.SendJobWasCancelled(checkCtx, job.ID) {
				recordCancelledCounts(sent, failed)
				return
			}
			if cur, serr := s.store.GetCampaign(checkCtx, campaign.ID); serr == nil {
				if cur.Status != string(store.StatusRunning) {
					failJobWithCounts("campaign is not running", "", sent, failed)
					return
				}
				if job.ScheduleVersion > 0 && cur.ScheduleVersion > 0 && cur.ScheduleVersion != job.ScheduleVersion {
					failJobWithCounts("schedule version superseded", "", sent, failed)
					return
				}
			}
			// If this worker was cancelled by a per-campaign restart while the scheduler
			// itself is still running, requeue the non-cancelled job immediately instead of
			// stranding it in status='running' until the 15-minute lease reaper fires.
			if parentCtx, ok := ctx.Value(schedulerParentCtxKey{}).(context.Context); ok && parentCtx != nil && parentCtx.Err() == nil {
				if rerr := s.store.RequeueCampaignSendJob(checkCtx, job.ID, sent, failed); rerr != nil {
					logutil.Errorf("scheduler: requeue cancelled job %s: %v", job.ID, rerr)
				} else {
					s.WakeScheduler()
					return
				}
			}
			// Graceful scheduler shutdown (parent ctx cancelled while job is still running):
			// persist partial progress without falsely failing or auto-pausing the campaign.
			recordCancelledCounts(sent, failed)
			return
		}
		logutil.Errorf("scheduler: campaign %s job %s failed: %v", campaign.ID, job.ID, err)
		failJobWithCounts(err.Error(), "send failed: "+err.Error(), sent, failed)
		return
	}
	if s.SendJobWasCancelled(context.WithoutCancel(ctx), job.ID) {
		recordCancelledCounts(sent, failed)
		return
	}
	var createdFollowUp bool
	var emptyPending bool
	var staleOrCancelled bool
	completeCtx, cancelComplete := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancelComplete()
	txErr := s.runInTx(completeCtx, func(txCtx context.Context) error {
		current, err := s.store.GetCampaign(txCtx, campaign.ID)
		if err != nil {
			return err
		}
		if current.Status != string(store.StatusRunning) {
			return errors.New("campaign is not running")
		}
		if job.ScheduleVersion > 0 && current.ScheduleVersion > 0 && current.ScheduleVersion != job.ScheduleVersion {
			staleOrCancelled = true
			return nil
		}
		completed, err := s.store.CompleteCampaignSendJob(txCtx, job.ID, sent, failed)
		if err != nil {
			return err
		}
		if !completed {
			staleOrCancelled = true
			return nil
		}
		pending, err := s.store.CountPendingTargets(txCtx, campaign.ID)
		if err != nil {
			return err
		}
		if pending == 0 {
			emptyPending = true
			return nil
		}
		if job.Kind != string(store.JobBatchSchedule) && strings.TrimSpace(job.TargetIDsJSON) == "" {
			if _, err := s.store.CreateCampaignSendJob(txCtx, store.CampaignSendJob{
				CampaignID: current.ID, Kind: string(store.JobInterval),
				BatchSize: BatchSizeForCampaign(current), RunAt: NextIntervalRunAt(job, current),
				ScheduleVersion: current.ScheduleVersion,
			}); err != nil {
				return err
			}
			createdFollowUp = true
		}
		return nil
	})
	if txErr != nil {
		if txErr.Error() == "campaign is not running" {
			failJobWithCounts("campaign is not running", "", sent, failed)
		} else {
			logutil.Errorf("scheduler: complete/follow-up job %s: %v", job.ID, txErr)
			failJobWithCounts("follow-up job creation failed: "+txErr.Error(), "follow-up job creation failed: "+txErr.Error(), sent, failed)
		}
		return
	}
	if staleOrCancelled {
		recordCancelledCounts(sent, failed)
		return
	}
	if emptyPending {
		s.handleEmptyPendingTargets(ctx, campaign)
		return
	}
	if createdFollowUp {
		s.WakeScheduler()
		return
	}
	s.pauseCampaignIfStalled(ctx, campaign.ID, "批次调度已执行完毕，仍有目标未发送（可能存在失败批次或未排入计划的目标）——补发请用【立即发送】或修改排程")
}

func (s *Service) handleEmptyPendingTargets(ctx context.Context, campaign store.Campaign) {
	if armed, err := s.store.CountCampaignSendJobs(ctx, campaign.ID); err != nil || armed > 0 {
		return
	}
	_ = s.store.CancelPendingCampaignSendJobs(ctx, campaign.ID)
	if campaign.BatchSchedule != "" || campaign.ScheduledAt.Valid() {
		_ = s.store.ClearCampaignSchedule(ctx, campaign.ID)
	}
}

func NextIntervalRunAt(job store.CampaignSendJob, campaign store.Campaign) doctime.Instant {
	base := util.Now()
	if job.RunAt.Valid() && job.RunAt.Time.After(base) {
		base = job.RunAt.Time
	}
	return doctime.New(base.Add(time.Duration(IntervalForCampaign(campaign)) * time.Second))
}

func (s *Service) replaceCampaignSendJobs(ctx context.Context, c store.Campaign) error {
	return s.replaceCampaignSendJobsSkipping(ctx, c, nil)
}

func (s *Service) replaceCampaignSendJobsSkipping(ctx context.Context, c store.Campaign, skipBatchNos map[int]bool) error {
	if err := s.store.CancelPendingCampaignSendJobs(ctx, c.ID); err != nil {
		return err
	}
	return s.ensureCampaignSendJobsWithSkip(ctx, c, true, false, skipBatchNos)
}

func (s *Service) ensureCampaignSendJobs(ctx context.Context, c store.Campaign, replace bool) error {
	return s.ensureCampaignSendJobsWithSkip(ctx, c, replace, false, nil)
}

func (s *Service) ensureCampaignSendJobsMode(ctx context.Context, c store.Campaign, replace, resume bool) error {
	return s.ensureCampaignSendJobsWithSkip(ctx, c, replace, resume, nil)
}

func (s *Service) ensureCampaignSendJobsWithSkip(ctx context.Context, c store.Campaign, replace, resume bool, skipBatchNos map[int]bool) error {
	switch c.Status {
	case string(store.StatusDraft):
		if replace {
			return s.store.CancelPendingCampaignSendJobs(ctx, c.ID)
		}
		return nil
	case string(store.StatusPaused), string(store.StatusCompleted), string(store.StatusCancelled):
		return s.store.CancelPendingCampaignSendJobs(ctx, c.ID)
	}
	if !replace {
		if count, err := s.store.CountCampaignSendJobs(ctx, c.ID); err != nil || count > 0 {
			return err
		}
		if c.BatchSchedule != "" || c.ScheduledAt.Valid() {
			if allCount, err := s.store.CountAllCampaignSendJobs(ctx, c.ID); err != nil || allCount > 0 {
				return err
			}
		}
	}
	if c.BatchSchedule != "" {
		batches, err := domaincampaign.ParseBatchSchedule(c.BatchSchedule)
		if err != nil {
			return err
		}
		succeeded := map[int]bool{}
		for n, skip := range skipBatchNos {
			if skip {
				succeeded[n] = true
			}
		}
		if resume {
			nums, err := s.store.ListSucceededBatchNumbers(ctx, c.ID, c.ScheduleVersion)
			if err != nil {
				return err
			}
			for _, n := range nums {
				succeeded[n] = true
			}
		}
		now := util.Now()
		for i, b := range batches {
			batchNo := i + 1
			if succeeded[batchNo] {
				continue
			}
			var runAt doctime.Instant
			if scheduled, perr := time.Parse(time.RFC3339, b.ScheduledAt); perr == nil {
				runAt = doctime.New(scheduled)
			}
			if resume && runAt.Valid() && runAt.Time.Before(now) {
				runAt = doctime.New(now)
			}
			batchSize := b.BatchSize
			if len(b.TargetIDs) > 0 {
				batchSize = len(b.TargetIDs)
			}
			if _, err := s.store.CreateCampaignSendJob(ctx, store.CampaignSendJob{
				CampaignID: c.ID, Kind: string(store.JobBatchSchedule), BatchNo: batchNo,
				BatchSize: batchSize, RunAt: runAt, ScheduleVersion: c.ScheduleVersion,
			}); err != nil {
				return err
			}
		}
		return nil
	}
	if c.ScheduledAt.Valid() {
		_, err := s.store.CreateCampaignSendJob(ctx, store.CampaignSendJob{
			CampaignID: c.ID, Kind: string(store.JobScheduled),
			BatchSize: BatchSizeForCampaign(c), RunAt: c.ScheduledAt, ScheduleVersion: c.ScheduleVersion,
		})
		return err
	}
	if c.Status == string(store.StatusRunning) {
		_, err := s.createImmediateJob(ctx, c)
		return err
	}
	return nil
}

func (s *Service) enqueueSend(ctx context.Context, campaignID string, resetFailed bool) (int, store.CampaignSendJob, error) {
	if !resetFailed {
		// Cancel any running worker BEFORE committing replacement jobs so the old
		// worker cannot claim the freshly inserted job right before cancellation.
		s.cancelCampaignWorker(campaignID)
	}
	var (
		count         int
		job           store.CampaignSendJob
		statusChanged bool
	)
	err := s.runInTx(ctx, func(txCtx context.Context) error {
		c, err := s.store.GetCampaign(txCtx, campaignID)
		if err != nil {
			return err
		}
		if c.Status == string(store.StatusCompleted) || c.Status == string(store.StatusCancelled) {
			return ErrCampaignEnded
		}
		var retryTargetIDs []string
		if resetFailed {
			prevStatus := c.Status
			retryTargetIDs, err = s.store.ListFailedTargetIDs(txCtx, campaignID)
			if err != nil {
				return err
			}
			if count, err = s.store.ResetFailedTargets(txCtx, campaignID); err != nil {
				return err
			}
			if count == 0 {
				return nil
			}
			// Always scope retry jobs to the exact failed target IDs so retrying failed
			// targets never destroys BatchSchedule/ScheduledAt waves or blasts future waves.
			if c.Status != string(store.StatusRunning) {
				if err := s.store.SetCampaignStatus(txCtx, c.ID, string(store.StatusRunning)); err != nil {
					return err
				}
				c.Status = string(store.StatusRunning)
				statusChanged = true
				// Re-arm remaining future waves for paused scheduled campaigns so the
				// campaign stays armed after the scoped retry finishes.
				if prevStatus == string(store.StatusPaused) && (c.BatchSchedule != "" || c.ScheduledAt.Valid()) {
					if err := s.armRemainingFutureScheduleJobs(txCtx, c); err != nil {
						return err
					}
				}
			}
			rawIDs := ""
			if len(retryTargetIDs) > 0 {
				b, _ := json.Marshal(retryTargetIDs)
				rawIDs = string(b)
			}
			batchSz := len(retryTargetIDs)
			if batchSz == 0 {
				batchSz = count
			}
			job, err = s.store.CreateCampaignSendJob(txCtx, store.CampaignSendJob{
				CampaignID:      c.ID,
				Kind:            string(store.JobImmediate),
				BatchSize:       batchSz,
				TargetIDsJSON:   rawIDs,
				RunAt:           doctime.Now(),
				ScheduleVersion: c.ScheduleVersion,
			})
			return err
		}
		if err := s.store.CancelPendingCampaignSendJobs(txCtx, c.ID); err != nil {
			return err
		}
		if c.Status != string(store.StatusRunning) {
			if err := s.store.SetCampaignStatus(txCtx, c.ID, string(store.StatusRunning)); err != nil {
				return err
			}
			statusChanged = true
		}
		job, err = s.createImmediateJob(txCtx, c)
		return err
	})
	if err != nil {
		return 0, store.CampaignSendJob{}, err
	}
	if statusChanged && s.campaignSiteInvalidated != nil {
		s.campaignSiteInvalidated(campaignID)
	}
	if job.ID != "" {
		if !resetFailed {
			s.cancelCampaignWorker(campaignID)
		}
		s.WakeScheduler()
	}
	return count, job, nil
}

// armRemainingFutureScheduleJobs re-arms only strictly-future remaining schedule jobs
// (without blasting past-due waves) when a paused scheduled campaign transitions to
// running to retry failed targets.
func (s *Service) armRemainingFutureScheduleJobs(ctx context.Context, c store.Campaign) error {
	now := util.Now()
	if c.BatchSchedule != "" {
		batches, err := domaincampaign.ParseBatchSchedule(c.BatchSchedule)
		if err != nil {
			return err
		}
		succeeded := map[int]bool{}
		nums, err := s.store.ListSucceededBatchNumbers(ctx, c.ID, c.ScheduleVersion)
		if err != nil {
			return err
		}
		for _, n := range nums {
			succeeded[n] = true
		}
		for i, b := range batches {
			batchNo := i + 1
			if succeeded[batchNo] {
				continue
			}
			scheduled, perr := time.Parse(time.RFC3339, b.ScheduledAt)
			if perr != nil || !scheduled.After(now) {
				continue
			}
			batchSize := b.BatchSize
			if len(b.TargetIDs) > 0 {
				batchSize = len(b.TargetIDs)
			}
			if _, err := s.store.CreateCampaignSendJob(ctx, store.CampaignSendJob{
				CampaignID: c.ID, Kind: string(store.JobBatchSchedule), BatchNo: batchNo,
				BatchSize: batchSize, RunAt: doctime.New(scheduled), ScheduleVersion: c.ScheduleVersion,
			}); err != nil {
				return err
			}
		}
		return nil
	}
	if c.ScheduledAt.Valid() && c.ScheduledAt.Time.After(now) {
		_, err := s.store.CreateCampaignSendJob(ctx, store.CampaignSendJob{
			CampaignID: c.ID, Kind: string(store.JobScheduled),
			BatchSize: BatchSizeForCampaign(c), RunAt: c.ScheduledAt, ScheduleVersion: c.ScheduleVersion,
		})
		return err
	}
	return nil
}

func (s *Service) EnqueueImmediateSend(ctx context.Context, campaignID string) (store.CampaignSendJob, error) {
	_, job, err := s.enqueueSend(ctx, campaignID, false)
	return job, err
}

func (s *Service) RetryFailedTargets(ctx context.Context, campaignID string) (int, store.CampaignSendJob, error) {
	return s.enqueueSend(ctx, campaignID, true)
}

func (s *Service) pauseInterruptedCampaigns(ctx context.Context) error {
	ids, err := s.store.ListInterruptedCampaignIDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if c, err := s.SetCampaignStatusAndSyncJobs(ctx, id, string(store.StatusPaused)); err == nil {
			s.publishProgress(c.ID)
		}
	}
	return nil
}

func (s *Service) pauseCampaignIfStalled(ctx context.Context, campaignID, reason string) {
	var pausedCampaign store.Campaign
	var didPause bool
	if err := s.runInTx(ctx, func(txCtx context.Context) error {
		c, err := s.store.GetCampaign(txCtx, campaignID)
		if err != nil || (c.Status != string(store.StatusRunning) && c.Status != string(store.StatusScheduled)) {
			return nil
		}
		if pending, err := s.store.CountPendingTargets(txCtx, campaignID); err != nil || pending == 0 {
			return err
		}
		if activeJobs, err := s.store.CountCampaignSendJobs(txCtx, campaignID); err != nil || activeJobs > 0 {
			return err
		}
		if err := s.store.SetCampaignStatus(txCtx, campaignID, string(store.StatusPaused)); err != nil {
			return err
		}
		if err := s.store.CancelPendingCampaignSendJobs(txCtx, campaignID); err != nil {
			return err
		}
		pausedCampaign, didPause = c, true
		return nil
	}); err != nil || !didPause {
		return
	}
	if s.campaignSiteInvalidated != nil {
		s.campaignSiteInvalidated(campaignID)
	}
	logutil.Warnf("scheduler: campaign %q (%s) paused after failure (%s)", pausedCampaign.Name, campaignID, reason)
	s.publishProgress(campaignID)
	s.notifyCampaign(ctx, notification.LevelWarning, notification.TypeCampaignAutoPaused, "notification.autopaused_title", "notification.autopaused_body", pausedCampaign)
}

func (s *Service) SendCampaignBatch(ctx context.Context, campaign store.Campaign, batchSize int, jobID string, batchTargetIDs []string) (int, int, error) {
	if batchSize <= 0 {
		batchSize = defaultSendBatchSize
	}
	const statusCacheDuration, jobHeartbeatInterval = 2 * time.Second, 5 * time.Second
	cancelInterval := batchCancelCheckInterval
	var (
		guardMu                                        sync.Mutex
		statusCheckedAt, cancelCheckedAt, jobTouchedAt time.Time
	)
	checkCanContinue := func(checkCtx context.Context) error {
		if err := checkCtx.Err(); err != nil {
			return err
		}
		now := time.Now()
		guardMu.Lock()
		needCancel := jobID != "" && (cancelCheckedAt.IsZero() || now.Sub(cancelCheckedAt) >= cancelInterval)
		needStatus := statusCheckedAt.IsZero() || now.Sub(statusCheckedAt) >= statusCacheDuration
		guardMu.Unlock()
		if needCancel {
			if s.SendJobWasCancelled(checkCtx, jobID) {
				return ErrSendStopped
			}
			guardMu.Lock()
			cancelCheckedAt = time.Now()
			guardMu.Unlock()
		}
		if needStatus {
			if status, err := s.store.GetCampaignStatus(checkCtx, campaign.ID); err != nil {
				return err
			} else if status != string(store.StatusRunning) {
				return ErrSendStopped
			}
			guardMu.Lock()
			statusCheckedAt = time.Now()
			guardMu.Unlock()
		}
		return nil
	}
	touchJobIfDue := func(touchCtx context.Context) {
		if jobID == "" {
			return
		}
		now := time.Now()
		guardMu.Lock()
		due := jobTouchedAt.IsZero() || now.Sub(jobTouchedAt) >= jobHeartbeatInterval
		if due {
			jobTouchedAt = now
		}
		guardMu.Unlock()
		if due {
			_ = s.store.TouchCampaignSendJob(touchCtx, jobID)
		}
	}

	scope := s.newSendScope(ctx, campaign)
	if scope == nil {
		scope = emptySendScope()
	}
	defer scope.close()

	sp, spErr := s.cachedSenderPool(ctx, campaign, scope)
	if spErr != nil {
		return 0, 0, spErr
	}
	if sp == nil || (len(sp.pool.Members) == 0 && len(sp.routedOnly) == 0) {
		return 0, 0, fmt.Errorf("%w: 暂无启用中的发件邮箱，批次已暂停", ErrNoHealthySender)
	}
	var (
		targets []store.CampaignTarget
		err     error
	)
	if len(batchTargetIDs) > 0 {
		targets, err = s.store.ListTargetsByIDs(ctx, campaign.ID, batchTargetIDs)
	} else {
		targets, err = s.loadPoolBatchTargets(ctx, campaign, sp, batchSize, scope)
	}
	if err != nil || len(targets) == 0 {
		return 0, 0, err
	}
	return s.sendPoolBatch(ctx, campaign, targets, jobID, len(batchTargetIDs) > 0, scope, sp, checkCanContinue, touchJobIfDue)
}

func (s *Service) SendJobWasCancelled(ctx context.Context, jobID string) bool {
	if jobID == "" {
		return false
	}
	job, err := s.store.GetCampaignSendJob(ctx, jobID)
	return err == nil && job.Status == string(store.JobCancelled)
}
