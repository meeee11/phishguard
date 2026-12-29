package dashboard

import (
	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	domaintracking "phishguard/internal/domain/tracking"
)

type CampaignOverview struct {
	CampaignTotal        int             `json:"campaign_total"`
	ArchivedCount        int             `json:"archived_count"`
	DraftCount           int             `json:"draft_count"`
	ScheduledCount       int             `json:"scheduled_count"`
	RunningCount         int             `json:"running_count"`
	PausedCount          int             `json:"paused_count"`
	CompletedCount       int             `json:"completed_count"`
	CancelledCount       int             `json:"cancelled_count"`
	TargetTotal          int             `json:"target_total"`
	UniqueTargetsCovered int             `json:"unique_targets_covered"`
	OrgPeopleTotal       int             `json:"org_people_total"`
	SmtpAccountTotal     int             `json:"smtp_account_total"`
	SmtpPoolTotal        int             `json:"smtp_pool_total"`
	BeaconHostTotal      int             `json:"beacon_host_total"`
	CampaignBeaconHits   int             `json:"campaign_beacon_hits"`
	PendingJobs          int             `json:"pending_jobs"`
	RunningJobs          int             `json:"running_jobs"`
	NextScheduledAt      doctime.Instant `json:"next_scheduled_at,omitempty"`
}

type EventDayCount struct {
	Date      string `json:"date"`
	Sent      int    `json:"sent"`
	Opened    int    `json:"opened"`
	Clicked   int    `json:"clicked"`
	Submitted int    `json:"submitted"`
}

type LiveHitEvent struct {
	ID          string          `json:"id"`
	CampaignID  string          `json:"campaign_id"`
	EventType   string          `json:"event_type"`
	TargetEmail string          `json:"target_email"`
	TargetName  string          `json:"target_name,omitempty"`
	Department  string          `json:"department,omitempty"`
	CreatedAt   doctime.Instant `json:"created_at"`
}

type LiveCampaign struct {
	Campaign   domaincampaign.Campaign       `json:"campaign"`
	Funnel     domaintracking.CampaignFunnel `json:"funnel"`
	RecentHits []LiveHitEvent                `json:"recent_hits"`
}

type RiskOrgUnit struct {
	OrgUnitID  string  `json:"org_unit_id,omitempty"`
	Path       string  `json:"path"`
	Company    string  `json:"company,omitempty"`
	Department string  `json:"department,omitempty"`
	Campaigns  int     `json:"campaigns"`
	Sent       int     `json:"sent"`
	Clicked    int     `json:"clicked"`
	Submitted  int     `json:"submitted"`
	ClickRate  float64 `json:"click_rate"`
	SubmitRate float64 `json:"submit_rate"`
}

type CampaignTrendPoint struct {
	CampaignID string          `json:"campaign_id"`
	Name       string          `json:"name"`
	Status     string          `json:"status"`
	CreatedAt  doctime.Instant `json:"created_at"`
	Sent       int             `json:"sent"`
	Clicked    int             `json:"clicked"`
	Submitted  int             `json:"submitted"`
	ClickRate  float64         `json:"click_rate"`
	SubmitRate float64         `json:"submit_rate"`
}
