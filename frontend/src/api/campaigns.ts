import { apiBatchIds, apiById, apiDelById, apiDownloadBlob, apiIdBody, apiRequest, apiWithBody, downloadEndpointFile, endpointUrl } from './client';
import type {
  AddCampaignTargetsRequest, AddTargetsResponse, BatchResultResponse, BranchRow, Campaign,
  CampaignBundleImportResult, CampaignDeletionImpact, CampaignEvent, CampaignFunnel, CampaignJobTargetsResponse,
  CampaignLinkStatsResponse, CampaignSendJob, CampaignSendLog, CampaignTarget,
  CampaignTestSendRequest, CampaignTestSendResponse, CampaignWarRoomResponse,
  CreateCampaignRequest, DistributionLinkItem, DistributionLinksResponse, FlowJourneyEvent,
  FlowSessionStatusResponse, FormSubmissionRow, FormSubmissionsResponse, MillisTime, OrgUnitStat,
  OrgUnitStatsResponse, PageFunnelRow, PaginatedResponse, PrecheckResult, RemoveTargetsResponse,
  RetryFailedResponse, RevokeLinksResponse, SendCampaignResponse, StatusResponse,
  TargetLinkStatus, TargetStats, UpdateCampaignRequest,
} from './generated';

export type CampaignLifecycleAction = 'start' | 'pause' | 'complete' | 'cancel';
export interface CampaignArchiveInfo { archived_at: MillisTime; size: number; counts: Record<string, number> }
export type FormSubmissionItem = FormSubmissionRow;
export interface AttachmentDistributionStatus { enabled: boolean; reason: string }
export type FlowStatusItem = FlowSessionStatusResponse;
export type FormSubmissionMode = 'target' | 'entry';
export type FormSubmissionsPage = FormSubmissionsResponse;
export type TargetLinkRow = TargetLinkStatus & { url?: string };
export type {
  AddTargetsResponse, DistributionLinkItem, DistributionLinksResponse, FormSubmissionsResponse,
  OrgUnitStatsResponse, RemoveTargetsResponse, RetryFailedResponse, RevokeLinksResponse,
  SendCampaignResponse, StatusResponse,
};
export interface CampaignCompareItem {
  id: string; name: string; org_name: string; status: string; archived_at?: MillisTime | null; created_at: MillisTime; target_count: number;
  funnel: CampaignFunnel; open_rate: number; click_rate: number; submit_rate: number; org_unit_stats: OrgUnitStat[];
}
export interface CanaryTarget {
  id: string;
  campaign_id: string;
  email: string;
  display_name: string;
  smtp_account_id: string;
  smtp_account_name: string;
  send_status: 'pending' | 'sent' | 'failed';
  send_error: string;
  sent_at?: MillisTime | null;
  opened_at?: MillisTime | null;
  clicked_at?: MillisTime | null;
  qr_scanned_at?: MillisTime | null;
  visited_at?: MillisTime | null;
  downloaded_at?: MillisTime | null;
  submitted_at?: MillisTime | null;
  callback_at?: MillisTime | null;
  last_event_type: string;
  last_event_at?: MillisTime | null;
  last_ip: string;
  created_at: MillisTime;
  updated_at: MillisTime;
}
export interface CanaryEvent {
  id: string;
  campaign_id: string;
  canary_target_id: string;
  target_email?: string;
  token_id?: string;
  event_type: string;
  page_id?: string;
  ip?: string;
  user_agent?: string;
  metadata_json?: string;
  created_at: MillisTime;
}
export interface CanarySummary {
  total: number;
  sent: number;
  failed: number;
  opened: number;
  clicked: number;
  qr_scanned: number;
  visited: number;
  downloaded: number;
  submitted: number;
  callback_captured: number;
}
export interface CanaryStages {
  delivered: boolean;
  opened: boolean;
  clicked: boolean;
  visited: boolean;
  completed: boolean;
}
export interface CanaryStatus {
  campaign_id: string;
  site_running: boolean;
  tracking_base_url: string;
  track_pixel_enabled: boolean;
  has_form_pages: boolean;
  has_callback_rules: boolean;
  link_verified: boolean;
  full_chain_verified: boolean;
  summary: CanarySummary;
  stages: CanaryStages;
  targets: CanaryTarget[];
  events: CanaryEvent[];
}
export interface CanaryRecipientInput {
  email: string;
  display_name?: string;
}
export interface CanarySendResult {
  status: CanaryStatus;
  attempted: number;
  sent: number;
  failed: number;
  dkim_signed: boolean;
  inline_qr_count: number;
  attachment_count: number;
  skipped_exe_build: boolean;
  tracking_base_url: string;
}

const ARCHIVE_TIMEOUT_MS = 15 * 60_000;
const ARTIFACT_TIMEOUT_MS = 11 * 60_000;
const LIFECYCLE_MAP = {
  start: 'campaignsStart', pause: 'campaignsPause', complete: 'campaignsComplete', cancel: 'campaignsCancel',
} as const;
const downloadReport = (id: string, ext: string, format?: string) => apiDownloadBlob('campaignsReportPdf', {
  params: { id }, query: format ? { format } : undefined, timeoutMs: ARTIFACT_TIMEOUT_MS, fallbackFilename: `campaign-report-${id}.${ext}`,
});

export const listCampaigns = (page = 1, pageSize = 20, q = '', status = '', sortBy = '', sortDir: 'asc' | 'desc' | '' = '') =>
  apiRequest<PaginatedResponse<Campaign>>('campaignsList', { query: { page, page_size: pageSize, q, status, sort_by: sortBy, sort_dir: sortDir } });
export const batchDeleteCampaigns = apiBatchIds<BatchResultResponse>('campaignsBatchDelete');
export const compareCampaigns = (ids: string[]) =>
  apiRequest<{ campaigns: CampaignCompareItem[] }>('analyticsCampaignsCompare', { query: { ids: ids.join(',') } });
export const getCampaign = apiById<Campaign>('campaignsGet');
export const createCampaign = apiWithBody<Campaign, Partial<CreateCampaignRequest> & { name: string }>('campaignsCreate');
export const updateCampaign = apiIdBody<Campaign, Partial<UpdateCampaignRequest>>('campaignsUpdate');
export const deleteCampaign = apiDelById('campaignsDelete');
export const getCampaignDeletionImpact = apiById<CampaignDeletionImpact>('campaignsDeletionImpact');
export const cloneCampaign = apiById<Campaign>('campaignsClone');
export const setCampaignLifecycle = (id: string, action: CampaignLifecycleAction) =>
  apiRequest<{ status: string }>(LIFECYCLE_MAP[action], { params: { id } });
export const getCampaignPrecheck = apiById<PrecheckResult>('campaignsPrecheck');
export const sendCampaignEmails = (id: string, commandId?: string) =>
  apiRequest<{ queued: number; job_id: string }>('campaignsSend', { params: { id }, query: commandId ? { command_id: commandId } : undefined });
export const testSendCampaign = apiIdBody<CampaignTestSendResponse, CampaignTestSendRequest>('campaignsTestSend', { timeoutMs: 50_000 });
export const getCampaignCanary = apiById<CanaryStatus>('campaignsCanaryGet');
export const sendCampaignCanary = apiIdBody<CanarySendResult, { recipients: CanaryRecipientInput[]; reset_previous?: boolean }>('campaignsCanarySend', { timeoutMs: 125_000 });
export const clearCampaignCanary = (id: string) => apiRequest<{ cleared: number }>('campaignsCanaryClear', { params: { id } });
export const retryFailedTargets = apiById<{ retried: number; job_id: string; message?: string }>('campaignsRetryFailed');
export const resendTargetEmail = (id: string, targetId: string) =>
  apiRequest<{ status: string }>('campaignsResendTarget', { params: { id, targetId }, timeoutMs: ARTIFACT_TIMEOUT_MS });
export const listCampaignTargets = (id: string, page = 1, pageSize = 20, q = '', sendStatus = '') =>
  apiRequest<PaginatedResponse<CampaignTarget>>('campaignsTargetsList', { params: { id }, query: { page, page_size: pageSize, q, send_status: sendStatus } });
export const addCampaignTargets = apiIdBody<{ added: number; skipped?: number }, AddCampaignTargetsRequest>('campaignsTargetsAdd');
export const removeCampaignTarget = (id: string, targetId: string) =>
  apiRequest<void>('campaignsTargetRemove', { params: { id, targetId }, responseType: 'void' });
export const batchRemoveCampaignTargets = (id: string, ids: string[]) =>
  apiRequest<{ removed: number }>('campaignsTargetsBatchRemove', { params: { id }, body: { ids } });
export const listCampaignJobs = (id: string, page = 1, pageSize = 10) =>
  apiRequest<PaginatedResponse<CampaignSendJob>>('campaignsJobs', { params: { id }, query: { page, page_size: pageSize } });
export const getCampaignJobTargets = (id: string, jobId: string) =>
  apiRequest<CampaignJobTargetsResponse>('campaignsJobTargets', { params: { id, jobId } });
export const listCampaignSendLogs = (id: string, page = 1, pageSize = 20, q = '', status = '') =>
  apiRequest<PaginatedResponse<CampaignSendLog>>('campaignsLogs', { params: { id }, query: { page, page_size: pageSize, q, status } });
export const getCampaignFunnel = apiById<CampaignFunnel>('campaignsFunnel');
export const getCampaignWarRoom = apiById<CampaignWarRoomResponse>('campaignsWarRoom');
export const getCampaignStats = (id: string, page = 1, pageSize = 20, q = '', stage = '') =>
  apiRequest<PaginatedResponse<TargetStats>>('campaignsStats', { params: { id }, query: { page, page_size: pageSize, q, stage } });
export const getCampaignOrgUnitStats = apiById<{ departments: OrgUnitStat[] }>('campaignsOrgUnitStats');
export const getCampaignLinkStats = apiById<CampaignLinkStatsResponse>('campaignsLinkStats');
export const getTargetEvents = (id: string, targetId: string, page = 1, pageSize = 20, uaFilter = '') =>
  apiRequest<PaginatedResponse<CampaignEvent>>('campaignsTargetEvents', { params: { id, targetId }, query: { page, page_size: pageSize, ua_filter: uaFilter } });
export const getFormSubmissions = (id: string, page = 1, pageSize = 20, q = '', mode: FormSubmissionMode = 'target', pagePath = '') =>
  apiRequest<FormSubmissionsPage>('campaignsFormSubmissions', {
    params: { id }, query: { page, page_size: pageSize, q, mode: mode !== 'target' ? mode : undefined, page_path: pagePath },
  });
export const getFlowFunnel = (campaignId: string) => apiRequest<PageFunnelRow[]>('flowFunnel', { query: { campaign_id: campaignId } });
export const getFlowBranches = (campaignId: string) => apiRequest<BranchRow[]>('flowBranches', { query: { campaign_id: campaignId } });
export const getFlowStatusByTarget = (targetId: string) => apiRequest<FlowStatusItem>('flowStatus', { query: { target_id: targetId } });
export const getFlowJourneyByTarget = (campaignId: string, targetId: string) =>
  apiRequest<PaginatedResponse<FlowJourneyEvent> | FlowJourneyEvent[]>('flowJourney', { query: { campaign_id: campaignId, target_id: targetId } })
    .then(res => (Array.isArray(res) ? res : (res.data ?? [])));
export const listTargetLinks = (id: string, page = 1, pageSize = 20, q = '') =>
  apiRequest<PaginatedResponse<TargetLinkRow>>('campaignsLinksList', { params: { id }, query: { page, page_size: pageSize, q } });
export const generateTargetLinks = apiIdBody<{ links: DistributionLinkItem[] }, { targets: string[]; all: boolean; mark_sent: boolean }>('campaignsLinksGenerate');
export const revokeTargetLinks = (id: string, targets: string[]) =>
  apiRequest<{ revoked: number }>('campaignsLinksRevoke', { params: { id }, body: { targets } });
export const getAttachmentDistStatus = apiById<AttachmentDistributionStatus>('campaignsAttachmentStatus');
export const downloadTargetAttachment = (id: string, targetId: string) =>
  apiDownloadBlob('campaignsAttachmentDownload', { params: { id }, query: { target_id: targetId }, timeoutMs: ARTIFACT_TIMEOUT_MS, fallbackFilename: `target-${targetId}.exe` });
export const exportTargetAttachmentsZip = (id: string, body: { targets: string[]; all: boolean; mark_sent: boolean }) =>
  apiDownloadBlob('campaignsAttachmentsExport', { params: { id }, body, timeoutMs: ARTIFACT_TIMEOUT_MS, fallbackFilename: `campaign-${id}-attachments.zip` });
export const downloadCampaignReportPdf = (id: string) => downloadReport(id, 'pdf');
export const downloadCampaignReportDocx = (id: string) => downloadReport(id, 'docx', 'docx');
export const downloadCampaignReportHtml = (id: string) => downloadReport(id, 'html', 'html');
export const downloadCampaignReportJson = (id: string) => downloadReport(id, 'json', 'json');
export const archiveCampaign = apiById<CampaignArchiveInfo>('campaignsArchive', { timeoutMs: ARCHIVE_TIMEOUT_MS });
export const downloadCampaignArchiveZip = (id: string) =>
  apiDownloadBlob('campaignsArchiveDownload', { params: { id }, timeoutMs: ARCHIVE_TIMEOUT_MS, fallbackFilename: `campaign-${id}.zip` });
export const downloadCampaignBundle = (id: string) =>
  apiDownloadBlob('campaignsBundleExport', { params: { id }, timeoutMs: ARTIFACT_TIMEOUT_MS, fallbackFilename: `campaign-${id}.pgbundle` });
export function importCampaignBundle(file: File, options?: { namePrefix?: string; createCampaign?: boolean }) {
  const fd = new FormData();
  fd.append('file', file);
  if (options?.namePrefix?.trim()) fd.append('name_prefix', options.namePrefix.trim());
  if (options?.createCampaign !== undefined) fd.append('create_campaign', options.createCampaign ? '1' : '0');
  return apiRequest<CampaignBundleImportResult>('campaignsBundleImport', { formData: fd, timeoutMs: ARTIFACT_TIMEOUT_MS });
}
export function restoreCampaign(id: string, zipFile?: File) {
  const formData = zipFile ? (() => { const fd = new FormData(); fd.append('archive', zipFile); return fd; })() : undefined;
  return apiRequest<Campaign>('campaignsRestore', { params: { id }, formData, timeoutMs: ARCHIVE_TIMEOUT_MS });
}

export const campaignUrls = {
  reportSvg: (id: string, v?: number) => endpointUrl('campaignsReportSvg', { id }, v ? { v } : undefined),
  reportHtmlPreview: (id: string, v?: number) => endpointUrl('campaignsReportPdf', { id }, v ? { format: 'html', inline: 1, v } : { format: 'html', inline: 1 }),
};
export const campaignDownloads = {
  statsCsv: (id: string) => downloadEndpointFile('campaignsStatsExport', { params: { id }, fallbackFilename: `campaign-${id}-stats.csv` }),
  eventsCsv: (id: string) => downloadEndpointFile('campaignsEventsExport', { params: { id }, fallbackFilename: `campaign-${id}-events.csv` }),
  logsCsv: (id: string) => downloadEndpointFile('campaignsLogsExport', { params: { id }, fallbackFilename: `campaign-${id}-logs.csv` }),
  formSubmissionsCsv: (id: string, q = '', mode: FormSubmissionMode = 'target', pagePath = '') =>
    downloadEndpointFile('campaignsFormSubmissionsExport', {
      params: { id }, query: { q, mode: mode !== 'target' ? mode : undefined, page_path: pagePath }, fallbackFilename: `campaign-${id}-submissions.csv`,
    }),
  linksCsv: (id: string, q = '') =>
    downloadEndpointFile('campaignsLinksExport', { params: { id }, query: { q }, fallbackFilename: `campaign-${id}-links.csv` }),
  targetEventsCsv: (id: string, targetId: string, uaFilter = '') =>
    downloadEndpointFile('campaignsTargetEventsExport', {
      params: { id, targetId },
      query: uaFilter ? { ua_filter: uaFilter } : undefined,
      fallbackFilename: `target-${targetId}-events.csv`,
    }),
};
