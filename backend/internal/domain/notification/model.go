package notification

import "phishguard/internal/doctime"

const (
	LevelInfo, LevelWarning, LevelCritical        = "info", "warning", "critical"
	TypeCampaignCompleted, TypeCampaignAutoPaused = "campaign_completed", "campaign_auto_paused"
	TypeLinkClicked                               = "link_clicked"
	TypeCredentialSubmitted, TypeFileDownloaded   = "credential_submitted", "file_downloaded"
	TypeFormSubmitAbuse, TypeTest                 = "form_submit_abuse", "test"
)

var (
	allWebhookEvents = []string{
		TypeLinkClicked,
		TypeFileDownloaded,
		TypeCredentialSubmitted,
		TypeCampaignCompleted,
		TypeCampaignAutoPaused,
		TypeFormSubmitAbuse,
	}
	defaultWebhookEvents = []string{
		TypeFileDownloaded,
		TypeCredentialSubmitted,
		TypeCampaignCompleted,
		TypeCampaignAutoPaused,
		TypeFormSubmitAbuse,
	}
)

func AllWebhookEvents() []string     { return append([]string(nil), allWebhookEvents...) }
func DefaultWebhookEvents() []string { return append([]string(nil), defaultWebhookEvents...) }

func ValidWebhookEvent(ev string) bool {
	for _, known := range allWebhookEvents {
		if ev == known {
			return true
		}
	}
	return false
}

// NormalizeWebhookEvents deduplicates known events into canonical order.
// Returns the normalized slice and any unrecognized event name.
func NormalizeWebhookEvents(raw []string) ([]string, string) {
	seen := make(map[string]struct{}, len(raw))
	for _, ev := range raw {
		if !ValidWebhookEvent(ev) {
			return nil, ev
		}
		seen[ev] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for _, known := range allWebhookEvents {
		if _, ok := seen[known]; ok {
			out = append(out, known)
		}
	}
	return out, ""
}

func EffectiveWebhookEvents(stored []string) []string {
	if len(stored) == 0 {
		return DefaultWebhookEvents()
	}
	out, bad := NormalizeWebhookEvents(stored)
	if bad != "" || len(out) == 0 {
		return DefaultWebhookEvents()
	}
	return out
}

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
