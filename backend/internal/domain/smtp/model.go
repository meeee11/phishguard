package smtp

import "phishguard/internal/doctime"

const (
	ModeDirectMX                               = "direct_mx"
	PoolRoundRobin, PoolFailover, PoolWeighted = "round_robin", "failover", "weighted"
)

func ValidPoolStrategy(s string) bool {
	return s == PoolRoundRobin || s == PoolFailover || s == PoolWeighted
}

type SMTPAccount struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	Host              string            `json:"host"`
	Port              int               `json:"port"`
	Username          string            `json:"username"`
	PasswordEncrypted string            `json:"password_encrypted,omitempty"`
	FromName          string            `json:"from_name"`
	FromAddress       string            `json:"from_address"`
	TLSMode           string            `json:"tls_mode"`
	Mode              string            `json:"mode"`
	EHLOName          string            `json:"ehlo_name"`
	Status            string            `json:"status"`
	IsDefault         bool              `json:"is_default"`
	LastTestAt        doctime.Instant   `json:"last_test_at"`
	LastTestOK        bool              `json:"last_test_ok"`
	DKIMEnabled       bool              `json:"dkim_enabled"`
	DKIMDomain        string            `json:"dkim_domain"`
	DKIMSelector      string            `json:"dkim_selector"`
	DKIMPrivateKeyEnc string            `json:"-"`
	CustomHeaders     map[string]string `json:"custom_headers,omitempty"`
	MinIntervalSec    int               `json:"min_interval_sec"`
	DailyCap          int               `json:"daily_cap"`
	HourlyCap         int               `json:"hourly_cap"`
	SentCount         int64             `json:"sent_count"`
	FailedCount       int64             `json:"failed_count"`
	CreatedAt         doctime.Instant   `json:"created_at"`
	UpdatedAt         doctime.Instant   `json:"updated_at"`
}

const (
	BanSourceAuto   = "auto"
	BanSourceManual = "manual"
)

type BannedEmail struct {
	Email         string          `json:"email"`
	Source        string          `json:"source"`
	Reason        string          `json:"reason"`
	SMTPAccountID string          `json:"smtp_account_id,omitempty"`
	CampaignID    string          `json:"campaign_id,omitempty"`
	HitCount      int             `json:"hit_count"`
	LastHitAt     doctime.Instant `json:"last_hit_at"`
	CreatedAt     doctime.Instant `json:"created_at"`
}

type BannedEmailCounts struct {
	Total  int `json:"total"`
	Auto   int `json:"auto"`
	Manual int `json:"manual"`
}

type Stats struct {
	Accounts  int   `json:"accounts"`
	Healthy   int   `json:"healthy"`
	SentTotal int64 `json:"sent_total"`
	SentMonth int64 `json:"sent_month"`
}

type Pool struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Strategy  string          `json:"strategy"`
	Notes     string          `json:"notes"`
	Members   []PoolMember    `json:"members"`
	CreatedAt doctime.Instant `json:"created_at"`
	UpdatedAt doctime.Instant `json:"updated_at"`
}

type PoolMember struct {
	SMTPAccountID  string `json:"smtp_account_id"`
	Priority       int    `json:"priority"`
	Weight         int    `json:"weight"`
	DailyCap       int    `json:"daily_cap"`
	HourlyCap      int    `json:"hourly_cap"`
	MinIntervalSec int    `json:"min_interval_sec"`
	AccountName    string `json:"account_name,omitempty"`
	FromAddress    string `json:"from_address,omitempty"`
}
