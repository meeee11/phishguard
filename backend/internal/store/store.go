package store

import (
	"context"
	"time"

	"phishguard/internal/doctime"
	domainattachment "phishguard/internal/domain/attachment"
	domaincampaign "phishguard/internal/domain/campaign"
	domaindashboard "phishguard/internal/domain/dashboard"
	domainflow "phishguard/internal/domain/flow"
	domainkit "phishguard/internal/domain/kit"
	domainllm "phishguard/internal/domain/llm"
	domainmcp "phishguard/internal/domain/mcp"
	domainnotification "phishguard/internal/domain/notification"
	domainoperations "phishguard/internal/domain/operations"
	domainorg "phishguard/internal/domain/org"
	domainperson "phishguard/internal/domain/person"
	domainroster "phishguard/internal/domain/roster"
	domainsite "phishguard/internal/domain/site"
	domainsmtp "phishguard/internal/domain/smtp"
	domaintemplate "phishguard/internal/domain/template"
	domaintracking "phishguard/internal/domain/tracking"
	domainuser "phishguard/internal/domain/user"
	"phishguard/internal/payload/model"
)

type (
	User                      = domainuser.User
	Session                   = domainuser.Session
	AuditLog                  = domainuser.AuditLog
	AuditLogFilter            = domainuser.AuditLogFilter
	Attachment                = domainattachment.Attachment
	Campaign                  = domaincampaign.Campaign
	CampaignStatus            = domaincampaign.CampaignStatus
	Listener                  = model.Listener
	ProfileRecord             = model.ProfileRecord
	RuntimeHeader             = model.RuntimeHeader
	ResourceRevision          = model.ResourceRevision
	BuildRecipe               = model.BuildRecipe
	BuildRecord               = model.BuildRecord
	IssuedPayload             = model.IssuedPayload
	PayloadRun                = model.PayloadRun
	Observation               = model.Observation
	Host                      = model.Host
	HostPayloadLink           = model.HostPayloadLink
	Evidence                  = model.Evidence
	HostQuery                 = model.HostQuery
	RunQuery                  = model.RunQuery
	ObservationQuery          = model.ObservationQuery
	EvidenceQuery             = model.EvidenceQuery
	EvidenceQuota             = model.EvidenceQuota
	ScenarioListItem          = domainflow.ScenarioListItem
	ScenarioStats             = domainflow.ScenarioStats
	Notification              = domainnotification.Notification
	NotificationStats         = domainnotification.NotificationStats
	CampaignTarget            = domaincampaign.CampaignTarget
	CampaignTargetOutcome     = domaincampaign.TargetOutcome
	OrgUnitStat               = domaincampaign.OrgUnitStat
	Person                    = domainperson.Person
	PersonAddress             = domainperson.Address
	PersonSearchRow           = domainperson.SearchRow
	PersonRiskProfile         = domainperson.PersonRiskProfile
	PersonCampaignRisk        = domainperson.PersonCampaignRisk
	PersonFilter              = domainperson.Filter
	PersonImportRow           = domainperson.ImportRow
	PersonImportResult        = domainperson.ImportResult
	OrgUnit                   = domainorg.Unit
	Membership                = domainorg.Membership
	OrgStats                  = domainorg.Stats
	OrgDeletionImpact         = domainorg.DeletionImpact
	OrgRiskTrendPoint         = domainorg.RiskTrendPoint
	Roster                    = domainroster.Roster
	RosterVersion             = domainroster.Version
	RosterVersionUsage        = domainroster.VersionUsage
	PersonRosterRef           = domainroster.PersonRef
	RosterMember              = domainroster.Member
	SiteAsset                 = domainsite.SiteAsset
	CampaignSendLog           = domaincampaign.CampaignSendLog
	CampaignSendJob           = domaincampaign.CampaignSendJob
	CanaryTarget              = domaincampaign.CanaryTarget
	CanaryToken               = domaincampaign.CanaryToken
	CanaryEvent               = domaincampaign.CanaryEvent
	BatchEntry                = domaincampaign.BatchEntry
	DashboardCampaignOverview = domaindashboard.CampaignOverview
	EventDayCount             = domaindashboard.EventDayCount
	LLMConfig                 = domainllm.LLMConfig
	MCPToken                  = domainmcp.Token
	MCPToolCallStatRow        = domainmcp.ToolCallStatRow
	SiteService               = domainsite.SiteService
	SiteStats                 = domainsite.Stats
	SiteTimelineItem          = domainsite.TimelineItem
	SiteVisitLog              = domainsite.SiteVisitLog
	SiteCallbackCapture       = domainsite.CallbackCapture
	SMTPAccount               = domainsmtp.SMTPAccount
	EmailBounce               = domainsmtp.EmailBounce
	SmtpPool                  = domainsmtp.Pool
	SmtpPoolMember            = domainsmtp.PoolMember
	CampaignSenderRoute       = domaincampaign.SenderRoute
	SMTPStats                 = domainsmtp.Stats
	EmailTemplate             = domaintemplate.EmailTemplate
	TrackingToken             = domaintracking.TrackingToken
	TargetLinkStatus          = domaintracking.TargetLinkStatus
	CampaignEvent             = domaintracking.CampaignEvent
	DropEvent                 = domaintracking.DropEvent
	EventExtent               = domaintracking.EventExtent
	StageDayCount             = domaintracking.StageDayCount
	CampaignDeletionImpact    = domaincampaign.DeletionImpact
	SiteDeletionImpact        = domainsite.DeletionImpact
	SiteDashboardSummary      = domainsite.DashboardSummary
	TargetStats               = domaintracking.TargetStats
	PageLinkStat              = domaintracking.PageLinkStat
	CampaignFunnel            = domaintracking.CampaignFunnel
	OperationalStats          = domainoperations.Stats
	Scenario                  = domainflow.Scenario
	ScenarioPublishedSnapshot = domainflow.ScenarioPublishedSnapshot
	ScenarioPage              = domainflow.ScenarioPage
	ScenarioTransition        = domainflow.ScenarioTransition
	FlowSession               = domainflow.FlowSession
)

type PaginatedResponse[T any] struct {
	Data     []T `json:"data"`
	Total    int `json:"total"`
	Page     int `json:"page"`
	PageSize int `json:"page_size"`
}

// CampaignSendJobSummary aggregates send job counts and schedule bounds across
// all jobs of a campaign in SQL (avoiding page-size truncation).
type CampaignSendJobSummary struct {
	Total             int
	Running           int
	Pending           int
	Succeeded         int
	Failed            int
	NextRunAt         doctime.Instant
	EarliestStartedAt doctime.Instant
}

// WarRoomTargetTiming holds per-target earliest sent/click/submit instants
// aggregated directly in SQL for exact median response times.
type WarRoomTargetTiming struct {
	SentAt      doctime.Instant
	FirstClick  doctime.Instant
	FirstSubmit doctime.Instant
}

// WarRoomIPStat holds non-scanner human hit counts aggregated by IP in SQL.
type WarRoomIPStat struct {
	IP      string
	Hits    int
	Clicks  int
	Submits int
}

// WarRoomUACount holds the number of distinct active targets sharing a User-Agent.
type WarRoomUACount struct {
	UserAgent string
	Count     int
}

// WarRoomTimelineBucket holds SQL-aggregated event counts for a War Room chart bucket.
type WarRoomTimelineBucket struct {
	BucketIndex int
	EventType   string
	Count       int
}

// WarRoomSQLAggregates holds exact campaign-wide War Room telemetry computed
// directly in SQL without per-stage event caps.
type WarRoomSQLAggregates struct {
	TargetTimings   []WarRoomTargetTiming
	PayloadExecuted int
	ScannerInEvents int
	NonOpenUAs      []WarRoomUACount
	OpenFallbackUAs []WarRoomUACount
	IPStats         []WarRoomIPStat
}

type TargetIdentity struct {
	TargetID    string `json:"target_id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Company     string `json:"company"`
	Department  string `json:"department"`
}

type ScenarioBoundSite struct {
	ID     string
	Name   string
	Status string
}

const (
	StatusDraft            = domaincampaign.StatusDraft
	StatusScheduled        = domaincampaign.StatusScheduled
	StatusRunning          = domaincampaign.StatusRunning
	StatusPaused           = domaincampaign.StatusPaused
	StatusCompleted        = domaincampaign.StatusCompleted
	StatusCancelled        = domaincampaign.StatusCancelled
	InterruptedSendMessage = domaincampaign.InterruptedSendMessage

	DropEmailBlocked    = domaintracking.DropEmailBlocked
	DropDuplicateSubmit = domaintracking.DropDuplicateSubmit
	DropScanner         = domaintracking.DropScanner
	DropInvalidToken    = domaintracking.DropInvalidToken
	DropWrongPageType   = domaintracking.DropWrongPageType
	DropTriggerRejected = domaintracking.DropTriggerRejected
	DropStalePage       = domaintracking.DropStalePage

	JobImmediate     = domaincampaign.JobImmediate
	JobScheduled     = domaincampaign.JobScheduled
	JobInterval      = domaincampaign.JobInterval
	JobBatchSchedule = domaincampaign.JobBatchSchedule

	JobPending   = domaincampaign.JobPending
	JobRunning   = domaincampaign.JobRunning
	JobSucceeded = domaincampaign.JobSucceeded
	JobFailed    = domaincampaign.JobFailed
	JobCancelled = domaincampaign.JobCancelled

	EventFormSubmitted = domaintracking.EventFormSubmitted
)

// Narrow interfaces consumed independently by handlers/services outside Store.

type AuditStore interface {
	WriteAudit(ctx context.Context, actorUserID, action, resourceType, resourceID, metadataJSON, ip, userAgent string) error
	ListAuditLogs(ctx context.Context, filter AuditLogFilter, page, pageSize int) ([]AuditLog, int, error)
	SearchAuditLogs(ctx context.Context, query string, limit int) ([]AuditLog, error)
	ListAuditLogFacets(ctx context.Context, filter AuditLogFilter) (actions []string, resourceTypes []string, err error)
}

type BeaconStore interface {
	ListListeners(ctx context.Context, search string, page, pageSize int) ([]Listener, int, error)
	SearchBeaconListeners(ctx context.Context, search string, limit int) ([]Listener, error)
	GetListener(ctx context.Context, id string) (Listener, error)
	CreateListener(ctx context.Context, l Listener) (Listener, error)
	UpdateListener(ctx context.Context, l Listener) (Listener, error)
	DeleteListener(ctx context.Context, id string) error
	SetListenerStatus(ctx context.Context, id, status string) error
	ListRunningListeners(ctx context.Context) ([]Listener, error)
}

type RevisionRepo interface {
	ListRevisions(ctx context.Context, kind, id string, page, pageSize int) ([]ResourceRevision, int, error)
	GetRevision(ctx context.Context, kind, id string, revision int) (ResourceRevision, error)
	RestoreProfile(ctx context.Context, kind, id string, revision int, note, createdBy string) (ProfileRecord, error)
}

type ProfileRepo interface {
	ListProfiles(ctx context.Context, kind, search string, page, pageSize int) ([]ProfileRecord, int, error)
	GetProfile(ctx context.Context, kind, id string) (ProfileRecord, error)
	GetProfileRevision(ctx context.Context, kind, id string, revision int) (ProfileRecord, error)
	CreateProfile(ctx context.Context, kind string, rec ProfileRecord, note, createdBy string) (ProfileRecord, error)
	UpdateProfile(ctx context.Context, kind string, rec ProfileRecord, expectedRevision int, note, createdBy string) (ProfileRecord, error)
	DeleteProfile(ctx context.Context, kind, id string) error
	SearchProfiles(ctx context.Context, kind, search string, limit int) ([]ProfileRecord, error)
}

type RuntimeHeaderRepo interface {
	ListRuntimeHeaders(ctx context.Context) ([]RuntimeHeader, error)
	GetRuntimeHeader(ctx context.Context, name string) (RuntimeHeader, error)
	CreateRuntimeHeader(ctx context.Context, h RuntimeHeader) (RuntimeHeader, error)
	UpdateRuntimeHeader(ctx context.Context, h RuntimeHeader) (RuntimeHeader, error)
	DeleteRuntimeHeader(ctx context.Context, name string) error
}

type RecipeRepo interface {
	ListRecipes(ctx context.Context, search string, page, pageSize int) ([]BuildRecipe, int, error)
	SearchBuildRecipes(ctx context.Context, search string, limit int) ([]BuildRecipe, error)
	GetRecipe(ctx context.Context, id string) (BuildRecipe, error)
	GetRecipeRevision(ctx context.Context, id string, revision int) (BuildRecipe, error)
	CreateRecipe(ctx context.Context, b BuildRecipe, note, createdBy string) (BuildRecipe, error)
	UpdateRecipe(ctx context.Context, b BuildRecipe, expectedRevision int, note, createdBy string) (BuildRecipe, error)
	DeleteRecipe(ctx context.Context, id string) error
}

type BuildRepo interface {
	SaveBuildRecord(ctx context.Context, b BuildRecord) (BuildRecord, error)
	GetBuildRecord(ctx context.Context, id string) (BuildRecord, error)
	ListBuildRecords(ctx context.Context, recipeID, result, buildKind string, page, pageSize int) ([]BuildRecord, int, error)
}

type IssuedRepo interface {
	IssuePayload(ctx context.Context, p IssuedPayload, b *BuildRecord) error
	GetIssuedPayload(ctx context.Context, payloadID string) (IssuedPayload, error)
	RevokeIssuedPayload(ctx context.Context, payloadID string) error
	ListIssuedPayloads(ctx context.Context, campaignID string, page, pageSize int) ([]IssuedPayload, int, error)
	CountActiveIssuedPayloadsByKey(ctx context.Context, keyID string) (int, error)
}

type TelemetryRepo interface {
	ClaimSeqWindow(ctx context.Context, payloadID string, session [8]byte, seq uint64) (model.SeqWindow, bool, bool, error)
	GetOrCreateRun(ctx context.Context, run PayloadRun) (PayloadRun, error)
	SetRunHost(ctx context.Context, runID, hostID string) error
	InsertObservation(ctx context.Context, o Observation) error
	ListObservationsByPayload(ctx context.Context, payloadID string) ([]Observation, error)
	ListObservationsByHost(ctx context.Context, hostID string, limit int) ([]Observation, error)
	ListObservationsByRun(ctx context.Context, runID string) ([]Observation, error)
	GetRun(ctx context.Context, id string) (PayloadRun, error)
	ListRunsByPayload(ctx context.Context, payloadID string) ([]PayloadRun, error)
	ListRunsByHost(ctx context.Context, hostID string, limit int) ([]PayloadRun, error)
	QueryRuns(ctx context.Context, q RunQuery) ([]PayloadRun, int, error)
	QueryObservations(ctx context.Context, q ObservationQuery) ([]Observation, int, error)
}

type HostRepo interface {
	GetHost(ctx context.Context, id string) (Host, error)
	GetHostByIdentity(ctx context.Context, kind, valueHash string) (Host, bool, error)
	CreateHost(ctx context.Context, h Host) (Host, error)
	UpdateHostSeen(ctx context.Context, id string, patch Host, now doctime.Instant) (Host, error)
	BindHostIdentity(ctx context.Context, id model.HostIdentity) error
	ListHostIdentityHashes(ctx context.Context, hostID, kind string) ([]string, error)
	UpsertHostLink(ctx context.Context, link HostPayloadLink) (bool, HostPayloadLink, error)
	RebindHost(ctx context.Context, fromHostID, toHostID, payloadID string) error
	DeleteHost(ctx context.Context, id string) ([]string, error)
	MergeHosts(ctx context.Context, targetID, sourceID string) (Host, error)
	ListHostPayloadLinks(ctx context.Context, hostID string) ([]HostPayloadLink, error)
	ListHosts(ctx context.Context, listenerID, search, activity string, page, pageSize int) ([]Host, int, error)
	QueryHosts(ctx context.Context, q HostQuery) ([]Host, int, error)
	SearchHosts(ctx context.Context, search string, limit int) ([]Host, error)
}

type EvidenceRepo interface {
	InsertEvidenceBlobAndLink(ctx context.Context, blob model.EvidenceBlob, link model.EvidenceLink) error
	GetEvidence(ctx context.Context, id string) (Evidence, bool, error)
	ListEvidenceByPayload(ctx context.Context, payloadID string) ([]Evidence, error)
	ListEvidenceByHost(ctx context.Context, hostID string) ([]Evidence, error)
	ListEvidenceByRun(ctx context.Context, runID string) ([]Evidence, error)
	PruneEvidenceLinks(ctx context.Context, payloadID, category string, maxFiles, keep int, campaignID string, campaignMax, campaignKeep int) ([]string, []model.EvidenceBlob, error)
	SetEvidencePinned(ctx context.Context, id string, pinned bool) error
	EvidenceQuota(ctx context.Context) (EvidenceQuota, error)
	GCExpiredEvidence(ctx context.Context, before doctime.Instant, maxBytes int64) ([]string, []model.EvidenceBlob, error)
	ReferencedEvidenceRelPaths(ctx context.Context) ([]string, error)
	IsEvidenceBlobReferenced(ctx context.Context, relPath string) (bool, error)
	QueryEvidence(ctx context.Context, q EvidenceQuery) ([]Evidence, int, error)
	MigrateLegacyEvidenceCAS(ctx context.Context, evidenceDir string) (int, error)
}

type ScenarioStore interface {
	ListScenarios(ctx context.Context, search string, page, pageSize int) ([]Scenario, int, error)
	SearchScenarios(ctx context.Context, search string, limit int) ([]Scenario, error)
	ListScenarioItems(ctx context.Context, search, status string, includePreview bool, page, pageSize int) ([]ScenarioListItem, int, error)
	GetScenarioStats(ctx context.Context) (ScenarioStats, error)
	GetScenario(ctx context.Context, id string) (Scenario, error)
	CreateScenario(ctx context.Context, s Scenario) (Scenario, error)
	UpdateScenario(ctx context.Context, s Scenario) (Scenario, error)
	UpdateScenarioConfig(ctx context.Context, scenarioID string, cfg domainflow.ScenarioConfig) error
	GetScenarioPublishedSnapshot(ctx context.Context, scenarioID string) (ScenarioPublishedSnapshot, error)
	SaveScenarioPublishedSnapshot(ctx context.Context, scenarioID string, snap ScenarioPublishedSnapshot) error
	DeleteScenario(ctx context.Context, id string) error
	CountSitesUsingScenario(ctx context.Context, id string) (int, error)
	ListSitesUsingScenario(ctx context.Context, scenarioID string) ([]ScenarioBoundSite, error)
	ListScenarioPages(ctx context.Context, scenarioID string) ([]ScenarioPage, int, error)
	ListScenarioPagesMeta(ctx context.Context, scenarioID string) ([]ScenarioPage, int, error)
	GetScenarioPage(ctx context.Context, id string) (ScenarioPage, error)
	GetScenarioPageByPath(ctx context.Context, scenarioID, path string) (ScenarioPage, error)
	CreateScenarioPage(ctx context.Context, p ScenarioPage) (ScenarioPage, error)
	UpdateScenarioPage(ctx context.Context, p ScenarioPage) (ScenarioPage, error)
	DeleteScenarioPage(ctx context.Context, id string) error
	UpdateScenarioPagesOrder(ctx context.Context, scenarioID string, ids []string) error
	ListScenarioTransitions(ctx context.Context, pageID string) ([]ScenarioTransition, int, error)
	ListAllScenarioTransitions(ctx context.Context, scenarioID string) ([]ScenarioTransition, error)
	GetScenarioTransition(ctx context.Context, id string) (ScenarioTransition, error)
	CreateScenarioTransition(ctx context.Context, t ScenarioTransition) (ScenarioTransition, error)
	UpdateScenarioTransition(ctx context.Context, t ScenarioTransition) (ScenarioTransition, error)
	DeleteScenarioTransition(ctx context.Context, id string) error
}

type TxRunner interface {
	RunInTx(ctx context.Context, fn func(ctx context.Context) error) error
}

type ReadTxRunner interface {
	RunInReadTx(ctx context.Context, fn func(ctx context.Context) error) error
}

type Store interface {
	AuditStore
	BeaconStore
	RevisionRepo
	ProfileRepo
	RuntimeHeaderRepo
	RecipeRepo
	BuildRepo
	IssuedRepo
	TelemetryRepo
	HostRepo
	EvidenceRepo
	ScenarioStore
	TxRunner
	ReadTxRunner

	// Users & sessions
	EnsureAdmin(ctx context.Context) (username, password string, err error)
	GetUserByUsername(ctx context.Context, username string) (User, error)
	GetUserByID(ctx context.Context, id string) (User, error)
	GetAdminUser(ctx context.Context) (User, error)
	CreateSession(ctx context.Context, userID string, ttl time.Duration) (string, Session, error)
	GetActiveSessionByToken(ctx context.Context, token string) (Session, error)
	RevokeSessionByToken(ctx context.Context, token string) error
	UpdateUserPassword(ctx context.Context, userID, passwordHash string) error
	RevokeUserSessionsExcept(ctx context.Context, userID, keepSessionID string) error
	DeleteStaleSessions(ctx context.Context, before doctime.Instant, limit int) (int64, error)
	PruneAuditLogs(ctx context.Context, before doctime.Instant, limit int) (int64, error)
	PruneSiteVisitLogs(ctx context.Context, before doctime.Instant, limit int) (int64, error)

	// Attachments
	ListAttachments(ctx context.Context, search string, page, pageSize int) ([]Attachment, int, error)
	SearchAttachments(ctx context.Context, search string, limit int) ([]Attachment, error)
	GetAttachment(ctx context.Context, id string) (Attachment, error)
	CreateAttachment(ctx context.Context, item Attachment) (Attachment, error)
	DeleteAttachment(ctx context.Context, id string) error

	// Campaigns, send jobs, targets & delivery
	ListCampaigns(ctx context.Context, search string, status string, page, pageSize int) ([]Campaign, int, error)
	ListRecentCampaigns(ctx context.Context, limit int) ([]Campaign, error)
	SearchCampaigns(ctx context.Context, search string, limit int) ([]Campaign, error)
	GetCampaign(ctx context.Context, id string) (Campaign, error)
	ListCampaignSenderRoutes(ctx context.Context, campaignID string) ([]CampaignSenderRoute, error)
	GetCampaignStatus(ctx context.Context, id string) (string, error)
	CreateCampaign(ctx context.Context, c Campaign) (Campaign, error)
	UpdateCampaign(ctx context.Context, c Campaign) (Campaign, error)
	ClearCampaignSchedule(ctx context.Context, id string) error
	BumpCampaignScheduleVersion(ctx context.Context, id string) (int, error)
	DeleteCampaign(ctx context.Context, id string) error
	CloneCampaign(ctx context.Context, id string) (Campaign, error)
	SetCampaignStatus(ctx context.Context, id, status string) error
	SetCampaignStatusIfCurrent(ctx context.Context, id, expected, status string) (bool, error)

	CreateCampaignSendJob(ctx context.Context, job CampaignSendJob) (CampaignSendJob, error)
	GetCampaignSendJob(ctx context.Context, id string) (CampaignSendJob, error)
	ListCampaignSendJobs(ctx context.Context, campaignID string, page, pageSize int) ([]CampaignSendJob, int, error)
	GetCampaignSendJobSummary(ctx context.Context, campaignID string) (CampaignSendJobSummary, error)
	ListPendingCampaignSendJobs(ctx context.Context, campaignID string) ([]CampaignSendJob, error)
	ListSucceededBatchNumbers(ctx context.Context, campaignID string, version int) ([]int, error)
	CarryForwardSucceededBatchJobs(ctx context.Context, campaignID string, fromVersion, toVersion int, batchNos []int) error
	CountCampaignSendJobs(ctx context.Context, campaignID string) (int, error)
	CountAllCampaignSendJobs(ctx context.Context, campaignID string) (int, error)
	CountCampaignsByStatus(ctx context.Context) (map[string]int, error)
	CancelPendingCampaignSendJobs(ctx context.Context, campaignID string) error
	ListDueCampaignIDs(ctx context.Context, now doctime.Instant, limit int) ([]string, error)
	ListDueCampaignSendJobsForCampaign(ctx context.Context, campaignID string, now doctime.Instant, limit int) ([]CampaignSendJob, error)
	NextPendingCampaignSendJobTime(ctx context.Context) (doctime.Instant, bool, error)
	ClaimCampaignSendJob(ctx context.Context, id string) (bool, error)
	TouchCampaignSendJob(ctx context.Context, id string) error
	CompleteCampaignSendJob(ctx context.Context, id string, sent, failed int) (bool, error)
	FailCampaignSendJob(ctx context.Context, id, message string) error
	FailCampaignSendJobWithCounts(ctx context.Context, id, message string, sent, failed int) error
	RecordCampaignSendJobCounts(ctx context.Context, id string, sent, failed int) error
	RequeueCampaignSendJob(ctx context.Context, id string, sent, failed int) error
	ListInterruptedCampaignIDs(ctx context.Context) ([]string, error)
	ListAbandonedCampaignSendJobs(ctx context.Context, minAge time.Duration) ([]CampaignSendJob, error)

	ListTargets(ctx context.Context, campaignID string, page, pageSize int) ([]CampaignTarget, int, error)
	ListTargetsFiltered(ctx context.Context, campaignID, search, sendStatus string, page, pageSize int) ([]CampaignTarget, int, error)
	ListPendingTargets(ctx context.Context, campaignID string, limit int) ([]CampaignTarget, error)
	ListPendingOrgUnitIDs(ctx context.Context, campaignID string) ([]string, error)
	ListPendingTargetsByOrgUnits(ctx context.Context, campaignID string, orgUnitIDs []string, limit int) ([]CampaignTarget, error)
	ListTargetsByIDs(ctx context.Context, campaignID string, ids []string) ([]CampaignTarget, error)
	ListTargetIdentities(ctx context.Context, campaignID string) (map[string]TargetIdentity, error)
	GetTarget(ctx context.Context, campaignID, targetID string) (CampaignTarget, error)
	AddTargets(ctx context.Context, campaignID string, emails []string) (int, error)
	AddTargetsWithRosterVersion(ctx context.Context, campaignID string, emails []string, rosterVersionID string) (int, error)
	AddTargetsByPersonIDs(ctx context.Context, campaignID string, personIDs []string) (added, skipped int, err error)
	AddTargetsFromRosterVersion(ctx context.Context, campaignID, versionID string) (added, skipped int, err error)
	AddTargetsFromOrgUnit(ctx context.Context, campaignID, orgUnitID string, includeDescendants bool) (added, skipped int, err error)
	RemoveTargets(ctx context.Context, campaignID string, targetIDs []string) (int, error)
	CountActiveTargets(ctx context.Context, campaignID string) (int, error)
	ListTargetDomains(ctx context.Context, campaignID string) ([]string, error)
	GetCampaignOrgUnitStats(ctx context.Context, campaignID string) ([]OrgUnitStat, error)
	CountPendingTargets(ctx context.Context, campaignID string) (int, error)

	ClaimTargetSend(ctx context.Context, targetID, jobID string) (bool, error)
	ReleaseTargetClaim(ctx context.Context, targetID, jobID string) error
	ClaimManualResend(ctx context.Context, targetID, jobID string) (bool, error)
	RecordTargetOutcome(ctx context.Context, in CampaignTargetOutcome) (recorded bool, err error)
	TouchTargetClaim(ctx context.Context, targetID, jobID string) error
	ResetFailedTargets(ctx context.Context, campaignID string) (int, error)
	ListFailedTargetIDs(ctx context.Context, campaignID string) ([]string, error)
	ReconcileClaimedTargets(ctx context.Context, message string) (int, error)
	ReapAbandonedTargetClaims(ctx context.Context, minAge time.Duration, message string) (int, error)
	ListSendLogsFiltered(ctx context.Context, campaignID, search, status string, page, pageSize int) ([]CampaignSendLog, int, error)
	ListSendLogsInWindow(ctx context.Context, campaignID string, from, to doctime.Instant, action string, limit int) ([]CampaignSendLog, error)

	// Campaign archives & canary
	GetCampaignArchive(ctx context.Context, id string) (CampaignArchive, error)
	CampaignEvidencePayloadIDs(ctx context.Context, id string) ([]string, error)
	FilterUnreferencedPayloadIDs(ctx context.Context, payloadIDs []string) ([]string, error)
	StreamCampaignTables(ctx context.Context, id string, fn func(table string, columns []string, next ArchiveRowIter) error) error
	CompleteCampaignArchive(ctx context.Context, id string, at doctime.Instant, file string, size int64, summary string, expected map[string]int) (map[string]int, error)
	RestoreCampaignDataStream(ctx context.Context, id string, fn func(restore func(table string, columns []string, next ArchiveRowIter) error) error) error
	Vacuum(ctx context.Context) error

	CreateCanaryTarget(ctx context.Context, t CanaryTarget) (CanaryTarget, error)
	GetCanaryTarget(ctx context.Context, campaignID, canaryTargetID string) (CanaryTarget, error)
	ListCanaryTargets(ctx context.Context, campaignID string) ([]CanaryTarget, error)
	UpdateCanaryTargetSendResult(ctx context.Context, id, smtpAccountID, smtpAccountName, sendStatus, sendError string, sentAt doctime.Instant) error
	CreateCanaryToken(ctx context.Context, tok CanaryToken) (CanaryToken, error)
	GetCanaryTokenByHash(ctx context.Context, hash string) (CanaryToken, error)
	MarkCanaryTokenSeen(ctx context.Context, id string) error
	RecordCanaryEvent(ctx context.Context, ev CanaryEvent) (CanaryEvent, error)
	ListCanaryEvents(ctx context.Context, campaignID string, limit int) ([]CanaryEvent, error)
	ListCanarySessionHashes(ctx context.Context, campaignID string) ([]string, error)
	ClearCanaryData(ctx context.Context, campaignID string) (deletedTargets int64, sessionHashes []string, err error)

	// Email templates & SMTP
	ListEmailTemplates(ctx context.Context, filterType, status, search string, page, pageSize int) ([]EmailTemplate, int, error)
	SearchEmailTemplates(ctx context.Context, search string, limit int) ([]EmailTemplate, error)
	GetEmailTemplate(ctx context.Context, id string) (EmailTemplate, error)
	CreateEmailTemplate(ctx context.Context, t EmailTemplate) (EmailTemplate, error)
	UpdateEmailTemplate(ctx context.Context, t EmailTemplate) (EmailTemplate, error)
	DeleteEmailTemplate(ctx context.Context, id string) error
	CountCampaignsUsingEmailTemplate(ctx context.Context, id string) (int, error)
	ListEmailTemplateNamesByAttachment(ctx context.Context, attachmentID string) ([]string, error)

	ListSMTPAccounts(ctx context.Context, search, health string, page, pageSize int) ([]SMTPAccount, int, error)
	SearchSMTPAccounts(ctx context.Context, search string, limit int) ([]SMTPAccount, error)
	SearchSmtpPools(ctx context.Context, search string, limit int) ([]SmtpPool, error)
	GetSMTPAccount(ctx context.Context, id string) (SMTPAccount, error)
	GetSmtpPool(ctx context.Context, id string) (SmtpPool, error)
	CreateSmtpPool(ctx context.Context, p SmtpPool) (SmtpPool, error)
	ListSmtpPools(ctx context.Context) ([]SmtpPool, error)
	UpdateSmtpPool(ctx context.Context, p SmtpPool) (SmtpPool, error)
	DeleteSmtpPool(ctx context.Context, id string) error
	CreateSMTPAccount(ctx context.Context, a SMTPAccount) (SMTPAccount, error)
	UpdateSMTPAccount(ctx context.Context, a SMTPAccount) (SMTPAccount, error)
	DeleteSMTPAccount(ctx context.Context, id string) error
	CountCampaignsUsingSMTPAccount(ctx context.Context, id string) (int, error)
	SetSMTPDefault(ctx context.Context, id string) error
	ClearSMTPDefault(ctx context.Context, id string) error
	RecordSMTPTestResult(ctx context.Context, id string, ok bool) error
	GetSMTPStats(ctx context.Context, month string) (SMTPStats, error)
	CountSentTodayBySMTPAccount(ctx context.Context, since doctime.Instant) (map[string]int, error)
	ListEmailBounces(ctx context.Context, search string, page, pageSize int) ([]EmailBounce, int, error)
	RecordEmailBounce(ctx context.Context, b EmailBounce) (EmailBounce, error)
	DeleteEmailBounce(ctx context.Context, email string) error
	IsEmailBounced(ctx context.Context, email string) (bool, string, error)
	ListBouncedEmails(ctx context.Context, emails []string) (map[string]string, error)

	// LLM & MCP
	ListLLMConfigs(ctx context.Context, search string, page, pageSize int) ([]LLMConfig, int, error)
	GetLLMConfig(ctx context.Context, id string) (LLMConfig, error)
	CreateLLMConfig(ctx context.Context, c LLMConfig) (LLMConfig, error)
	UpdateLLMConfig(ctx context.Context, c LLMConfig) (LLMConfig, error)
	DeleteLLMConfig(ctx context.Context, id string) error

	ListMCPTokens(ctx context.Context) ([]MCPToken, error)
	CreateMCPToken(ctx context.Context, t MCPToken) (MCPToken, error)
	GetMCPTokenByHash(ctx context.Context, tokenHash string) (MCPToken, error)
	TouchMCPTokenLastUsed(ctx context.Context, id string, at doctime.Instant) error
	RevokeMCPToken(ctx context.Context, id string, at doctime.Instant) error
	RecordMCPToolCall(ctx context.Context, rec domainmcp.ToolCallRecord) error
	ListMCPToolCallStats(ctx context.Context) ([]MCPToolCallStatRow, error)
	ResetMCPToolCallStats(ctx context.Context) error

	// Sites, assets & callbacks
	ListSiteServices(ctx context.Context, search, scenarioID string, page, pageSize int) ([]SiteService, int, error)
	SearchSiteServices(ctx context.Context, search string, limit int) ([]SiteService, error)
	ListSiteServicesByRuntime(ctx context.Context, search, runtimeStatus, scenarioID string, runningIDs []string, page, pageSize int) ([]SiteService, int, error)
	GetSiteDashboardSummary(ctx context.Context) (SiteDashboardSummary, error)
	GetSiteService(ctx context.Context, id string) (SiteService, error)
	CreateSiteService(ctx context.Context, ss SiteService) (SiteService, error)
	UpdateSiteService(ctx context.Context, ss SiteService) (SiteService, error)
	SetSiteServiceStatus(ctx context.Context, id, status string) error
	ResetRunningSiteStatuses(ctx context.Context) (int, error)
	DeleteSiteService(ctx context.Context, id string) error
	GetSiteCFTunnelToken(ctx context.Context, siteID string) (string, error)
	SetSiteCFTunnelToken(ctx context.Context, siteID, encryptedToken string) error
	WriteVisitLog(ctx context.Context, log SiteVisitLog) error
	ListVisitLogs(ctx context.Context, siteServiceID string, filter VisitLogFilter, page, pageSize int) ([]SiteVisitLog, int, error)
	GetSiteStats(ctx context.Context, weekCutoff doctime.Instant) (SiteStats, error)
	GetSiteTimeline(ctx context.Context, siteID, target, eventFilter string, excludeBehaviors bool, page, pageSize int) ([]SiteTimelineItem, int, error)
	GetSiteTimelineTargets(ctx context.Context, siteID, eventFilter string, excludeBehaviors bool) ([]string, error)
	CreateSiteCallbackCapture(ctx context.Context, item SiteCallbackCapture) (SiteCallbackCapture, error)
	ListSiteCallbackCaptures(ctx context.Context, siteID, search, attributedFilter string, page, pageSize int) ([]SiteCallbackCapture, int, error)
	CountSiteCallbackCaptures(ctx context.Context, siteID string) (total int, attributed int, err error)
	DeleteSiteCallbackCapture(ctx context.Context, siteID, captureID string) error
	ClearSiteCallbackCaptures(ctx context.Context, siteID string) (int64, error)
	UpsertSiteAsset(ctx context.Context, a SiteAsset) (stored SiteAsset, previousStorageName string, err error)
	ListSiteAssets(ctx context.Context, siteID string) ([]SiteAsset, error)
	GetSiteAssetByName(ctx context.Context, siteID, name string) (SiteAsset, error)
	SiteDeletionImpact(ctx context.Context, siteID string) (SiteDeletionImpact, error)
	DeleteSiteAsset(ctx context.Context, siteID, id string) (storageName string, err error)
	SetSiteFavicon(ctx context.Context, siteID, assetName string) error
	SiteFaviconAsset(ctx context.Context, siteID string) (SiteAsset, error)

	// Tracking, analytics & dashboard
	CreateTrackingToken(ctx context.Context, t TrackingToken) (TrackingToken, error)
	CreateDistributionTokens(ctx context.Context, tokens []TrackingToken, markSent bool) error
	MarkTargetsDeliveredExternally(ctx context.Context, campaignID string, targetIDs []string) error
	GetLatestActiveClickTokens(ctx context.Context, campaignID string, targetIDs []string) ([]TrackingToken, error)
	GetTargetLinkStatuses(ctx context.Context, campaignID, search string, page, pageSize int) ([]TargetLinkStatus, int, error)
	RevokeTargetLinks(ctx context.Context, campaignID string, targetIDs []string) (int64, error)
	GetTrackingTokenByHash(ctx context.Context, hash string) (TrackingToken, error)
	MarkTokenSeen(ctx context.Context, id string) (first bool, err error)
	TouchTokenSeen(ctx context.Context, id string) error
	WriteCampaignEvent(ctx context.Context, e CampaignEvent) error
	RecordTargetDwell(ctx context.Context, targetID string, dwellMs int64, touchedFields []string, at doctime.Instant) error
	ListCampaignEvents(ctx context.Context, campaignID string, page, pageSize int) ([]CampaignEvent, int, error)
	ListCampaignEventsByType(ctx context.Context, campaignID, eventType string, page, pageSize int) ([]CampaignEvent, int, error)
	ListWarRoomLiveFeed(ctx context.Context, campaignID string, limit int) ([]CampaignEvent, error)
	ListTargetEvents(ctx context.Context, campaignID, targetID string, page, pageSize int) ([]CampaignEvent, int, error)
	ListTargetEventsFiltered(ctx context.Context, campaignID, targetID string, page, pageSize int, userAgentFilters []string) ([]CampaignEvent, int, error)
	WriteDropEvent(ctx context.Context, e DropEvent) error
	SetOnDropEvent(fn func())
	ListDropEvents(ctx context.Context, campaignID, kind string, page, pageSize int) ([]DropEvent, int, error)
	CountDropEventsByKind(ctx context.Context, campaignID string) (map[string]int, error)

	GetDashboardCampaignOverview(ctx context.Context) (DashboardCampaignOverview, error)
	GetLatestActiveCampaign(ctx context.Context) (Campaign, error)
	ListLiveCampaigns(ctx context.Context, limit int) ([]Campaign, error)
	ListRecentHitEvents(ctx context.Context, campaignIDs []string, perCampaign int) (map[string][]domaindashboard.LiveHitEvent, error)
	GetTopRiskOrgUnits(ctx context.Context, recentCampaignLimit, topN int) ([]domaindashboard.RiskOrgUnit, error)
	CountEventsByDay(ctx context.Context, since doctime.Instant) ([]EventDayCount, error)

	GetCampaignFunnel(ctx context.Context, campaignID string) (CampaignFunnel, error)
	GetCampaignFunnels(ctx context.Context, campaignIDs []string) (map[string]CampaignFunnel, error)
	GetWorkspaceFunnel(ctx context.Context) (CampaignFunnel, error)
	GetCampaignStats(ctx context.Context, campaignID, search string, stage string, page, pageSize int) ([]TargetStats, int, error)
	CountDirectLinkTargets(ctx context.Context, campaignID string) (int, error)
	GetCampaignTargetFirstTouchTimes(ctx context.Context, campaignID string) (map[string]domaintracking.TargetFirstTouchTimes, error)
	GetCampaignWarRoomAggregates(ctx context.Context, campaignID string) (WarRoomSQLAggregates, error)
	GetWarRoomTimelineBuckets(ctx context.Context, campaignID string, startMs, endMs, stepMs int64) ([]WarRoomTimelineBucket, error)
	GetCampaignLinkStats(ctx context.Context, campaignID string) ([]PageLinkStat, error)
	CampaignDeletionImpact(ctx context.Context, campaignID string) (CampaignDeletionImpact, error)
	GetLabelClickCounts(ctx context.Context, campaignID string) (map[string]map[string]int, error)
	CampaignEventExtents(ctx context.Context, campaignID string) (map[string]EventExtent, error)
	CampaignFirstTouchByDay(ctx context.Context, campaignID string) ([]StageDayCount, error)
	PreviousCompletedCampaign(ctx context.Context, campaignID string, createdAt doctime.Instant) (Campaign, error)

	// Audience (org units, persons, memberships & rosters)
	ListUnits(ctx context.Context) ([]OrgUnit, error)
	ListUnitsAt(ctx context.Context, asOf int64) ([]OrgUnit, error)
	SearchOrgUnits(ctx context.Context, search string, limit int) ([]OrgUnit, error)
	UnitPathByID(ctx context.Context, id string) (string, bool, error)
	GetUnit(ctx context.Context, id string) (OrgUnit, error)
	CreateUnit(ctx context.Context, u OrgUnit) (OrgUnit, error)
	UpdateUnit(ctx context.Context, u OrgUnit) (OrgUnit, error)
	MoveUnit(ctx context.Context, id, newParentID string) (OrgUnit, error)
	DeleteUnit(ctx context.Context, id string, purgeHistory bool) error
	GetOrgStats(ctx context.Context, month string, asOf int64) (OrgStats, error)
	GetOrgUnitDeletionImpact(ctx context.Context, id string) (OrgDeletionImpact, error)
	PromoteMembership(ctx context.Context, unitID, id string) (Membership, error)
	ListUnitMembers(ctx context.Context, unitID string, includeDescendants bool, search string, asOf int64, page, pageSize int) ([]Person, int, error)
	ListUnitMemberships(ctx context.Context, unitID string, includeDescendants, includeEnded bool, search string, asOf int64, page, pageSize int) ([]Membership, int, error)
	GetOrgUnitRiskTrend(ctx context.Context, unitID string, includeDescendants bool) ([]OrgRiskTrendPoint, error)

	ListPersons(ctx context.Context, f PersonFilter, page, pageSize int) ([]Person, int, error)
	SearchPersons(ctx context.Context, search string, limit int) ([]PersonSearchRow, error)
	ListPersonsByAddresses(ctx context.Context, addresses []string) ([]Person, error)
	GetPerson(ctx context.Context, id string) (Person, error)
	CreatePerson(ctx context.Context, p Person) (Person, error)
	UpdatePerson(ctx context.Context, p Person) (Person, error)
	DeletePerson(ctx context.Context, id string) error
	ListPersonTags(ctx context.Context, f PersonFilter) ([]string, error)
	ListPersonMemberships(ctx context.Context, personID string, includeEnded bool) ([]Membership, error)
	CountUnplacedPersons(ctx context.Context) (int, error)
	GetPersonRiskProfile(ctx context.Context, personID string) (PersonRiskProfile, error)
	ListPersonFormSubmissions(ctx context.Context, personID string, page, pageSize int) ([]domainperson.PersonFormSubmission, int, error)
	ImportPersons(ctx context.Context, rows []PersonImportRow, rosterID, rosterName, note, source, placementMode string) (PersonImportResult, error)
	ResolveOrgPath(ctx context.Context, path string) (string, error)

	GetMembership(ctx context.Context, id string) (Membership, error)
	AssignMembership(ctx context.Context, m Membership) (Membership, error)
	EndMembership(ctx context.Context, id string) error

	CreateRoster(ctx context.Context, r Roster) (Roster, error)
	GetRoster(ctx context.Context, id string) (Roster, error)
	ListRosters(ctx context.Context, orgUnitID string, includeDescendants bool, search string, page, pageSize int) ([]Roster, int, error)
	SearchRosters(ctx context.Context, search string, limit int) ([]Roster, error)
	UpdateRoster(ctx context.Context, r Roster) (Roster, error)
	DeleteRoster(ctx context.Context, id string) error
	CreateRosterVersion(ctx context.Context, rosterID, note string, members []RosterMember) (RosterVersion, error)
	GetRosterVersion(ctx context.Context, id string) (RosterVersion, error)
	ListRosterVersions(ctx context.Context, rosterID string) ([]RosterVersion, error)
	ListRosterMembers(ctx context.Context, versionID string) ([]RosterMember, error)
	ListRosterMembersPage(ctx context.Context, versionID, search string, page, pageSize int) ([]RosterMember, int, error)
	ListPersonRosters(ctx context.Context, personID string) ([]PersonRosterRef, error)
	AddRosterMembers(ctx context.Context, versionID string, members []RosterMember) (int, error)
	RemoveRosterMember(ctx context.Context, versionID, personID string) error
	PublishRosterVersion(ctx context.Context, versionID string) (RosterVersion, error)
	DeleteRosterVersion(ctx context.Context, versionID string) error
	CountRosterVersionUsages(ctx context.Context, versionID string) (int, error)
	ListCampaignsByRosterVersion(ctx context.Context, versionID string) ([]RosterVersionUsage, error)
	DiffRosterVersions(ctx context.Context, fromVersionID, toVersionID string) (domainroster.Diff, error)

	// Flow sessions & analytics
	CreateFlowSession(ctx context.Context, s FlowSession) (FlowSession, error)
	GetFlowSessionByToken(ctx context.Context, tokenHash string) (FlowSession, error)
	GetFlowSessionByTarget(ctx context.Context, targetID string) (FlowSession, error)
	UpdateFlowSession(ctx context.Context, s FlowSession) (FlowSession, error)
	FinishFlowSession(ctx context.Context, id, status string) error
	BatchExpireFlowSessions(ctx context.Context, before doctime.Instant, limit int) ([]string, error)
	GetFlowJourney(ctx context.Context, tokenHash string) ([]domainflow.FlowJourneyEvent, int, error)
	GetFlowJourneyByTarget(ctx context.Context, targetID string) ([]domainflow.FlowJourneyEvent, int, error)
	GetPageFunnel(ctx context.Context, campaignID string) ([]domainflow.PageFunnelRow, error)
	GetBranchDistribution(ctx context.Context, campaignID string) ([]domainflow.BranchRow, error)

	// Notifications, settings, kits, exetools & maintenance
	CreateNotification(ctx context.Context, n Notification) (Notification, error)
	ListNotifications(ctx context.Context, page, pageSize int, unreadOnly bool, types []string) ([]Notification, int, error)
	CountNotificationStats(ctx context.Context) (NotificationStats, error)
	CountUnreadNotifications(ctx context.Context) (int, error)
	MarkNotificationRead(ctx context.Context, id string) error
	MarkAllNotificationsRead(ctx context.Context) error
	DeleteNotification(ctx context.Context, id string) error
	DeleteReadNotifications(ctx context.Context) (int, error)
	PruneStaleNotifications(ctx context.Context, before doctime.Instant, limit int) (int64, error)

	GetSystemSetting(ctx context.Context, key string) (string, bool, error)
	DeleteSystemSetting(ctx context.Context, key string) error
	SetSystemSetting(ctx context.Context, key, valueJSON string) error

	ListDrillKits(ctx context.Context, f domainkit.Filter) ([]domainkit.DrillKit, error)
	GetDrillKit(ctx context.Context, id string) (domainkit.DrillKit, error)
	CreateDrillKit(ctx context.Context, k domainkit.DrillKit) (domainkit.DrillKit, error)
	UpdateDrillKit(ctx context.Context, k domainkit.DrillKit) (domainkit.DrillKit, error)
	DeleteDrillKit(ctx context.Context, id string) error

	GetOperationalStats(ctx context.Context) (OperationalStats, error)
	GetReadinessSnapshot(ctx context.Context) (domainoperations.ReadinessSnapshot, error)
	BackupTo(ctx context.Context, destPath string) error
	DBPageStats(ctx context.Context) (allocatedBytes, freeBytes int64, err error)
	IncrementalVacuum(ctx context.Context, pages int) error
	Ping(ctx context.Context) error
}
