package campaign

import (
	"phishguard/internal/doctime"
	domaintracking "phishguard/internal/domain/tracking"
)

type (
	WarRoomCampaignMeta struct {
		ID           string          `json:"id"`
		Name         string          `json:"name"`
		OrgName      string          `json:"org_name"`
		Status       string          `json:"status"`
		SiteName     string          `json:"site_name"`
		TemplateName string          `json:"template_name"`
		TargetCount  int             `json:"target_count"`
		CreatedAt    doctime.Instant `json:"created_at"`
		StartedAt    doctime.Instant `json:"started_at"`
		ScheduledAt  doctime.Instant `json:"scheduled_at"`
		ServerNow    doctime.Instant `json:"server_now"`
	}
	WarRoomMetrics struct {
		RiskIndex          int     `json:"risk_index"`
		DeliveryPct        float64 `json:"delivery_pct"`
		OpenRate           float64 `json:"open_rate"`
		ClickRate          float64 `json:"click_rate"`
		DownloadRate       float64 `json:"download_rate"`
		SubmitRate         float64 `json:"submit_rate"`
		QRRate             float64 `json:"qr_rate"`
		Downloaded         int     `json:"downloaded"`
		PayloadExecuted    int     `json:"payload_executed"`
		MedianTimeToClick  int     `json:"median_time_to_click"`
		MedianTimeToSubmit int     `json:"median_time_to_submit"`
	}
	WarRoomTimelinePoint struct {
		Label     string          `json:"label"`
		At        doctime.Instant `json:"at"`
		Sent      int             `json:"sent"`
		Opened    int             `json:"opened"`
		Clicked   int             `json:"clicked"`
		Submitted int             `json:"submitted"`
	}
	WarRoomDepartmentRow struct {
		OrgUnitID  string  `json:"org_unit_id"`
		Name       string  `json:"name"`
		Path       string  `json:"path"`
		Targets    int     `json:"targets"`
		Sent       int     `json:"sent"`
		Opened     int     `json:"opened"`
		Clicked    int     `json:"clicked"`
		Submitted  int     `json:"submitted"`
		ClickRate  float64 `json:"click_rate"`
		SubmitRate float64 `json:"submit_rate"`
		RiskScore  int     `json:"risk_score"`
	}
	WarRoomGeoRegion struct {
		Region    string `json:"region"`
		Country   string `json:"country,omitempty"`
		Province  string `json:"province,omitempty"`
		City      string `json:"city,omitempty"`
		Hits      int    `json:"hits"`
		Clicks    int    `json:"clicks"`
		Submits   int    `json:"submits"`
		IsPrivate bool   `json:"is_private"`
		IsZone    bool   `json:"is_zone,omitempty"`
	}
	WarRoomDeviceStat struct {
		OS    string  `json:"os"`
		Count int     `json:"count"`
		Pct   float64 `json:"pct"`
	}
	WarRoomWaveJob struct {
		ID          string          `json:"id"`
		BatchNo     int             `json:"batch_no"`
		Kind        string          `json:"kind"`
		Status      string          `json:"status"`
		SentCount   int             `json:"sent_count"`
		FailedCount int             `json:"failed_count"`
		RunAt       doctime.Instant `json:"run_at"`
	}
	WarRoomWaves struct {
		TotalJobs     int              `json:"total_jobs"`
		RunningJobs   int              `json:"running_jobs"`
		PendingJobs   int              `json:"pending_jobs"`
		SucceededJobs int              `json:"succeeded_jobs"`
		FailedJobs    int              `json:"failed_jobs"`
		NextRunAt     doctime.Instant  `json:"next_run_at"`
		RecentJobs    []WarRoomWaveJob `json:"recent_jobs"`
	}
	WarRoomShield struct {
		ScannerFiltered  int `json:"scanner_filtered"`
		DuplicateDropped int `json:"duplicate_dropped"`
		BlockedEmailDrop int `json:"blocked_email_dropped"`
		InvalidTokenDrop int `json:"invalid_token_dropped"`
		OtherDropped     int `json:"other_dropped"`
		TotalShielded    int `json:"total_shielded"`
	}
	WarRoomFeedItem struct {
		ID               string          `json:"id"`
		EventType        string          `json:"event_type"`
		Detail           string          `json:"detail,omitempty"`
		TargetMasked     string          `json:"target_masked"`
		TargetLabel      string          `json:"target_label"`
		Department       string          `json:"department"`
		IPMasked         string          `json:"ip_masked"`
		IP               string          `json:"ip"`
		Location         string          `json:"location"`
		OS               string          `json:"os"`
		Browser          string          `json:"browser"`
		ScannerSuspected bool            `json:"scanner_suspected"`
		CreatedAt        doctime.Instant `json:"created_at"`
	}
	CampaignWarRoomResponse struct {
		Campaign          WarRoomCampaignMeta           `json:"campaign"`
		Funnel            domaintracking.CampaignFunnel `json:"funnel"`
		Metrics           WarRoomMetrics                `json:"metrics"`
		TimelineMode      string                        `json:"timeline_mode"`
		Timeline          []WarRoomTimelinePoint        `json:"timeline"`
		Departments       []WarRoomDepartmentRow        `json:"departments"`
		GeoIPInstalled    bool                          `json:"geoip_installed"`
		IntranetZoneCount int                           `json:"intranet_zone_count"`
		GeoRegions        []WarRoomGeoRegion            `json:"geo_regions"`
		Devices           []WarRoomDeviceStat           `json:"devices"`
		Waves             WarRoomWaves                  `json:"waves"`
		Shield            WarRoomShield                 `json:"shield"`
		LiveFeed          []WarRoomFeedItem             `json:"live_feed"`
	}
)
