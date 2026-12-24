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
	PayloadID      string
	HostID         string
}

type ObservationQuery struct {
	Page, PageSize int
	CampaignID     string
	PayloadID      string
	HostID         string
	ModuleType     string
}

type EvidenceQuery struct {
	Page, PageSize int
	CampaignID     string
	PayloadID      string
	HostID         string
	Category       string
	Pinned         *bool
}

type EvidenceQuota struct {
	Files       int   `json:"files"`
	PinnedFiles int   `json:"pinned_files"`
	Bytes       int64 `json:"bytes"`
}
