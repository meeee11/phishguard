package campaign

import "phishguard/internal/doctime"

type CanaryTarget struct {
	ID              string          `json:"id"`
	CampaignID      string          `json:"campaign_id"`
	Email           string          `json:"email"`
	DisplayName     string          `json:"display_name"`
	SMTPAccountID   string          `json:"smtp_account_id"`
	SMTPAccountName string          `json:"smtp_account_name"`
	SendStatus      string          `json:"send_status"`
	SendError       string          `json:"send_error"`
	SentAt          doctime.Instant `json:"sent_at"`
	OpenedAt        doctime.Instant `json:"opened_at"`
	ClickedAt       doctime.Instant `json:"clicked_at"`
	QRScannedAt     doctime.Instant `json:"qr_scanned_at"`
	VisitedAt       doctime.Instant `json:"visited_at"`
	DownloadedAt    doctime.Instant `json:"downloaded_at"`
	SubmittedAt     doctime.Instant `json:"submitted_at"`
	CallbackAt      doctime.Instant `json:"callback_at"`
	LastEventType   string          `json:"last_event_type"`
	LastEventAt     doctime.Instant `json:"last_event_at"`
	LastIP          string          `json:"last_ip"`
	CreatedAt       doctime.Instant `json:"created_at"`
	UpdatedAt       doctime.Instant `json:"updated_at"`
}

type CanaryToken struct {
	ID             string          `json:"id"`
	CampaignID     string          `json:"campaign_id"`
	CanaryTargetID string          `json:"canary_target_id"`
	TokenHash      string          `json:"-"`
	TokenType      string          `json:"token_type"`
	ParentTokenID  string          `json:"parent_token_id"`
	Label          string          `json:"label"`
	ExpiresAt      doctime.Instant `json:"expires_at"`
	FirstSeenAt    doctime.Instant `json:"first_seen_at"`
	LastSeenAt     doctime.Instant `json:"last_seen_at"`
	CreatedAt      doctime.Instant `json:"created_at"`
}

type CanaryEvent struct {
	ID             string          `json:"id"`
	CampaignID     string          `json:"campaign_id"`
	CanaryTargetID string          `json:"canary_target_id"`
	TargetEmail    string          `json:"target_email,omitempty"`
	TokenID        string          `json:"token_id,omitempty"`
	EventType      string          `json:"event_type"`
	PageID         string          `json:"page_id,omitempty"`
	IP             string          `json:"ip,omitempty"`
	UserAgent      string          `json:"user_agent,omitempty"`
	MetadataJSON   string          `json:"metadata_json,omitempty"`
	CreatedAt      doctime.Instant `json:"created_at"`
}
