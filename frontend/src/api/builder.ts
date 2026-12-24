import { apiBinaryResponse, apiCall, apiDelById, apiIdBody, apiPaged, apiRequest, apiWithBody, type BinaryApiResult } from './client';

export interface ModuleSpec {
  id: string;
  label: string;
  description: string;
  version: number;
  sdk_version: number;
  platforms?: string[];
  capabilities?: string[];
  params_schema?: unknown;
  fields: Array<{ key: string; wire_name?: string; label: string; type: string; sensitive?: boolean; canonical?: boolean; optional?: boolean }>;
}
export interface ActionSpec {
  type: string;
  label: string;
  description: string;
  params_schema?: unknown;
  requires_desktop?: boolean;
}
export interface CatalogResponse {
  modules: ModuleSpec[];
  actions: ActionSpec[];
  runtime_version: string;
  body_formats: string[];
  wire_transports: string[];
  wire_artifact_modes: string[];
  delivery_node_types: string[];
  delivery_containers: string[];
  zip_encryptions: string[];
}
export interface ToolchainStatus { ok: boolean; compiler: string; error?: string }
export interface ToolchainResponse { architectures: Record<string, ToolchainStatus> }
export interface MingwCheckResponse { ok: boolean; error: string; compiler: string }

export interface AgentProfileConfig {
  schema_version?: number;
  arch?: 'x64' | 'x86';
  modules: Array<{ id: string; type: string; params?: Record<string, unknown>; fields?: string[] }>;
  actions: Array<{ type: string; params?: Record<string, unknown>; when?: string; on_error?: string }>;
  wire: {
    transport?: string; method?: string; path?: string; headers?: Record<string, string>;
    content_type?: string; user_agent?: string; body_format?: string; layout?: unknown;
    artifacts?: { mode?: string };
  };
  runtime?: Record<string, unknown>;
  executable?: Record<string, unknown>;
  source_mode?: string;
  custom_source?: string;
}
export interface DeliveryProfileConfig {
  schema_version?: number;
  entry?: string;
  nodes: Array<{
    id: string; type: string; filename?: string; directory?: string; name_transform?: string;
    source?: string; asset_id?: string; content?: string; target?: string;
    arguments?: string; working_dir?: string; description?: string;
  }>;
  container?: {
    type?: string; filename?: string; compression?: string; encryption?: string;
    password_mode?: string; password?: string;
  };
}

export interface AgentProfile {
  id: string; name: string; description: string; revision: number; schema_version: number; arch: string;
  config: AgentProfileConfig; created_at: number | null; updated_at: number | null;
}
export interface DeliveryProfile {
  id: string; name: string; description: string; revision: number; schema_version: number;
  config: DeliveryProfileConfig; created_at: number | null; updated_at: number | null;
}
export interface BuildRecipe {
  id: string; name: string; description: string; revision: number;
  listener_id: string; callback_host: string; callback_port: number; arch: string;
  agent_profile_id: string; agent_profile_revision: number;
  delivery_profile_id: string; delivery_profile_revision: number; output_name: string;
  created_at: number | null; updated_at: number | null;
}
export interface BuildRecord {
  id: string; recipe_id: string; recipe_revision: number; agent_profile_id: string; agent_profile_revision: number;
  delivery_profile_id: string; delivery_profile_revision: number; arch: string; build_kind: string;
  campaign_id: string; target_id: string; target_label: string; payload_id: string;
  result: string; error_message: string; duration_ms: number; stage_timings_json: string;
  snapshot_json: string; output_kind: string; artifact_filename: string; artifact_sha256: string;
  manifest_json: string; created_at: number | null;
}
export interface IssuedPayload {
  payload_id: string; build_id: string; recipe_id: string; campaign_id: string; target_id: string;
  target_label: string; source: string; key_id: string; output_kind: string; artifact_filename: string;
  artifact_sha256: string; manifest_json: string; agent_snapshot_json: string; delivery_snapshot_json: string;
  artifact_password?: string; status: string; revoked_at?: number | null; expires_at?: number | null;
  created_at: number | null;
}
export interface PaginatedResponse<T> { data: T[]; total: number; page: number; page_size: number }

export interface SaveProfileRequest<C> { name: string; description?: string; config: C; expected_revision?: number }
export interface SaveRecipeRequest {
  name: string; description?: string; listener_id?: string; callback_host?: string; callback_port?: number;
  arch?: string; agent_profile_id: string; delivery_profile_id: string; output_name?: string;
  expected_revision?: number;
}
export interface BuilderBuildRequest {
  recipe_id: string; listener_id?: string; callback_host?: string; callback_port?: number;
  campaign_id?: string; target_id?: string; target_label?: string; source?: string; output_name?: string;
  expires_in_sec?: number;
}
export interface KeyringKey { key_id: string; active: boolean }
export interface KeyringResponse { active_key_id: string; keys: KeyringKey[] }
export interface BuildCheckResponse { ok: boolean; error?: string; callback_host?: string; callback_port?: number; arch?: string; key_id?: string; output_name?: string }
export interface BuildArtifactMeta {
  blob: Blob; filename: string; payloadId: string; buildId: string; sha256: string;
  buildKind: string; durationMs: number; manifest: unknown; password: string; headers: Headers;
}
export interface SignatureCheckResponse { signed: boolean; size: number }

function decodeB64(value: string | null): string {
  if (!value) return '';
  try {
    const bytes = Uint8Array.from(atob(value), c => c.charCodeAt(0));
    return new TextDecoder().decode(bytes);
  } catch {
    return '';
  }
}

export const getBuilderCatalog = apiCall<CatalogResponse>('builderCatalog');
export const getBuilderDefaults = apiCall<{ agent_profile: AgentProfileConfig; delivery_profile: DeliveryProfileConfig }>('builderDefaults');

export async function checkMingw(): Promise<MingwCheckResponse> {
  const res = await apiRequest<ToolchainResponse>('builderToolchain');
  const x64 = res.architectures?.x64;
  const x86 = res.architectures?.x86;
  if (x64?.ok) return { ok: true, error: '', compiler: x64.compiler };
  if (x86?.ok) return { ok: true, error: '', compiler: x86.compiler };
  return { ok: false, error: x64?.error || x86?.error || 'MinGW compiler unavailable', compiler: '' };
}

export const listAgentProfiles = apiPaged<AgentProfile>('builderAgentProfilesList', 50);
export const createAgentProfile = apiWithBody<AgentProfile, SaveProfileRequest<AgentProfileConfig>>('builderAgentProfilesCreate');
export const updateAgentProfile = apiIdBody<AgentProfile, SaveProfileRequest<AgentProfileConfig>>('builderAgentProfileUpdate');
export const deleteAgentProfile = apiDelById('builderAgentProfileDelete');

export const listDeliveryProfiles = apiPaged<DeliveryProfile>('builderDeliveryProfilesList', 50);
export const createDeliveryProfile = apiWithBody<DeliveryProfile, SaveProfileRequest<DeliveryProfileConfig>>('builderDeliveryProfilesCreate');
export const updateDeliveryProfile = apiIdBody<DeliveryProfile, SaveProfileRequest<DeliveryProfileConfig>>('builderDeliveryProfileUpdate');
export const deleteDeliveryProfile = apiDelById('builderDeliveryProfileDelete');

export const listRecipes = apiPaged<BuildRecipe>('builderRecipesList', 50);
export const createRecipe = apiWithBody<BuildRecipe, SaveRecipeRequest>('builderRecipesCreate');
export const updateRecipe = apiIdBody<BuildRecipe, SaveRecipeRequest>('builderRecipeUpdate');
export const deleteRecipe = apiDelById('builderRecipeDelete');

export const checkBuild = (body: BuilderBuildRequest) => apiRequest<BuildCheckResponse>('builderCheck', { body });

export async function buildArtifact(body: BuilderBuildRequest, signal?: AbortSignal): Promise<BuildArtifactMeta> {
  const res: BinaryApiResult = await apiBinaryResponse('builderBuild', {
    body, signal, timeoutMs: 5 * 60_000, fallbackFilename: 'artifact.bin',
  });
  const h = res.headers;
  const manifestRaw = decodeB64(h.get('X-Deliverable-Manifest-B64'));
  let manifest: unknown = null;
  if (manifestRaw) { try { manifest = JSON.parse(manifestRaw); } catch { manifest = manifestRaw; } }
  return {
    blob: res.blob,
    filename: decodeB64(h.get('X-Artifact-Filename-B64')) || res.filename,
    payloadId: h.get('X-Payload-Id') || '',
    buildId: h.get('X-Build-Id') || '',
    sha256: h.get('X-Artifact-Sha256') || '',
    buildKind: h.get('X-Build-Kind') || '',
    durationMs: Number(h.get('X-Build-Duration-Ms') || '0'),
    manifest,
    password: decodeB64(h.get('X-Artifact-Password-B64')),
    headers: h,
  };
}

export const listBuildRecords = (
  page = 1, pageSize = 20, recipeId = '', result = '', buildKind = '',
) => apiRequest<PaginatedResponse<BuildRecord>>('builderBuildsList', {
  query: { page, page_size: pageSize, recipe_id: recipeId, result, build_kind: buildKind },
});

export const listIssuedPayloads = (page = 1, pageSize = 20, campaignId = '') =>
  apiRequest<PaginatedResponse<IssuedPayload>>('builderPayloadsList', { query: { page, page_size: pageSize, campaign_id: campaignId } });

export const peInspect = (file: File) => {
  const fd = new FormData();
  fd.append('file', file, file.name);
  return apiRequest<SignatureCheckResponse>('builderPEInspect', { formData: fd, timeoutMs: 120_000 });
};
export type PeTransformAction = 'strip_manifest' | 'remove_signature' | 'extract_signature' | 'replace_icon' | 'copy_resources' | 'add_signature';
export const peTransform = (action: PeTransformAction, file: File, extra?: { icon?: File; source?: File; sig?: File }): Promise<BinaryApiResult> => {
  const fd = new FormData();
  fd.append('action', action);
  fd.append('file', file, file.name);
  if (extra?.icon) fd.append('icon', extra.icon, extra.icon.name);
  if (extra?.source) fd.append('source', extra.source, extra.source.name);
  if (extra?.sig) fd.append('sig', extra.sig, extra.sig.name);
  return apiBinaryResponse('builderPETransform', { formData: fd, timeoutMs: 120_000, fallbackFilename: 'output.bin' });
};
export const generateSource = (body: { prompt: string; config_id?: string; model?: string }) =>
  apiRequest<{ source: string }>('builderGenerateSource', { body, timeoutMs: 180_000 });

export const listKeyring = apiCall<KeyringResponse>('builderKeyringList');
export const rotateKeyring = () => apiRequest<{ active_key_id: string }>('builderKeyringRotate');
export const deleteKeyringKey = (keyID: string) =>
  apiRequest<void>('builderKeyringDelete', { params: { keyID } });
