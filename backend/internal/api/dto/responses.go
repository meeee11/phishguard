package dto

import (
	"phishguard/internal/doctime"
	domaindashboard "phishguard/internal/domain/dashboard"
	domainflow "phishguard/internal/domain/flow"
	domainkit "phishguard/internal/domain/kit"
	domaintemplate "phishguard/internal/domain/template"
	"phishguard/internal/store"
)

type (
	StatusResponse struct {
		Status string `json:"status"`
	}
	ActionOKResponse struct {
		OK      bool   `json:"ok"`
		Message string `json:"message,omitempty"`
	}
	DeletedCountResponse struct {
		Deleted int `json:"deleted"`
	}
	AuthUserSummary struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	}
	LoginResponse struct {
		User      AuthUserSummary `json:"user"`
		ExpiresAt doctime.Instant `json:"expires_at"`
	}
	AuthMeResponse struct {
		User      AuthUserSummary `json:"user"`
		ExpiresAt doctime.Instant `json:"expires_at,omitempty"`
	}
	ChangePasswordRequest struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	AuditFacetsResponse struct {
		Actions       []string `json:"actions"`
		ResourceTypes []string `json:"resource_types"`
	}
	CheckPortResponse struct {
		Available bool   `json:"available"`
		Message   string `json:"message"`
	}
	OrgUnitStatsResponse struct {
		Departments []store.OrgUnitStat `json:"departments"`
	}
	DistributionLinkItem struct {
		TargetID    string `json:"target_id"`
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
		URL         string `json:"url"`
	}
	DistributionLinksResponse struct {
		Links []DistributionLinkItem `json:"links"`
	}
	RevokeLinksResponse struct {
		Revoked int64 `json:"revoked"`
	}
	TargetLinkRow struct {
		store.TargetLinkStatus
		URL string `json:"url,omitempty"`
	}
	ImportSkippedRow struct {
		Line   int    `json:"line"`
		Email  string `json:"email,omitempty"`
		Reason string `json:"reason"`
	}
	ImportPeopleCSVResponse struct {
		ImportPeopleResponse
		Skipped []ImportSkippedRow `json:"skipped"`
	}
	FormSubmissionStep struct {
		EventID     string            `json:"event_id"`
		PagePath    string            `json:"page_path,omitempty"`
		PageTitle   string            `json:"page_title,omitempty"`
		SubmittedAt string            `json:"submitted_at"`
		IP          string            `json:"ip,omitempty"`
		Country     string            `json:"country,omitempty"`
		Province    string            `json:"province,omitempty"`
		City        string            `json:"city,omitempty"`
		District    string            `json:"district,omitempty"`
		ISP         string            `json:"isp,omitempty"`
		Location    string            `json:"location,omitempty"`
		UserAgent   string            `json:"user_agent,omitempty"`
		Fields      map[string]string `json:"fields"`
	}
	FormSubmissionPageSummary struct {
		PagePath    string   `json:"page_path"`
		PageTitle   string   `json:"page_title,omitempty"`
		Submissions int      `json:"submissions"`
		Targets     int      `json:"targets"`
		FieldKeys   []string `json:"field_keys"`
	}
	FormSubmissionRow struct {
		EventID         string               `json:"event_id,omitempty"`
		TargetID        string               `json:"target_id"`
		Email           string               `json:"email"`
		DisplayName     string               `json:"display_name"`
		SubmittedAt     string               `json:"submitted_at"`
		PagePath        string               `json:"page_path,omitempty"`
		PageTitle       string               `json:"page_title,omitempty"`
		Pages           []string             `json:"pages,omitempty"`
		SubmissionCount int                  `json:"submission_count,omitempty"`
		IP              string               `json:"ip,omitempty"`
		Country         string               `json:"country,omitempty"`
		Province        string               `json:"province,omitempty"`
		City            string               `json:"city,omitempty"`
		District        string               `json:"district,omitempty"`
		ISP             string               `json:"isp,omitempty"`
		Location        string               `json:"location,omitempty"`
		UserAgent       string               `json:"user_agent,omitempty"`
		Fields          map[string]string    `json:"fields"`
		Steps           []FormSubmissionStep `json:"steps,omitempty"`
	}
	FormSubmissionsResponse struct {
		Submissions []FormSubmissionRow         `json:"submissions"`
		Total       int                         `json:"total"`
		Page        int                         `json:"page"`
		PageSize    int                         `json:"page_size"`
		FieldKeys   []string                    `json:"field_keys"`
		Pages       []FormSubmissionPageSummary `json:"pages,omitempty"`
		Mode        string                      `json:"mode,omitempty"`
	}
	SendCampaignResponse struct {
		Queued int    `json:"queued"`
		JobID  string `json:"job_id"`
	}
	RetryFailedResponse struct {
		Retried int    `json:"retried"`
		JobID   string `json:"job_id,omitempty"`
		Message string `json:"message,omitempty"`
	}
	AddTargetsResponse struct {
		Added   int `json:"added"`
		Skipped int `json:"skipped"`
	}
	RemoveTargetsResponse struct {
		Removed int `json:"removed"`
	}
	CampaignJobTargetItem struct {
		TargetID        string          `json:"target_id"`
		Email           string          `json:"email"`
		DisplayName     string          `json:"display_name"`
		OrgPath         string          `json:"org_path,omitempty"`
		SendStatus      string          `json:"send_status"`
		LogStatus       string          `json:"log_status,omitempty"`
		LogMessage      string          `json:"log_message,omitempty"`
		SMTPAccountName string          `json:"smtp_account_name,omitempty"`
		SentAt          doctime.Instant `json:"sent_at,omitempty"`
	}
	CampaignJobTargetsResponse struct {
		JobID          string                  `json:"job_id"`
		Kind           string                  `json:"kind"`
		Status         string                  `json:"status"`
		BatchNo        int                     `json:"batch_no"`
		BatchSize      int                     `json:"batch_size"`
		AllocationMode string                  `json:"allocation_mode"`
		Total          int                     `json:"total"`
		Truncated      bool                    `json:"truncated,omitempty"`
		Targets        []CampaignJobTargetItem `json:"targets"`
	}
	PersonResolveMatch struct {
		Address     string `json:"address"`
		PersonID    string `json:"person_id"`
		DisplayName string `json:"display_name"`
		IsPrimary   bool   `json:"is_primary"`
	}
	PersonResolveResponse struct {
		Matches []PersonResolveMatch `json:"matches"`
	}
	PersonFacetsResponse struct {
		Tags     []string `json:"tags"`
		Unplaced int      `json:"unplaced"`
	}
	PersonDetailResponse struct {
		Person      PersonResponse       `json:"person"`
		Memberships []MembershipResponse `json:"memberships"`
	}
	PersonMembershipsResponse struct {
		Memberships []MembershipResponse `json:"memberships"`
	}
	PersonRostersResponse struct {
		Rosters []PersonRosterRefResponse `json:"rosters"`
	}
	PersonFormSubmissionItem struct {
		EventID        string            `json:"event_id"`
		CampaignID     string            `json:"campaign_id"`
		CampaignName   string            `json:"campaign_name"`
		CampaignStatus string            `json:"campaign_status"`
		TargetID       string            `json:"target_id"`
		Email          string            `json:"email"`
		PagePath       string            `json:"page_path,omitempty"`
		PageTitle      string            `json:"page_title,omitempty"`
		SubmittedAt    string            `json:"submitted_at"`
		IP             string            `json:"ip,omitempty"`
		Country        string            `json:"country,omitempty"`
		Province       string            `json:"province,omitempty"`
		City           string            `json:"city,omitempty"`
		District       string            `json:"district,omitempty"`
		ISP            string            `json:"isp,omitempty"`
		Location       string            `json:"location,omitempty"`
		UserAgent      string            `json:"user_agent,omitempty"`
		Fields         map[string]string `json:"fields"`
	}
	PersonFormSubmissionsResponse struct {
		Submissions []PersonFormSubmissionItem `json:"submissions"`
		Total       int                        `json:"total"`
		Page        int                        `json:"page"`
		PageSize    int                        `json:"page_size"`
	}
	RosterDetailResponse struct {
		Roster   RosterResponse          `json:"roster"`
		Versions []RosterVersionResponse `json:"versions"`
	}
	RosterVersionsListResponse struct {
		Versions []RosterVersionResponse `json:"versions"`
	}
	AddRosterMembersResponse struct {
		Added int `json:"added"`
	}
	ScenarioDetailResponse struct {
		Scenario             store.Scenario       `json:"scenario"`
		Pages                []store.ScenarioPage `json:"pages"`
		BoundRunningSites    []string             `json:"bound_running_sites,omitempty"`
		EditableWhileRunning bool                 `json:"editable_while_running,omitempty"`
	}
	ScenarioPublishStatusResponse struct {
		ScenarioID           string   `json:"scenario_id"`
		PublishedVersion     int      `json:"published_version"`
		PublishedAt          string   `json:"published_at,omitempty"`
		DraftDirty           bool     `json:"draft_dirty"`
		BoundRunningSites    []string `json:"bound_running_sites,omitempty"`
		EditableWhileRunning bool     `json:"editable_while_running"`
	}
	ScenarioLayoutUpdateRequest struct {
		CanvasLayout map[string]domainflow.CanvasNodePos `json:"canvas_layout"`
	}
	CreateScenarioFromBlueprintRequest struct {
		BlueprintID string `json:"blueprint_id"`
		Name        string `json:"name,omitempty"`
	}
	ScenarioBlueprintsResponse struct {
		Blueprints []domainflow.ScenarioBlueprintSummary `json:"blueprints"`
	}
	ScenarioSingleResponse struct {
		Scenario store.Scenario `json:"scenario"`
	}
	ScenarioImportResponse struct {
		Scenario store.Scenario `json:"scenario"`
		Pages    int            `json:"pages"`
	}
	ScenarioValidationIssue struct {
		Level   string            `json:"level"`
		Code    string            `json:"code"`
		Message string            `json:"message"`
		Params  map[string]string `json:"params,omitempty"`
	}
	ScenarioValidationResponse struct {
		ScenarioID string                    `json:"scenario_id"`
		Valid      bool                      `json:"valid"`
		ErrorCount int                       `json:"error_count"`
		Issues     []ScenarioValidationIssue `json:"issues"`
		PageCount  int                       `json:"page_count"`
		TransCount int                       `json:"trans_count"`
	}
	FlowGraphNode struct {
		ID           string                    `json:"id"`
		Path         string                    `json:"path"`
		Title        string                    `json:"title"`
		PageType     string                    `json:"page_type"`
		IsEntry      bool                      `json:"is_entry"`
		SubmitPolicy string                    `json:"submit_policy,omitempty"`
		MaxSubmits   int                       `json:"max_submits,omitempty"`
		Position     *domainflow.CanvasNodePos `json:"position,omitempty"`
	}
	FlowGraphEdge struct {
		ID           string `json:"id"`
		Source       string `json:"source"`
		Target       string `json:"target"`
		TriggerType  string `json:"trigger_type"`
		ConditionSum string `json:"condition_summary"`
		ActionType   string `json:"action_type"`
		Label        string `json:"label"`
		Priority     int    `json:"priority"`
		Kind         string `json:"kind,omitempty"`
	}
	ScenarioFlowGraphResponse struct {
		Scenario store.Scenario  `json:"scenario"`
		Nodes    []FlowGraphNode `json:"nodes"`
		Edges    []FlowGraphEdge `json:"edges"`
	}
	ScenarioPagesOrderResponse struct {
		PageIDs []string `json:"page_ids"`
	}
	FlowSessionStatusResponse struct {
		Status       string            `json:"status"`
		CurrentPage  string            `json:"current_page"`
		ScenarioID   string            `json:"scenario_id"`
		Variables    map[string]string `json:"variables"`
		StartedAt    doctime.Instant   `json:"started_at"`
		LastActiveAt doctime.Instant   `json:"last_active_at"`
		FinishedAt   doctime.Instant   `json:"finished_at"`
	}
	SiteFaviconResponse struct {
		ID             string `json:"id"`
		FaviconAssetID string `json:"favicon_asset_id"`
	}
	SiteAssetsResponse struct {
		Assets []store.SiteAsset `json:"assets"`
	}
	SiteTimelineTargetsResponse struct {
		Targets []string `json:"targets"`
	}
	SiteCallbackCapturesResponse struct {
		Data              []store.SiteCallbackCapture `json:"data"`
		Total             int                         `json:"total"`
		Page              int                         `json:"page"`
		PageSize          int                         `json:"page_size"`
		AttributedCount   int                         `json:"attributed_count"`
		UnattributedCount int                         `json:"unattributed_count"`
	}
	SitePreviewLinkResponse struct {
		URL       string `json:"url"`
		ExpiresAt string `json:"expires_at"`
	}
	LLMModelsResponse struct {
		Models []string `json:"models"`
	}
	LLMGenerateResponse struct {
		Content string `json:"content"`
	}
	MCPGroupInfo struct {
		ID         string `json:"id"`
		ToolCount  int    `json:"tool_count"`
		ReadCount  int    `json:"read_count"`
		WriteCount int    `json:"write_count"`
	}
	MCPGroupsResponse struct {
		Groups  []string       `json:"groups"`
		Details []MCPGroupInfo `json:"details,omitempty"`
	}
	MCPRevokeResponse struct {
		Revoked bool `json:"revoked"`
	}
	UnreadCountResponse struct {
		Count int `json:"count"`
	}
	OrgUnitListResponse struct {
		Units []OrgUnitResponse `json:"units"`
		Stats *store.OrgStats   `json:"stats,omitempty"`
	}
	BatchIDsRequest struct {
		IDs []string `json:"ids"`
	}
	BatchActionRequest struct {
		Action string   `json:"action"`
		IDs    []string `json:"ids"`
	}
	BatchItemError struct {
		ID    string `json:"id"`
		Error string `json:"error"`
	}
	BatchResultResponse struct {
		Succeeded []string         `json:"succeeded"`
		Failed    []BatchItemError `json:"failed"`
	}
	DashboardSummaryResponse struct {
		CampaignTotal        int                                  `json:"campaign_total"`
		ArchivedTotal        int                                  `json:"archived_total"`
		TargetTotal          int                                  `json:"target_total"`
		UniqueTargetsCovered int                                  `json:"unique_targets_covered"`
		OrgPeopleTotal       int                                  `json:"org_people_total"`
		SmtpAccountTotal     int                                  `json:"smtp_account_total"`
		SmtpPoolTotal        int                                  `json:"smtp_pool_total"`
		BeaconHostTotal      int                                  `json:"beacon_host_total"`
		CampaignBeaconHits   int                                  `json:"campaign_beacon_hits"`
		PendingJobs          int                                  `json:"pending_jobs"`
		RunningJobs          int                                  `json:"running_jobs"`
		NextScheduledAt      doctime.Instant                      `json:"next_scheduled_at,omitempty"`
		WorkspaceFunnel      store.CampaignFunnel                 `json:"workspace_funnel"`
		SiteTotal            int                                  `json:"site_total"`
		RunningSiteTotal     int                                  `json:"running_site_total"`
		StatusCounts         map[string]int                       `json:"status_counts"`
		RecentCampaigns      []store.Campaign                     `json:"recent_campaigns"`
		RecentFunnels        map[string]store.CampaignFunnel      `json:"recent_funnels"`
		RecentSites          []store.SiteService                  `json:"recent_sites"`
		ActiveCampaign       *store.Campaign                      `json:"active_campaign,omitempty"`
		LiveCampaigns        []domaindashboard.LiveCampaign       `json:"live_campaigns"`
		TopRiskOrgUnits      []domaindashboard.RiskOrgUnit        `json:"top_risk_org_units"`
		RecentCampaignTrend  []domaindashboard.CampaignTrendPoint `json:"recent_campaign_trend"`
	}
	DashboardTimeSeriesResponse struct {
		Days   int                   `json:"days"`
		Series []store.EventDayCount `json:"series"`
	}
	WebhookChannelView struct {
		Enabled   bool   `json:"enabled"`
		URL       string `json:"url"`
		SecretSet bool   `json:"secret_set"`
	}
	NotificationWebhooksResponse struct {
		Feishu   WebhookChannelView `json:"feishu"`
		WeCom    WebhookChannelView `json:"wecom"`
		DingTalk WebhookChannelView `json:"dingtalk"`
		Webhook  WebhookChannelView `json:"webhook"`
	}
	WebhookChannelUpdate struct {
		Enabled     bool   `json:"enabled" mcp:"optional;desc=Enable delivery for this channel"`
		URL         string `json:"url" mcp:"optional;desc=HTTPS webhook URL (required when enabled=true)"`
		Secret      string `json:"secret,omitempty" mcp:"optional;desc=Optional signing secret (omit to keep existing stored secret)"`
		ClearSecret bool   `json:"clear_secret,omitempty" mcp:"optional;desc=Set true to erase the stored signing secret"`
	}
	UpdateNotificationWebhooksRequest struct {
		Feishu   WebhookChannelUpdate `json:"feishu" mcp:"optional;desc=Feishu custom bot webhook config"`
		WeCom    WebhookChannelUpdate `json:"wecom" mcp:"optional;desc=WeCom (Enterprise WeChat) bot webhook config"`
		DingTalk WebhookChannelUpdate `json:"dingtalk" mcp:"optional;desc=DingTalk custom bot webhook config"`
		Webhook  WebhookChannelUpdate `json:"webhook" mcp:"optional;desc=Generic custom HTTPS webhook config"`
	}
	WebhookTestRequest struct {
		Channel     string  `json:"channel" mcp:"enum=feishu|wecom|dingtalk|webhook;desc=Notification channel to test"`
		URL         *string `json:"url,omitempty" mcp:"optional;desc=Optional unsaved HTTPS URL to probe (omit to use stored URL)"`
		Secret      *string `json:"secret,omitempty" mcp:"optional;desc=Optional unsaved signing secret (omit to use stored secret)"`
		ClearSecret bool    `json:"clear_secret,omitempty" mcp:"optional;desc=Probe without signing secret even if one is stored"`
	}
	RetentionPolicy struct {
		AutoCleanup      bool `json:"auto_cleanup" mcp:"optional;desc=Enable scheduled background cleanup (default false; manual cleanup remains available)"`
		AuditLogDays     int  `json:"audit_log_days" mcp:"desc=Retention days for audit logs (7-3650)"`
		VisitLogDays     int  `json:"visit_log_days" mcp:"desc=Retention days for site visit logs (7-3650)"`
		NotificationDays int  `json:"notification_days" mcp:"desc=Retention days for in-app notifications (1-365)"`
	}
	RetentionRunResult struct {
		SessionsDeleted      int64 `json:"sessions_deleted"`
		NotificationsDeleted int64 `json:"notifications_deleted"`
		AuditLogsDeleted     int64 `json:"audit_logs_deleted"`
		VisitLogsDeleted     int64 `json:"visit_logs_deleted"`
	}
	DBVacuumResponse struct {
		AllocatedBytesBefore int64 `json:"allocated_bytes_before"`
		AllocatedBytesAfter  int64 `json:"allocated_bytes_after"`
		FreeBytesBefore      int64 `json:"free_bytes_before"`
		FreeBytesAfter       int64 `json:"free_bytes_after"`
		ReclaimedBytes       int64 `json:"reclaimed_bytes"`
	}
	DrillKitCounts struct {
		Total    int `json:"total"`
		Builtin  int `json:"builtin"`
		Custom   int `json:"custom"`
		Bundle   int `json:"bundle"`
		Email    int `json:"email"`
		Scenario int `json:"scenario"`
	}
	DrillKitListResponse struct {
		Items  []domainkit.DrillKit `json:"items"`
		Total  int                  `json:"total"`
		Counts DrillKitCounts       `json:"counts"`
	}
	PagePresetsResponse struct {
		Presets []domainkit.PagePreset `json:"presets"`
	}
	CreateDrillKitRequest struct {
		Name                string                      `json:"name" mcp:"optional;desc=Kit display name (optional when capturing from existing template/scenario/campaign)"`
		Description         string                      `json:"description,omitempty" mcp:"optional"`
		Category            string                      `json:"category,omitempty" mcp:"optional"`
		Channel             string                      `json:"channel,omitempty" mcp:"optional;enum=link|qr|multi_link|attachment"`
		Difficulty          string                      `json:"difficulty,omitempty" mcp:"optional;enum=easy|medium|hard"`
		AccentColor         string                      `json:"accent_color,omitempty" mcp:"optional;desc=Hex accent color (#RRGGBB)"`
		Tags                []string                    `json:"tags,omitempty" mcp:"optional"`
		Highlights          []string                    `json:"highlights,omitempty" mcp:"optional"`
		Email               *domainkit.EmailSnapshot    `json:"email,omitempty" mcp:"optional;desc=Inline email template snapshot"`
		Scenario            *domainkit.ScenarioSnapshot `json:"scenario,omitempty" mcp:"optional;desc=Inline scenario snapshot"`
		FromEmailTemplateID string                      `json:"from_email_template_id,omitempty" mcp:"optional;desc=Capture snapshot from an existing email template ID"`
		FromScenarioID      string                      `json:"from_scenario_id,omitempty" mcp:"optional;desc=Capture snapshot from an existing scenario ID"`
		FromCampaignID      string                      `json:"from_campaign_id,omitempty" mcp:"optional;desc=Capture both email and scenario snapshots from an existing campaign ID"`
	}
	UpdateDrillKitRequest struct {
		Name                *string                     `json:"name,omitempty"`
		Description         *string                     `json:"description,omitempty"`
		Category            *string                     `json:"category,omitempty"`
		Channel             *string                     `json:"channel,omitempty"`
		Difficulty          *string                     `json:"difficulty,omitempty"`
		AccentColor         *string                     `json:"accent_color,omitempty"`
		Tags                []string                    `json:"tags,omitempty"`
		Highlights          []string                    `json:"highlights,omitempty"`
		Email               *domainkit.EmailSnapshot    `json:"email,omitempty"`
		Scenario            *domainkit.ScenarioSnapshot `json:"scenario,omitempty"`
		ClearEmail          bool                        `json:"clear_email,omitempty"`
		ClearScenario       bool                        `json:"clear_scenario,omitempty"`
		FromEmailTemplateID string                      `json:"from_email_template_id,omitempty"`
		FromScenarioID      string                      `json:"from_scenario_id,omitempty"`
	}
	CloneDrillKitRequest struct {
		Name   string `json:"name,omitempty"`
		Locale string `json:"locale,omitempty"`
	}
	InstantiateDrillKitRequest struct {
		CreateEmail    *bool  `json:"create_email,omitempty"`
		CreateScenario *bool  `json:"create_scenario,omitempty"`
		NamePrefix     string `json:"name_prefix,omitempty"`
		EmailName      string `json:"email_name,omitempty"`
		ScenarioName   string `json:"scenario_name,omitempty"`
		AccentColor    string `json:"accent_color,omitempty"`
		Locale         string `json:"locale,omitempty"`
	}
	InstantiateDrillKitResponse struct {
		EmailTemplate *domaintemplate.EmailTemplate `json:"email_template,omitempty"`
		Scenario      *domainflow.Scenario          `json:"scenario,omitempty"`
	}
	DrillKitExportDocument struct {
		FormatVersion string                      `json:"format_version"`
		Name          string                      `json:"name"`
		Description   string                      `json:"description,omitempty"`
		Category      string                      `json:"category,omitempty"`
		Channel       string                      `json:"channel,omitempty"`
		Difficulty    string                      `json:"difficulty,omitempty"`
		AccentColor   string                      `json:"accent_color,omitempty"`
		Tags          []string                    `json:"tags,omitempty"`
		Highlights    []string                    `json:"highlights,omitempty"`
		Email         *domainkit.EmailSnapshot    `json:"email,omitempty"`
		Scenario      *domainkit.ScenarioSnapshot `json:"scenario,omitempty"`
	}
)

func DefaultRetentionPolicy() RetentionPolicy {
	return RetentionPolicy{AutoCleanup: false, AuditLogDays: 365, VisitLogDays: 180, NotificationDays: 30}
}

func (p RetentionPolicy) WithDefaults() RetentionPolicy {
	def := DefaultRetentionPolicy()
	for _, kv := range [3][2]*int{
		{&p.AuditLogDays, &def.AuditLogDays},
		{&p.VisitLogDays, &def.VisitLogDays},
		{&p.NotificationDays, &def.NotificationDays},
	} {
		if *kv[0] <= 0 {
			*kv[0] = *kv[1]
		}
	}
	return p
}
