package store

import "errors"

// MaxRosterMembers bounds cumulative members in one roster.
const MaxRosterMembers = 20000

// Storage contract sentinel errors mapped by identity in callers (404/409/422).
var (
	ErrNotFound                   = errors.New("not found")
	ErrSessionExpired             = errors.New("session expired")
	ErrAdminNotActive             = errors.New("existing user account is not active")
	ErrPersonExists               = errors.New("address already belongs to another person")
	ErrNoAddress                  = errors.New("person needs at least one address")
	ErrInvalidAddress             = errors.New("invalid mailbox address")
	ErrMembershipExists           = errors.New("person is already placed in this org unit")
	ErrOrgUnitExists              = errors.New("org unit name already exists among siblings")
	ErrOrgUnitInUse               = errors.New("org unit still has children or members")
	ErrOrgUnitCycle               = errors.New("cannot move an org unit into its own subtree")
	ErrOrgUnitHasHistory          = errors.New("org unit still has placement history")
	ErrOrgUnitKind                = errors.New("org unit kind does not fit its position")
	ErrSMTPAccountInUse           = errors.New("smtp account is still referenced by campaigns")
	ErrEmailTemplateInUse         = errors.New("email template is still referenced by campaigns")
	ErrAddressNotOwned            = errors.New("address does not belong to this person")
	ErrRosterFull                 = errors.New("roster is full")
	ErrTooManyTargets             = errors.New("too many targets in one enrollment")
	ErrCampaignTerminal           = errors.New("campaign is in a terminal state")
	ErrCampaignAlreadyArchived    = errors.New("campaign is already archived")
	ErrCampaignNotArchivable      = errors.New("only completed or cancelled campaigns can be archived")
	ErrCampaignNotArchived        = errors.New("campaign is not archived")
	ErrCampaignArchiveChanged     = errors.New("campaign rows changed while packaging the archive")
	ErrTargetClaimLost            = errors.New("target claim was lost before its outcome was recorded")
	ErrMembershipOverlap          = errors.New("membership window overlaps an existing placement")
	ErrMembershipWindowInvalid    = errors.New("membership window is invalid (ends before it starts)")
	ErrMultiplePrimaryAddresses   = errors.New("a person has at most one primary address")
	ErrRosterNameExists           = errors.New("roster name already exists")
	ErrSmtpPoolNameExists         = errors.New("smtp pool name already exists")
	ErrSmtpPoolInUse              = errors.New("smtp pool is still referenced by campaigns")
	ErrMembershipEnded            = errors.New("membership window is closed (placement ended)")
	ErrSmtpPoolMemberMissing      = errors.New("pool member references an smtp account that does not exist")
	ErrCampaignSenderRouteMissing = errors.New("campaign sender route references a missing org unit or smtp account")
	ErrListenerInUse              = errors.New("listener is still referenced by build recipes")
	ErrRevisionConflict           = errors.New("revision conflict")
	ErrBuildRecipeInUse           = errors.New("build recipe is still referenced by campaigns")
	ErrProfileInUse               = errors.New("profile is still referenced by build recipes")
	ErrHostMergeSame              = errors.New("cannot merge a host into itself")
	ErrEvidencePinnedLimit        = errors.New("pinned evidence quota exceeded")
	ErrHeaderExists               = errors.New("runtime header already exists")
)
