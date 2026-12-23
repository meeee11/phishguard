package dto

import (
	"context"
	"errors"
	"strings"
	"time"

	"fishtool/internal/doctime"
	"fishtool/internal/service/mailer"
	"fishtool/internal/store"
	"fishtool/pkg/validator"
)

type CreateSMTPAccountRequest struct {
	Name            string            `json:"name" mcp:"desc=Display name for this SMTP sender"`
	Host            string            `json:"host" mcp:"optional;desc=Relay hostname (required when mode=relay; ignored for direct_mx)"`
	Port            int               `json:"port" mcp:"optional;desc=Relay port 1-65535 (required when mode=relay)"`
	Username        string            `json:"username" mcp:"optional;desc=SMTP AUTH username (must be empty for direct_mx)"`
	Password        string            `json:"password" mcp:"optional;desc=SMTP AUTH password (must be empty for direct_mx)"`
	FromName        string            `json:"from_name" mcp:"optional;desc=Sender display name shown in From header"`
	FromAddress     string            `json:"from_address" mcp:"desc=Sender email address"`
	TLSMode         string            `json:"tls_mode" mcp:"enum=tls|starttls|none;desc=Transport security mode (required)"`
	Mode            string            `json:"mode" mcp:"optional;enum=relay|direct_mx;desc=Delivery mode (default relay)"`
	EHLOName        string            `json:"ehlo_name" mcp:"optional;desc=EHLO/HELO client hostname"`
	Status          string            `json:"status" mcp:"optional;enum=active|disabled;desc=Account status (default active)"`
	DKIMEnabled     bool              `json:"dkim_enabled,omitempty"`
	DKIMDomain      string            `json:"dkim_domain,omitempty"`
	DKIMSelector    string            `json:"dkim_selector,omitempty"`
	DKIMPrivateKey  string            `json:"dkim_private_key,omitempty"`
	CustomHeaders   map[string]string `json:"custom_headers,omitempty"`
	WarmupEnabled   bool              `json:"warmup_enabled,omitempty"`
	WarmupStartCap  int               `json:"warmup_start_cap,omitempty"`
	WarmupDailyStep int               `json:"warmup_daily_step,omitempty"`
	MinIntervalSec  int               `json:"min_interval_sec,omitempty" mcp:"optional;desc=Per-account minimum interval between emails in seconds (0 = use campaign default)"`
	DailyCap        int               `json:"daily_cap,omitempty" mcp:"optional;desc=Per-account daily send cap across all pools and campaigns (0 = unlimited)"`
	HourlyCap       int               `json:"hourly_cap,omitempty" mcp:"optional;desc=Per-account hourly send cap across all pools and campaigns (0 = unlimited)"`
}

func (r CreateSMTPAccountRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valName(v, r.Name, 0)
	v.Required("from_address", r.FromAddress).Email("from_address", r.FromAddress)
	v.OneOf("tls_mode", r.TLSMode, "tls", "starttls", "none").OneOf("mode", r.Mode, "relay", "direct_mx", "")
	if r.Mode != "direct_mx" {
		v.Required("host", r.Host).Range("port", r.Port, 1, 65535)
		if strings.TrimSpace(r.Username) != "" && r.Password != "" && r.TLSMode != "tls" && r.TLSMode != "starttls" {
			valErr(ctx, v, "tls_mode", "precheck.smtp.tls_required")
		}
	} else if r.Username != "" || r.Password != "" {
		valErr(ctx, v, "username", "smtp.direct_mx_no_credentials")
	}
	v.OneOf("status", r.Status, "active", "disabled", "")
	validateDKIMFields(ctx, v, r.DKIMEnabled, r.DKIMDomain, r.DKIMSelector, r.DKIMPrivateKey, true)
	validateCustomHeaders(ctx, v, "custom_headers", r.CustomHeaders)
	if r.WarmupEnabled {
		v.Range("warmup_start_cap", r.WarmupStartCap, 1, 1000000).Range("warmup_daily_step", r.WarmupDailyStep, 0, 1000000)
	}
	v.Range("min_interval_sec", r.MinIntervalSec, 0, 86400).Range("daily_cap", r.DailyCap, 0, poolMemberValueMax).Range("hourly_cap", r.HourlyCap, 0, poolMemberValueMax)
	return v
}

func (r CreateSMTPAccountRequest) SMTPAccount() store.SMTPAccount {
	mode := r.Mode
	if mode == "" {
		mode = "relay"
	}
	var warmupStarted doctime.Instant
	if r.WarmupEnabled {
		warmupStarted = doctime.Now()
	}
	return store.SMTPAccount{
		Name: r.Name, Host: r.Host, Port: r.Port, Username: r.Username, FromName: r.FromName, FromAddress: mailer.BareEmailAddress(r.FromAddress),
		TLSMode: r.TLSMode, Mode: mode, EHLOName: r.EHLOName, Status: r.Status, DKIMEnabled: r.DKIMEnabled,
		DKIMDomain:    strings.ToLower(strings.TrimSuffix(strings.TrimSpace(r.DKIMDomain), ".")),
		DKIMSelector:  strings.TrimSpace(r.DKIMSelector),
		CustomHeaders: mailer.NormalizeCustomHeaders(r.CustomHeaders),
		WarmupEnabled: r.WarmupEnabled, WarmupStartCap: r.WarmupStartCap, WarmupDailyStep: r.WarmupDailyStep, WarmupStartedAt: warmupStarted,
		MinIntervalSec: r.MinIntervalSec, DailyCap: r.DailyCap, HourlyCap: r.HourlyCap,
	}
}

type UpdateSMTPAccountRequest struct {
	ExpectedRevision int64              `json:"expected_revision" mcp:"optional;desc=Optimistic concurrency token: pass the account's current updated_at (UTC milliseconds); 0 or omitted skips the check"`
	Name             *string            `json:"name"`
	Host             *string            `json:"host"`
	Port             *int               `json:"port"`
	Username         *string            `json:"username"`
	Password         *string            `json:"password"`
	FromName         *string            `json:"from_name"`
	FromAddress      *string            `json:"from_address"`
	TLSMode          *string            `json:"tls_mode" mcp:"enum=tls|starttls|none"`
	Mode             *string            `json:"mode" mcp:"enum=relay|direct_mx"`
	EHLOName         *string            `json:"ehlo_name"`
	Status           *string            `json:"status" mcp:"enum=active|disabled"`
	DKIMEnabled      *bool              `json:"dkim_enabled,omitempty"`
	DKIMDomain       *string            `json:"dkim_domain,omitempty"`
	DKIMSelector     *string            `json:"dkim_selector,omitempty"`
	DKIMPrivateKey   *string            `json:"dkim_private_key,omitempty"`
	ClearDKIMKey     bool               `json:"clear_dkim_key,omitempty"`
	CustomHeaders    *map[string]string `json:"custom_headers,omitempty"`
	WarmupEnabled    *bool              `json:"warmup_enabled,omitempty"`
	WarmupStartCap   *int               `json:"warmup_start_cap,omitempty"`
	WarmupDailyStep  *int               `json:"warmup_daily_step,omitempty"`
	ResetWarmup      bool               `json:"reset_warmup,omitempty"`
	MinIntervalSec   *int               `json:"min_interval_sec,omitempty"`
	DailyCap         *int               `json:"daily_cap,omitempty"`
	HourlyCap        *int               `json:"hourly_cap,omitempty"`
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (r UpdateSMTPAccountRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valOptName(v, r.Name, 0)
	if r.Mode == nil || *r.Mode != "direct_mx" {
		valOptReq(v, "host", r.Host)
		valOptRange(v, "port", r.Port, 1, 65535)
	}
	if r.FromAddress != nil {
		v.Email("from_address", *r.FromAddress)
	}
	valOptOneOf(v, "tls_mode", r.TLSMode, "tls", "starttls", "none")
	valOptOneOf(v, "mode", r.Mode, "relay", "direct_mx")
	valOptOneOf(v, "status", r.Status, "active", "disabled")
	validateDKIMFields(ctx, v, false, derefStr(r.DKIMDomain), derefStr(r.DKIMSelector), derefStr(r.DKIMPrivateKey), false)
	if r.CustomHeaders != nil {
		validateCustomHeaders(ctx, v, "custom_headers", *r.CustomHeaders)
	}
	valOptRange(v, "min_interval_sec", r.MinIntervalSec, 0, 86400)
	valOptRange(v, "daily_cap", r.DailyCap, 0, poolMemberValueMax)
	valOptRange(v, "hourly_cap", r.HourlyCap, 0, poolMemberValueMax)
	return v
}

func (r UpdateSMTPAccountRequest) ApplyTo(dst *store.SMTPAccount) {
	setPtr(&dst.Name, r.Name)
	setPtr(&dst.Host, r.Host)
	setPtr(&dst.Port, r.Port)
	setPtr(&dst.Username, r.Username)
	setPtr(&dst.FromName, r.FromName)
	if r.FromAddress != nil {
		dst.FromAddress = mailer.BareEmailAddress(*r.FromAddress)
	}
	setPtr(&dst.TLSMode, r.TLSMode)
	setPtr(&dst.Mode, r.Mode)
	setPtr(&dst.EHLOName, r.EHLOName)
	setPtr(&dst.Status, r.Status)
	setPtr(&dst.DKIMEnabled, r.DKIMEnabled)
	if r.DKIMDomain != nil {
		dst.DKIMDomain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(*r.DKIMDomain), "."))
	}
	setTrim(&dst.DKIMSelector, r.DKIMSelector)
	if r.ClearDKIMKey {
		dst.DKIMPrivateKeyEnc = ""
	}
	if r.CustomHeaders != nil {
		dst.CustomHeaders = mailer.NormalizeCustomHeaders(*r.CustomHeaders)
	}
	if r.WarmupEnabled != nil {
		was := dst.WarmupEnabled
		dst.WarmupEnabled = *r.WarmupEnabled
		if dst.WarmupEnabled && (!was || !dst.WarmupStartedAt.Valid()) {
			dst.WarmupStartedAt = doctime.Now()
		}
	}
	setPtr(&dst.WarmupStartCap, r.WarmupStartCap)
	setPtr(&dst.WarmupDailyStep, r.WarmupDailyStep)
	setPtr(&dst.MinIntervalSec, r.MinIntervalSec)
	setPtr(&dst.DailyCap, r.DailyCap)
	setPtr(&dst.HourlyCap, r.HourlyCap)
	if r.ResetWarmup && dst.WarmupEnabled {
		dst.WarmupStartedAt = doctime.Now()
	}
}

func validateDKIMFields(ctx context.Context, v *validator.Validator, enabled bool, domain, selector, privateKey string, requireWhenEnabled bool) {
	d, sel, key := strings.TrimSpace(domain), strings.TrimSpace(selector), strings.TrimSpace(privateKey)
	if d != "" && !mailer.ValidDKIMDomain(d) {
		valErr(ctx, v, "dkim_domain", "smtp.dkim_domain_invalid")
	}
	if sel != "" && !mailer.ValidDKIMSelector(sel) {
		valErr(ctx, v, "dkim_selector", "smtp.dkim_selector_invalid")
	}
	if key != "" {
		if _, _, err := mailer.ParseDKIMPrivateKey(key); err != nil {
			valErr(ctx, v, "dkim_private_key", "smtp.dkim_key_invalid")
		}
	}
	if requireWhenEnabled && enabled {
		if d == "" {
			valErr(ctx, v, "dkim_domain", "smtp.dkim_domain_required")
		}
		if sel == "" {
			valErr(ctx, v, "dkim_selector", "smtp.dkim_selector_required")
		}
		if key == "" {
			valErr(ctx, v, "dkim_private_key", "smtp.dkim_key_required")
		}
	}
}

func validateCustomHeaders(ctx context.Context, v *validator.Validator, field string, headers map[string]string) {
	err := mailer.ValidateCustomHeaders(headers)
	if err == nil {
		return
	}
	key := "validator.custom_headers_invalid_name"
	switch {
	case errors.Is(err, mailer.ErrTooManyCustomHeaders):
		key = "validator.custom_headers_too_many"
	case errors.Is(err, mailer.ErrDuplicateCustomHeader):
		key = "validator.custom_headers_duplicate"
	case errors.Is(err, mailer.ErrReservedCustomHeader):
		key = "validator.custom_headers_reserved"
	case errors.Is(err, mailer.ErrInvalidCustomHeaderValue):
		key = "validator.custom_headers_invalid_value"
	}
	valErr(ctx, v, field, key)
}

type TestSMTPConnectionRequest struct {
	TestEmail    string `json:"test_email" mcp:"optional;desc=Recipient email for a real test message (required unless validate_only=true)"`
	ValidateOnly bool   `json:"validate_only,omitempty" mcp:"desc=When true, only verifies TCP/TLS/EHLO/AUTH+NOOP+QUIT without sending an email (relay mode only; works even when allow_sending is off)"`
}

func (r TestSMTPConnectionRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	if !r.ValidateOnly {
		v.Required("test_email", r.TestEmail).Email("test_email", r.TestEmail)
	}
	return v
}

type (
	SMTPAccountResponse struct {
		ID                string            `json:"id"`
		Name              string            `json:"name"`
		Host              string            `json:"host"`
		Port              int               `json:"port"`
		Username          string            `json:"username"`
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
		DKIMKeySet        bool              `json:"dkim_key_set"`
		DKIMDNSRecord     string            `json:"dkim_dns_record,omitempty"`
		CustomHeaders     map[string]string `json:"custom_headers,omitempty"`
		WarmupEnabled     bool              `json:"warmup_enabled"`
		WarmupStartCap    int               `json:"warmup_start_cap"`
		WarmupDailyStep   int               `json:"warmup_daily_step"`
		WarmupStartedAt   doctime.Instant   `json:"warmup_started_at"`
		MinIntervalSec    int               `json:"min_interval_sec"`
		DailyCap          int               `json:"daily_cap"`
		HourlyCap         int               `json:"hourly_cap"`
		EffectiveDailyCap int               `json:"effective_daily_cap"`
		SentCount         int64             `json:"sent_count"`
		FailedCount       int64             `json:"failed_count"`
		CreatedAt         doctime.Instant   `json:"created_at"`
		UpdatedAt         doctime.Instant   `json:"updated_at"`
	}
	DNSRecordCheck struct {
		Status  string   `json:"status"`
		Query   string   `json:"query"`
		Records []string `json:"records"`
		Detail  string   `json:"detail"`
	}
	SMTPDNSCheckResponse struct {
		Domain        string         `json:"domain"`
		MX            DNSRecordCheck `json:"mx"`
		SPF           DNSRecordCheck `json:"spf"`
		DMARC         DNSRecordCheck `json:"dmarc"`
		DKIM          DNSRecordCheck `json:"dkim"`
		OverallStatus string         `json:"overall_status"`
		CheckedAt     string         `json:"checked_at"`
	}
	SMTPPoolTestMemberResult struct {
		SMTPAccountID string `json:"smtp_account_id"`
		Name          string `json:"name"`
		Success       bool   `json:"success"`
		Message       string `json:"message"`
		LatencyMs     int64  `json:"latency_ms"`
	}
	SMTPPoolTestResponse struct {
		PoolID    string                     `json:"pool_id"`
		Total     int                        `json:"total"`
		Succeeded int                        `json:"succeeded"`
		Failed    int                        `json:"failed"`
		Results   []SMTPPoolTestMemberResult `json:"results"`
	}
	SmtpPoolRequest struct {
		Name     string                  `json:"name" mcp:"desc=Sender pool name"`
		Strategy string                  `json:"strategy" mcp:"optional;enum=round_robin|failover|weighted;desc=Routing strategy (default round_robin)"`
		Notes    string                  `json:"notes" mcp:"optional"`
		Members  []SmtpPoolMemberRequest `json:"members" mcp:"optional;desc=Pool member SMTP accounts"`
		Routes   []SmtpPoolRouteRequest  `json:"routes" mcp:"optional;desc=Optional per-org-unit sender overrides"`
	}
	SmtpPoolMemberRequest struct {
		SMTPAccountID  string `json:"smtp_account_id"`
		Priority       int    `json:"priority" mcp:"optional"`
		Weight         int    `json:"weight" mcp:"optional"`
		DailyCap       int    `json:"daily_cap" mcp:"optional"`
		HourlyCap      int    `json:"hourly_cap" mcp:"optional"`
		MinIntervalSec int    `json:"min_interval_sec" mcp:"optional"`
	}
	SmtpPoolRouteRequest struct {
		OrgUnitID     string `json:"org_unit_id"`
		SMTPAccountID string `json:"smtp_account_id"`
	}
)

func SMTPAccountResponseFromStore(a store.SMTPAccount) SMTPAccountResponse {
	return SMTPAccountResponse{
		ID: a.ID, Name: a.Name, Host: a.Host, Port: a.Port, Username: a.Username, FromName: a.FromName,
		FromAddress: a.FromAddress, TLSMode: a.TLSMode, Mode: a.Mode, EHLOName: a.EHLOName, Status: a.Status,
		IsDefault: a.IsDefault, LastTestAt: a.LastTestAt, LastTestOK: a.LastTestOK, DKIMEnabled: a.DKIMEnabled,
		DKIMDomain: a.DKIMDomain, DKIMSelector: a.DKIMSelector, DKIMKeySet: a.DKIMPrivateKeyEnc != "",
		CustomHeaders: a.CustomHeaders, WarmupEnabled: a.WarmupEnabled, WarmupStartCap: a.WarmupStartCap,
		WarmupDailyStep: a.WarmupDailyStep, WarmupStartedAt: a.WarmupStartedAt,
		MinIntervalSec: a.MinIntervalSec, DailyCap: a.DailyCap, HourlyCap: a.HourlyCap,
		EffectiveDailyCap: a.EffectiveDailyCap(time.Now()), SentCount: a.SentCount, FailedCount: a.FailedCount,
		CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
	}
}

func SMTPAccountResponsesFromStore(accounts []store.SMTPAccount) []SMTPAccountResponse {
	return mapSlice(accounts, SMTPAccountResponseFromStore)
}

const (
	poolMemberValueMax       = 1_000_000
	poolMemberMinIntervalMax = 86_400
)

func (r SmtpPoolRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valName(v, r.Name, 120)
	v.MaxLength("notes", r.Notes, 480)
	if r.Strategy != "" {
		v.OneOf("strategy", r.Strategy, "round_robin", "failover", "weighted")
	}
	seen := map[string]bool{}
	for _, m := range r.Members {
		v.Required("members.smtp_account_id", m.SMTPAccountID)
		if m.Weight < 0 || m.DailyCap < 0 || m.HourlyCap < 0 || m.MinIntervalSec < 0 || m.Priority < 0 {
			valErr(ctx, v, "members", "smtp.pool_member_negative")
		}
		if m.Weight > poolMemberValueMax || m.DailyCap > poolMemberValueMax || m.HourlyCap > poolMemberValueMax || m.Priority > poolMemberValueMax || m.MinIntervalSec > poolMemberMinIntervalMax {
			valErr(ctx, v, "members", "smtp.pool_member_huge")
		}
		if seen[m.SMTPAccountID] {
			valErr(ctx, v, "members", "smtp.pool_member_duplicate")
		}
		seen[m.SMTPAccountID] = true
	}
	seenRoute := map[string]bool{}
	for _, rt := range r.Routes {
		v.Required("routes.org_unit_id", rt.OrgUnitID).Required("routes.smtp_account_id", rt.SMTPAccountID)
		if seenRoute[rt.OrgUnitID] {
			valErr(ctx, v, "routes", "smtp.pool_route_duplicate")
		}
		if rt.SMTPAccountID != "" && !seen[rt.SMTPAccountID] {
			valErr(ctx, v, "routes", "smtp.pool_route_missing")
		}
		seenRoute[rt.OrgUnitID] = true
	}
	return v
}

func (r SmtpPoolRequest) Pool() store.SmtpPool {
	strategy := r.Strategy
	if strategy == "" {
		strategy = "round_robin"
	}
	p := store.SmtpPool{Name: strings.TrimSpace(r.Name), Strategy: strategy, Notes: strings.TrimSpace(r.Notes)}
	for _, m := range r.Members {
		p.Members = append(p.Members, store.SmtpPoolMember{
			SMTPAccountID: strings.TrimSpace(m.SMTPAccountID), Priority: m.Priority, Weight: m.Weight,
			DailyCap: m.DailyCap, HourlyCap: m.HourlyCap, MinIntervalSec: m.MinIntervalSec,
		})
	}
	for _, rt := range r.Routes {
		p.Routes = append(p.Routes, store.SmtpPoolRoute{OrgUnitID: strings.TrimSpace(rt.OrgUnitID), SMTPAccountID: strings.TrimSpace(rt.SMTPAccountID)})
	}
	return p
}
