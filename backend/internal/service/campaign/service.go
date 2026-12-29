package campaign

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	"phishguard/internal/geoip"
	"phishguard/internal/payload/build"
	"phishguard/internal/service/events"
	"phishguard/internal/service/mailer"
	"phishguard/internal/service/notification"
	"phishguard/internal/store"
	"phishguard/internal/util"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
)

var (
	ErrInvalidCampaignTransition = errors.New("invalid campaign status transition")
	ErrCampaignEnded             = errors.New("campaign already ended, cannot send")
	ErrResumeUncoveredTargets    = errors.New("resume blocked: pending targets are not covered by the batch schedule")
)

type (
	SecretDecryptor     func(value, label string) (string, error)
	SecretCipher        func(value, label string) (string, error)
	TokenRevocationHook func(campaignID string, targetIDs []string)
	SiteStatusChecker   interface{ IsRunning(id string) bool }
	geoIPStatusProvider interface {
		Status() geoip.Status
		Lookup(ip string) geoip.Location
	}
)

type MetricsRecorder interface {
	RecordJobProcessed()
	RecordEmails(sent, failed int)
	RecordLoopRun(err error)
}

type PayloadBuildService interface {
	Build(ctx context.Context, req build.BuildRequest) (*build.BuildResult, error)
	ResolveBuild(ctx context.Context, req build.BuildRequest) (*build.ResolvedBuild, error)
	CheckResolved(ctx context.Context, rb *build.ResolvedBuild) error
}

type PrecheckStore interface {
	GetCampaign(ctx context.Context, id string) (store.Campaign, error)
	ListCampaignSenderRoutes(ctx context.Context, campaignID string) ([]store.CampaignSenderRoute, error)
	GetSMTPAccount(ctx context.Context, id string) (store.SMTPAccount, error)
	GetSmtpPool(ctx context.Context, id string) (store.SmtpPool, error)
	GetEmailTemplate(ctx context.Context, id string) (store.EmailTemplate, error)
	GetSiteService(ctx context.Context, id string) (store.SiteService, error)
	CountActiveTargets(ctx context.Context, campaignID string) (int, error)
	CountPendingTargets(ctx context.Context, campaignID string) (int, error)
	ListTargetDomains(ctx context.Context, campaignID string) ([]string, error)
}

type ReportStore interface {
	GetCampaign(ctx context.Context, id string) (store.Campaign, error)
	GetCampaignFunnel(ctx context.Context, campaignID string) (store.CampaignFunnel, error)
	ListTargetsByIDs(ctx context.Context, campaignID string, ids []string) ([]store.CampaignTarget, error)
	CountDirectLinkTargets(ctx context.Context, campaignID string) (int, error)
	GetCampaignOrgUnitStats(ctx context.Context, campaignID string) ([]store.OrgUnitStat, error)
	GetCampaignLinkStats(ctx context.Context, campaignID string) ([]store.PageLinkStat, error)
	GetLabelClickCounts(ctx context.Context, campaignID string) (map[string]map[string]int, error)
	CampaignEventExtents(ctx context.Context, campaignID string) (map[string]store.EventExtent, error)
	CampaignFirstTouchByDay(ctx context.Context, campaignID string) ([]store.StageDayCount, error)
	CountDropEventsByKind(ctx context.Context, campaignID string) (map[string]int, error)
	ListCampaignEventsByType(ctx context.Context, campaignID, eventType string, page, pageSize int) ([]store.CampaignEvent, int, error)
	PreviousCompletedCampaign(ctx context.Context, campaignID string, createdAt doctime.Instant) (store.Campaign, error)
	GetWorkspaceFunnel(ctx context.Context) (store.CampaignFunnel, error)
}

type ArchiveRepository interface {
	ReportStore
	store.ReadTxRunner
	GetCampaignArchive(ctx context.Context, id string) (store.CampaignArchive, error)
	CampaignEvidencePayloadIDs(ctx context.Context, id string) ([]string, error)
	FilterUnreferencedPayloadIDs(ctx context.Context, payloadIDs []string) ([]string, error)
	StreamCampaignTables(ctx context.Context, id string, fn func(table string, columns []string, next store.ArchiveRowIter) error) error
	CompleteCampaignArchive(ctx context.Context, id string, at doctime.Instant, file string, size int64, summary string, expected map[string]int) (map[string]int, error)
	RestoreCampaignDataStream(ctx context.Context, id string, fn func(restore func(table string, columns []string, next store.ArchiveRowIter) error) error) error
	CampaignEvidenceRelPaths(ctx context.Context, campaignID string) ([]string, error)
	EmptyOrphanEvidenceBlobs(ctx context.Context) ([]string, error)
	IsEvidenceBlobReferenced(ctx context.Context, relPath string) (bool, error)
	Vacuum(ctx context.Context) error
}

type CampaignRepository interface {
	PrecheckStore
	store.TxRunner
	GetCampaignStatus(ctx context.Context, id string) (string, error)
	ListCampaigns(ctx context.Context, search string, status string, page, pageSize int) ([]store.Campaign, int, error)
	CreateCampaign(ctx context.Context, c store.Campaign) (store.Campaign, error)
	UpdateCampaign(ctx context.Context, c store.Campaign) (store.Campaign, error)
	ClearCampaignSchedule(ctx context.Context, id string) error
	BumpCampaignScheduleVersion(ctx context.Context, id string) (int, error)
	CloneCampaign(ctx context.Context, id string) (store.Campaign, error)
	SetCampaignStatus(ctx context.Context, id, status string) error
	SetCampaignStatusIfCurrent(ctx context.Context, id, expected, status string) (bool, error)
	DeleteCampaign(ctx context.Context, id string) error
	UnitPathByID(ctx context.Context, id string) (string, bool, error)
	GetAttachment(ctx context.Context, id string) (store.Attachment, error)
	CreateTrackingToken(ctx context.Context, t store.TrackingToken) (store.TrackingToken, error)
	CreateDistributionTokens(ctx context.Context, tokens []store.TrackingToken, markSent bool) error
	MarkTargetsDeliveredExternally(ctx context.Context, campaignID string, targetIDs []string) error
	GetLatestActiveClickTokens(ctx context.Context, campaignID string, targetIDs []string) ([]store.TrackingToken, error)
	WriteCampaignEvent(ctx context.Context, e store.CampaignEvent) error
	ListDueCampaignIDs(ctx context.Context, now doctime.Instant, limit int) ([]string, error)
	ListDueCampaignSendJobsForCampaign(ctx context.Context, campaignID string, now doctime.Instant, limit int) ([]store.CampaignSendJob, error)
	ListCampaignSendJobs(ctx context.Context, campaignID string, page, pageSize int) ([]store.CampaignSendJob, int, error)
	ListSucceededBatchNumbers(ctx context.Context, campaignID string, version int) ([]int, error)
	CarryForwardSucceededBatchJobs(ctx context.Context, campaignID string, fromVersion, toVersion int, batchNos []int) error
	GetCampaignSendJob(ctx context.Context, id string) (store.CampaignSendJob, error)
	CreateCampaignSendJob(ctx context.Context, j store.CampaignSendJob) (store.CampaignSendJob, error)
	ClaimCampaignSendJob(ctx context.Context, id string) (bool, error)
	TouchCampaignSendJob(ctx context.Context, id string) error
	CompleteCampaignSendJob(ctx context.Context, id string, sent, failed int) (bool, error)
	FailCampaignSendJob(ctx context.Context, id, message string) error
	FailCampaignSendJobWithCounts(ctx context.Context, id, message string, sent, failed int) error
	RecordCampaignSendJobCounts(ctx context.Context, id string, sent, failed int) error
	RequeueCampaignSendJob(ctx context.Context, id string, sent, failed int) error
	CancelPendingCampaignSendJobs(ctx context.Context, campaignID string) error
	CountCampaignSendJobs(ctx context.Context, campaignID string) (int, error)
	CountAllCampaignSendJobs(ctx context.Context, campaignID string) (int, error)
	NextPendingCampaignSendJobTime(ctx context.Context) (doctime.Instant, bool, error)
	ListInterruptedCampaignIDs(ctx context.Context) ([]string, error)
	ListAbandonedCampaignSendJobs(ctx context.Context, minAge time.Duration) ([]store.CampaignSendJob, error)
	ListTargets(ctx context.Context, campaignID string, page, pageSize int) ([]store.CampaignTarget, int, error)
	ListPendingTargets(ctx context.Context, campaignID string, limit int) ([]store.CampaignTarget, error)
	ListPendingOrgUnitIDs(ctx context.Context, campaignID string) ([]string, error)
	ListPendingTargetsByOrgUnits(ctx context.Context, campaignID string, orgUnitIDs []string, limit int) ([]store.CampaignTarget, error)
	ListTargetsByIDs(ctx context.Context, campaignID string, ids []string) ([]store.CampaignTarget, error)
	GetTarget(ctx context.Context, campaignID, targetID string) (store.CampaignTarget, error)
	RemoveTargets(ctx context.Context, campaignID string, targetIDs []string) (int, error)
	RevokeTargetLinks(ctx context.Context, campaignID string, targetIDs []string) (int64, error)
	ClaimTargetSend(ctx context.Context, targetID, jobID string) (bool, error)
	ClaimManualResend(ctx context.Context, targetID, jobID string) (bool, error)
	ReleaseTargetClaim(ctx context.Context, targetID, jobID string) error
	RecordTargetOutcome(ctx context.Context, in store.CampaignTargetOutcome) (recorded bool, err error)
	TouchTargetClaim(ctx context.Context, targetID, jobID string) error
	ResetFailedTargets(ctx context.Context, campaignID string) (int, error)
	ListFailedTargetIDs(ctx context.Context, campaignID string) ([]string, error)
	ReconcileClaimedTargets(ctx context.Context, message string) (int, error)
	ReapAbandonedTargetClaims(ctx context.Context, minAge time.Duration, message string) (int, error)
	ListCanarySessionHashes(ctx context.Context, campaignID string) ([]string, error)
	CountSentTodayBySMTPAccount(ctx context.Context, since doctime.Instant) (map[string]int, error)
	IsEmailBounced(ctx context.Context, email string) (bool, string, error)
	ListBouncedEmails(ctx context.Context, emails []string) (map[string]string, error)
	RecordEmailBounce(ctx context.Context, b store.EmailBounce) (store.EmailBounce, error)
	GetScenario(ctx context.Context, id string) (store.Scenario, error)
	GetScenarioPage(ctx context.Context, id string) (store.ScenarioPage, error)
	ListScenarioPages(ctx context.Context, scenarioID string) ([]store.ScenarioPage, int, error)
	GetScenarioPublishedSnapshot(ctx context.Context, scenarioID string) (store.ScenarioPublishedSnapshot, error)
}

type Service struct {
	store                                                 CampaignRepository
	siteRunner                                            SiteStatusChecker
	decryptSecret                                         SecretDecryptor
	secretCipher                                          SecretCipher
	wakeCh                                                chan struct{}
	metrics                                               MetricsRecorder
	broker                                                *events.Broker
	attachmentDir, siteAssetsDir, archiveDir, evidenceDir string
	archiveRepo                                           ArchiveRepository
	bundleRepo                                            BundleRepository
	canaryRepo                                            CanaryRepository
	payloadBuildSvc                                       PayloadBuildService
	notifier                                              notification.Notifier
	geoIP                                                 geoIPStatusProvider
	senderHealth                                          *SenderHealth
	relayPool                                             *mailer.RelayPool
	tokenRevoked                                          TokenRevocationHook
	canaryClearHook                                       func(campaignID string, sessionHashes []string)
	campaignSiteInvalidated                               func(campaignID string)
	evidenceBlobLocks                                     *util.KeyedLock
	dispatchMu, sweepMu                                   sync.Mutex
	workers                                               map[string]*campaignWorker
	workersFull                                           bool
	workerWG                                              sync.WaitGroup
	lastClaimSweep                                        time.Time
}

func New(st CampaignRepository, runner SiteStatusChecker, decrypt SecretDecryptor, broker *events.Broker) *Service {
	svc := &Service{
		senderHealth: NewSenderHealth(), relayPool: mailer.NewRelayPool(), store: st, siteRunner: runner, decryptSecret: decrypt,
		broker: broker, wakeCh: make(chan struct{}, 1), workers: map[string]*campaignWorker{},
	}
	svc.archiveRepo, _ = st.(ArchiveRepository)
	svc.bundleRepo, _ = st.(BundleRepository)
	svc.canaryRepo, _ = st.(CanaryRepository)
	return svc
}

func (s *Service) Close() {
	if s == nil {
		return
	}
	if s.relayPool != nil {
		s.relayPool.Close()
	}
}

func (s *Service) EvictRelayAccount(accountID string) {
	if s != nil && s.relayPool != nil {
		s.relayPool.Evict(accountID)
	}
}

func (s *Service) SetBuildService(svc PayloadBuildService)         { s.payloadBuildSvc = svc }
func (s *Service) SetSecretCipher(c SecretCipher)                  { s.secretCipher = c }
func (s *Service) SetNotifier(n notification.Notifier)             { s.notifier = n }
func (s *Service) SetTokenRevocationHook(fn TokenRevocationHook)   { s.tokenRevoked = fn }
func (s *Service) SetCanaryClearHook(fn func(string, []string))    { s.canaryClearHook = fn }
func (s *Service) SetCampaignSiteInvalidationHook(fn func(string)) { s.campaignSiteInvalidated = fn }
func (s *Service) SetAttachmentDir(dir string)                     { s.attachmentDir = dir }
func (s *Service) SetSiteAssetsDir(dir string)                     { s.siteAssetsDir = dir }
func (s *Service) SetArchiveDirs(archiveDir, evidenceDir string) {
	s.archiveDir, s.evidenceDir = archiveDir, evidenceDir
}
func (s *Service) SetEvidenceBlobLocks(locks *util.KeyedLock) { s.evidenceBlobLocks = locks }
func (s *Service) SetMetrics(m MetricsRecorder) { s.metrics = m }
func (s *Service) SetGeoIP(g *geoip.Service) {
	if g == nil {
		s.geoIP = nil
		return
	}
	s.geoIP = g
}

func CanTransitionCampaign(from, to string) bool {
	return domaincampaign.CampaignStatus(from).CanTransitionTo(domaincampaign.CampaignStatus(to))
}

func (s *Service) runInTx(ctx context.Context, fn func(context.Context) error) error {
	if s == nil || s.store == nil {
		return fn(ctx)
	}
	return s.store.RunInTx(ctx, fn)
}

func (s *Service) createImmediateJob(ctx context.Context, c store.Campaign) (store.CampaignSendJob, error) {
	return s.store.CreateCampaignSendJob(ctx, store.CampaignSendJob{
		CampaignID: c.ID, Kind: string(store.JobImmediate), BatchSize: BatchSizeForCampaign(c),
		RunAt: doctime.Now(), ScheduleVersion: c.ScheduleVersion,
	})
}

func syncCampaignScheduleStatus(c *store.Campaign) {
	if c != nil && (c.Status == "" || (c.Status == string(store.StatusScheduled) && !c.ScheduledAt.Valid() && c.BatchSchedule == "")) {
		c.Status = string(store.StatusDraft)
	}
}

func (s *Service) CreateCampaign(ctx context.Context, c store.Campaign) (store.Campaign, error) {
	var created store.Campaign
	err := s.runInTx(ctx, func(txCtx context.Context) error {
		syncCampaignScheduleStatus(&c)
		var err error
		if created, err = s.store.CreateCampaign(txCtx, c); err != nil {
			return err
		}
		return s.replaceCampaignSendJobs(txCtx, created)
	})
	return created, err
}

func sameBatchEntry(a, b store.BatchEntry) bool {
	return a.ScheduledAt == b.ScheduledAt && a.BatchSize == b.BatchSize && slices.Equal(a.TargetIDs, b.TargetIDs)
}

func (s *Service) UpdateCampaign(ctx context.Context, c store.Campaign, replaceJobs bool) (store.Campaign, error) {
	if replaceJobs {
		s.cancelCampaignWorker(c.ID)
	}
	var updated store.Campaign
	err := s.runInTx(ctx, func(txCtx context.Context) error {
		syncCampaignScheduleStatus(&c)
		var skipBatchNos map[int]bool
		var prevScheduleVersion int
		if replaceJobs {
			before, berr := s.store.GetCampaign(txCtx, c.ID)
			if berr == nil {
				prevScheduleVersion = before.ScheduleVersion
			}
			if berr == nil && before.BatchSchedule != "" && c.BatchSchedule != "" {
				if prevSucceeded, serr := s.store.ListSucceededBatchNumbers(txCtx, c.ID, before.ScheduleVersion); serr == nil && len(prevSucceeded) > 0 {
					oldEntries, oerr := domaincampaign.ParseBatchSchedule(before.BatchSchedule)
					newEntries, nerr := domaincampaign.ParseBatchSchedule(c.BatchSchedule)
					if oerr == nil && nerr == nil {
						skipBatchNos = make(map[int]bool, len(prevSucceeded))
						for _, batchNo := range prevSucceeded {
							idx := batchNo - 1
							if idx >= 0 && idx < len(oldEntries) && idx < len(newEntries) && sameBatchEntry(oldEntries[idx], newEntries[idx]) {
								skipBatchNos[batchNo] = true
							}
						}
					}
				}
			}
			v, err := s.store.BumpCampaignScheduleVersion(txCtx, c.ID)
			if err != nil {
				return err
			}
			c.ScheduleVersion = v
			if len(skipBatchNos) > 0 {
				carry := make([]int, 0, len(skipBatchNos))
				for bn := range skipBatchNos {
					carry = append(carry, bn)
				}
				if cerr := s.store.CarryForwardSucceededBatchJobs(txCtx, c.ID, prevScheduleVersion, v, carry); cerr != nil {
					return cerr
				}
			}
		}
		var err error
		if updated, err = s.store.UpdateCampaign(txCtx, c); err != nil {
			return err
		}
		if replaceJobs {
			return s.replaceCampaignSendJobsSkipping(txCtx, updated, skipBatchNos)
		}
		return nil
	})
	if err == nil {
		if replaceJobs {
			s.cancelCampaignWorker(updated.ID)
			s.WakeScheduler()
		}
		if s.campaignSiteInvalidated != nil {
			s.campaignSiteInvalidated(updated.ID)
		}
	}
	return updated, err
}

func (s *Service) SetCampaignStatusAndSyncJobs(ctx context.Context, id, status string) (store.Campaign, error) {
	var campaign store.Campaign
	err := s.runInTx(ctx, func(txCtx context.Context) error {
		prev, err := s.store.GetCampaign(txCtx, id)
		if err != nil {
			return err
		}
		eff := status
		if prev.Status == string(store.StatusDraft) && status == string(store.StatusRunning) && (prev.ScheduledAt.Valid() || prev.BatchSchedule != "") {
			eff = string(store.StatusScheduled)
		}
		if !CanTransitionCampaign(prev.Status, eff) {
			return fmt.Errorf("%w: %s -> %s", ErrInvalidCampaignTransition, prev.Status, eff)
		}
		if err := s.store.SetCampaignStatus(txCtx, id, eff); err != nil {
			return err
		}
		if campaign, err = s.store.GetCampaign(txCtx, id); err != nil {
			return err
		}
		switch eff {
		case string(store.StatusPaused), string(store.StatusCompleted), string(store.StatusCancelled):
			return s.store.CancelPendingCampaignSendJobs(txCtx, id)
		case string(store.StatusScheduled):
			return s.replaceCampaignSendJobs(txCtx, campaign)
		case string(store.StatusRunning):
			if prev.Status == string(store.StatusPaused) {
				return s.resumeCampaignSendJobs(txCtx, campaign)
			}
			return s.ensureCampaignSendJobs(txCtx, campaign, !campaign.ScheduledAt.Valid() && campaign.BatchSchedule == "")
		default:
			return nil
		}
	})
	if err == nil {
		if campaign.Status == string(store.StatusPaused) || campaign.Status == string(store.StatusCompleted) || campaign.Status == string(store.StatusCancelled) {
			s.cancelCampaignWorker(campaign.ID)
		}
		if s.campaignSiteInvalidated != nil {
			s.campaignSiteInvalidated(campaign.ID)
		}
	}
	if err == nil && status == string(store.StatusCompleted) {
		s.notifyCampaign(context.Background(), notification.LevelInfo, notification.TypeCampaignCompleted, "notification.completed_title", "notification.completed_body", campaign)
	}
	return campaign, err
}

func (s *Service) resumeCampaignSendJobs(ctx context.Context, campaign store.Campaign) error {
	if err := s.store.CancelPendingCampaignSendJobs(ctx, campaign.ID); err != nil {
		return err
	}
	if pending, err := s.store.CountPendingTargets(ctx, campaign.ID); err != nil || pending == 0 {
		return err
	} else if campaign.BatchSchedule != "" || campaign.ScheduledAt.Valid() {
		if err := s.ensureCampaignSendJobsMode(ctx, campaign, true, true); err != nil {
			return err
		}
		if armed, err := s.store.CountCampaignSendJobs(ctx, campaign.ID); err != nil || armed > 0 {
			return err
		}
		if campaign.BatchSchedule != "" {
			return fmt.Errorf("%w: %d 个目标未排入批次计划", ErrResumeUncoveredTargets, pending)
		}
	}
	_, err := s.createImmediateJob(ctx, campaign)
	return err
}

func (s *Service) RevokeTargetLinks(ctx context.Context, campaignID string, targetIDs []string) (int64, error) {
	revoked, err := s.store.RevokeTargetLinks(ctx, campaignID, targetIDs)
	if err == nil && s.tokenRevoked != nil && len(targetIDs) > 0 {
		s.tokenRevoked(campaignID, targetIDs)
	}
	return revoked, err
}

func (s *Service) RemoveTargets(ctx context.Context, campaignID string, targetIDs []string) (int, error) {
	removed, err := s.store.RemoveTargets(ctx, campaignID, targetIDs)
	if err == nil && removed > 0 && s.tokenRevoked != nil {
		s.tokenRevoked(campaignID, targetIDs)
	}
	return removed, err
}

func (s *Service) DeleteCampaign(ctx context.Context, id string) (string, error) {
	s.cancelCampaignWorker(id)
	archivePath := s.ArchiveFileForDelete(ctx, id)
	targets, _, err := s.store.ListTargets(ctx, id, 0, 0)
	if err != nil {
		return "", err
	}
	canaryHashes, _ := s.store.ListCanarySessionHashes(ctx, id)
	var payloadIDs []string
	if s.archiveRepo != nil {
		payloadIDs, _ = s.archiveRepo.CampaignEvidencePayloadIDs(ctx, id)
	}
	if err := s.store.DeleteCampaign(ctx, id); err != nil {
		return "", err
	}
	removeEvidencePayloadDirs(s.evidenceDir, payloadIDs)
	s.cleanupOrphanEvidenceFiles(ctx)
	if s.tokenRevoked != nil && len(targets) > 0 {
		s.tokenRevoked(id, targetIDsOf(targets))
	}
	if s.canaryClearHook != nil {
		s.canaryClearHook(id, canaryHashes)
	}
	if s.campaignSiteInvalidated != nil {
		s.campaignSiteInvalidated(id)
	}
	return archivePath, nil
}

func targetIDsOf(targets []store.CampaignTarget) []string {
	ids := make([]string, len(targets))
	for i, t := range targets {
		ids[i] = t.ID
	}
	return ids
}

func (s *Service) publishProgress(campaignID string) {
	for _, topic := range []string{events.CampaignTopic(campaignID), events.TopicDashboard} {
		s.broker.Publish(events.Event{Topic: topic, Type: events.TypeCampaignProgress, CampaignID: campaignID})
	}
}

func (s *Service) notifyCampaign(ctx context.Context, level, typ string, titleKey, bodyKey msg.Key, c store.Campaign) {
	if s.notifier != nil {
		s.notifier.Notify(ctx, notification.Input{
			Level: level, Type: typ, Link: "/campaigns/" + c.ID, CampaignID: c.ID,
			Title: i18n.Render(i18n.ZH, msg.M(titleKey, msg.Params{"name": c.Name})),
			Body:  i18n.Render(i18n.ZH, msg.M(bodyKey, nil)),
		})
	}
}

func (s *Service) WakeScheduler() {
	if s != nil {
		select {
		case s.wakeCh <- struct{}{}:
		default:
		}
	}
}

func (s *Service) SchedWake() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.wakeCh
}

func (s *Service) BuildPrecheck(ctx context.Context, campaignID string) (PrecheckResult, error) {
	result, loaded, err := buildPrecheckCore(ctx, s.store, s.siteRunner, campaignID)
	if err != nil {
		return result, err
	}
	s.extendDeliveryPrecheck(ctx, loaded, &result)
	result.RefreshError(ctx)
	return result, nil
}

func (s *Service) decrypt(value, label string) (string, error) {
	if s == nil || s.decryptSecret == nil {
		return "", fmt.Errorf("decrypt: secret decryptor not available")
	}
	return s.decryptSecret(value, label)
}
