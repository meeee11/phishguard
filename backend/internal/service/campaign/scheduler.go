package campaign

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime/debug"
	"sync"
	"time"

	"fishtool/internal/doctime"
	domaincampaign "fishtool/internal/domain/campaign"
	"fishtool/internal/logutil"
	"fishtool/internal/store"
	"fishtool/internal/util"
)

const (
	defaultSendBatchSize       = 50
	defaultSendIntervalSeconds = 60
	sendLeaseTimeout           = 15 * time.Minute
	claimSweepInterval         = 5 * time.Minute
	maxCampaignWorkers         = 8
	maxJobsPerDrain            = 25
	batchSendConcurrency       = 8
)

var (
	schedulerStartGrace      = 10 * time.Second
	ErrSendStopped           = errors.New("send stopped")
	preDataRetryBackoff      = 2 * time.Second
	batchCancelCheckInterval = 500 * time.Millisecond
)

type SchedulerStats struct {
	Running       bool      `json:"running"`
	StartedAt     time.Time `json:"started_at,omitempty"`
	JobsProcessed int64     `json:"jobs_processed"`
	EmailsSent    int64     `json:"emails_sent"`
	EmailsFailed  int64     `json:"emails_failed"`
	LastRunAt     time.Time `json:"last_run_at,omitempty"`
	LastRunError  string    `json:"last_run_error,omitempty"`
}

type Scheduler struct {
	svc             *Service
	stats           SchedulerStats
	mu              sync.RWMutex
	ctx             context.Context
	cancel          context.CancelFunc
	done, stoppedCh chan struct{}
	launched        bool
}

func NewScheduler(svc *Service) *Scheduler { return &Scheduler{svc: svc, done: make(chan struct{})} }

func waitChanOrTimeout(ch <-chan struct{}, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ch:
		return true
	case <-timer.C:
		return false
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (sch *Scheduler) Start() {
	sch.mu.Lock()
	if sch.ctx != nil {
		sch.mu.Unlock()
		return
	}
	prev, waitForPrev := sch.done, sch.launched
	sch.mu.Unlock()
	if waitForPrev && !waitChanOrTimeout(prev, schedulerStartGrace) {
		logutil.Errorf("scheduler: previous loop still running after %v; refusing to start a second one", schedulerStartGrace)
		return
	}
	sch.mu.Lock()
	defer sch.mu.Unlock()
	if sch.ctx != nil {
		return
	}
	done, stoppedCh := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	sch.done, sch.stoppedCh, sch.launched, sch.ctx, sch.cancel = done, stoppedCh, true, ctx, cancel
	sch.stats.Running, sch.stats.StartedAt = true, time.Now()
	logutil.Infof("scheduler: started")
	go func() { defer close(done); sch.svc.RunScheduler(ctx) }()
}

func (sch *Scheduler) Stop(timeout time.Duration) {
	sch.mu.Lock()
	if sch.cancel == nil {
		waitCh := sch.stoppedCh
		sch.mu.Unlock()
		if waitCh != nil && !waitChanOrTimeout(waitCh, timeout) {
			logutil.Warnf("scheduler: concurrent stop timed out waiting after %v", timeout)
		}
		return
	}
	cancel, done, stoppedCh := sch.cancel, sch.done, sch.stoppedCh
	sch.cancel, sch.ctx = nil, nil
	sch.mu.Unlock()
	defer func() {
		if stoppedCh != nil {
			close(stoppedCh)
		}
	}()
	cancel()
	started := time.Now()
	if waitChanOrTimeout(done, timeout) {
		logutil.Infof("scheduler: stopped")
	} else {
		logutil.Warnf("scheduler: stop timed out after %v", timeout)
	}
	if sch.svc != nil {
		sch.svc.StopWorkers(max(500*time.Millisecond, timeout-time.Since(started)))
	}
	sch.mu.Lock()
	if sch.ctx == nil {
		sch.stats.Running = false
	}
	sch.mu.Unlock()
}

func (sch *Scheduler) Stats() SchedulerStats {
	sch.mu.RLock()
	defer sch.mu.RUnlock()
	return sch.stats
}
func (sch *Scheduler) RecordJobProcessed() {
	sch.mu.Lock()
	sch.stats.JobsProcessed++
	sch.mu.Unlock()
}
func (sch *Scheduler) RecordEmails(sent, failed int) {
	sch.mu.Lock()
	sch.stats.EmailsSent += int64(sent)
	sch.stats.EmailsFailed += int64(failed)
	sch.mu.Unlock()
}
func (sch *Scheduler) RecordLoopRun(err error) {
	sch.mu.Lock()
	sch.stats.LastRunAt, sch.stats.LastRunError = time.Now(), ""
	if err != nil {
		sch.stats.LastRunError = err.Error()
	}
	sch.mu.Unlock()
}

func BatchSizeForCampaign(c store.Campaign) int {
	if c.SendBatchSize > 0 {
		return c.SendBatchSize
	}
	return defaultSendBatchSize
}

func IntervalForCampaign(c store.Campaign) int {
	if c.SendIntervalSeconds > 0 {
		return c.SendIntervalSeconds
	}
	return defaultSendIntervalSeconds
}

func PerEmailIntervalRange(c store.Campaign) (int, int) {
	minDelay := max(0, c.SendPerEmailIntervalSeconds)
	return minDelay, max(minDelay, c.SendPerEmailIntervalMaxSeconds)
}

func PerEmailIntervalForCampaign(c store.Campaign) time.Duration {
	minDelay, maxDelay := PerEmailIntervalRange(c)
	if maxDelay <= 0 {
		return 0
	}
	sec := minDelay
	if maxDelay > minDelay {
		sec += rand.IntN(maxDelay - minDelay + 1)
	}
	return time.Duration(sec) * time.Second
}

func (s *Service) waitPerEmailIntervalDuration(ctx context.Context, campaignID, jobID string, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	const sleepStep, touchEvery = 2 * time.Second, 5 * time.Second
	rem := delay
	lastTouch := time.Now()
	for rem > 0 {
		step := min(rem, sleepStep)
		if err := sleepCtx(ctx, step); err != nil {
			return err
		}
		rem -= step
		if jobID != "" && rem > 0 && s.store != nil && time.Since(lastTouch) >= touchEvery {
			_ = s.store.TouchCampaignSendJob(ctx, jobID)
			lastTouch = time.Now()
		}
		if err := s.EnsureSendCanContinue(ctx, campaignID, jobID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) RunScheduler(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	if err := s.runRecovered("bootstrap", func() error { return s.bootstrapSendJobs(ctx) }); err != nil {
		logutil.Errorf("scheduler: bootstrap send jobs: %v", err)
	}
	for {
		var dispatched int
		if err := s.runRecovered("loop pass", func() error {
			var derr error
			dispatched, derr = s.processDueSendJobs(ctx)
			s.recordLoopRun(derr)
			s.runSweepIfDue(ctx)
			return derr
		}); err == nil && dispatched > 0 {
			continue
		}
		sleepDuration := claimSweepInterval
		if next, ok, err := s.store.NextPendingCampaignSendJobTime(ctx); err != nil {
			logutil.Errorf("scheduler: next job lookup: %v", err)
			sleepDuration = time.Minute
			s.recordLoopRun(err)
		} else if ok {
			sleepDuration = min(sleepDuration, max(time.Second, time.Until(next.Time)))
		}
		timer := time.NewTimer(sleepDuration)
		select {
		case <-ctx.Done():
			timer.Stop()
			s.StopWorkers(5 * time.Second)
			return
		case <-timer.C:
		case <-s.SchedWake():
			timer.Stop()
		}
	}
}

func (s *Service) bootstrapSendJobs(ctx context.Context) error {
	if err := s.WarmupSenderDailyCaps(ctx); err != nil {
		logutil.Warnf("scheduler: warmup sender daily caps: %v", err)
	}
	if reconciled, err := s.store.ReconcileClaimedTargets(ctx, store.InterruptedSendMessage); err != nil {
		return err
	} else if reconciled > 0 {
		logutil.Warnf("scheduler: marked %d interrupted target sends as failed", reconciled)
	}
	if err := s.pauseInterruptedCampaigns(ctx); err != nil {
		return err
	}
	campaigns, _, err := s.store.ListCampaigns(ctx, "", "", 0, 0)
	if err != nil {
		return err
	}
	for _, c := range campaigns {
		if c.Status != string(domaincampaign.StatusRunning) && c.Status != string(domaincampaign.StatusScheduled) {
			continue
		}
		if c.Status == string(domaincampaign.StatusRunning) && c.BatchSchedule == "" && !c.ScheduledAt.Valid() {
			if pending, perr := s.store.CountPendingTargets(ctx, c.ID); perr != nil || pending == 0 {
				continue
			}
		}
		if err := s.ensureCampaignSendJobs(ctx, c, false); err != nil {
			logutil.Warnf("scheduler: ensure campaign %s jobs: %v", c.ID, err)
		}
	}
	return nil
}

func (s *Service) runRecovered(what string, fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%s panic: %v", what, r)
			logutil.Errorf("scheduler: %s\n%s", err, debug.Stack())
		}
	}()
	return fn()
}

func (s *Service) runSweepIfDue(ctx context.Context) {
	now := util.Now()
	s.sweepMu.Lock()
	due := s.lastClaimSweep.IsZero() || now.Sub(s.lastClaimSweep) >= claimSweepInterval
	if due {
		s.lastClaimSweep = now
	}
	s.sweepMu.Unlock()
	if !due || s == nil || s.store == nil {
		return
	}
	if reaped, err := s.store.ReapAbandonedTargetClaims(ctx, sendLeaseTimeout, store.InterruptedSendMessage); err != nil {
		logutil.Errorf("scheduler: reap abandoned target claims: %v", err)
	} else if reaped > 0 {
		logutil.Warnf("scheduler: reconciled %d abandoned target claim(s) as failed", reaped)
	}
	jobs, err := s.store.ListAbandonedCampaignSendJobs(ctx, sendLeaseTimeout)
	if err != nil {
		logutil.Errorf("scheduler: list abandoned send jobs: %v", err)
		return
	}
	for _, job := range jobs {
		if ctx.Err() != nil {
			return
		}
		if err := s.store.FailCampaignSendJob(ctx, job.ID, store.InterruptedSendMessage); err != nil {
			logutil.Errorf("scheduler: fail abandoned job %s: %v", job.ID, err)
			continue
		}
		s.pauseCampaignIfStalled(ctx, job.CampaignID, "发送作业长时间无进展，已自动暂停")
	}
}

func (s *Service) recordLoopRun(err error) {
	if s.metrics != nil {
		s.metrics.RecordLoopRun(err)
	}
}

func (s *Service) processDueSendJobs(ctx context.Context) (dispatched int, err error) {
	err = s.runRecovered("dispatch", func() error {
		now := doctime.Now()
		var campaignIDs []string
		if idLister, ok := s.store.(interface {
			ListDueCampaignIDs(context.Context, doctime.Instant, int) ([]string, error)
		}); ok {
			var lerr error
			campaignIDs, lerr = idLister.ListDueCampaignIDs(ctx, now, 50)
			if lerr != nil {
				logutil.Errorf("scheduler: list due campaign ids: %v", lerr)
				return lerr
			}
		} else {
			jobs, lerr := s.store.ListDueCampaignSendJobs(ctx, now, 50)
			if lerr != nil {
				logutil.Errorf("scheduler: list due send jobs: %v", lerr)
				return lerr
			}
			seen := make(map[string]bool, len(jobs))
			for _, job := range jobs {
				if !seen[job.CampaignID] {
					seen[job.CampaignID] = true
					campaignIDs = append(campaignIDs, job.CampaignID)
				}
			}
		}
		for _, cid := range campaignIDs {
			if ctx.Err() != nil {
				return nil
			}
			if s.kickCampaignForJobs(ctx, cid) {
				dispatched++
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return dispatched, nil
}

func (s *Service) runSendJobRecovered(ctx context.Context, jobID string) {
	defer func() {
		if rv := recover(); rv != nil {
			logutil.Errorf("scheduler: PANIC in send job %s: %v\n%s", jobID, rv, debug.Stack())
			msg := fmt.Sprintf("panic: %v", rv)
			_ = s.store.FailCampaignSendJob(ctx, jobID, msg)
			if job, err := s.store.GetCampaignSendJob(ctx, jobID); err == nil {
				s.pauseCampaignIfStalled(ctx, job.CampaignID, msg)
			}
		}
	}()
	s.RunSendJob(ctx, jobID)
}

type schedulerParentCtxKey struct{}

type campaignWorker struct {
	kick       chan struct{}
	cancel     context.CancelFunc
	canceled   bool
	reschedule bool
}

func (s *Service) cancelCampaignWorker(campaignID string) {
	if s == nil || campaignID == "" {
		return
	}
	s.dispatchMu.Lock()
	w := s.workers[campaignID]
	if w != nil {
		w.canceled = true
	}
	s.dispatchMu.Unlock()
	if w != nil && w.cancel != nil {
		w.cancel()
	}
}

func (s *Service) kickCampaignForJobs(ctx context.Context, campaignID string) bool {
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	if w, ok := s.workers[campaignID]; ok {
		if w.canceled {
			w.reschedule = true
			return false
		}
		select {
		case w.kick <- struct{}{}:
			return true
		default:
			return false
		}
	}
	if len(s.workers) >= maxCampaignWorkers {
		return false
	}
	rawWCtx, wCancel := context.WithCancel(ctx)
	wCtx := context.WithValue(rawWCtx, schedulerParentCtxKey{}, ctx)
	w := &campaignWorker{kick: make(chan struct{}, 1), cancel: wCancel}
	w.kick <- struct{}{}
	s.workers[campaignID] = w
	s.workerWG.Add(1)
	go s.campaignWorkerLoop(wCtx, campaignID, w)
	return true
}

func (s *Service) campaignWorkerLoop(ctx context.Context, campaignID string, w *campaignWorker) {
	defer s.workerWG.Done()
	defer w.cancel()
	unregister := func() bool {
		if s.workers[campaignID] == w {
			delete(s.workers, campaignID)
		}
		return w.reschedule
	}
	for {
		select {
		case <-ctx.Done():
			s.dispatchMu.Lock()
			needWake := unregister()
			s.dispatchMu.Unlock()
			if needWake {
				s.WakeScheduler()
			}
			return
		case <-w.kick:
		}
		for {
			for ran := 0; ran < maxJobsPerDrain && ctx.Err() == nil; ran++ {
				jobID, found := s.claimNextDueJobForCampaign(ctx, campaignID)
				if !found {
					break
				}
				s.runSendJobRecovered(ctx, jobID)
			}
			s.dispatchMu.Lock()
			if ctx.Err() != nil || w.canceled {
				needWake := unregister()
				s.dispatchMu.Unlock()
				if needWake {
					s.WakeScheduler()
				}
				return
			}
			select {
			case <-w.kick:
				s.dispatchMu.Unlock()
				continue
			default:
				needWake := unregister()
				s.dispatchMu.Unlock()
				if needWake {
					s.WakeScheduler()
				}
				return
			}
		}
	}
}

func (s *Service) claimNextDueJobForCampaign(ctx context.Context, campaignID string) (string, bool) {
	jobs, err := s.store.ListDueCampaignSendJobsForCampaign(ctx, campaignID, doctime.Now(), 50)
	if err != nil {
		logutil.Errorf("scheduler: list due send jobs for campaign %s: %v", campaignID, err)
		return "", false
	}
	for _, job := range jobs {
		if claimed, err := s.store.ClaimCampaignSendJob(ctx, job.ID); err == nil && claimed {
			return job.ID, true
		}
	}
	return "", false
}

func (s *Service) StopWorkers(timeout time.Duration) {
	if s == nil {
		return
	}
	done := make(chan struct{})
	go func() { s.workerWG.Wait(); close(done) }()
	if !waitChanOrTimeout(done, timeout) {
		logutil.Warnf("scheduler: %v elapsed waiting for campaign senders to stop", timeout)
	}
}
