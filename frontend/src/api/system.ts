import {
  ApiError, apiById, apiCall, apiDelById, apiDownloadBlob, apiIdBody, apiPaged, apiRequest,
  apiVoid, apiWithBody, downloadEndpointFile, fileFormData, notifyUnauthorized,
  parseErrorEnvelope, resolveErrorMessage,
} from './client';
import { ENDPOINTS } from './endpoints';
import { getActiveLocale } from '@/i18n';
import { withAdminApiPath } from '@/lib/adminPath';
import { streamAiSseChunks } from '@/lib/sseStream';
import type {
  ActionOKResponse, AuditFacetsResponse, AuditLog, BatchResultResponse, CreateLLMConfigRequest,
  CreateMCPTokenRequest, DBVacuumResponse, DeletedCountResponse, DropEvent, EmailBounce,
  FetchLLMModelsRequest, GeoIPDBFileInfo, GeoIPIntranetZone, GeoIPLocation, GeoIPStatus,
  LLMConfigResponse, LLMModelsResponse, MCPGroupCallStat, MCPGroupsResponse, MCPRevokeResponse,
  MCPStatsResetResponse, MCPStatsResponse, MCPStatsSummary, MCPTokenCallStat,
  MCPTokenCreatedResponse, MCPTokenResponse, MCPToolCallStat, MillisTime, Notification,
  NotificationStats, NotificationWebhooksResponse, PaginatedResponse, RetentionPolicy,
  RetentionRunResult, SystemUpdateApplyResult, SystemUpdateBackup, SystemUpdateManifest,
  SystemUpdateOnlineCheck, SystemUpdatePreflight, SystemUpdateRecord, SystemUpdateStaged,
  SystemUpdateStatus, TestLLMRequest, UnreadCountResponse, UpdateLLMConfigRequest,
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
export type { ActionOKResponse, LLMModelsResponse, MCPGroupsResponse };
export interface DropEventsPage extends PaginatedResponse<DropEvent> { counts: Record<string, number> }

export const listAuditLogs = (page = 1, pageSize = 20, filter: AuditFilter = {}) =>
  apiRequest<PaginatedResponse<AuditLog>>('auditLogsList', { query: { page, page_size: pageSize, ...filter } });
export const getAuditLogFacets = (filter: AuditFilter = {}) =>
  apiRequest<AuditFacetsResponse>('auditLogsFacets', { query: { ...filter } });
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
export const testLlmConfig = (id: string) =>
  apiRequest<{ success: boolean; message: string }>('llmTestBody', { body: { config_id: id } });
export const testLlmUnsaved = apiWithBody<{ success: boolean; message: string }, TestLLMRequest>('llmTestBody');
export const fetchLlmModels = apiWithBody<LLMModelsResponse, FetchLLMModelsRequest>('llmConfigsModelsPost');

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
export async function* generateLlmContentStream(
  prompt: string, signal?: AbortSignal, overrides?: LlmGenerateOverrides,
): AsyncGenerator<string> {
  yield* streamAiSseChunks(
    ENDPOINTS.llmGenerateStream.path,
    ENDPOINTS.llmGenerateStream.method,
    llmBody(prompt, overrides),
    signal,
  );
}

interface CopilotToolCall {
  id: string;
  name: string;
  arguments: string;
}

export interface CopilotLlmMessage {
  role: 'user' | 'assistant' | 'tool';
  content: string;
  tool_calls?: CopilotToolCall[];
  tool_call_id?: string;
  name?: string;
}

export interface CopilotResourceLink {
  kind: string;
  id?: string;
  name?: string;
  route: string;
}

export type CopilotStreamEvent =
  | { type: 'tool_start'; tool_call_id: string; tool: string; args?: Record<string, unknown> }
  | { type: 'tool_result'; tool_call_id: string; tool: string; ok: boolean; summary: string; resource?: CopilotResourceLink }
  | { type: 'pending_action'; action_id: string; tool_call_id: string; tool: string; args: Record<string, unknown>; target_route: string }
  | { type: 'blocked_action'; tool_call_id: string; tool: string; reason: string; target_route: string }
  | { type: 'assistant'; content: string }
  | { type: 'history'; messages: CopilotLlmMessage[] }
  | { type: 'notice'; code: string; message: string }
  | { type: 'error'; error: string };

interface CopilotChatParams {
  messages: CopilotLlmMessage[];
  current_path?: string;
  config_id?: string;
  model?: string;
  locale?: string;
}

export interface CopilotExecuteResult {
  ok: boolean;
  rejected?: boolean;
  tool: string;
  tool_call_id: string;
  result_text: string;
  resource?: CopilotResourceLink;
}

export async function* streamCopilotChat(
  params: CopilotChatParams,
  signal?: AbortSignal,
): AsyncGenerator<CopilotStreamEvent> {
  const res = await fetch(withAdminApiPath(ENDPOINTS.llmCopilotChat.path), {
    method: ENDPOINTS.llmCopilotChat.method,
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', 'Accept-Language': getActiveLocale() },
    body: JSON.stringify(params),
    signal,
  });
  if (!res.ok) {
    const envelope = await parseErrorEnvelope(res);
    if (res.status === 401) notifyUnauthorized();
    throw new ApiError(res.status, resolveErrorMessage(res.status, envelope), envelope);
  }
  const reader = res.body?.getReader();
  if (!reader) return;
  const onAbort = () => { void reader.cancel().catch(() => {}); };
  signal?.addEventListener('abort', onAbort, { once: true });
  const decoder = new TextDecoder();
  let buffer = '';
  const parseLine = (rawLine: string): { done?: boolean; event?: CopilotStreamEvent } => {
    const line = rawLine.trimEnd();
    if (!line.startsWith('data: ')) return {};
    const payload = line.slice(6);
    if (payload === '[DONE]') return { done: true };
    try {
      const parsed = JSON.parse(payload) as CopilotStreamEvent;
      return parsed && typeof parsed.type === 'string' ? { event: parsed } : {};
    } catch {
      return {};
    }
  };
  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done || signal?.aborted) break;
      buffer += decoder.decode(value, { stream: true });
      const lines = buffer.split('\n');
      buffer = lines.pop() ?? '';
      for (const rawLine of lines) {
        const parsed = parseLine(rawLine);
        if (parsed.done) return;
        if (parsed.event) yield parsed.event;
      }
    }
    if (!signal?.aborted) {
      buffer += decoder.decode();
      if (buffer) {
        for (const rawLine of buffer.split('\n')) {
          const parsed = parseLine(rawLine);
          if (parsed.done) return;
          if (parsed.event) yield parsed.event;
        }
      }
    }
  } finally {
    signal?.removeEventListener('abort', onAbort);
    reader.releaseLock();
  }
}

export const executeCopilotAction = (actionId: string, decision: 'approve' | 'reject') =>
  apiRequest<CopilotExecuteResult>('llmCopilotExecute', {
    body: { action_id: actionId, decision },
    timeoutMs: 90_000,
  });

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
    beacon_listeners: number; running_listeners: number; hosts: number;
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
export type {
  MCPGroupCallStat, MCPStatsResetResponse, MCPStatsResponse, MCPStatsSummary,
  MCPTokenCallStat, MCPToolCallStat, SystemUpdateApplyResult, SystemUpdateBackup,
  SystemUpdateManifest, SystemUpdateOnlineCheck, SystemUpdatePreflight, SystemUpdateRecord,
  SystemUpdateStaged, SystemUpdateStatus,
};
export interface MCPStatsFilter { group?: string; token_id?: string; q?: string }

export const getOperationsStatus = apiCall<OperationsStatus>('operationsStatus');
export async function getHealthDetail(): Promise<HealthDetail> {
  const res = await apiRequest<Partial<HealthDetail>>('healthDetail', { acceptStatuses: [503] });
  return { status: res?.status === 'ok' ? 'ok' : 'degraded', checks: res?.checks ?? {} };
}
export const getMetricsText = apiCall<string>('metrics', { responseType: 'text' });

export const getUaFilters = apiCall<{ rules: UAFilterRule[] }>('settingsUaFiltersGet');
export const updateUaFilters = (rules: UAFilterRule[]) => apiRequest<{ rules: UAFilterRule[] }>('settingsUaFiltersPut', { body: { rules } });
export const getAccessGuard = apiCall<AccessGuardStatus>('settingsAccessGuardGet');
export const updateAccessGuard = apiWithBody<AccessGuardConfig, AccessGuardConfig>('settingsAccessGuardPut');
export const addAccessGuardBan = (ip: string, note: string, hours: number) =>
  apiRequest<ActionOKResponse>('settingsAccessGuardBanAdd', { body: { ip, note, hours } });
export const removeAccessGuardBan = (ip: string) => apiRequest<ActionOKResponse>('settingsAccessGuardBanRemove', { body: { ip } });
export const unbanAccessGuard = (rule: string, key: string) => apiRequest<ActionOKResponse>('settingsAccessGuardUnban', { body: { rule, key } });
export const listBlockedEmails = apiCall<BlockedEmailsResponse>('settingsBlockedEmailsGet');
export const addBlockedEmail = (email: string, note: string) => apiRequest<BlockedEmailsResponse>('settingsBlockedEmailsAdd', { body: { email, note } });
export const removeBlockedEmail = (email: string) => apiRequest<BlockedEmailsResponse>('settingsBlockedEmailsRemove', { body: { email } });
export const listEmailBounces = apiPaged<EmailBounce>('settingsBouncesGet');
export const addEmailBounce = (email: string, reason = '') => apiRequest<EmailBounce>('settingsBouncesAdd', { body: { email, reason } });
export const removeEmailBounce = (email: string) => apiRequest<void>('settingsBouncesRemove', { query: { email }, responseType: 'void' });
export const getRetentionPolicy = apiCall<RetentionPolicy>('settingsRetentionGet');
export const updateRetentionPolicy = apiWithBody<RetentionPolicy, RetentionPolicy>('settingsRetentionPut');
export const runRetentionNow = apiCall<RetentionRunResult>('settingsRetentionRun', { timeoutMs: 5 * 60_000 });
export const downloadDbBackup = () => apiDownloadBlob('settingsDbBackup', {
  timeoutMs: 10 * 60_000, fallbackFilename: `phishguard-backup-${new Date().toISOString().slice(0, 10)}.db`,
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
export const resetMcpStats = apiCall<MCPStatsResetResponse>('mcpStatsReset');
export const listMcpTokens = apiCall<PaginatedResponse<MCPTokenResponse>>('mcpTokensList');
export const createMcpToken = apiWithBody<MCPTokenCreatedResponse, CreateMCPTokenRequest>('mcpTokensCreate');
export const revokeMcpToken = apiById<MCPRevokeResponse>('mcpTokenRevoke');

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
