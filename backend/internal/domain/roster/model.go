package roster

import "phishguard/internal/doctime"

type Roster struct {
	ID          string          `json:"id"`
	OrgUnitID   string          `json:"org_unit_id"`
	Name        string          `json:"name"`
	Notes       string          `json:"notes"`
	OrgUnitName string          `json:"org_unit_name,omitempty"`
	MemberCount int             `json:"member_count"`
	UsageCount  int             `json:"usage_count"`
	CreatedAt   doctime.Instant `json:"created_at"`
	UpdatedAt   doctime.Instant `json:"updated_at"`
}

type Usage struct {
	CampaignID   string `json:"campaign_id"`
	CampaignName string `json:"campaign_name"`
	Status       string `json:"status"`
	TargetCount  int    `json:"target_count"`
}

type Member struct {
	RosterID    string `json:"roster_id"`
	PersonID    string `json:"person_id"`
	AddressID   string `json:"address_id"`
	Address     string `json:"address"`
	DisplayName string `json:"display_name"`
	Status      string `json:"status"`
}

type PersonRef struct {
	RosterID    string          `json:"roster_id"`
	RosterName  string          `json:"roster_name"`
	MemberCount int             `json:"member_count"`
	LastAddedAt doctime.Instant `json:"last_added_at"`
}
