package sqlite

import (
	domaincampaign "phishguard/internal/domain/campaign"
	domainperson "phishguard/internal/domain/person"
	domainsite "phishguard/internal/domain/site"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/store"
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
	ErrOrgUnitKind                = store.ErrOrgUnitKind
	ErrSMTPAccountInUse           = store.ErrSMTPAccountInUse
	ErrSmtpPoolNameExists         = store.ErrSmtpPoolNameExists
	ErrSmtpPoolInUse              = store.ErrSmtpPoolInUse
	ErrEmailTemplateInUse         = store.ErrEmailTemplateInUse
	ErrRosterNameExists           = store.ErrRosterNameExists
	ErrMembershipOverlap          = store.ErrMembershipOverlap
	ErrMembershipWindowInvalid    = store.ErrMembershipWindowInvalid
	ErrMembershipEnded            = store.ErrMembershipEnded
	ErrSmtpPoolMemberMissing      = store.ErrSmtpPoolMemberMissing
	ErrCampaignSenderRouteMissing = store.ErrCampaignSenderRouteMissing
	ErrMultiplePrimaryAddresses   = store.ErrMultiplePrimaryAddresses
	ErrAddressNotOwned            = store.ErrAddressNotOwned
	ErrRosterFull                 = store.ErrRosterFull
	ErrTooManyTargets             = store.ErrTooManyTargets
	ErrCampaignTerminal           = store.ErrCampaignTerminal
	ErrHeaderExists               = store.ErrHeaderExists
)

const MaxRosterMembers = store.MaxRosterMembers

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
