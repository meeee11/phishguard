import { apiBatchIds, apiById, apiCall, apiDelById, apiIdBody, apiPaged, apiRequest, apiVoid, apiWithBody, downloadEndpointFile, endpointUrl } from './client';
import type {
  BeaconVictimActivityCounts, CreateListenerRequest, ListenerResponse, PaginatedResponse,
  UpdateListenerRequest, VictimResponse, VictimTagGroup,
} from './generated';

export type { BeaconVictimActivityCounts, CreateListenerRequest, ListenerResponse, UpdateListenerRequest, VictimResponse, VictimTagGroup };
export type VictimActivity = 'active' | 'offline' | 'history';
export type VictimActivitySummary = BeaconVictimActivityCounts;
export interface VictimShot { filename: string; captured_at: string; size_bytes: number }
export interface VictimScreenshotsResponse { payload_id: string; data: VictimShot[]; total: number }
export interface BulkDeleteResponse { deleted: number }

const LISTENER_CTRL_TIMEOUT_MS = 75_000;

export const listListeners = apiPaged<ListenerResponse>('beaconListenersList');
export const createListener = apiWithBody<ListenerResponse, CreateListenerRequest>('beaconListenersCreate');
export const updateListener = apiIdBody<ListenerResponse, UpdateListenerRequest>('beaconListenersUpdate');
export const deleteListener = apiDelById('beaconListenersDelete');
export const startListener = apiById<ListenerResponse>('beaconListenersStart', { timeoutMs: LISTENER_CTRL_TIMEOUT_MS });
export const stopListener = apiById<ListenerResponse>('beaconListenersStop', { timeoutMs: LISTENER_CTRL_TIMEOUT_MS });

export const listVictims = (
  page = 1, pageSize = 20, listenerId = '', search = '',
  activity: VictimActivity | '' = '', sortBy = '', sortDir: 'asc' | 'desc' | '' = '',
) => apiRequest<PaginatedResponse<VictimResponse>>('beaconVictimsList', {
  query: { page, page_size: pageSize, listener_id: listenerId, search, activity, sort_by: sortBy, sort_dir: sortDir },
});
export const getVictimActivitySummary = (listenerId = '', search = '') =>
  apiRequest<VictimActivitySummary>('beaconVictimsActivitySummary', { query: { listener_id: listenerId, search } });
export const deleteVictim = apiDelById('beaconVictimDelete');
export const deleteVictimsBatch = apiBatchIds<BulkDeleteResponse>('beaconVictimsBulkDelete');
export const deleteAllVictims = apiVoid('beaconVictimsDeleteAll');
export const getListenerHostCounts = apiCall<Record<string, number>>('beaconListenerHostCounts');
export const listVictimTagGroups = (page = 1, pageSize = 20, search = '', activity: VictimActivity | '' = '') =>
  apiRequest<PaginatedResponse<VictimTagGroup>>('beaconVictimsTagGroups', { query: { page, page_size: pageSize, search, activity } });
export const listVictimsByTag = (tag: string, page = 1, pageSize = 20) =>
  apiRequest<PaginatedResponse<VictimResponse>>('beaconVictimsByTag', { query: { tag, page, page_size: pageSize } });
export const listVictimScreenshots = apiById<VictimScreenshotsResponse>('beaconVictimScreenshots');
export const revokeBeaconPayload = (payloadId: string) =>
  apiRequest<{ status: string }>('beaconPayloadRevoke', { params: { payloadId } });
export const downloadVictimsZip = (search = '', listenerId = '', activity: VictimActivity | '' = '') =>
  downloadEndpointFile('beaconExportVictims', { query: { search, listener: listenerId, activity }, fallbackFilename: 'beacon-victims.zip' });
export const downloadVictimsByTagZip = (tag: string) =>
  downloadEndpointFile('beaconVictimsExportByTag', { query: { tag }, fallbackFilename: `beacon-${tag || 'tag'}.zip` });
export const downloadTagGroupsCsv = (search = '', activity: VictimActivity | '' = '') =>
  downloadEndpointFile('beaconVictimsExportTagGroups', { query: { search, activity }, fallbackFilename: 'beacon-tag-groups.csv' });
export const screenshotUrl = (payloadId: string, filename: string) =>
  endpointUrl('beaconScreenshotFile', { payloadId, filename });
