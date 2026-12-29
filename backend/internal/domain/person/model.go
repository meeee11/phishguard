package person

import "phishguard/internal/doctime"

type RiskLevel string

const (
	StatusActive                                                     = "active"
	AddressKindWork, AddressKindPersonal, AddressKindOther           = "work", "personal", "other"
	RiskLow, RiskMedium, RiskHigh                          RiskLevel = "low", "medium", "high"
	riskHighSubmits, riskHighClicks, riskMediumOpens                 = 1, 3, 5
	RiskReasonSubmitted, RiskReasonRepeatClick                       = "submitted_credentials", "clicked_repeatedly"
	RiskReasonClicked, RiskReasonOpensOnly                           = "clicked_link", "opened_repeatedly"
	ImportModeMove, ImportModeAdd                                    = "move", "add"
)

func ValidAddressKind(k string) bool {
	return k == AddressKindWork || k == AddressKindPersonal || k == AddressKindOther
}

type Person struct {
	ID             string          `json:"id"`
	DisplayName    string          `json:"display_name"`
	Status         string          `json:"status"`
	Notes          string          `json:"notes"`
	Addresses      []Address       `json:"addresses"`
	PrimaryAddress string          `json:"primary_address,omitempty"`
	OrgUnitID      string          `json:"org_unit_id,omitempty"`
	OrgPath        string          `json:"org_path,omitempty"`
	Tags           []string        `json:"tags,omitempty"`
	AddressCount   int             `json:"address_count"`
	PlacementCount int             `json:"placement_count"`
	CreatedAt      doctime.Instant `json:"created_at"`
	UpdatedAt      doctime.Instant `json:"updated_at"`
}

type Address struct {
	ID        string          `json:"id"`
	PersonID  string          `json:"person_id"`
	Address   string          `json:"address"`
	Kind      string          `json:"kind"`
	IsPrimary bool            `json:"is_primary"`
	CreatedAt doctime.Instant `json:"created_at"`
	UpdatedAt doctime.Instant `json:"updated_at"`
}

type PersonCampaignRisk struct {
	CampaignID     string          `json:"campaign_id"`
	CampaignName   string          `json:"campaign_name"`
	CampaignStatus string          `json:"campaign_status"`
	SentAt         doctime.Instant `json:"sent_at"`
	Opens          int             `json:"opens"`
	Clicks         int             `json:"clicks"`
	Submits        int             `json:"submits"`
	LastEventAt    doctime.Instant `json:"last_event_at"`
}

type PersonRiskProfile struct {
	PersonID          string               `json:"person_id"`
	PrimaryAddress    string               `json:"primary_address"`
	Campaigns         []PersonCampaignRisk `json:"campaigns"`
	TotalCampaigns    int                  `json:"total_campaigns"`
	TotalOpens        int                  `json:"total_opens"`
	TotalClicks       int                  `json:"total_clicks"`
	TotalSubmits      int                  `json:"total_submits"`
	ExcludedCampaigns int                  `json:"excluded_campaigns"`
	LastCompromiseAt  doctime.Instant      `json:"last_compromise_at"`
	Level             RiskLevel            `json:"risk_level"`
	Reasons           []string             `json:"risk_reasons,omitempty"`
}

func (p *PersonRiskProfile) Grade() {
	switch {
	case p.TotalSubmits >= riskHighSubmits, p.TotalClicks >= riskHighClicks:
		p.Level = RiskHigh
	case p.TotalClicks > 0, p.TotalOpens >= riskMediumOpens:
		p.Level = RiskMedium
	default:
		p.Level = RiskLow
	}
	if p.TotalSubmits >= riskHighSubmits {
		p.Reasons = append(p.Reasons, RiskReasonSubmitted)
	}
	switch {
	case p.TotalClicks >= riskHighClicks:
		p.Reasons = append(p.Reasons, RiskReasonRepeatClick)
	case p.TotalClicks > 0:
		p.Reasons = append(p.Reasons, RiskReasonClicked)
	case p.TotalOpens >= riskMediumOpens && p.TotalSubmits == 0:
		p.Reasons = append(p.Reasons, RiskReasonOpensOnly)
	}
}

type PersonFormSubmission struct {
	EventID, CampaignID, CampaignName, CampaignStatus, TargetID, Email string
	PageID, PagePath, PageTitle, IP, UserAgent, MetadataJSON           string
	CreatedAt                                                          doctime.Instant
}

type Filter struct {
	Search, OrgUnitID, RosterVersionID, Address, Tag, Status string
	IncludeDescendants, Unplaced                             bool
	AsOf                                                     int64
}

type ImportRow struct {
	DisplayName, Status, Notes, OrgUnitID, Title, Tags string
	Addresses                                          []Address
}

type ImportResult struct {
	Created, Updated, Unplaced, VersionNo, MemberCount, ClosedPlacements int
	PersonIDs                                                            []string
	RosterID, VersionID                                                  string
}

type SearchRow struct{ ID, DisplayName, PrimaryAddress, Status string }
