package campaign

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"phishguard/internal/doctime"
	"phishguard/internal/util"
)

type (
	CampaignStatus string
	TargetStatus   string
	SendStatus     string
	ClaimAction    string
	JobKind        string
	JobStatus      string
)

const (
	StatusDraft, StatusScheduled, StatusRunning    CampaignStatus = "draft", "scheduled", "running"
	StatusPaused, StatusCompleted, StatusCancelled CampaignStatus = "paused", "completed", "cancelled"
	DrillTypeCredential                            string         = "credential"
	DrillTypeBeacon                                string         = "beacon"
	DrillTypeClick                                 string         = "click"
	TargetActive, TargetRemoved                    TargetStatus   = "active", "removed"
	SendPending, SendClaimed, SendSent, SendFailed SendStatus     = "pending", "claimed", "sent", "failed"
	ClaimSend, ClaimResend                         ClaimAction    = "send", "resend"
	JobImmediate, JobScheduled, JobInterval        JobKind        = "immediate", "scheduled", "interval"
	JobBatchSchedule                               JobKind        = "batch_schedule"
	JobPending, JobRunning, JobSucceeded           JobStatus      = "pending", "running", "succeeded"
	JobFailed, JobCancelled                        JobStatus      = "failed", "cancelled"
	DrillCountedTargetState                                       = TargetStatus("active")
	InterruptedSendMessage                                        = "发送进程中断，投递结果未知；请确认后手动重试"
	RemovedDuringSendMessage                                      = "目标已被移除，本次投递不记录结果"
)

var campaignTransitions = map[CampaignStatus][]CampaignStatus{
	StatusDraft: {StatusRunning, StatusScheduled}, StatusScheduled: {StatusRunning, StatusPaused, StatusCancelled},
	StatusRunning: {StatusPaused, StatusCompleted, StatusCancelled}, StatusPaused: {StatusRunning, StatusCompleted, StatusCancelled},
}

func (s CampaignStatus) Valid() bool {
	return slices.Contains([]CampaignStatus{StatusDraft, StatusScheduled, StatusRunning, StatusPaused, StatusCompleted, StatusCancelled}, s)
}
func (s CampaignStatus) CanTransitionTo(to CampaignStatus) bool {
	return s == to || slices.Contains(campaignTransitions[s], to)
}

func DeriveDrillType(buildRecipeID, siteServiceID string) string {
	if strings.TrimSpace(buildRecipeID) != "" {
		return DrillTypeBeacon
	}
	if strings.TrimSpace(siteServiceID) != "" {
		return DrillTypeCredential
	}
	return DrillTypeClick
}

func ValidDrillType(t string) bool {
	return t == DrillTypeCredential || t == DrillTypeBeacon || t == DrillTypeClick
}

type Campaign struct {
	ID                             string            `json:"id"`
	Code                           string            `json:"code"`
	Name                           string            `json:"name"`
	DrillType                      string            `json:"drill_type,omitempty"`
	OrgName                        string            `json:"org_name"`
	OrgUnitID                      string            `json:"org_unit_id"`
	Status                         string            `json:"status"`
	SMTPAccountID                  string            `json:"smtp_account_id"`
	SMTPPoolID                     string            `json:"smtp_pool_id"`
	SMTPPoolName                   string            `json:"smtp_pool_name,omitempty"`
	EmailTemplateID                string            `json:"email_template_id"`
	BuildRecipeID                  string            `json:"build_recipe_id"`
	SiteServiceID                  string            `json:"site_service_id"`
	Notes                          string            `json:"notes"`
	TrackPixel                     int               `json:"track_pixel"`
	RedactPasswords                int               `json:"redact_passwords"`
	SendBatchSize                  int               `json:"send_batch_size"`
	SendIntervalSeconds            int               `json:"send_interval_seconds"`
	SendPerEmailIntervalSeconds    int               `json:"send_per_email_interval_seconds"`
	SendPerEmailIntervalMaxSeconds int               `json:"send_per_email_interval_max_seconds"`
	BatchSchedule                  string            `json:"batch_schedule"`
	ScheduledAt                    doctime.Instant   `json:"scheduled_at"`
	ScheduleVersion                int               `json:"schedule_version"`
	CreatedAt                      doctime.Instant   `json:"created_at"`
	UpdatedAt                      doctime.Instant   `json:"updated_at"`
	ArchivedAt                     doctime.Instant   `json:"archived_at"`
	ArchiveSize                    int64             `json:"archive_size"`
	ArchiveSummary                 string            `json:"archive_summary,omitempty"`
	CustomHeaders                  map[string]string `json:"custom_headers,omitempty"`
	SenderRoutes                   []SenderRoute     `json:"sender_routes,omitempty"`
	SMTPAccountName                string            `json:"smtp_account_name,omitempty"`
	EmailTemplateName              string            `json:"email_template_name,omitempty"`
	SiteServiceName                string            `json:"site_service_name,omitempty"`
	SitePublicURL                  string            `json:"site_public_url,omitempty"`
	TargetCount                    int               `json:"target_count"`
	SentCount                      int               `json:"sent_count,omitempty"`
	FailedCount                    int               `json:"failed_count,omitempty"`
	OpenedCount                    int               `json:"opened_count,omitempty"`
	ClickedCount                   int               `json:"clicked_count,omitempty"`
	DownloadedCount                int               `json:"downloaded_count,omitempty"`
	SubmittedCount                 int               `json:"submitted_count,omitempty"`
	BeaconCount                    int               `json:"beacon_count,omitempty"`
}

type SenderRoute struct {
	OrgUnitID       string `json:"org_unit_id"`
	OrgUnitName     string `json:"org_unit_name,omitempty"`
	SMTPAccountID   string `json:"smtp_account_id"`
	SMTPAccountName string `json:"smtp_account_name,omitempty"`
}

type CampaignTarget struct {
	ID              string          `json:"id"`
	CampaignID      string          `json:"campaign_id"`
	PersonID        string          `json:"person_id"`
	RosterVersionID string          `json:"roster_version_id"`
	OrgUnitID       string          `json:"org_unit_id"`
	Email           string          `json:"email"`
	DisplayName     string          `json:"display_name"`
	OrgPathSnapshot string          `json:"org_path_snapshot"`
	Tags            string          `json:"tags"`
	Status          string          `json:"status"`
	SendStatus      string          `json:"send_status"`
	SendError       string          `json:"send_error"`
	ClaimAction     ClaimAction     `json:"claim_action,omitempty"`
	ClaimAt         doctime.Instant `json:"claim_at,omitempty"`
	ClaimJobID      string          `json:"claim_job_id,omitempty"`
	FirstSentAt     doctime.Instant `json:"first_sent_at"`
	LastSentAt      doctime.Instant `json:"last_sent_at"`
	CreatedAt       doctime.Instant `json:"created_at"`
	UpdatedAt       doctime.Instant `json:"updated_at"`
}

type TargetOutcome struct {
	CampaignID, TargetID, Email, SMTPAccountID, Action, ClaimJobID string
	Status                                                         SendStatus
	Message, EventType, OpenTokenID, ClickTokenID, ClickTokenHash  string
}

type CampaignSendLog struct {
	ID              string          `json:"id"`
	CampaignID      string          `json:"campaign_id"`
	TargetID        string          `json:"target_id"`
	Email           string          `json:"email"`
	SMTPAccountID   string          `json:"smtp_account_id"`
	SMTPAccountName string          `json:"smtp_account_name,omitempty"`
	Action          string          `json:"action"`
	Status          string          `json:"status"`
	Message         string          `json:"message"`
	OpenTokenID     string          `json:"open_token_id"`
	ClickTokenID    string          `json:"click_token_id"`
	ClickTokenHash  string          `json:"click_token_hash"`
	CreatedAt       doctime.Instant `json:"created_at"`
}

type CampaignSendJob struct {
	ID              string          `json:"id"`
	CampaignID      string          `json:"campaign_id"`
	Kind            string          `json:"kind"`
	BatchNo         int             `json:"batch_no"`
	BatchSize       int             `json:"batch_size"`
	RunAt           doctime.Instant `json:"run_at"`
	Status          string          `json:"status"`
	Attempts        int             `json:"attempts"`
	LockedAt        doctime.Instant `json:"locked_at"`
	StartedAt       doctime.Instant `json:"started_at"`
	FinishedAt      doctime.Instant `json:"finished_at"`
	SentCount       int             `json:"sent_count"`
	FailedCount     int             `json:"failed_count"`
	LastError       string          `json:"last_error"`
	ScheduleVersion int             `json:"schedule_version"`
	TargetIDsJSON   string          `json:"-"`
	CreatedAt       doctime.Instant `json:"created_at"`
	UpdatedAt       doctime.Instant `json:"updated_at"`
}

type BatchEntry struct {
	ScheduledAt string   `json:"scheduled_at"`
	BatchSize   int      `json:"batch_size"`
	TargetIDs   []string `json:"target_ids,omitempty"`
}

type OrgUnitStat struct {
	OrgUnitID  string `json:"org_unit_id"`
	Path       string `json:"path"`
	Company    string `json:"company"`
	Department string `json:"department"`
	Targets    int    `json:"targets"`
	Sent       int    `json:"sent"`
	Opened     int    `json:"opened"`
	Clicked    int    `json:"clicked"`
	Submitted  int    `json:"submitted"`
}

type DeletionImpact struct {
	Targets                int `json:"targets"`
	TargetsWithCredentials int `json:"targets_with_credentials"`
	Events                 int `json:"events"`
	SendLogs               int `json:"send_logs"`
	SendJobs               int `json:"send_jobs"`
	TrackingTokens         int `json:"tracking_tokens"`
	FlowSessions           int `json:"flow_sessions"`
	PayloadBuilds          int `json:"payload_builds"`
	Hosts                  int `json:"hosts"`
}

func ParseBatchSchedule(raw string) ([]BatchEntry, error) {
	if raw == "" {
		return nil, nil
	}
	var entries []BatchEntry
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return nil, fmt.Errorf("parse batch_schedule: %w", err)
	}
	type timedEntry struct {
		entry BatchEntry
		at    time.Time
	}
	timed := make([]timedEntry, len(entries))
	assigned := make(map[string]int, len(entries))
	for i := range entries {
		e := &entries[i]
		e.TargetIDs = normalizeBatchTargetIDs(e.TargetIDs)
		if len(e.TargetIDs) > 0 {
			for _, id := range e.TargetIDs {
				if prev := assigned[id]; prev > 0 {
					return nil, fmt.Errorf("parse batch_schedule: 目标 %s 同时被批次 %d 和 %d 选中，每个目标只能出现在一个批次中", id, prev, i+1)
				}
				assigned[id] = i + 1
			}
		} else if e.BatchSize <= 0 {
			return nil, fmt.Errorf("parse batch_schedule: entry %d: batch_size must be greater than 0", i+1)
		}
		t, err := ParseScheduleTime(e.ScheduledAt)
		if err != nil {
			return nil, fmt.Errorf("parse batch_schedule: entry %d: %w", i+1, err)
		}
		e.ScheduledAt = FormatJobTime(t)
		timed[i] = timedEntry{entry: *e, at: t}
	}
	sort.SliceStable(timed, func(i, j int) bool { return timed[i].at.Before(timed[j].at) })
	for i := range timed {
		entries[i] = timed[i].entry
	}
	return entries, nil
}

func NormalizeBatchSchedule(raw string) (string, error) {
	entries, err := ParseBatchSchedule(raw)
	if err != nil || len(entries) == 0 {
		return "", err
	}
	body, err := json.Marshal(entries)
	if err != nil {
		return "", fmt.Errorf("normalize batch_schedule: %w", err)
	}
	return string(body), nil
}

func ParseScheduleTime(raw string) (time.Time, error) {
	if raw = strings.TrimSpace(raw); raw == "" {
		return time.Time{}, fmt.Errorf("scheduled time is empty")
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC(), nil
	}
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, raw, util.Location()); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("scheduled time %q is not a recognized time", raw)
}

func FormatJobTime(t time.Time) string { return t.In(util.Location()).Format(time.RFC3339Nano) }

func normalizeBatchTargetIDs(ids []string) []string {
	var out []string
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
