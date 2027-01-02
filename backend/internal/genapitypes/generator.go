package genapitypes

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"

	"phishguard/internal/api/dto"
	domaincampaign "phishguard/internal/domain/campaign"
	domaindashboard "phishguard/internal/domain/dashboard"
	domainflow "phishguard/internal/domain/flow"
	domainkit "phishguard/internal/domain/kit"
	domainnotification "phishguard/internal/domain/notification"
	domainsite "phishguard/internal/domain/site"
	domainsmtp "phishguard/internal/domain/smtp"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/geoip"
	"phishguard/internal/guard"
	"phishguard/internal/mcp"
	campaignservice "phishguard/internal/service/campaign"
	"phishguard/internal/service/cftunnel"
	eventssvc "phishguard/internal/service/events"
	flowsvc "phishguard/internal/service/flow"
	"phishguard/internal/payload/model"
	"phishguard/internal/store"
	"phishguard/internal/updater"
	"phishguard/internal/version"
)

type entry struct {
	TSName string
	Type   reflect.Type
}
type tsField struct{ name, tsType, optional string }
type tsEnum struct {
	ConstName, TypeName string
	Values              []string
	GoType              reflect.Type
}

func te[T ~string](constName, typeName string, vals ...T) tsEnum {
	s := make([]string, len(vals))
	for i, v := range vals {
		s[i] = string(v)
	}
	return tsEnum{constName, typeName, s, reflect.TypeFor[T]()}
}
func se(constName, typeName string, vals ...string) tsEnum {
	return tsEnum{ConstName: constName, TypeName: typeName, Values: vals}
}
func renamed[T any](name string) entry { return entry{name, reflect.TypeFor[T]()} }

func buildRegistry(items ...any) []entry {
	out := make([]entry, len(items))
	for i, it := range items {
		if e, ok := it.(entry); ok {
			out[i] = e
		} else {
			t := reflect.TypeOf(it)
			out[i] = entry{t.Name(), t}
		}
	}
	return out
}

var (
	timeType       = reflect.TypeFor[time.Time]()
	rawMessageType = reflect.TypeFor[json.RawMessage]()
	tsEnums        = []tsEnum{
		te("CAMPAIGN_STATUSES", "CampaignStatus", domaincampaign.StatusDraft, domaincampaign.StatusScheduled, domaincampaign.StatusRunning, domaincampaign.StatusPaused, domaincampaign.StatusCompleted, domaincampaign.StatusCancelled),
		te("TARGET_STATUSES", "TargetStatus", domaincampaign.TargetActive, domaincampaign.TargetRemoved),
		te("SEND_STATUSES", "SendStatus", domaincampaign.SendPending, domaincampaign.SendClaimed, domaincampaign.SendSent, domaincampaign.SendFailed),
		te("JOB_KINDS", "JobKind", domaincampaign.JobImmediate, domaincampaign.JobScheduled, domaincampaign.JobInterval, domaincampaign.JobBatchSchedule),
		te("JOB_STATUSES", "JobStatus", domaincampaign.JobPending, domaincampaign.JobRunning, domaincampaign.JobSucceeded, domaincampaign.JobFailed, domaincampaign.JobCancelled),
		se("PRECHECK_OWNERS", "PrecheckOwner", campaignservice.PrecheckOwnerSMTP, campaignservice.PrecheckOwnerTemplates, campaignservice.PrecheckOwnerSites, campaignservice.PrecheckOwnerTargets, campaignservice.PrecheckOwnerSchedule),
		se("SMTP_POOL_STRATEGIES", "SmtpPoolStrategy", domainsmtp.PoolRoundRobin, domainsmtp.PoolFailover, domainsmtp.PoolWeighted),
		te("SITE_SERVING_MODES", "SiteServingMode", domainsite.ServingModePort, domainsite.ServingModeDomain),
		te("SITE_STATUSES", "SiteStatus", domainsite.ServiceStatusRunning, domainsite.ServiceStatusStopped),
		te("SITE_SCHEMES", "SiteScheme", domainsite.SchemeHTTP, domainsite.SchemeHTTPS),
		te("SCENARIO_PAGE_TYPES", "ScenarioPageType", domainflow.PageForm, domainflow.PageStatic, domainflow.PageRedirect, domainflow.PageDelay, domainflow.PageExternal, domainflow.PageProxy),
		te("SCENARIO_TRIGGER_TYPES", "ScenarioTriggerType", domainflow.TriggerFormSubmit, domainflow.TriggerButtonClick, domainflow.TriggerAutoTimer, domainflow.TriggerPageLoad),
		te("SCENARIO_ACTION_TYPES", "ScenarioActionType", domainflow.ActionNavigate, domainflow.ActionRedirect, domainflow.ActionLanding, domainflow.ActionFeedback, domainflow.ActionWebhook, domainflow.ActionEndFlow, domainflow.ActionPipeline),
		te("SCENARIO_REENTRY_POLICIES", "ScenarioReentryPolicy", domainflow.ReentryReuseSession, domainflow.ReentryNewSessionOnComplete, domainflow.ReentryAlwaysFresh),
		te("SCENARIO_SUBMIT_POLICIES", "ScenarioSubmitPolicy", domainflow.SubmitOnce, domainflow.SubmitAllowRetry, domainflow.SubmitUnlimited),
		te("SCENARIO_FEEDBACK_MODES", "ScenarioFeedbackMode", domainflow.FeedbackAlert, domainflow.FeedbackInline, domainflow.FeedbackToast),
		te("SCENARIO_ACCESS_POLICIES", "ScenarioAccessPolicy", domainflow.AccessVisitedOrCurrent, domainflow.AccessCurrentOnly, domainflow.AccessOpen),
		se("BEACON_LISTENER_STATUSES", "BeaconListenerStatus", model.ListenerRunning, model.ListenerStopped),
		te("PAYLOAD_ARCHES", "PayloadArch", model.ArchX64, model.ArchX86),
		te("DRILL_KIT_KINDS", "DrillKitKind", domainkit.KindBundle, domainkit.KindEmail, domainkit.KindScenario),
		te("DRILL_KIT_SOURCES", "DrillKitSource", domainkit.SourceBuiltin, domainkit.SourceCustom),
		se("MCP_GROUPS", "MCPGroup", mcp.KnownGroups()...),
		se("SSE_TOPICS", "SSETopic", eventssvc.TopicDashboard, eventssvc.TopicNotifications, eventssvc.TopicBeacon, eventssvc.TopicAudit, eventssvc.TopicSecurity),
		se("SSE_EVENT_TYPES", "SSEEventType", eventssvc.TypeCampaignStatus, eventssvc.TypeCampaignActivity, eventssvc.TypeCampaignProgress, eventssvc.TypeSiteVisit, eventssvc.TypeSiteStatus, eventssvc.TypeNotificationNew, eventssvc.TypeBeaconListener, eventssvc.TypeBeaconCheckin, eventssvc.TypeBeaconPayload, eventssvc.TypeAuditNew, eventssvc.TypeDropNew, eventssvc.TypeSecurityGuard),
		se("WEBHOOK_EVENT_TYPES", "WebhookEventType", domainnotification.AllWebhookEvents()...),
	}
	typeRegistry = buildRegistry(
		dto.AuthUserSummary{}, dto.LoginResponse{}, dto.AuthMeResponse{}, dto.ChangePasswordRequest{}, dto.StatusResponse{}, dto.ActionOKResponse{}, dto.DeletedCountResponse{}, dto.BatchIDsRequest{}, dto.BatchActionRequest{}, dto.BatchItemError{}, dto.BatchResultResponse{}, dto.RetentionPolicy{}, dto.RetentionRunResult{}, dto.DBVacuumResponse{}, store.AuditLog{},
		dto.AuditFacetsResponse{}, dto.CheckPortResponse{}, store.DropEvent{}, renamed[store.OperationalStats]("OperationalStats"), store.EventDayCount{}, renamed[domaindashboard.LiveHitEvent]("DashboardLiveHitEvent"), renamed[domaindashboard.LiveCampaign]("DashboardLiveCampaign"), renamed[domaindashboard.RiskOrgUnit]("DashboardRiskOrgUnit"), renamed[domaindashboard.CampaignTrendPoint]("DashboardCampaignTrendPoint"), renamed[dto.DashboardSummaryResponse]("DashboardSummary"), renamed[dto.DashboardTimeSeriesResponse]("DashboardTimeSeries"), renamed[store.CampaignSenderRoute]("CampaignSenderRoute"), dto.CampaignSenderRouteRequest{}, store.Campaign{}, store.CampaignTarget{}, store.CampaignEvent{}, store.CampaignSendJob{}, dto.CampaignJobTargetItem{}, dto.CampaignJobTargetsResponse{}, store.CampaignSendLog{}, domaintracking.CampaignFunnel{},
		store.TargetStats{}, domaintracking.PageLinkStat{}, dto.CampaignLinkStatsSummary{}, dto.CampaignLinkStatsResponse{}, store.OrgUnitStat{}, store.TargetLinkStatus{}, renamed[store.CampaignDeletionImpact]("CampaignDeletionImpact"), campaignservice.PrecheckItem{}, campaignservice.PrecheckResult{}, renamed[campaignservice.BundleImportedItem]("CampaignBundleImportedItem"), renamed[campaignservice.BundleImportResult]("CampaignBundleImportResult"), dto.CreateCampaignRequest{}, dto.UpdateCampaignRequest{}, dto.AddCampaignTargetsRequest{}, dto.OrgUnitStatsResponse{}, dto.DistributionLinkItem{}, dto.DistributionLinksResponse{},
		dto.RevokeLinksResponse{}, dto.FormSubmissionStep{}, dto.FormSubmissionPageSummary{}, dto.FormSubmissionRow{}, dto.FormSubmissionsResponse{}, dto.SendCampaignResponse{}, dto.CampaignTestSendRequest{}, dto.CampaignTestSendResponse{}, dto.RetryFailedResponse{}, dto.AddTargetsResponse{}, dto.RemoveTargetsResponse{}, renamed[store.OrgUnit]("OrgUnit"), renamed[store.OrgStats]("OrgStats"), renamed[store.OrgDeletionImpact]("OrgDeletionImpact"), renamed[store.OrgRiskTrendPoint]("OrgRiskTrendPoint"),
		renamed[store.OrgUnit]("OrgUnitResponse"), dto.MembershipResponse{}, dto.CreateOrgUnitRequest{}, dto.UpdateOrgUnitRequest{}, dto.MoveOrgUnitRequest{}, dto.AssignMembershipRequest{}, dto.AddressRequest{}, dto.AddressResponse{}, dto.PersonResponse{}, store.PersonRiskProfile{}, store.PersonCampaignRisk{}, dto.CreatePersonRequest{}, dto.UpdatePersonRequest{}, dto.ImportPeopleRequest{}, dto.ImportPeopleResponse{},
		renamed[store.Roster]("RosterResponse"), dto.RosterMemberResponse{}, renamed[store.RosterUsage]("RosterUsageCampaign"), dto.RosterUsageResponse{}, renamed[store.PersonRosterRef]("PersonRosterRefResponse"), dto.CreateRosterRequest{}, dto.UpdateRosterRequest{}, dto.RosterMemberRequest{}, dto.AddRosterMembersRequest{}, dto.PersonResolveMatch{}, dto.OrgUnitListResponse{},
		dto.PersonResolveResponse{}, dto.PersonFacetsResponse{}, dto.PersonDetailResponse{}, dto.PersonMembershipsResponse{}, dto.PersonRostersResponse{}, dto.PersonFormSubmissionItem{}, dto.PersonFormSubmissionsResponse{}, dto.AddRosterMembersResponse{}, store.EmailTemplate{}, dto.CreateEmailTemplateRequest{}, dto.UpdateEmailTemplateRequest{}, store.Attachment{}, domainflow.CanvasNodePos{},
		domainflow.ScenarioConfig{}, domainflow.ScenarioBlueprintSummary{}, dto.ScenarioBlueprintsResponse{}, dto.CreateScenarioFromBlueprintRequest{}, dto.ScenarioPublishStatusResponse{}, dto.ScenarioLayoutUpdateRequest{}, store.Scenario{}, store.ScenarioListItem{}, store.ScenarioStats{}, store.ScenarioPage{}, store.ScenarioTransition{}, store.FlowSession{}, domainflow.FlowJourneyEvent{}, domainflow.PageFunnelRow{}, domainflow.BranchRow{},
		dto.ScenarioDetailResponse{}, dto.ScenarioSingleResponse{}, dto.ScenarioImportResponse{}, dto.ScenarioValidationIssue{}, dto.ScenarioValidationResponse{}, dto.ScenarioPagesOrderResponse{}, dto.FlowSessionStatusResponse{}, flowsvc.EvalTraceStep{}, flowsvc.SandboxRequest{}, flowsvc.SandboxPageSummary{}, flowsvc.SandboxAutoplayHint{}, flowsvc.SandboxResult{},
		renamed[domainsite.RoutePrefixes]("SiteRoutePrefixes"), renamed[domainsite.HeaderKV]("SiteHeaderKV"), renamed[domainsite.FallbackConfig]("SiteFallbackConfig"), renamed[domainsite.AccessPolicy]("SiteAccessPolicy"), renamed[domainsite.RouteMount]("SiteRouteMount"), renamed[domainsite.IngressConfig]("SiteIngressConfig"), renamed[domainsite.CallbackCaptureRule]("SiteCallbackCaptureRule"), renamed[domainsite.CallbackCaptureConfig]("SiteCallbackCaptureConfig"), renamed[domainsite.EntryLinkConfig]("SiteEntryLinkConfig"), renamed[domainsite.Config]("SiteConfig"), dto.VhostPortsConfig{}, renamed[dto.SiteSimulateRequest]("SiteSimulateRequest"), renamed[domainsite.SimulateResult]("SiteSimulateResponse"), store.SiteService{}, renamed[store.SiteStats]("SiteStats"), renamed[store.SiteTimelineItem]("SiteTimelineItem"), store.SiteVisitLog{}, store.SiteAsset{}, renamed[store.SiteCallbackCapture]("SiteCallbackCapture"), dto.SiteCallbackCapturesResponse{},
		renamed[store.SiteDeletionImpact]("SiteDeletionImpact"), dto.CreateSiteServiceRequest{}, dto.UpdateSiteServiceRequest{}, dto.SiteFaviconResponse{}, dto.SiteAssetsResponse{}, dto.SiteTimelineTargetsResponse{}, dto.SitePreviewLinkResponse{}, dto.SMTPAccountResponse{}, renamed[store.SMTPStats]("SMTPStats"), dto.CreateSMTPAccountRequest{}, dto.UpdateSMTPAccountRequest{}, dto.TestSMTPConnectionRequest{}, renamed[store.SmtpPoolMember]("SmtpPoolMember"), renamed[store.SmtpPool]("SmtpPool"),
		dto.SmtpPoolMemberRequest{}, dto.SmtpPoolRequest{}, store.BannedEmail{}, store.BannedEmailCounts{}, dto.BannedEmailsResponse{}, dto.DNSRecordCheck{}, dto.SMTPDNSCheckResponse{}, dto.SMTPPoolTestMemberResult{}, dto.SMTPPoolTestResponse{},
		renamed[model.CompileOptions]("CompileOptionsConfig"), model.RuntimeHeader{}, model.ResponsePolicy{}, model.VersionInfoConfig{}, model.PackageMetadataConfig{}, model.DeliveryNode{}, model.DeliveryContainer{}, model.DeliveryProfileConfig{}, model.ResourceRef{}, model.RecipeRefs{}, model.EndpointBinding{}, model.ResourceRevision{}, model.JSONChange{}, model.HostPayloadLink{},
		renamed[guard.Rule]("GuardRule"), renamed[guard.Config]("AccessGuardConfig"), renamed[guard.Event]("AccessGuardEvent"), renamed[guard.ManualBan]("AccessGuardManualBan"),
		store.Listener{}, store.ProfileRecord{}, store.BuildRecipe{}, store.BuildRecord{}, store.IssuedPayload{}, store.Host{}, store.PayloadRun{}, store.Observation{}, store.Evidence{}, renamed[store.LLMConfig]("LLMConfigResponse"), dto.CreateLLMConfigRequest{}, dto.UpdateLLMConfigRequest{}, dto.FetchLLMModelsRequest{}, dto.TestLLMRequest{}, dto.GenerateLLMRequest{}, dto.LLMModelsResponse{},
		store.Notification{}, store.NotificationStats{}, dto.UnreadCountResponse{}, dto.WebhookChannelView{}, dto.NotificationWebhooksResponse{}, dto.WebhookChannelUpdate{}, dto.UpdateNotificationWebhooksRequest{}, dto.WebhookTestRequest{}, dto.MCPTokenResponse{}, dto.MCPTokenCreatedResponse{}, dto.CreateMCPTokenRequest{}, dto.MCPGroupInfo{},
		dto.MCPGroupsResponse{}, dto.MCPRevokeResponse{}, renamed[geoip.Location]("GeoIPLocation"), renamed[geoip.IntranetZone]("GeoIPIntranetZone"), renamed[geoip.Preset]("GeoIPPreset"), renamed[geoip.DBFileInfo]("GeoIPDBFileInfo"), renamed[geoip.Status]("GeoIPStatus"), cftunnel.SiteTunnelStatus{}, domaincampaign.WarRoomCampaignMeta{}, domaincampaign.WarRoomMetrics{}, domaincampaign.WarRoomTimelinePoint{}, domaincampaign.WarRoomDepartmentRow{}, domaincampaign.WarRoomGeoRegion{}, domaincampaign.WarRoomDeviceStat{}, domaincampaign.WarRoomWaveJob{}, domaincampaign.WarRoomWaves{},
		domaincampaign.WarRoomShield{}, domaincampaign.WarRoomFeedItem{}, domaincampaign.CampaignWarRoomResponse{},
		dto.TargetLinkRow{}, dto.ImportSkippedRow{}, dto.ImportPeopleCSVResponse{}, dto.SiteProbeURLResponse{},
		domainkit.EmailSnapshot{}, domainkit.ScenarioTransitionSnapshot{}, domainkit.ScenarioPageSnapshot{}, domainkit.ScenarioConfigSnapshot{}, domainkit.ScenarioSnapshot{}, domainkit.DrillKit{}, domainkit.PagePreset{},
		dto.DrillKitCounts{}, dto.DrillKitListResponse{}, dto.PagePresetsResponse{}, dto.CreateDrillKitRequest{}, dto.UpdateDrillKitRequest{}, dto.CloneDrillKitRequest{}, dto.InstantiateDrillKitRequest{}, dto.InstantiateDrillKitResponse{}, dto.DrillKitExportDocument{},
		domainflow.PageQualityIssue{}, domainflow.PageQualityReport{}, dto.ScenarioAISiblingPage{}, dto.GenerateScenarioPageAIRequest{}, dto.GenerateScenarioAIRequest{}, dto.ScenarioImportConfig{}, dto.CreateScenarioTransitionRequest{}, dto.ScenarioImportPage{}, dto.ScenarioImportRequest{}, dto.ScenarioAIGeneratedResponse{},
		dto.MCPToolCallStat{}, dto.MCPGroupCallStat{}, dto.MCPTokenCallStat{}, dto.MCPStatsSummary{}, dto.MCPStatsResponse{}, dto.MCPStatsResetResponse{},
		renamed[version.Info]("SystemVersionInfo"), renamed[updater.Manifest]("SystemUpdateManifest"), renamed[updater.PreflightInfo]("SystemUpdatePreflight"), renamed[updater.StagedSummary]("SystemUpdateStaged"), renamed[updater.BackupInfo]("SystemUpdateBackup"), renamed[updater.UpdateRecord]("SystemUpdateRecord"), renamed[updater.StatusResponse]("SystemUpdateStatus"), renamed[updater.OnlineCheckResult]("SystemUpdateOnlineCheck"), renamed[updater.ApplyResult]("SystemUpdateApplyResult"),
	)
)

func Generate() (string, error) {
	namedStructs := make(map[reflect.Type]string, len(typeRegistry))
	for _, e := range typeRegistry {
		namedStructs[e.Type] = e.TSName
	}
	namedEnums := make(map[reflect.Type]string, len(tsEnums))
	for _, e := range tsEnums {
		if e.GoType != nil {
			namedEnums[e.GoType] = e.TypeName
		}
	}
	var b strings.Builder
	b.WriteString("// Code generated by backend/internal/genapitypes; DO NOT EDIT.\n" +
		"// Regenerate with: go run ./cmd/genapitypes -out ../frontend/src/api/generated.ts\n" +
		"// (from the backend/ directory). TestGeneratedFileIsFresh fails on drift.\n\n" +
		"/** UTC milliseconds; null before the instant happens (doctime.Instant). */\n" +
		"export type MillisTime = number | null;\n\n" +
		"export interface PaginatedResponse<T> {\n  data: T[];\n  total: number;\n  page: number;\n  page_size: number;\n}\n\n")
	for _, e := range tsEnums {
		quoted := make([]string, len(e.Values))
		for i, v := range e.Values {
			quoted[i] = fmt.Sprintf("%q", v)
		}
		fmt.Fprintf(&b, "export const %s = [%s] as const;\nexport type %s = (typeof %s)[number];\n\n", e.ConstName, strings.Join(quoted, ", "), e.TypeName, e.ConstName)
	}
	for _, e := range typeRegistry {
		if e.Type.Kind() != reflect.Struct {
			return "", fmt.Errorf("genapitypes: %s: expected struct, got %s", e.TSName, e.Type.Kind())
		}
		fields, err := structFields(e.Type, namedStructs, namedEnums, strings.HasPrefix(e.TSName, "Update") && strings.HasSuffix(e.TSName, "Request"))
		if err != nil {
			return "", fmt.Errorf("genapitypes: %s: %w", e.TSName, err)
		}
		fmt.Fprintf(&b, "export interface %s {\n", e.TSName)
		for _, f := range fields {
			fmt.Fprintf(&b, "  %s%s: %s;\n", f.name, f.optional, f.tsType)
		}
		b.WriteString("}\n\n")
	}
	return b.String(), nil
}

func structFields(t reflect.Type, namedStructs, namedEnums map[reflect.Type]string, patchPtrs bool) ([]tsField, error) {
	var out []tsField
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if f.PkgPath != "" || tag == "-" {
			continue
		}
		parts := strings.Split(tag, ",")
		name := parts[0]
		if f.Anonymous && name == "" {
			ft := f.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct && ft != timeType {
				embedded, err := structFields(ft, namedStructs, namedEnums, patchPtrs)
				if err != nil {
					return nil, err
				}
				out = append(out, embedded...)
				continue
			}
		}
		if name == "" {
			name = f.Name
		}
		optional := ""
		for _, opt := range parts[1:] {
			if opt == "omitempty" {
				optional = "?"
			}
		}
		ft := f.Type
		if patchPtrs && ft.Kind() == reflect.Pointer {
			optional, ft = "?", ft.Elem()
		}
		ts, err := goToTSType(ft, namedStructs, namedEnums)
		if err != nil {
			return nil, fmt.Errorf("field %s: %w", name, err)
		}
		out = append(out, tsField{name, ts, optional})
	}
	return out, nil
}

func goToTSType(t reflect.Type, namedStructs, namedEnums map[reflect.Type]string) (string, error) {
	switch {
	case t.PkgPath() == "phishguard/internal/doctime" && t.Name() == "Instant":
		return "MillisTime", nil
	case t == timeType:
		return "string", nil
	case t == rawMessageType:
		return "unknown", nil
	}
	if name, ok := namedEnums[t]; ok {
		return name, nil
	}
	if name, ok := namedStructs[t]; ok {
		return name, nil
	}
	switch t.Kind() {
	case reflect.String:
		return "string", nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		return "number", nil
	case reflect.Bool:
		return "boolean", nil
	case reflect.Pointer:
		inner, err := goToTSType(t.Elem(), namedStructs, namedEnums)
		return inner + " | null", err
	case reflect.Slice, reflect.Array:
		if t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8 {
			return "string", nil
		}
		inner, err := goToTSType(t.Elem(), namedStructs, namedEnums)
		return inner + "[]", err
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return "", fmt.Errorf("map with %s key", t.Key().Kind())
		}
		inner, err := goToTSType(t.Elem(), namedStructs, namedEnums)
		return "Record<string, " + inner + ">", err
	case reflect.Struct:
		fields, err := structFields(t, namedStructs, namedEnums, false)
		if err != nil {
			return "", err
		}
		parts := make([]string, len(fields))
		for i, f := range fields {
			parts[i] = fmt.Sprintf("%s%s: %s", f.name, f.optional, f.tsType)
		}
		return "{ " + strings.Join(parts, "; ") + " }", nil
	case reflect.Interface:
		return "unknown", nil
	default:
		return "", fmt.Errorf("unsupported kind %s", t.Kind())
	}
}
