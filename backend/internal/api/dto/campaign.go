package dto

import (
	"context"
	"fmt"
	"strings"

	"fishtool/internal/doctime"
	"fishtool/internal/service/mailer"
	"fishtool/internal/store"
	"fishtool/pkg/contract"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
	"fishtool/pkg/validator"
)

const maxEnrollAddresses = 20000

type CreateCampaignRequest struct {
	Name                           string            `json:"name" mcp:"desc=Campaign name"`
	OrgName                        string            `json:"org_name" mcp:"optional;desc=Organization label printed in reports and templates"`
	OrgUnitID                      string            `json:"org_unit_id" mcp:"optional;desc=Owning organization unit ID"`
	RosterVersionID                string            `json:"roster_version_id" mcp:"optional;desc=Published roster version ID; members are automatically enrolled as campaign targets on create"`
	Status                         string            `json:"status" mcp:"optional;enum=draft|scheduled|running;desc=Initial status (default draft; saving a schedule keeps status=draft until campaigns_start)"`
	SMTPAccountID                  string            `json:"smtp_account_id" mcp:"optional;desc=Single SMTP account ID (mutually exclusive with smtp_pool_id; if both are passed smtp_pool_id wins)"`
	SMTPPoolID                     string            `json:"smtp_pool_id" mcp:"optional;desc=Sender pool ID (mutually exclusive with smtp_account_id; takes precedence if both are provided)"`
	EmailTemplateID                string            `json:"email_template_id" mcp:"optional;desc=Bound email template ID"`
	SiteServiceID                  string            `json:"site_service_id" mcp:"optional;desc=Bound landing site service ID"`
	Notes                          string            `json:"notes" mcp:"optional"`
	TrackPixel                     int               `json:"track_pixel" mcp:"optional;desc=1 injects an open-tracking pixel automatically at send time; 0 disables"`
	RedactPasswords                int               `json:"redact_passwords" mcp:"optional;desc=1 redacts password fields server-side before saving form submissions or input events (never persists real passwords); 0 keeps default capture"`
	SendBatchSize                  int               `json:"send_batch_size" mcp:"optional;desc=Targets per batch (0 or omitted defaults to 50)"`
	SendIntervalSeconds            int               `json:"send_interval_seconds" mcp:"optional;desc=Delay in seconds between follow-up batches (0 or omitted defaults to 60s; use 1 for fastest follow-up)"`
	SendPerEmailIntervalSeconds    int               `json:"send_per_email_interval_seconds" mcp:"optional;desc=Minimum jitter delay in seconds between individual emails"`
	SendPerEmailIntervalMaxSeconds int               `json:"send_per_email_interval_max_seconds" mcp:"optional;desc=Maximum jitter delay in seconds between individual emails"`
	BatchSchedule                  JSONText          `json:"batch_schedule" mcp:"optional;desc=JSON array string (or native JSON array) of waves [{scheduled_at,batch_size,target_ids?}]; saved on draft without arming until campaigns_start"`
	StartsAt                       string            `json:"starts_at" mcp:"optional;desc=Optional RFC3339 campaign window start"`
	ScheduledAt                    string            `json:"scheduled_at" mcp:"optional;desc=Optional RFC3339 single scheduled send time; saved on draft without arming until campaigns_start"`
	EndsAt                         string            `json:"ends_at" mcp:"optional;desc=Optional RFC3339 campaign window end"`
	Targets                        []string          `json:"targets" mcp:"optional;desc=Initial target email addresses to enroll"`
	OrgUnitTargetID                string            `json:"org_unit_target_id,omitempty" mcp:"desc=Enroll members of this org unit as initial targets"`
	IncludeDescendants             *bool             `json:"include_descendants,omitempty" mcp:"desc=Include child units when enrolling org_unit_target_id (default true)"`
	PersonIDs                      []string          `json:"person_ids,omitempty" mcp:"desc=Initial person IDs to enroll as targets"`
	CustomHeaders                  map[string]string `json:"custom_headers,omitempty" mcp:"desc=Optional custom SMTP allowlist headers"`
}

func (r CreateCampaignRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valName(v, r.Name, 0)
	v.MaxLength("roster_version_id", r.RosterVersionID, 128).MaxLength("org_unit_id", r.OrgUnitID, 128).MaxLength("org_unit_target_id", r.OrgUnitTargetID, 128)
	c := r.Campaign()
	v.OneOf("status", c.Status, string(store.StatusDraft), string(store.StatusScheduled), "").Range("track_pixel", c.TrackPixel, 0, 1).Range("redact_passwords", c.RedactPasswords, 0, 1)
	v.NonNegative("send_batch_size", c.SendBatchSize).NonNegative("send_interval_seconds", c.SendIntervalSeconds)
	v.NonNegative("send_per_email_interval_seconds", c.SendPerEmailIntervalSeconds).MaxValue("send_per_email_interval_seconds", c.SendPerEmailIntervalSeconds, 3600)
	v.NonNegative("send_per_email_interval_max_seconds", c.SendPerEmailIntervalMaxSeconds).MaxValue("send_per_email_interval_max_seconds", c.SendPerEmailIntervalMaxSeconds, 3600)
	validateScheduleTime(ctx, v, "starts_at", r.StartsAt)
	validateScheduleTime(ctx, v, "scheduled_at", r.ScheduledAt)
	validateScheduleTime(ctx, v, "ends_at", r.EndsAt)
	targets := r.TargetsList()
	validateEnrollSize(ctx, v, "targets", len(targets))
	validateEnrollSize(ctx, v, "person_ids", len(r.PersonIDs))
	for _, addr := range targets {
		v.Email("targets", addr)
	}
	validateCustomHeaders(ctx, v, "custom_headers", r.CustomHeaders)
	return v
}

func (r CreateCampaignRequest) TargetsList() []string { return normalizedAddresses(r.Targets) }

func (r CreateCampaignRequest) Campaign() store.Campaign {
	acct := r.SMTPAccountID
	if r.SMTPPoolID != "" {
		acct = ""
	}
	return store.Campaign{
		Name: r.Name, OrgName: r.OrgName, OrgUnitID: r.OrgUnitID, Status: r.Status,
		SMTPAccountID: acct, SMTPPoolID: r.SMTPPoolID, EmailTemplateID: r.EmailTemplateID,
		SiteServiceID: r.SiteServiceID, Notes: r.Notes, TrackPixel: r.TrackPixel, RedactPasswords: r.RedactPasswords,
		SendBatchSize: r.SendBatchSize, SendIntervalSeconds: r.SendIntervalSeconds,
		SendPerEmailIntervalSeconds: r.SendPerEmailIntervalSeconds, SendPerEmailIntervalMaxSeconds: r.SendPerEmailIntervalMaxSeconds,
		BatchSchedule: string(r.BatchSchedule), StartsAt: scheduledInstant(r.StartsAt),
		ScheduledAt: scheduledInstant(r.ScheduledAt), EndsAt: scheduledInstant(r.EndsAt),
		CustomHeaders: mailer.NormalizeCustomHeaders(r.CustomHeaders),
	}
}

type UpdateCampaignRequest struct {
	Name                           *string            `json:"name"`
	ExpectedRevision               int64              `json:"expected_revision" mcp:"optional;desc=Optimistic concurrency token: pass the campaign's current updated_at (UTC milliseconds); 0 or omitted skips the check"`
	OrgName                        *string            `json:"org_name"`
	OrgUnitID                      *string            `json:"org_unit_id"`
	SMTPAccountID                  *string            `json:"smtp_account_id" mcp:"desc=Mutually exclusive with smtp_pool_id; if both are non-empty smtp_pool_id takes precedence"`
	SMTPPoolID                     *string            `json:"smtp_pool_id" mcp:"desc=Mutually exclusive with smtp_account_id; takes precedence if both are non-empty"`
	EmailTemplateID                *string            `json:"email_template_id"`
	SiteServiceID                  *string            `json:"site_service_id"`
	Notes                          *string            `json:"notes"`
	TrackPixel                     *int               `json:"track_pixel"`
	RedactPasswords                *int               `json:"redact_passwords" mcp:"optional;desc=1 redacts password fields server-side before persistence; 0 disables"`
	SendBatchSize                  *int               `json:"send_batch_size" mcp:"desc=Targets per batch (0 defaults to 50)"`
	SendIntervalSeconds            *int               `json:"send_interval_seconds" mcp:"desc=Seconds between follow-up batches (0 defaults to 60s; use 1 for fastest follow-up)"`
	SendPerEmailIntervalSeconds    *int               `json:"send_per_email_interval_seconds"`
	SendPerEmailIntervalMaxSeconds *int               `json:"send_per_email_interval_max_seconds"`
	BatchSchedule                  *JSONText          `json:"batch_schedule" mcp:"desc=FULL REPLACEMENT of the wave schedule (JSON array string or native JSON array); to append a wave, first read existing batch_schedule via campaigns_get and re-send all waves. On a draft it saves without arming; on an already-armed scheduled/running campaign it cancels and rebuilds all pending jobs under a new schedule version"`
	StartsAt                       *string            `json:"starts_at"`
	ScheduledAt                    *string            `json:"scheduled_at" mcp:"desc=RFC3339 send time; updating a draft saves without arming until campaigns_start"`
	EndsAt                         *string            `json:"ends_at"`
	CustomHeaders                  *map[string]string `json:"custom_headers,omitempty"`
}

func (r UpdateCampaignRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valOptName(v, r.Name, 0)
	for _, f := range []struct {
		k string
		p *string
	}{{"starts_at", r.StartsAt}, {"scheduled_at", r.ScheduledAt}, {"ends_at", r.EndsAt}} {
		if f.p != nil {
			validateScheduleTime(ctx, v, f.k, *f.p)
		}
	}
	valOptRange(v, "track_pixel", r.TrackPixel, 0, 1)
	valOptRange(v, "redact_passwords", r.RedactPasswords, 0, 1)
	valOptNonNeg(v, "send_batch_size", r.SendBatchSize)
	valOptNonNeg(v, "send_interval_seconds", r.SendIntervalSeconds)
	valOptRange(v, "send_per_email_interval_seconds", r.SendPerEmailIntervalSeconds, 0, 3600)
	valOptRange(v, "send_per_email_interval_max_seconds", r.SendPerEmailIntervalMaxSeconds, 0, 3600)
	if r.CustomHeaders != nil {
		validateCustomHeaders(ctx, v, "custom_headers", *r.CustomHeaders)
	}
	return v
}

func (r UpdateCampaignRequest) ApplyTo(c *store.Campaign) {
	setPtr(&c.Name, r.Name)
	setTrim(&c.OrgUnitID, r.OrgUnitID)
	setPtr(&c.OrgName, r.OrgName)
	setPtr(&c.TrackPixel, r.TrackPixel)
	setPtr(&c.RedactPasswords, r.RedactPasswords)
	setPtr(&c.SendBatchSize, r.SendBatchSize)
	setPtr(&c.SendIntervalSeconds, r.SendIntervalSeconds)
	setPtr(&c.SendPerEmailIntervalSeconds, r.SendPerEmailIntervalSeconds)
	setPtr(&c.SendPerEmailIntervalMaxSeconds, r.SendPerEmailIntervalMaxSeconds)
	setPtr(&c.SMTPAccountID, r.SMTPAccountID)
	if r.SMTPPoolID != nil {
		c.SMTPPoolID = *r.SMTPPoolID
		if *r.SMTPPoolID != "" {
			c.SMTPAccountID = ""
		}
	}
	if r.SMTPAccountID != nil && *r.SMTPAccountID != "" {
		c.SMTPPoolID = ""
	}
	setPtr(&c.EmailTemplateID, r.EmailTemplateID)
	setPtr(&c.SiteServiceID, r.SiteServiceID)
	setPtr(&c.Notes, r.Notes)
	if r.StartsAt != nil {
		c.StartsAt = scheduledInstant(*r.StartsAt)
	}
	if r.EndsAt != nil {
		c.EndsAt = scheduledInstant(*r.EndsAt)
	}
	if r.ScheduledAt != nil {
		c.ScheduledAt = scheduledInstant(*r.ScheduledAt)
	}
	setJSONText(&c.BatchSchedule, r.BatchSchedule)
	if r.CustomHeaders != nil {
		c.CustomHeaders = mailer.NormalizeCustomHeaders(*r.CustomHeaders)
	}
}

func validateScheduleTime(ctx context.Context, v *validator.Validator, field, raw string) {
	if strings.TrimSpace(raw) != "" {
		v.Custom(field, func() string {
			if _, err := store.ParseScheduleTime(raw); err != nil {
				return i18n.T(ctx, "validator.invalid_time")
			}
			return ""
		})
	}
}

func scheduledInstant(raw string) doctime.Instant {
	if strings.TrimSpace(raw) != "" {
		if t, err := store.ParseScheduleTime(raw); err == nil {
			return doctime.New(t)
		}
	}
	return doctime.Instant{}
}

type AddCampaignTargetsRequest struct {
	Addresses          []string `json:"addresses" mcp:"optional;desc=Raw target email addresses (used only when roster_version_id, org_unit_id, and person_ids are all omitted)"`
	PersonIDs          []string `json:"person_ids" mcp:"optional;desc=Specific person IDs to enroll (used when roster_version_id and org_unit_id are omitted)"`
	RosterVersionID    string   `json:"roster_version_id" mcp:"optional;desc=Published roster version ID to enroll (highest priority if multiple sources are passed)"`
	OrgUnitID          string   `json:"org_unit_id" mcp:"optional;desc=Organization unit ID to enroll current members from"`
	IncludeDescendants bool     `json:"include_descendants" mcp:"optional;desc=Include child org units when enrolling by org_unit_id (default false)"`
}

func (r AddCampaignTargetsRequest) AddressesList() []string { return normalizedAddresses(r.Addresses) }

func normalizedAddresses(addresses []string) []string {
	out := make([]string, 0, len(addresses))
	for _, addr := range addresses {
		if addr = strings.TrimSpace(addr); addr != "" {
			out = append(out, addr)
		}
	}
	return out
}

func (r AddCampaignTargetsRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	v.MaxLength("roster_version_id", r.RosterVersionID, 128).MaxLength("org_unit_id", r.OrgUnitID, 128)
	if len(r.PersonIDs) > maxEnrollAddresses {
		valErr(ctx, v, "person_ids", "roster.add_limit")
	}
	noStructured := len(r.PersonIDs) == 0 && strings.TrimSpace(r.RosterVersionID) == "" && strings.TrimSpace(r.OrgUnitID) == ""
	addrs := r.AddressesList()
	if noStructured && len(addrs) == 0 {
		valErr(ctx, v, "addresses", "campaign.targets_source_required")
		return v
	}
	if noStructured {
		validateEnrollSize(ctx, v, "addresses", len(addrs))
		for _, addr := range addrs {
			v.Email("addresses", addr)
		}
	}
	return v
}

func validateEnrollSize(ctx context.Context, v *validator.Validator, field string, n int) {
	if n > maxEnrollAddresses {
		v.Custom(field, func() string {
			return i18n.RenderCtx(ctx, msg.M(contract.CampaignEnrollLimit, msg.Params{"max": maxEnrollAddresses}))
		})
	}
}

type CampaignTestSendRequest struct {
	Email       string `json:"email" mcp:"desc=Recipient mailbox for the single preview test email"`
	DisplayName string `json:"display_name,omitempty" mcp:"optional;desc=Optional display name substituted into {{.DisplayName}}"`
}

func (r CampaignTestSendRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	email := strings.TrimSpace(r.Email)
	v.Required("email", email)
	if email != "" {
		v.Email("email", email)
	}
	v.MaxLength("display_name", strings.TrimSpace(r.DisplayName), 120)
	return v
}

type CampaignCanaryRecipient struct {
	Email       string `json:"email"`
	DisplayName string `json:"display_name,omitempty"`
}

type CampaignCanarySendRequest struct {
	Recipients    []CampaignCanaryRecipient `json:"recipients"`
	ResetPrevious bool                      `json:"reset_previous,omitempty"`
}

func (r CampaignCanarySendRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	if len(r.Recipients) == 0 {
		v.Required("recipients", "")
		return v
	}
	if len(r.Recipients) > 10 {
		v.Custom("recipients", func() string {
			return i18n.RenderCtx(ctx, msg.M("campaign.canary_too_many", msg.Params{"max": 10}))
		})
		return v
	}
	for i, rcpt := range r.Recipients {
		email := strings.TrimSpace(rcpt.Email)
		field := fmt.Sprintf("recipients[%d].email", i)
		v.Required(field, email)
		if email != "" {
			v.Email(field, email)
		}
		v.MaxLength(fmt.Sprintf("recipients[%d].display_name", i), strings.TrimSpace(rcpt.DisplayName), 120)
	}
	return v
}

type CampaignCanaryClearResponse struct {
	Cleared int64 `json:"cleared"`
}

type (
	CampaignTestSendResponse struct {
		Success         bool   `json:"success"`
		Message         string `json:"message"`
		SMTPAccountName string `json:"smtp_account_name,omitempty"`
		DKIMSigned      bool   `json:"dkim_signed"`
		HeadersApplied  int    `json:"headers_applied"`
		InlineQRCount   int    `json:"inline_qr_count"`
		AttachmentCount int    `json:"attachment_count"`
		SkippedEXEBuild bool   `json:"skipped_exe_build"`
	}
	CampaignLinkStatsSummary struct {
		TotalClicks     int `json:"total_clicks"`
		LinkClicks      int `json:"link_clicks"`
		DownloadClicks  int `json:"download_clicks"`
		GoalClicks      int `json:"goal_clicks"`
		DistinctLinks   int `json:"distinct_links"`
		DownloadedCount int `json:"downloaded_count"`
	}
	CampaignLinkStatsResponse struct {
		Items   []store.PageLinkStat     `json:"items"`
		Summary CampaignLinkStatsSummary `json:"summary"`
	}
)
