package model

// HostQuery filters paginated host queries.
type HostQuery struct {
	Page, PageSize int
	CampaignID     string
	ListenerID     string
	Search         string
	Activity       string
	Sort           string
}

type RunQuery struct {
	Page, PageSize int
	CampaignID     string
	ListenerID     string
	PayloadID      string
	HostID         string
	Search         string
}

type ObservationQuery struct {
	Page, PageSize int
	CampaignID     string
	PayloadID      string
	HostID         string
	RunID          string
	ModuleType     string
}

type EvidenceQuery struct {
	Page, PageSize int
	CampaignID     string
	PayloadID      string
	HostID         string
	RunID          string
	Category       string
	Pinned         *bool
}

type EvidenceQuota struct {
	Files                     int   `json:"files"`
	PinnedFiles               int   `json:"pinned_files"`
	Bytes                     int64 `json:"bytes"`
	PinnedBytes               int64 `json:"pinned_bytes"`
	MaxBytes                  int64 `json:"max_bytes"`
	MaxPinnedGlobalFiles      int   `json:"max_pinned_global_files"`
	MaxPinnedGlobalBytes      int64 `json:"max_pinned_global_bytes"`
	MaxPinnedPerCampaignFiles int   `json:"max_pinned_per_campaign_files"`
	MaxPinnedPerCampaignBytes int64 `json:"max_pinned_per_campaign_bytes"`
}
