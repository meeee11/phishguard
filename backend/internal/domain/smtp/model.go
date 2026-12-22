package smtp

import (
	"time"

	"fishtool/internal/doctime"
)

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
	WarmupEnabled     bool              `json:"warmup_enabled"`
	WarmupStartCap    int               `json:"warmup_start_cap"`
	WarmupDailyStep   int               `json:"warmup_daily_step"`
	WarmupStartedAt   doctime.Instant   `json:"warmup_started_at"`
	MinIntervalSec    int               `json:"min_interval_sec"`
	DailyCap          int               `json:"daily_cap"`
	HourlyCap         int               `json:"hourly_cap"`
	SentCount         int64             `json:"sent_count"`
	FailedCount       int64             `json:"failed_count"`
	CreatedAt         doctime.Instant   `json:"created_at"`
	UpdatedAt         doctime.Instant   `json:"updated_at"`
}

func MinPositiveCap(caps ...int) int {
	best := 0
	for _, c := range caps {
		if c > 0 && (best <= 0 || c < best) {
			best = c
		}
	}
	return best
}

func (a SMTPAccount) EffectiveWarmupCap(now time.Time) int {
	if !a.WarmupEnabled || a.WarmupStartCap <= 0 {
		return 0
	}
	days := 0
	if a.WarmupStartedAt.Valid() {
		days = max(int(now.Sub(a.WarmupStartedAt.Time).Hours()/24), 0)
	}
	return a.WarmupStartCap + days*max(a.WarmupDailyStep, 0)
}

func (a SMTPAccount) EffectiveDailyCap(now time.Time) int {
	return MinPositiveCap(a.DailyCap, a.EffectiveWarmupCap(now))
}

type EmailBounce struct {
	Email         string          `json:"email"`
	Reason        string          `json:"reason"`
	SMTPAccountID string          `json:"smtp_account_id"`
	CampaignID    string          `json:"campaign_id"`
	BounceCount   int             `json:"bounce_count"`
	LastBouncedAt doctime.Instant `json:"last_bounced_at"`
	CreatedAt     doctime.Instant `json:"created_at"`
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
	Routes    []PoolRoute     `json:"routes"`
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

type PoolRoute struct {
	OrgUnitID     string `json:"org_unit_id"`
	SMTPAccountID string `json:"smtp_account_id"`
	UnitName      string `json:"unit_name,omitempty"`
	AccountName   string `json:"account_name,omitempty"`
}
