package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fishtool/internal/doctime"
	domaincampaign "fishtool/internal/domain/campaign"
	"fishtool/internal/logutil"
	"fishtool/internal/service/mailer"
	"fishtool/internal/service/notification"
	"fishtool/internal/store"
	"fishtool/internal/util"
)

func (s *Service) RunSendJob(ctx context.Context, jobID string) {
	job, err := s.store.GetCampaignSendJob(ctx, jobID)
	if err != nil {
		logutil.Errorf("scheduler: get job %s: %v", jobID, err)
		return
	}
	failJob := func(msg, pauseReason string) {
		_ = s.store.FailCampaignSendJob(ctx, job.ID, msg)
		if pauseReason != "" {
			s.pauseCampaignIfStalled(ctx, job.CampaignID, pauseReason)
		}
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
	if pendingBefore, err := s.store.CountPendingTargets(ctx, campaign.ID); err != nil {
		failJob(err.Error(), "")
		return
	} else if pendingBefore == 0 {
		if err := s.store.CompleteCampaignSendJob(ctx, job.ID, 0, 0); err == nil {
			s.handleEmptyPendingTargets(ctx, campaign)
		}
		return
	}
	if precheck, err := s.BuildPrecheck(ctx, campaign.ID); err != nil {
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
		entries, perr := store.ParseBatchSchedule(campaign.BatchSchedule)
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
		if errors.Is(err, ErrSendStopped) {
			if !s.SendJobWasCancelled(ctx, job.ID) {
				failJob("campaign is not running", "")
			}
			return
		}
		logutil.Errorf("scheduler: campaign %s job %s failed: %v", campaign.ID, job.ID, err)
		failJob(err.Error(), "send failed: "+err.Error())
		return
	}
	if s.SendJobWasCancelled(ctx, job.ID) {
		return
	}
	var createdFollowUp bool
	var emptyPending bool
	txErr := s.runInTx(ctx, func(txCtx context.Context) error {
		current, err := s.store.GetCampaign(txCtx, campaign.ID)
		if err != nil {
			return err
		}
		if current.Status != string(store.StatusRunning) {
			return errors.New("campaign is not running")
		}
		if err := s.store.CompleteCampaignSendJob(txCtx, job.ID, sent, failed); err != nil {
			return err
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
				CampaignID: campaign.ID, Kind: string(store.JobInterval),
				BatchSize: BatchSizeForCampaign(campaign), RunAt: NextIntervalRunAt(job, campaign),
			}); err != nil {
				return err
			}
			createdFollowUp = true
		}
		return nil
	})
	if txErr != nil {
		if txErr.Error() == "campaign is not running" {
			failJob("campaign is not running", "")
		} else {
			logutil.Errorf("scheduler: complete/follow-up job %s: %v", job.ID, txErr)
			s.pauseCampaignIfStalled(ctx, campaign.ID, "follow-up job creation failed: "+txErr.Error())
		}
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
	if err := s.store.CancelPendingCampaignSendJobs(ctx, c.ID); err != nil {
		return err
	}
	return s.ensureCampaignSendJobsMode(ctx, c, true, false)
}

func (s *Service) ensureCampaignSendJobs(ctx context.Context, c store.Campaign, replace bool) error {
	return s.ensureCampaignSendJobsMode(ctx, c, replace, false)
}

func (s *Service) ensureCampaignSendJobsMode(ctx context.Context, c store.Campaign, replace, resume bool) error {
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
		batches, err := store.ParseBatchSchedule(c.BatchSchedule)
		if err != nil {
			return err
		}
		succeeded := map[int]bool{}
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
			if resume && succeeded[batchNo] {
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
	var count int
	var job store.CampaignSendJob
	err := s.runInTx(ctx, func(txCtx context.Context) error {
		c, err := s.store.GetCampaign(txCtx, campaignID)
		if err != nil {
			return err
		}
		if c.Status == string(store.StatusCompleted) || c.Status == string(store.StatusCancelled) {
			return ErrCampaignEnded
		}
		var retryTargetIDs []string
		preserveScheduled := false
		if resetFailed {
			if lister, ok := s.store.(interface {
				ListFailedTargetIDs(context.Context, string) ([]string, error)
			}); ok {
				retryTargetIDs, err = lister.ListFailedTargetIDs(txCtx, campaignID)
				if err != nil {
					return err
				}
			}
			if jobs, _, jerr := s.store.ListCampaignSendJobs(txCtx, c.ID, 1, 50); jerr == nil {
				for _, j := range jobs {
					if j.Status == string(store.JobPending) && (j.Kind == string(store.JobBatchSchedule) || j.Kind == string(store.JobScheduled)) {
						preserveScheduled = true
						break
					}
				}
			}
			if count, err = s.store.ResetFailedTargets(txCtx, campaignID); err != nil {
				return err
			}
			if count == 0 {
				if pending, err := s.store.CountPendingTargets(txCtx, campaignID); err != nil || pending == 0 {
					return err
				}
				if armed, err := s.store.CountCampaignSendJobs(txCtx, campaignID); err != nil || armed > 0 {
					return err
				}
			}
		}
		if preserveScheduled && len(retryTargetIDs) > 0 {
			if c.Status != string(store.StatusRunning) {
				if err := s.store.SetCampaignStatus(txCtx, c.ID, string(store.StatusRunning)); err != nil {
					return err
				}
			}
			rawIDs, _ := json.Marshal(retryTargetIDs)
			job, err = s.store.CreateCampaignSendJob(txCtx, store.CampaignSendJob{
				CampaignID:    c.ID,
				Kind:          string(store.JobImmediate),
				BatchSize:     len(retryTargetIDs),
				TargetIDsJSON: string(rawIDs),
				RunAt:         doctime.Now(),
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
		}
		job, err = s.createImmediateJob(txCtx, c)
		return err
	})
	if err != nil {
		return 0, store.CampaignSendJob{}, err
	}
	if job.ID != "" {
		s.WakeScheduler()
	}
	return count, job, nil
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
	var targets []store.CampaignTarget
	var err error
	if len(batchTargetIDs) > 0 {
		targets, err = s.store.ListTargetsByIDs(ctx, campaign.ID, batchTargetIDs)
	} else {
		if batchSize <= 0 {
			batchSize = defaultSendBatchSize
		}
		targets, err = s.store.ListPendingTargets(ctx, campaign.ID, batchSize)
	}
	if err != nil || len(targets) == 0 {
		return 0, 0, err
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

	workers := s.batchWorkerCount(ctx, campaign, len(targets), scope)
	if workers <= 1 {
		attempted, sent, failed := 0, 0, 0
		for _, t := range targets {
			if err := checkCanContinue(ctx); err != nil {
				return sent, failed, err
			}
			if campaign.SMTPPoolID == "" && attempted > 0 {
				if err := s.waitPerEmailInterval(ctx, campaign, jobID); err != nil {
					return sent, failed, err
				}
				guardMu.Lock()
				statusCheckedAt = time.Time{}
				guardMu.Unlock()
			}
			sd, fd, fatalErr := s.processBatchTarget(ctx, ctx, campaign, t, jobID, scope, touchJobIfDue)
			sent, failed = sent+sd, failed+fd
			if sd > 0 || fd > 0 {
				attempted++
			}
			if fatalErr != nil {
				return sent, failed, fatalErr
			}
		}
		return sent, failed, nil
	}

	if err := checkCanContinue(ctx); err != nil {
		return 0, 0, err
	}
	batchCtx, cancelBatch := context.WithCancel(ctx)
	defer cancelBatch()

	var (
		sentTotal, failedTotal, nextIdx atomic.Int64
		errMu                           sync.Mutex
		firstErr                        error
	)
	recordFatal := func(err error) {
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
		cancelBatch()
	}
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if err := checkCanContinue(batchCtx); err != nil {
					if batchCtx.Err() == nil || ctx.Err() != nil {
						recordFatal(err)
					}
					return
				}
				idx := int(nextIdx.Add(1) - 1)
				if idx >= len(targets) {
					return
				}
				sd, fd, fatalErr := s.processBatchTarget(batchCtx, ctx, campaign, targets[idx], jobID, scope, touchJobIfDue)
				sentTotal.Add(int64(sd))
				failedTotal.Add(int64(fd))
				if fatalErr != nil {
					if batchCtx.Err() == nil || ctx.Err() != nil || !errors.Is(fatalErr, context.Canceled) {
						recordFatal(fatalErr)
					}
					return
				}
			}
		}()
	}
	wg.Wait()
	return int(sentTotal.Load()), int(failedTotal.Load()), firstErr
}

func (s *Service) batchWorkerCount(ctx context.Context, campaign store.Campaign, nTargets int, scope *sendScope) int {
	if nTargets <= 1 {
		return 1
	}
	_, maxDelay := PerEmailIntervalRange(campaign)
	now := util.Now()
	if campaign.SMTPPoolID == "" {
		if maxDelay > 0 || scope == nil || campaign.SMTPAccountID == "" {
			return 1
		}
		scope.mu.RLock()
		ac, ok := scope.accounts[campaign.SMTPAccountID]
		scope.mu.RUnlock()
		if !ok || ac.account.EffectiveWarmupCap(now) > 0 {
			return 1
		}
		return min(batchSendConcurrency, nTargets)
	}
	sp, err := s.cachedSenderPool(ctx, campaign, scope)
	if err != nil || sp == nil {
		return 1
	}
	for _, m := range sp.pool.Members {
		if m.DailyCap > 0 {
			if ok, rem := s.senderHealth.Available(m, now); !ok || rem < nTargets {
				return 1
			}
		}
	}
	if maxDelay > 0 && len(sp.pool.Members) < 2 {
		return 1
	}
	return min(batchSendConcurrency, nTargets)
}

func (s *Service) processBatchTarget(
	claimCtx, sendCtx context.Context, campaign store.Campaign, t store.CampaignTarget,
	jobID string, scope *sendScope, touchJobIfDue func(context.Context),
) (int, int, error) {
	if err := claimCtx.Err(); err != nil {
		return 0, 0, err
	}
	noHealthy := fmt.Errorf("%w: 池内全部发件邮箱暂不可用（熔断或达每日上限），批次已暂停", ErrNoHealthySender)
	release := func() { _ = s.store.ReleaseTargetClaim(context.WithoutCancel(sendCtx), t.ID, jobID) }

	if claimed, claimErr := s.store.ClaimTargetSend(claimCtx, t.ID, jobID); claimErr != nil || !claimed {
		return 0, 0, claimErr
	}
	touchJobIfDue(sendCtx)

	if campaign.SMTPPoolID != "" {
		accountID, _, rerr := s.resolveSenderForTarget(claimCtx, campaign, t, scope)
		if errors.Is(rerr, ErrNoHealthySender) {
			release()
			return 0, 0, noHealthy
		}
		if rerr != nil {
			release()
			return 0, 0, rerr
		}
		aerr := s.senderHealth.AcquireSlotWithTick(claimCtx, accountID, PerEmailIntervalForCampaign(campaign), func() error {
			touchJobIfDue(sendCtx)
			return s.EnsureSendCanContinue(claimCtx, campaign.ID, jobID)
		})
		if aerr != nil {
			release()
			return 0, 0, aerr
		}
		touchJobIfDue(sendCtx)
		if cerr := s.EnsureSendCanContinue(claimCtx, campaign.ID, jobID); cerr != nil {
			release()
			return 0, 0, cerr
		}
	}

	var (
		sendResult EmailSendResult
		err        error
		reuse      *EmailSendResult
	)
	for attempt := 0; attempt < 2; attempt++ {
		sendResult, err = s.sendOneEmail(sendCtx, campaign, t, scope, reuse)
		if errors.Is(err, ErrNoHealthySender) {
			release()
			return 0, 0, noHealthy
		}
		var pre *mailer.PreDataError
		if attempt > 0 || err == nil || errors.Is(err, ErrTargetRemoved) || !errors.As(err, &pre) {
			break
		}
		if serr := sleepCtx(claimCtx, preDataRetryBackoff); serr != nil {
			release()
			return 0, 0, serr
		}
		if campaign.SMTPPoolID != "" && scope != nil {
			scope.mu.Lock()
			delete(scope.senderByTarget, t.ID)
			if sendResult.SMTPAccountID != "" {
				scope.retryExcludeByTarget[t.ID] = sendResult.SMTPAccountID
			}
			scope.mu.Unlock()
		}
		_ = s.store.TouchTargetClaim(sendCtx, t.ID, jobID)
		prev := sendResult
		reuse = &prev
	}

	outcome := buildTargetOutcome(campaign.ID, t, jobID, "send", "发送成功", sendResult, err)
	persistCtx, cancelPersist := context.WithTimeout(context.WithoutCancel(sendCtx), 10*time.Second)
	defer cancelPersist()
	recorded, recordErr := s.store.RecordTargetOutcome(persistCtx, outcome)
	if recordErr != nil {
		logutil.Errorf("RecordTargetOutcome campaign=%s target=%s: %v", campaign.ID, t.ID, recordErr)
		return 0, 1, nil
	}
	if !recorded {
		return 0, 0, nil
	}
	if outcome.Status == domaincampaign.SendSent {
		return 1, 0, nil
	}
	return 0, 1, nil
}

func (s *Service) EnsureSendCanContinue(ctx context.Context, campaignID, jobID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if jobID != "" && s.SendJobWasCancelled(ctx, jobID) {
		return ErrSendStopped
	}
	if status, err := s.store.GetCampaignStatus(ctx, campaignID); err != nil {
		return err
	} else if status != string(store.StatusRunning) {
		return ErrSendStopped
	}
	return nil
}

func (s *Service) SendJobWasCancelled(ctx context.Context, jobID string) bool {
	if jobID == "" {
		return false
	}
	job, err := s.store.GetCampaignSendJob(ctx, jobID)
	return err == nil && job.Status == string(store.JobCancelled)
}
