package sqlite

import (
	domaincampaign "fishtool/internal/domain/campaign"
	domainperson "fishtool/internal/domain/person"
	domainsite "fishtool/internal/domain/site"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/store"
)

var _ store.Store = (*Store)(nil)

var (
	ErrNotFound                  = store.ErrNotFound
	ErrSessionExpired            = store.ErrSessionExpired
	ErrAdminNotActive            = store.ErrAdminNotActive
	ErrPersonExists              = store.ErrPersonExists
	ErrNoAddress                 = store.ErrNoAddress
	ErrInvalidAddress            = store.ErrInvalidAddress
	ErrMembershipExists          = store.ErrMembershipExists
	ErrOrgUnitExists             = store.ErrOrgUnitExists
	ErrOrgUnitInUse              = store.ErrOrgUnitInUse
	ErrOrgUnitCycle              = store.ErrOrgUnitCycle
	ErrOrgUnitHasHistory         = store.ErrOrgUnitHasHistory
	ErrOrgUnitKind               = store.ErrOrgUnitKind
	ErrRosterVersionFrozen       = store.ErrRosterVersionFrozen
	ErrRosterVersionPublished    = store.ErrRosterVersionPublished
	ErrRosterVersionInUse        = store.ErrRosterVersionInUse
	ErrRosterHasPublishedVersion = store.ErrRosterHasPublishedVersion
	ErrRosterInUse               = store.ErrRosterInUse
	ErrSMTPAccountInUse          = store.ErrSMTPAccountInUse
	ErrSmtpPoolNameExists        = store.ErrSmtpPoolNameExists
	ErrSmtpPoolInUse             = store.ErrSmtpPoolInUse
	ErrEmailTemplateInUse        = store.ErrEmailTemplateInUse
	ErrPersonInPublishedRoster   = store.ErrPersonInPublishedRoster
	ErrRosterNameExists          = store.ErrRosterNameExists
	ErrMembershipOverlap         = store.ErrMembershipOverlap
	ErrMembershipWindowInvalid   = store.ErrMembershipWindowInvalid
	ErrMembershipEnded           = store.ErrMembershipEnded
	ErrSmtpPoolMemberMissing     = store.ErrSmtpPoolMemberMissing
	ErrSmtpPoolRouteMissing      = store.ErrSmtpPoolRouteMissing
	ErrMultiplePrimaryAddresses  = store.ErrMultiplePrimaryAddresses
	ErrRosterNameAmbiguous       = store.ErrRosterNameAmbiguous
	ErrRosterDiffCrossRoster     = store.ErrRosterDiffCrossRoster
	ErrRosterDiffOrder           = store.ErrRosterDiffOrder
	ErrAddressNotOwned           = store.ErrAddressNotOwned
	ErrRosterVersionFull         = store.ErrRosterVersionFull
	ErrTooManyTargets            = store.ErrTooManyTargets
	ErrCampaignTerminal          = store.ErrCampaignTerminal

	ParseBatchSchedule     = domaincampaign.ParseBatchSchedule
	NormalizeBatchSchedule = domaincampaign.NormalizeBatchSchedule
	NormalizeScheduleTime  = domaincampaign.NormalizeScheduleTime
	ParseScheduleTime      = domaincampaign.ParseScheduleTime
	FormatJobTime          = domaincampaign.FormatJobTime
)

const (
	MaxRosterMembersPerVersion = store.MaxRosterMembersPerVersion
	DropEmailBlocked           = domaintracking.DropEmailBlocked
	DropDuplicateSubmit        = domaintracking.DropDuplicateSubmit
	DropScanner                = domaintracking.DropScanner
	DropInvalidToken           = domaintracking.DropInvalidToken
)

type (
	DropEvent              = domaintracking.DropEvent
	EventExtent            = domaintracking.EventExtent
	StageDayCount          = domaintracking.StageDayCount
	PersonFilter           = domainperson.Filter
	PersonImportRow        = domainperson.ImportRow
	PersonImportResult     = domainperson.ImportResult
	CampaignDeletionImpact = domaincampaign.DeletionImpact
	SiteDeletionImpact     = domainsite.DeletionImpact
	SiteDashboardSummary   = domainsite.DashboardSummary
)
