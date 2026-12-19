package beacon

import "fishtool/internal/doctime"

type ListenerStatus string

const ListenerRunning, ListenerStopped ListenerStatus = "running", "stopped"

func (s ListenerStatus) Valid() bool { return s == ListenerRunning || s == ListenerStopped }

type Listener struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	BindAddr  string          `json:"bind_addr"`
	Port      int             `json:"port"`
	Status    string          `json:"status"`
	CreatedAt doctime.Instant `json:"created_at"`
	UpdatedAt doctime.Instant `json:"updated_at"`
}

type Victim struct {
	ID              string          `json:"id"`
	ListenerID      string          `json:"listener_id"`
	PayloadID       string          `json:"payload_id"`
	CampaignID      string          `json:"campaign_id"`
	TargetID        string          `json:"target_id"`
	Hostname        string          `json:"hostname"`
	Username        string          `json:"username"`
	MACAddress      string          `json:"mac_address"`
	InternalIPs     string          `json:"internal_ips"`
	PublicIP        string          `json:"public_ip"`
	OSVersion       string          `json:"os_version"`
	Uptime          string          `json:"uptime"`
	ScreenshotFile  string          `json:"screenshot_file"`
	ScreenshotLocal string          `json:"screenshot_local"`
	SocketSourceIP  string          `json:"socket_source_ip"`
	ExtraJSON       string          `json:"extra_data"`
	FirstSeenAt     doctime.Instant `json:"first_seen_at"`
	LastSeenAt      doctime.Instant `json:"last_seen_at"`
	CreatedAt       doctime.Instant `json:"created_at"`
	UpdatedAt       doctime.Instant `json:"updated_at"`
}

type VictimActivityCounts struct {
	Active     int             `json:"active"`
	Offline    int             `json:"offline"`
	History    int             `json:"history"`
	LastSeenAt doctime.Instant `json:"last_seen_at"`
}

type VictimTagGroup struct {
	Tag       string          `json:"tag"`
	Runs      int             `json:"runs"`
	FirstSeen doctime.Instant `json:"first_seen"`
	LastSeen  doctime.Instant `json:"last_seen"`
}
