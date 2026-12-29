package tracking

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"phishguard/internal/doctime"
)

type (
	EventType  string
	TokenType  string
	StatsStage string
	Behaviors  map[string]bool
)

const (
	StatsStageSent       StatsStage = "sent"
	StatsStageOpened     StatsStage = "opened"
	StatsStageClicked    StatsStage = "clicked"
	StatsStageInteracted StatsStage = "interacted"
	StatsStagePageLinked StatsStage = "page_linked"
	StatsStageDownloaded StatsStage = "downloaded"
	StatsStageSubmitted  StatsStage = "submitted"

	EventEmailSent, EventEmailFailed, EventEmailOpened                          EventType = "email_sent", "email_failed", "email_opened"
	EventLinkClicked, EventQRScanned, EventPageVisited, EventPageHeartbeat      EventType = "link_clicked", "qr_scanned", "page_visited", "page_heartbeat"
	EventInputFocused, EventInputBlurred, EventPageLeft, EventInputTyped        EventType = "input_focused", "input_blurred", "page_left", "input_typed"
	EventButtonClicked, EventPageLinkClicked, EventFileDownloaded               EventType = "button_clicked", "page_link_clicked", "file_downloaded"
	EventFormSubmitted, EventEducationOpened, EventFlowCompleted                EventType = "form_submitted", "education_opened", "flow_completed"
	EventPayloadExecuted                                                        EventType = "payload_executed"
	TokenOpen, TokenClick, TokenQR, TokenPage                                   TokenType = "open", "click", "qr", "page"
	CanaryTargetIDPrefix                                                                  = "canary_"
	BehaviorFocus, BehaviorBlur, BehaviorInput, BehaviorHeartbeat                         = "focus", "blur", "input", "heartbeat"
	BehaviorPageLeave, BehaviorLinkClick, BehaviorDownload, BehaviorButtonClick           = "page_leave", "link_click", "download", "button_click"
	DropEmailBlocked, DropDuplicateSubmit, DropScanner, DropInvalidToken                  = "email_block", "duplicate_submit", "scanner_suspected", "invalid_token"
	DropWrongPageType, DropTriggerRejected, DropStalePage                                 = "wrong_page_type", "trigger_rejected", "stale_page"
)

var (
	allEventTypes = []EventType{
		EventEmailSent, EventEmailFailed, EventEmailOpened, EventLinkClicked,
		EventPageVisited, EventPageHeartbeat, EventInputFocused, EventInputBlurred, EventPageLeft,
		EventInputTyped, EventButtonClicked, EventPageLinkClicked, EventFileDownloaded,
		EventFormSubmitted, EventEducationOpened, EventFlowCompleted, EventPayloadExecuted, EventQRScanned,
	}
	allBehaviors = []string{
		BehaviorFocus, BehaviorBlur, BehaviorInput, BehaviorHeartbeat,
		BehaviorPageLeave, BehaviorLinkClick, BehaviorDownload, BehaviorButtonClick,
	}
	ErrBehaviorsNotJSONArray  = errors.New("track_behaviors must be a JSON array of strings")
	ignoredHeaderMetadataKeys = map[string]bool{
		"Accept": true, "Accept-Language": true, "Sec-CH-UA": true,
		"Sec-CH-UA-Mobile": true, "Sec-CH-UA-Platform": true, "Sec-Fetch-Site": true, "Sec-Fetch-Mode": true,
		"Sec-Fetch-Dest": true, "Sec-Fetch-User": true, "X-Forwarded-For": true, "X-Real-IP": true,
		"Forwarded": true, "CF-Connecting-IP": true, "True-Client-IP": true, "X-Forwarded-Host": true,
		"X-Forwarded-Proto": true, "Via": true, "Purpose": true, "Sec-Purpose": true, "X-Purpose": true,
		"DNT": true, "Save-Data": true,
	}
)

func (e EventType) Valid() bool { return slices.Contains(allEventTypes, e) }

func AllEventTypeStrings() []string {
	out := make([]string, len(allEventTypes))
	for i, e := range allEventTypes {
		out[i] = string(e)
	}
	return out
}

func ValidStatsStage(stage string) bool {
	switch StatsStage(stage) {
	case "", StatsStageSent, StatsStageOpened, StatsStageClicked, StatsStageInteracted, StatsStagePageLinked, StatsStageDownloaded, StatsStageSubmitted:
		return true
	default:
		return false
	}
}

func IsCanaryTargetID(id string) bool { return strings.HasPrefix(id, CanaryTargetIDPrefix) }

type TrackingToken struct {
	ID            string          `json:"id"`
	CampaignID    string          `json:"campaign_id"`
	TargetID      string          `json:"target_id"`
	TokenHash     string          `json:"-"`
	TokenType     string          `json:"token_type"`
	ParentTokenID string          `json:"parent_token_id"`
	Label         string          `json:"label"`
	Status        string          `json:"status"`
	ExpiresAt     doctime.Instant `json:"expires_at"`
	RevokedAt     doctime.Instant `json:"revoked_at"`
	RevokeReason  string          `json:"revoke_reason"`
	FirstSeenAt   doctime.Instant `json:"first_seen_at"`
	LastSeenAt    doctime.Instant `json:"last_seen_at"`
	CreatedAt     doctime.Instant `json:"created_at"`
	SecretEnc     string          `json:"-"`
	IsCanary      bool            `json:"-"`
}

type CampaignEvent struct {
	ID                    string          `json:"id"`
	CampaignID            string          `json:"campaign_id"`
	TargetID              string          `json:"target_id"`
	TokenID               string          `json:"token_id"`
	EventType             string          `json:"event_type"`
	IP                    string          `json:"ip"`
	UserAgent             string          `json:"user_agent"`
	Referer               string          `json:"referer"`
	PageID                string          `json:"page_id"`
	DurationMs            int             `json:"duration_ms"`
	MetadataJSON          string          `json:"metadata_json"`
	ScannerSuspected      int             `json:"scanner_suspected"`
	InvalidTokenSuspected int             `json:"invalid_token_suspected"`
	CreatedAt             doctime.Instant `json:"created_at"`
	CreatedDate           string          `json:"created_date"`
}

type TargetStats struct {
	TargetID        string          `json:"target_id"`
	Email           string          `json:"email"`
	DisplayName     string          `json:"display_name"`
	Company         string          `json:"company"`
	Department      string          `json:"department"`
	EmailSent       int             `json:"email_sent"`
	EmailOpened     int             `json:"email_opened"`
	LinkClicked     int             `json:"link_clicked"`
	QRScanned       int             `json:"qr_scanned"`
	FieldsTouched   int             `json:"fields_touched"`
	DwellMs         int64           `json:"dwell_ms"`
	PageLinkClicked int             `json:"page_link_clicked"`
	FileDownloaded  int             `json:"file_downloaded"`
	FormSubmitted   int             `json:"form_submitted"`
	OpenedAt        doctime.Instant `json:"opened_at"`
	ClickedAt       doctime.Instant `json:"clicked_at"`
	DownloadedAt    doctime.Instant `json:"downloaded_at"`
	SubmittedAt     doctime.Instant `json:"submitted_at"`
	LinkLabelClicks map[string]int  `json:"link_label_clicks,omitempty"`
}

type PageLinkStat struct {
	EventType     string          `json:"event_type"`
	LinkKind      string          `json:"link_kind"`
	Label         string          `json:"label"`
	Href          string          `json:"href"`
	PagePath      string          `json:"page_path,omitempty"`
	Goal          bool            `json:"goal"`
	UniqueTargets int             `json:"unique_targets"`
	ClickCount    int             `json:"click_count"`
	LastClickedAt doctime.Instant `json:"last_clicked_at"`
}

type CampaignFunnel struct {
	TargetTotal  int `json:"target_total"`
	Pending      int `json:"pending"`
	Sent         int `json:"sent"`
	Failed       int `json:"failed"`
	Opened       int `json:"opened"`
	Clicked      int `json:"clicked"`
	QRScanned    int `json:"qr_scanned"`
	Interacted   int `json:"interacted"`
	Downloaded   int `json:"downloaded"`
	Submitted    int `json:"submitted"`
	DeliveryRate int `json:"delivery_rate"`
	OpenRate     int `json:"open_rate"`
	ClickRate    int `json:"click_rate"`
	DownloadRate int `json:"download_rate"`
	SubmitRate   int `json:"submit_rate"`
}

type TargetLinkStatus struct {
	TargetID     string          `json:"target_id"`
	Email        string          `json:"email"`
	DisplayName  string          `json:"display_name"`
	SendStatus   string          `json:"send_status"`
	ActiveLinks  int             `json:"active_links"`
	RevokedLinks int             `json:"revoked_links"`
	LastTokenAt  doctime.Instant `json:"last_token_at"`
}

type DropEvent struct {
	ID           string          `json:"id"`
	Kind         string          `json:"kind"`
	Stored       bool            `json:"stored"`
	CampaignID   string          `json:"campaign_id"`
	TargetID     string          `json:"target_id"`
	Email        string          `json:"email"`
	Channel      string          `json:"channel"`
	Detail       string          `json:"detail"`
	CampaignName string          `json:"campaign_name,omitempty"`
	TargetName   string          `json:"target_name,omitempty"`
	CreatedAt    doctime.Instant `json:"created_at"`
}

type EventExtent struct {
	First, Last doctime.Instant
	Count       int
}

type StageDayCount struct {
	Day, Stage string
	Count      int
}

// TargetFirstTouchTimes holds the earliest non-scanner timestamp for each
// funnel stage of a campaign target, aggregated directly in SQL for fast stats export.
type TargetFirstTouchTimes struct {
	OpenedAt     doctime.Instant
	ClickedAt    doctime.Instant
	InteractedAt doctime.Instant
	DownloadedAt doctime.Instant
}

type UnknownBehaviorError struct{ Behavior string }

func (e *UnknownBehaviorError) Error() string {
	return fmt.Sprintf("unsupported tracking behavior %q", e.Behavior)
}
func DefaultBehaviors() Behaviors { return behaviorsFromList(allBehaviors) }

func behaviorsFromList(list []string) Behaviors {
	out := make(Behaviors, len(list))
	for _, b := range list {
		out[b] = true
	}
	return out
}

func (b Behaviors) Empty() bool {
	for _, on := range b {
		if on {
			return false
		}
	}
	return true
}

func ResolveBehaviors(page string) (Behaviors, error) {
	pageList, err := ParseTrackBehaviors(page)
	if err != nil {
		return nil, err
	}
	if page != "" {
		return behaviorsFromList(pageList), nil
	}
	return DefaultBehaviors(), nil
}

func ParseTrackBehaviors(value string) ([]string, error) {
	if value == "" {
		return nil, nil
	}
	var behaviors []string
	if err := json.Unmarshal([]byte(value), &behaviors); err != nil {
		return nil, ErrBehaviorsNotJSONArray
	}
	for _, b := range behaviors {
		if !slices.Contains(allBehaviors, b) {
			return nil, &UnknownBehaviorError{Behavior: b}
		}
	}
	return behaviors, nil
}

func MetadataWithoutHeaders(raw string) map[string]string {
	var payload map[string]any
	if json.Unmarshal([]byte(raw), &payload) != nil {
		return nil
	}
	out := make(map[string]string, len(payload))
	for key, value := range payload {
		if !ignoredHeaderMetadataKeys[key] && strings.TrimSpace(key) != "" {
			out[key] = StringifyFormValue(value)
		}
	}
	return out
}

func FormFieldsFromMetadata(raw string) map[string]string {
	fields := MetadataWithoutHeaders(raw)
	for _, k := range []string{"path", "_attempt", "_form_id", "_passwords_redacted", "_redacted_fields"} {
		delete(fields, k)
	}
	return fields
}

func StringifyFormValue(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
		return fmt.Sprint(v)
	}
}
