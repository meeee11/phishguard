import { apiBatchIds, apiById, apiCall, apiDelById, apiIdBody, apiRequest, apiWithBody, downloadEndpointFile, fileFormData } from './client';
import type {
  BatchResultResponse, CheckPortResponse, CreateSMTPAccountRequest, CreateSiteServiceRequest,
  DeletedCountResponse, PaginatedResponse, SMTPAccountResponse, SMTPDNSCheckResponse,
  SMTPPoolTestResponse, SMTPStats, SiteAsset, SiteAssetsResponse, SiteCallbackCapture,
  SiteCallbackCaptureConfig, SiteCallbackCaptureRule, SiteCallbackCapturesResponse,
  SiteDeletionImpact, SiteFaviconResponse, SitePreviewLinkResponse, SiteService,
  SiteSimulateRequest, SiteSimulateResponse, SiteStats, SiteTimelineItem,
  SiteTimelineTargetsResponse, SiteTunnelStatus, SiteVisitLog, SmtpPool, SmtpPoolRequest,
  StatusResponse, UpdateSMTPAccountRequest, UpdateSiteServiceRequest,
} from './generated';

export interface NetInterfaceInfo { name: string; address: string; ips: string[] }
export interface SiteRouteInfo { path: string; method: string; desc: string; type: string }
export interface SiteCertStatus { hostname: string; source: string; not_after?: string; days_left?: number }
export type PreviewLinkResult = SitePreviewLinkResponse;
export type {
  CheckPortResponse, SiteAssetsResponse, SiteCallbackCapture, SiteCallbackCaptureConfig,
  SiteCallbackCaptureRule, SiteCallbackCapturesResponse, SiteFaviconResponse,
  SiteTimelineTargetsResponse, StatusResponse,
};

const SOCKET_CTRL_TIMEOUT_MS = 75_000;

export const listSites = (
  page = 1, pageSize = 20, q = '', status = '',
  opts: { scenarioId?: string; sortBy?: string; sortDir?: 'asc' | 'desc' | '' } = {},
) => apiRequest<PaginatedResponse<SiteService>>('sitesList', {
  query: { page, page_size: pageSize, q, status, scenario_id: opts.scenarioId, sort_by: opts.sortBy, sort_dir: opts.sortDir },
});
export const batchSiteAction = (action: 'start' | 'stop' | 'delete', ids: string[]) =>
  apiRequest<BatchResultResponse>('sitesBatchAction', { body: { action, ids }, timeoutMs: SOCKET_CTRL_TIMEOUT_MS });
export const getSiteStats = apiCall<SiteStats>('sitesStats');
export const getSite = apiById<SiteService>('sitesGet');
export const createSite = apiWithBody<SiteService, CreateSiteServiceRequest>('sitesCreate');
export const updateSite = apiIdBody<SiteService, UpdateSiteServiceRequest>('sitesUpdate');
export const deleteSite = apiDelById('sitesDelete');
export const getSiteDeletionImpact = apiById<SiteDeletionImpact>('sitesDeletionImpact');
export const startSite = apiById<{ status: string }>('sitesStart', { timeoutMs: SOCKET_CTRL_TIMEOUT_MS });
export const stopSite = apiById<{ status: string }>('sitesStop', { timeoutMs: SOCKET_CTRL_TIMEOUT_MS });
export const createSitePreviewLink = apiById<PreviewLinkResult>('sitesPreviewLink');
export const getSiteRoutes = apiById<SiteRouteInfo[]>('sitesRoutes');
export const simulateSiteRequest = apiIdBody<SiteSimulateResponse, SiteSimulateRequest>('sitesSimulate');
export const getSiteTimeline = (
  id: string, opts: { page?: number; pageSize?: number; target?: string; event?: string; excludeBehaviors?: boolean } = {},
) => apiRequest<PaginatedResponse<SiteTimelineItem>>('sitesTimeline', {
  params: { id }, query: { page: opts.page ?? 1, page_size: opts.pageSize ?? 20, target: opts.target, event: opts.event, exclude_behaviors: opts.excludeBehaviors ? 1 : undefined },
});
export const getSiteTimelineTargets = (id: string, event = '', excludeBehaviors = false) =>
  apiRequest<{ targets: string[] }>('sitesTimeline', {
    params: { id }, query: { targets: 1, event, exclude_behaviors: excludeBehaviors ? 1 : undefined },
  });
export const listSiteVisitLogs = (id: string, page = 1, pageSize = 20, opts: { q?: string; status?: string; method?: string } = {}) =>
  apiRequest<PaginatedResponse<SiteVisitLog>>('siteVisitLogs', {
    params: { id }, query: { page, page_size: pageSize, q: opts.q, status: opts.status, method: opts.method },
  });
export const downloadSiteVisitLogsCsv = (id: string, opts: { q?: string; status?: string; method?: string } = {}) =>
  downloadEndpointFile('siteVisitLogs', {
    params: { id }, query: { export: 1, q: opts.q, status: opts.status, method: opts.method }, fallbackFilename: `site-${id}-visit-logs.csv`,
  });
export const downloadSiteTimelineCsv = (id: string, target = '', event = '', excludeBehaviors = false) =>
  downloadEndpointFile('sitesTimeline', {
    params: { id }, query: { export: 1, target, event, exclude_behaviors: excludeBehaviors ? 1 : undefined }, fallbackFilename: `site-${id}-timeline.csv`,
  });
export const getSiteCertificates = apiById<SiteCertStatus[]>('sitesCertificateGet');
export const uploadSiteCertificate = apiIdBody<SiteCertStatus[], { hostname: string; certificate: string; private_key: string }>('sitesCertificateSet');
export const deleteSiteCertificate = (id: string, hostname: string) =>
  apiRequest<SiteCertStatus[]>('sitesCertificateDelete', { params: { id }, query: { hostname } });
export const listSiteAssets = apiById<{ assets: SiteAsset[] }>('sitesAssetsList');
export const uploadSiteAsset = (id: string, file: File) =>
  apiRequest<SiteAsset>('sitesAssetsUpload', { params: { id }, formData: fileFormData(file) });
export const deleteSiteAsset = (id: string, aid: string) =>
  apiRequest<void>('sitesAssetDelete', { params: { id, aid }, responseType: 'void' });
export const listSiteCallbacks = (
  id: string,
  opts: { page?: number; pageSize?: number; q?: string; attributed?: 'all' | 'true' | 'false' } = {},
) => apiRequest<SiteCallbackCapturesResponse>('sitesCallbacksList', {
  params: { id },
  query: {
    page: opts.page ?? 1,
    page_size: opts.pageSize ?? 20,
    q: opts.q,
    attributed: opts.attributed && opts.attributed !== 'all' ? opts.attributed : undefined,
  },
});
export const deleteSiteCallback = (id: string, cid: string) =>
  apiRequest<{ ok: boolean }>('sitesCallbackDelete', { params: { id, cid } });
export const clearSiteCallbacks = (id: string) =>
  apiRequest<DeletedCountResponse>('sitesCallbacksClear', { params: { id } });
export const setSiteFavicon = (id: string, assetName: string) =>
  apiRequest<{ id: string; favicon_asset_id: string }>('sitesFaviconSet', { params: { id }, body: { asset_name: assetName } });
export const clearSiteFavicon = apiById<{ id: string; favicon_asset_id: string }>('sitesFaviconDelete');

export const getSiteTunnelStatus = apiById<SiteTunnelStatus>('sitesTunnelStatus');
export const startSiteTunnel = (
  id: string, opts: { mode?: 'quick' | 'named'; sync_public_url?: boolean; protocol?: 'http2' | 'quic'; tunnel_token?: string } = {},
) => apiRequest<SiteTunnelStatus>('sitesTunnelStart', { params: { id }, body: opts, timeoutMs: 45_000 });
export const stopSiteTunnel = apiById<SiteTunnelStatus>('sitesTunnelStop');
export const createSiteTunnelPreviewLink = apiById<SitePreviewLinkResponse>('sitesTunnelPreviewLink');
export const installCloudflaredBinary = apiCall<SiteTunnelStatus>('sitesTunnelInstall');
export const listNetworkInterfaces = apiCall<NetInterfaceInfo[]>('networkInterfaces');
export const checkPortAvailable = (bindAddr: string, port: number) =>
  apiRequest<{ available: boolean; message: string }>('checkPort', { body: { bind_addr: bindAddr, port } });

export const listSmtpAccounts = (page = 1, pageSize = 20, q = '', health = '') =>
  apiRequest<PaginatedResponse<SMTPAccountResponse>>('smtpAccountsList', { query: { page, page_size: pageSize, q, health } });
export const getSmtpAccount = apiById<SMTPAccountResponse>('smtpAccountsGet');
export const getSmtpStats = apiCall<SMTPStats>('smtpAccountsStats');
export const createSmtpAccount = apiWithBody<SMTPAccountResponse, CreateSMTPAccountRequest>('smtpAccountsCreate');
export const updateSmtpAccount = apiIdBody<SMTPAccountResponse, Partial<UpdateSMTPAccountRequest> & { expected_revision: number }>('smtpAccountsUpdate');
export const deleteSmtpAccount = apiDelById('smtpAccountsDelete');
export const batchDeleteSmtpAccounts = apiBatchIds<BatchResultResponse>('smtpAccountsBatchDelete');
export const testSmtpAccount = (id: string, testEmail: string) =>
  apiRequest<{ success: boolean; message: string }>('smtpAccountsTest', { params: { id }, body: { test_email: testEmail } });
export const checkSmtpAccountDns = apiById<SMTPDNSCheckResponse>('smtpAccountsDnsCheck', { timeoutMs: 15_000 });
export const setSmtpDefault = apiDelById('smtpAccountsSetDefault');
export const clearSmtpDefault = apiDelById('smtpAccountsClearDefault');
export const listSmtpPools = apiCall<SmtpPool[]>('smtpPoolsList');
export const createSmtpPool = apiWithBody<SmtpPool, SmtpPoolRequest>('smtpPoolsCreate');
export const updateSmtpPool = apiIdBody<SmtpPool, SmtpPoolRequest>('smtpPoolsUpdate');
export const deleteSmtpPool = apiDelById('smtpPoolsDelete');
export const testSmtpPool = (id: string, testEmail: string) =>
  apiRequest<SMTPPoolTestResponse>('smtpPoolsTest', { params: { id }, body: { test_email: testEmail }, timeoutMs: 60_000 });
