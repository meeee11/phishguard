import { apiDelById, apiIdBody, apiPaged, apiRequest, apiWithBody, endpointUrl } from './client';
import type {
  DeletedCountResponse, Evidence, Host, Listener, MillisTime,
  Observation, PaginatedResponse, PayloadRun, StatusResponse,
} from './generated';

export type { DeletedCountResponse, Evidence, MillisTime, Observation, PaginatedResponse, PayloadRun, StatusResponse };

export type BeaconListener = Omit<Listener, 'status'> & { status: 'running' | 'stopped' };

export interface CreateListenerRequest {
  name: string;
  bind_addr?: string;
  callback_host?: string;
  codec_mode?: string;
  port: number;
}

export interface UpdateListenerRequest {
  name?: string;
  bind_addr?: string;
  callback_host?: string;
  codec_mode?: string;
  port?: number;
}

export type BeaconHost = Host;

export interface HostPayloadLink {
  host_id: string;
  payload_id: string;
  campaign_id: string;
  target_id: string;
  target_label: string;
  payload_status?: string;
  first_seen_at: MillisTime;
  last_seen_at: MillisTime;
  checkin_count: number;
}

export interface HostDetail {
  host: BeaconHost;
  links: HostPayloadLink[];
  observations: Observation[];
  evidence: Evidence[];
  runs: PayloadRun[];
}

export interface RunDetail {
  run: PayloadRun;
  host?: BeaconHost | null;
  observations: Observation[];
  evidence: Evidence[];
}

export interface PayloadEvidenceResponse {
  payload_id: string;
  evidence: Evidence[];
  observations: Observation[];
  runs: PayloadRun[];
}

export type HostActivity = 'active' | 'offline' | 'history';

export const listListeners = apiPaged<BeaconListener>('beaconListenersList');
export const createListener = apiWithBody<BeaconListener, CreateListenerRequest>('beaconListenersCreate');
export const updateListener = apiIdBody<BeaconListener, UpdateListenerRequest>('beaconListenersUpdate');
export const deleteListener = apiDelById('beaconListenersDelete');
export const startListener = (id: string) => apiRequest<BeaconListener>('beaconListenersStart', { params: { id }, timeoutMs: 75_000 });
export const stopListener = (id: string) => apiRequest<BeaconListener>('beaconListenersStop', { params: { id }, timeoutMs: 75_000 });

export const listHosts = (
  page = 1, pageSize = 20, listenerId = '', q = '', activity: HostActivity | '' = '', campaignId = '',
) => apiRequest<PaginatedResponse<BeaconHost>>('beaconHostsList', {
  query: { page, page_size: pageSize, listener_id: listenerId, q, activity, campaign_id: campaignId },
});
export const getHost = (id: string) => apiRequest<HostDetail>('beaconHostGet', { params: { id } });
export const listRuns = (
  page = 1, pageSize = 20, listenerId = '', q = '', hostId = '', payloadId = '', campaignId = '',
) => apiRequest<PaginatedResponse<PayloadRun>>('beaconRunsList', {
  query: {
    page, page_size: pageSize, listener_id: listenerId, q,
    host_id: hostId, payload_id: payloadId, campaign_id: campaignId,
  },
});
export const getRun = (id: string) => apiRequest<RunDetail>('beaconRunGet', { params: { id } });
export const getPayloadEvidence = (payloadId: string) =>
  apiRequest<PayloadEvidenceResponse>('beaconPayloadEvidence', { params: { payloadId } });
export const deleteHost = apiDelById('beaconHostDelete');
export const mergeHost = (targetHostId: string, sourceHostId: string) =>
  apiRequest<BeaconHost>('beaconHostMerge', { params: { id: targetHostId }, body: { source_host_id: sourceHostId } });
export const revokeBeaconPayload = (payloadId: string) =>
  apiRequest<StatusResponse>('beaconPayloadRevoke', { params: { payloadId } });
export const evidenceUrl = (id: string) => endpointUrl('beaconEvidenceFile', { id });

export interface EvidenceQuota {
  files: number;
  pinned_files: number;
  bytes: number;
  pinned_bytes?: number;
  max_bytes?: number;
  max_pinned_global_files?: number;
  max_pinned_global_bytes?: number;
  max_pinned_per_campaign_files?: number;
  max_pinned_per_campaign_bytes?: number;
}
export const getEvidenceQuota = () => apiRequest<EvidenceQuota>('beaconEvidenceQuota');
export const pinEvidence = (id: string, pinned: boolean) =>
  apiRequest<{ id: string; pinned: boolean }>('beaconEvidencePin', { params: { id }, body: { pinned } });
