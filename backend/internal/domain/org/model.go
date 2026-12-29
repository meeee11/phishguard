package org

import "phishguard/internal/doctime"

const (
	KindCompany, KindDepartment            = "company", "department"
	SourceImport, SourceManual, SourceSync = "import", "manual", "sync"
)

func ValidKind(k string) bool   { return k == KindCompany || k == KindDepartment }
func ValidSource(s string) bool { return s == SourceImport || s == SourceManual || s == SourceSync }

type Unit struct {
	ID          string          `json:"id"`
	ParentID    string          `json:"parent_id"`
	Kind        string          `json:"kind"`
	Name        string          `json:"name"`
	Path        string          `json:"path"`
	Code        string          `json:"code"`
	Industry    string          `json:"industry"`
	Notes       string          `json:"notes"`
	NamePath    string          `json:"name_path"`
	Depth       int             `json:"depth"`
	ChildCount  int             `json:"child_count"`
	MemberCount int             `json:"member_count"`
	CreatedAt   doctime.Instant `json:"created_at"`
	UpdatedAt   doctime.Instant `json:"updated_at"`
}

type Membership struct {
	ID              string          `json:"id"`
	PersonID        string          `json:"person_id"`
	OrgUnitID       string          `json:"org_unit_id"`
	Title           string          `json:"title"`
	Tags            string          `json:"tags"`
	Source          string          `json:"source"`
	RosterVersionID string          `json:"roster_version_id"`
	ValidFrom       doctime.Instant `json:"valid_from"`
	ValidTo         doctime.Instant `json:"valid_to"`
	IsPrimary       bool            `json:"is_primary"`
	CreatedAt       doctime.Instant `json:"created_at"`
	UpdatedAt       doctime.Instant `json:"updated_at"`
	PersonName      string          `json:"person_name,omitempty"`
	PrimaryAddr     string          `json:"primary_address,omitempty"`
	UnitName        string          `json:"unit_name,omitempty"`
	UnitPath        string          `json:"unit_path,omitempty"`
}

func (m Membership) Active() bool {
	now := doctime.Now().UnixMilli()
	return (!m.ValidTo.Valid() || m.ValidTo.UnixMilli() > now) && (!m.ValidFrom.Valid() || m.ValidFrom.UnixMilli() <= now)
}

type Stats struct {
	Units          int `json:"units"`
	Companies      int `json:"companies"`
	Departments    int `json:"departments"`
	PeopleAssigned int `json:"people_assigned"`
	Rosters        int `json:"rosters"`
	NewUnits       int `json:"new_units_month"`
	NewPeople      int `json:"new_people_month"`
	NewRosters     int `json:"new_rosters_month"`
}

type RiskTrendPoint struct {
	CampaignID   string          `json:"campaign_id"`
	CampaignName string          `json:"campaign_name"`
	CreatedAt    doctime.Instant `json:"created_at"`
	Targets      int             `json:"targets"`
	Sent         int             `json:"sent"`
	Opened       int             `json:"opened"`
	Clicked      int             `json:"clicked"`
	Submitted    int             `json:"submitted"`
	OpenRate     float64         `json:"open_rate"`
	ClickRate    float64         `json:"click_rate"`
	SubmitRate   float64         `json:"submit_rate"`
}

type DeletionImpact struct {
	Children          int `json:"children"`
	ActiveMemberships int `json:"active_memberships"`
	EndedMemberships  int `json:"ended_memberships"`
	RostersScoped     int `json:"rosters_scoped"`
	CampaignsScoped   int `json:"campaigns_scoped"`
}
