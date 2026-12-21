import {
  ApiError, apiById, apiCall, apiDelById, apiDownloadBlob, apiIdBody, apiPaged, apiRequest,
  apiVoid, apiWithBody, downloadEndpointFile, fileFormData, notifyUnauthorized,
  resolveErrorMessage, type ErrorEnvelope,
} from './client';
import { ENDPOINTS } from './endpoints';
import { withAdminApiPath } from '@/lib/adminPath';
import { streamAiSseChunks } from '@/lib/sseStream';
import { getActiveLocale } from '@/i18n';
import type {
  ActionOKResponse, AuditFacetsResponse, AuditLog, BatchResultResponse, CreateLLMConfigRequest,
  CreateMCPTokenRequest, DBVacuumResponse, DeletedCountResponse, DropEvent, EmailBounce,
  FetchLLMModelsRequest, GeoIPDBFileInfo, GeoIPIntranetZone, GeoIPLocation, GeoIPStatus, LLMConfigResponse,
  LLMModelsResponse, MCPGroupsResponse, MCPTokenCreatedResponse, MCPTokenResponse, MillisTime,
  Notification, NotificationStats, NotificationWebhooksResponse, PaginatedResponse, RetentionPolicy,
  RetentionRunResult, TestLLMRequest, UnreadCountResponse, UpdateLLMConfigRequest,
  UpdateNotificationWebhooksRequest, VhostPortsConfig, WebhookTestRequest,
} from './generated';

export const listNotifications = (page = 1, pageSize = 20, unreadOnly = false, types: string[] = []) =>
  apiRequest<PaginatedResponse<Notification>>('notificationsList', {
    query: { page, page_size: pageSize, unread: unreadOnly ? 1 : undefined, types: types.length ? types.join(',') : undefined },
  });
export const getNotificationStats = apiCall<NotificationStats>('notificationsStats');
export const getUnreadNotificationCount = apiCall<UnreadCountResponse>('notificationsUnreadCount');
export const markNotificationRead = apiDelById('notificationsMarkRead');
export const markAllNotificationsRead = apiVoid('notificationsReadAll');
export const deleteNotification = apiDelById('notificationsDelete');
export const clearReadNotifications = apiCall<DeletedCountResponse>('notificationsClearRead');
export const simulateNotification = apiCall<Notification>('notificationsSimulate');
export const batchNotificationAction = (action: 'read' | 'delete', ids: string[]) =>
  apiRequest<BatchResultResponse>('notificationsBatchAction', { body: { action, ids } });

export interface AuditFilter { q?: string; action?: string; resource_type?: string; from?: string; to?: string; sort_by?: string; sort_dir?: 'asc' | 'desc' }
export type AuditFacets = AuditFacetsResponse;
export type { ActionOKResponse, LLMModelsResponse, MCPGroupsResponse };
export interface DropEventsPage extends PaginatedResponse<DropEvent> { counts: Record<string, number> }

export const listAuditLogs = (page = 1, pageSize = 20, filter: AuditFilter = {}) =>
  apiRequest<PaginatedResponse<AuditLog>>('auditLogsList', { query: { page, page_size: pageSize, ...filter } });
export const getAuditLogFacets = (filter: AuditFilter = {}) =>
  apiRequest<AuditFacets>('auditLogsFacets', { query: { ...filter } });
export const downloadAuditLogsCsv = (filter: AuditFilter = {}) =>
  downloadEndpointFile('auditLogsExport', { query: { ...filter }, fallbackFilename: 'audit_logs.csv' });
export const listDropEvents = (page = 1, pageSize = 20, campaignId = '', kind = '') =>
  apiRequest<DropEventsPage>('dropEventsList', { query: { page, page_size: pageSize, campaign_id: campaignId, kind } });
export const downloadDropEventsCsv = (campaignId = '', kind = '') =>
  downloadEndpointFile('dropEventsExport', { query: { campaign_id: campaignId, kind }, fallbackFilename: 'drop_events.csv' });

export const listLlmConfigs = apiPaged<LLMConfigResponse>('llmConfigsList');
export const createLlmConfig = apiWithBody<LLMConfigResponse, CreateLLMConfigRequest>('llmConfigsCreate');
export const updateLlmConfig = apiIdBody<LLMConfigResponse, Partial<UpdateLLMConfigRequest>>('llmConfigsUpdate');
export const deleteLlmConfig = apiDelById('llmConfigsDelete');
export const testLlmConfig = apiById<{ success: boolean; message: string }>('llmConfigsTest');
export const testLlmUnsaved = apiWithBody<{ success: boolean; message: string }, TestLLMRequest>('llmTestBody');
export const fetchLlmModels = apiWithBody<{ models: string[] }, FetchLLMModelsRequest>('llmConfigsModelsPost');

export interface LlmGenerateOverrides {
  config_id?: string;
  model?: string;
  system_prompt?: string;
  max_tokens?: number;
  temperature?: number;
}
const llmBody = (prompt: string, overrides?: LlmGenerateOverrides) => ({
  prompt,
  config_id: overrides?.config_id || undefined,
  model: overrides?.model || undefined,
  system_prompt: overrides?.system_prompt || undefined,
  max_tokens: overrides?.max_tokens || undefined,
  temperature: overrides?.temperature,
});
export const generateLlmContent = (prompt: string, overrides?: LlmGenerateOverrides) =>
  apiRequest<{ content: string }>('llmGenerate', { body: llmBody(prompt, overrides), timeoutMs: 120_000 });

export async function* generateLlmContentStream(
  prompt: string, signal?: AbortSignal, overrides?: LlmGenerateOverrides,
): AsyncGenerator<string> {
  yield* streamAiSseChunks(
    ENDPOINTS.llmGenerateStream.path,
    ENDPOINTS.llmGenerateStream.method,
    llmBody(prompt, overrides),
    signal,
    async () => (await generateLlmContent(prompt, overrides)).content,
  );
}

export interface OperationsStatus {
  status: 'ok' | 'degraded'; refreshed_at: string;
  application: {
    version: string; commit?: string; build_time?: string; dirty?: boolean;
    go_version: string; os: string; architecture: string; started_at: string; uptime_seconds: number;
  };
  database: { status: 'ok' | 'unavailable'; allocated_bytes: number };
  storage: {
    status: 'ok' | 'unavailable'; data_usage_bytes: number; attachment_bytes: number;
    screenshot_bytes: number; disk_total_bytes: number; disk_free_bytes: number; disk_available_bytes: number;
  };
  entities: {
    campaigns: number; email_templates: number; smtp_accounts: number; active_smtp: number;
    site_services: number; running_sites: number; scenarios: number; attachments: number;
    beacon_listeners: number; running_listeners: number; beacon_victims: number;
  };
  scheduler: {
    running: boolean; started_at?: string; jobs_processed: number; emails_sent: number; emails_failed: number;
    last_run_at?: string; last_run_error?: string; pending_targets: number; pending_jobs: number;
    running_jobs: number; failed_jobs: number; last_failure_at?: MillisTime;
  };
}
export interface HealthDetail { status: 'ok' | 'degraded'; checks: Record<string, string> }
export interface UAFilterRule { id: string; name: string; pattern: string; enabled: boolean }
export interface GuardRule { enabled: boolean; max: number; window_sec: number; block_sec: number }
export interface AccessGuardConfig {
  c2: { payload: GuardRule; ip: GuardRule };
  anon_visit_log: { record: boolean; ip: GuardRule };
  form_submit?: { target: GuardRule; ip: GuardRule };
}
export interface AccessGuardEvent {
  id: string; at: string; entry: string; dimension: string; rule: string; key: string;
  hits: number; until: string; manual: boolean; note?: string; released: boolean; active: boolean;
}
export interface AccessGuardStatus {
  config: AccessGuardConfig; events: AccessGuardEvent[]; stats: Record<string, number>;
  manual_bans: Array<{ ip: string; note: string; until: string }>;
}
export interface BlockedEmailItem { email: string; note?: string; created_at?: string }
export interface BlockedEmailsResponse { emails: BlockedEmailItem[]; dropped: number }
export interface MCPSettings { enabled: boolean; groups: string[]; allow_sending: boolean }
interface MCPCallCounters { call_count: number; success_count: number; error_count: number; last_called_at: number | null }
export interface MCPToolCallStat extends MCPCallCounters { tool_name: string; group: string; avg_duration_ms: number }
export interface MCPGroupCallStat extends MCPCallCounters { group: string }
export interface MCPTokenCallStat extends MCPCallCounters { token_id: string; token_name: string; revoked: boolean }
export interface MCPStatsSummary { total_calls: number; success_calls: number; error_calls: number; active_tools: number; last_called_at: number | null }
export interface MCPStatsResponse { summary: MCPStatsSummary; tools: MCPToolCallStat[]; groups: MCPGroupCallStat[]; tokens: MCPTokenCallStat[] }
export interface MCPStatsFilter { group?: string; token_id?: string; q?: string }

export const getOperationsStatus = apiCall<OperationsStatus>('operationsStatus');
export async function getHealthDetail(): Promise<HealthDetail> {
  const res = await fetch(withAdminApiPath(ENDPOINTS.healthDetail.path), {
    method: ENDPOINTS.healthDetail.method, credentials: 'same-origin', headers: { 'Accept-Language': getActiveLocale() },
  });
  if (res.status === 401) notifyUnauthorized();
  const text = await res.text();
  let parsed: unknown;
  try { parsed = text ? JSON.parse(text) : null; } catch { parsed = null; }
  if (parsed && typeof parsed === 'object' && 'checks' in parsed && (res.ok || res.status === 503)) {
    const obj = parsed as Partial<HealthDetail>;
    return { status: obj.status === 'ok' ? 'ok' : 'degraded', checks: obj.checks ?? {} };
  }
  const envelope = (parsed && typeof parsed === 'object' ? parsed : {}) as ErrorEnvelope;
  throw new ApiError(res.status, resolveErrorMessage(res.status, envelope), envelope);
}
export const getMetricsText = apiCall<string>('metrics', { responseType: 'text' });

export const getUaFilters = apiCall<{ rules: UAFilterRule[] }>('settingsUaFiltersGet');
export const updateUaFilters = (rules: UAFilterRule[]) => apiRequest<{ rules: UAFilterRule[] }>('settingsUaFiltersPut', { body: { rules } });
export const getAccessGuard = apiCall<AccessGuardStatus>('settingsAccessGuardGet');
export const updateAccessGuard = apiWithBody<AccessGuardConfig, AccessGuardConfig>('settingsAccessGuardPut');
export const addAccessGuardBan = (ip: string, note: string, hours: number) =>
  apiRequest<{ ok: boolean }>('settingsAccessGuardBanAdd', { body: { ip, note, hours } });
export const removeAccessGuardBan = (ip: string) => apiRequest<{ ok: boolean }>('settingsAccessGuardBanRemove', { body: { ip } });
export const unbanAccessGuard = (rule: string, key: string) => apiRequest<{ ok: boolean }>('settingsAccessGuardUnban', { body: { rule, key } });
export const listBlockedEmails = apiCall<BlockedEmailsResponse>('settingsBlockedEmailsGet');
export const addBlockedEmail = (email: string, note: string) => apiRequest<BlockedEmailsResponse>('settingsBlockedEmailsAdd', { body: { email, note } });
export const removeBlockedEmail = (email: string) => apiRequest<BlockedEmailsResponse>('settingsBlockedEmailsRemove', { body: { email } });
export const listEmailBounces = apiPaged<EmailBounce>('settingsBouncesGet');
export const addEmailBounce = (email: string, reason = '') => apiRequest<EmailBounce>('settingsBouncesAdd', { body: { email, reason } });
export const removeEmailBounce = (email: string) => apiRequest<void>('settingsBouncesRemove', { body: { email }, responseType: 'void' });
export const getRetentionPolicy = apiCall<RetentionPolicy>('settingsRetentionGet');
export const updateRetentionPolicy = apiWithBody<RetentionPolicy, RetentionPolicy>('settingsRetentionPut');
export const runRetentionNow = apiCall<RetentionRunResult>('settingsRetentionRun', { timeoutMs: 5 * 60_000 });
export const downloadDbBackup = () => apiDownloadBlob('settingsDbBackup', {
  timeoutMs: 10 * 60_000, fallbackFilename: `fishtool-backup-${new Date().toISOString().slice(0, 10)}.db`,
});
export const vacuumDatabase = apiCall<DBVacuumResponse>('settingsDbVacuum', { timeoutMs: 10 * 60_000 });
export const getTrustedProxies = apiCall<{ spec: string }>('settingsTrustedProxiesGet');
export const updateTrustedProxies = (spec: string) => apiRequest<{ spec: string }>('settingsTrustedProxiesPut', { body: { spec } });
export const getVhostPorts = apiCall<VhostPortsConfig>('settingsVhostPortsGet');
export const updateVhostPorts = apiWithBody<VhostPortsConfig, VhostPortsConfig>('settingsVhostPortsPut');
export const getAcmeSettings = apiCall<{ enabled: boolean; email: string }>('settingsAcmeGet');
export const updateAcmeSettings = apiWithBody<{ enabled: boolean; email: string }, { enabled: boolean; email: string }>('settingsAcmePut');
export const getNotificationSettings = apiCall<{ credential_alert_once: boolean }>('settingsNotificationGet');
export const updateNotificationSettings = (credentialAlertOnce: boolean) =>
  apiRequest<{ credential_alert_once: boolean }>('settingsNotificationPut', { body: { credential_alert_once: credentialAlertOnce } });
export const getNotificationWebhooks = apiCall<NotificationWebhooksResponse>('settingsWebhooksGet');
export const updateNotificationWebhooks = apiWithBody<NotificationWebhooksResponse, UpdateNotificationWebhooksRequest>('settingsWebhooksPut');
export const testNotificationWebhook = apiWithBody<ActionOKResponse, WebhookTestRequest>('settingsWebhooksTest');
export const getLlmPolicySettings = apiCall<{ allow_private_endpoints: boolean }>('settingsLlmGet');
export const updateLlmPolicySettings = (allowPrivateEndpoints: boolean) =>
  apiRequest<{ allow_private_endpoints: boolean }>('settingsLlmPut', { body: { allow_private_endpoints: allowPrivateEndpoints } });
export const getConnectivityPolicySettings = apiCall<{ allow_private_targets: boolean }>('settingsConnectivityGet');
export const updateConnectivityPolicySettings = (allowPrivateTargets: boolean) =>
  apiRequest<{ allow_private_targets: boolean }>('settingsConnectivityPut', { body: { allow_private_targets: allowPrivateTargets } });
export const getMingwSettings = apiCall<{ x64: string; x86: string }>('settingsMingwGet');
export const updateMingwSettings = apiWithBody<{ x64: string; x86: string }, { x64: string; x86: string }>('settingsMingwPut');
export const getMcpSettings = apiCall<MCPSettings>('settingsMcpGet');
export const updateMcpSettings = apiWithBody<MCPSettings, MCPSettings>('settingsMcpPut');
export const listMcpGroups = apiCall<MCPGroupsResponse>('mcpGroups');
export const getMcpStats = (filter?: MCPStatsFilter) =>
  apiRequest<MCPStatsResponse>('mcpStats', { query: { group: filter?.group, token_id: filter?.token_id, q: filter?.q } });
export const resetMcpStats = apiCall<{ reset: boolean }>('mcpStatsReset');
export const listMcpTokens = apiCall<PaginatedResponse<MCPTokenResponse>>('mcpTokensList');
export const createMcpToken = apiWithBody<MCPTokenCreatedResponse, CreateMCPTokenRequest>('mcpTokensCreate');
export const revokeMcpToken = apiById<{ revoked: boolean }>('mcpTokenRevoke');

export const getGeoipStatus = apiCall<GeoIPStatus>('settingsGeoipGet');
export const updateGeoipIntranetZones = (zones: GeoIPIntranetZone[]) =>
  apiRequest<{ zones: GeoIPIntranetZone[]; status: GeoIPStatus }>('settingsGeoipZonesPut', { body: { zones } });
export const startGeoipDownload = (preset: string, includeIpv6: boolean) =>
  apiRequest<GeoIPStatus>('settingsGeoipDownload', { body: { preset, include_ipv6: includeIpv6 } });
export const uploadGeoipDatabase = (file: File) =>
  apiRequest<{ file: GeoIPDBFileInfo; status: GeoIPStatus }>('settingsGeoipUpload', { formData: fileFormData(file), timeoutMs: 300_000 });
export const removeGeoipDatabase = (target: 'all' | 'v4' | 'v6' = 'all') =>
  apiRequest<GeoIPStatus>('settingsGeoipDelete', { query: { target } });
export const lookupGeoip = (ip: string) =>
  apiRequest<{ ip: string; installed: boolean; location: GeoIPLocation }>('settingsGeoipLookup', { query: { ip } });

export interface SystemUpdateManifest {
  schema: number;
  version: string;
  os: string;
  arch: string;
  binary_name?: string;
  binary_size: number;
  binary_sha256: string;
  min_version?: string;
  built_at?: string;
  commit?: string;
  notes?: string;
}

export interface SystemUpdatePreflight {
  running_campaigns: number;
  running_sites: number;
  running_listeners: number;
  disk_available_bytes: number;
  executable_writable: boolean;
}

export interface SystemUpdateStaged {
  stage_id: string;
  filename: string;
  uploaded_at: string;
  expires_at: string;
  manifest: SystemUpdateManifest;
  version_relation: 'upgrade' | 'same' | 'downgrade';
  signature_valid: boolean;
  checksum_valid: boolean;
  probe_output: string;
  preflight: SystemUpdatePreflight;
}

export interface SystemUpdateBackup {
  name: string;
  size_bytes: number;
  created_at: string;
}

export interface SystemUpdateRecord {
  from_version: string;
  to_version: string;
  applied_at: string;
  backup_file?: string;
  actor?: string;
}

export interface SystemUpdateStatus {
  current: {
    version: string;
    commit?: string;
    short_commit?: string;
    build_time?: string;
    dirty?: boolean;
    go_version: string;
    os: string;
    arch: string;
  };
  started_at: string;
  executable_path?: string;
  can_self_update: boolean;
  disabled_reason?: string;
  public_key_configured: boolean;
  public_key_source: 'embedded' | 'env' | 'setting' | 'none';
  public_key_fingerprint?: string;
  public_key_editable: boolean;
  public_key?: string;
  manifest_url?: string;
  staged?: SystemUpdateStaged | null;
  backups: SystemUpdateBackup[];
  last_update?: SystemUpdateRecord | null;
}

export interface SystemUpdateOnlineCheck {
  current_version: string;
  latest_version: string;
  update_available: boolean;
  version_relation: 'upgrade' | 'same' | 'downgrade';
  signature_valid: boolean;
  manifest: SystemUpdateManifest;
  download_url?: string;
  checked_at: string;
}

export interface SystemUpdateApplyResult {
  accepted: boolean;
  from_version: string;
  to_version: string;
  backup_file?: string;
  restarting: boolean;
  record: SystemUpdateRecord;
}

export const getSystemUpdateStatus = apiCall<SystemUpdateStatus>('settingsUpdateStatus');
export const saveSystemUpdateConfig = (body: { public_key: string; manifest_url: string; current_password?: string }) =>
  apiRequest<SystemUpdateStatus>('settingsUpdateConfigPut', { body });
export const checkSystemUpdateOnline = (manifestUrl = '') =>
  apiRequest<SystemUpdateOnlineCheck>('settingsUpdateCheck', {
    body: manifestUrl ? { manifest_url: manifestUrl } : {},
    timeoutMs: 30_000,
  });
export const stageSystemUpdatePackage = (file: File) =>
  apiRequest<SystemUpdateStaged>('settingsUpdateStage', { formData: fileFormData(file), timeoutMs: 300_000 });
export const discardSystemUpdateStage = () =>
  apiRequest<ActionOKResponse>('settingsUpdateStageDiscard');
export const applySystemUpdate = (body: { stage_id: string; current_password: string; allow_downgrade?: boolean }) =>
  apiRequest<SystemUpdateApplyResult>('settingsUpdateApply', { body, timeoutMs: 120_000 });
