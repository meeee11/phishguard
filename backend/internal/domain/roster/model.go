package roster

import "phishguard/internal/doctime"

const StatusDraft, StatusPublished = "draft", "published"

type Roster struct {
	ID              string          `json:"id"`
	OrgUnitID       string          `json:"org_unit_id"`
	Name            string          `json:"name"`
	Notes           string          `json:"notes"`
	OrgUnitName     string          `json:"org_unit_name,omitempty"`
	VersionCount    int             `json:"version_count"`
	LatestVersionNo int             `json:"latest_version_no"`
	CreatedAt       doctime.Instant `json:"created_at"`
	UpdatedAt       doctime.Instant `json:"updated_at"`
}

type Version struct {
	ID          string          `json:"id"`
	RosterID    string          `json:"roster_id"`
	VersionNo   int             `json:"version_no"`
	Status      string          `json:"status"`
	Note        string          `json:"note"`
	MemberCount int             `json:"member_count"`
	UsageCount  int             `json:"usage_count"`
	CreatedAt   doctime.Instant `json:"created_at"`
	RosterName  string          `json:"roster_name,omitempty"`
}

func (v Version) Editable() bool { return v.Status == StatusDraft }

type VersionUsage struct {
	CampaignID   string `json:"campaign_id"`
	CampaignName string `json:"campaign_name"`
	Status       string `json:"status"`
	TargetCount  int    `json:"target_count"`
}

type Member struct {
	VersionID   string `json:"version_id"`
	PersonID    string `json:"person_id"`
	AddressID   string `json:"address_id"`
	Address     string `json:"address"`
	DisplayName string `json:"display_name"`
	Status      string `json:"status"`
}

type PersonRef struct {
	RosterID        string          `json:"roster_id"`
	RosterName      string          `json:"roster_name"`
	LatestVersionID string          `json:"latest_version_id"`
	LatestVersionNo int             `json:"latest_version_no"`
	VersionCount    int             `json:"version_count"`
	LastAddedAt     doctime.Instant `json:"last_added_at"`
}

type Diff struct {
	Added   []Member `json:"added"`
	Removed []Member `json:"removed"`
}
