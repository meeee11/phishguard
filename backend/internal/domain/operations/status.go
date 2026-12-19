package operations

import "fishtool/internal/doctime"

type EntityCounts struct {
	Campaigns        int `json:"campaigns"`
	EmailTemplates   int `json:"email_templates"`
	SMTPAccounts     int `json:"smtp_accounts"`
	ActiveSMTP       int `json:"active_smtp"`
	SiteServices     int `json:"site_services"`
	RunningSites     int `json:"running_sites"`
	Scenarios        int `json:"scenarios"`
	Attachments      int `json:"attachments"`
	BeaconListeners  int `json:"beacon_listeners"`
	RunningListeners int `json:"running_listeners"`
	BeaconVictims    int `json:"beacon_victims"`
}

type QueueStats struct {
	PendingTargets int             `json:"pending_targets"`
	PendingJobs    int             `json:"pending_jobs"`
	RunningJobs    int             `json:"running_jobs"`
	FailedJobs     int             `json:"failed_jobs"`
	LastFailureAt  doctime.Instant `json:"last_failure_at,omitempty"`
}

type Stats struct {
	DatabaseAllocatedBytes int64        `json:"database_allocated_bytes"`
	Entities               EntityCounts `json:"entities"`
	Queue                  QueueStats   `json:"queue"`
}

type ReadinessSnapshot struct {
	Campaigns                                                                              int
	HasOrgUnits, HasPersons, HasSMTP, HasTemplates, HasScenarios, HasSites, HasRunningSite bool
}
