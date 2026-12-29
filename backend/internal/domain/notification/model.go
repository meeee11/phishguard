package notification

import "phishguard/internal/doctime"

const (
	LevelInfo, LevelWarning, LevelCritical        = "info", "warning", "critical"
	TypeCampaignCompleted, TypeCampaignAutoPaused = "campaign_completed", "campaign_auto_paused"
	TypeCredentialSubmitted, TypeFileDownloaded   = "credential_submitted", "file_downloaded"
	TypeFormSubmitAbuse, TypeTest                 = "form_submit_abuse", "test"
)

func ValidLevel(l string) bool { return l == LevelInfo || l == LevelWarning || l == LevelCritical }

type Notification struct {
	ID         string          `json:"id"`
	Level      string          `json:"level"`
	Type       string          `json:"type"`
	Title      string          `json:"title"`
	Body       string          `json:"body"`
	Link       string          `json:"link"`
	CampaignID string          `json:"campaign_id,omitempty"`
	Read       bool            `json:"read"`
	CreatedAt  doctime.Instant `json:"created_at"`
}

type NotificationStats struct {
	Total    int `json:"total"`
	Unread   int `json:"unread"`
	Today    int `json:"today"`
	Abnormal int `json:"abnormal"`
}
