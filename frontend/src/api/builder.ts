import { apiBinaryResponse, apiCall, apiRequest, type BinaryApiResult } from './client';
import type { EndpointKey } from './endpoints';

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
export interface TransportPreset {
  schema_version: number;
  builtin?: boolean;
  transport?: string;
  method?: string;
  path?: string;
  headers?: Record<string, string>;
  user_agent?: string;
  codec: string;
  response?: ResponsePolicy;
}
export interface CatalogResponse {
  modules: ModuleSpec[];
  actions: ActionSpec[];
  runtime_version: string;
  codecs: string[];
  transports: string[];
  delivery_node_types: string[];
  delivery_containers: string[];
  zip_encryptions: string[];
  builtin_transports: TransportPreset[];
}
export interface ToolchainStatus { ok: boolean; compiler: string; error?: string }
export interface ToolchainResponse { architectures: Record<string, ToolchainStatus> }
export interface MingwCheckResponse { ok: boolean; error: string; compiler: string }

export interface ConditionValueRef {
  field?: string;
  literal?: unknown;
}
export interface ConditionNode {
  op: string;
  lhs?: ConditionValueRef;
  rhs?: unknown;
  case_insensitive?: boolean;
  nodes?: ConditionNode[];
}
export interface BehaviorProfileConfig {
  schema_version: 4;
  modules: Array<{ id: string; type: string; params?: Record<string, unknown>; fields?: string[] }>;
  actions: Array<{ type: string; params?: Record<string, unknown>; when?: ConditionNode; on_error?: string }>;
  runtime?: {
    anti_vm?: boolean;
    sandbox_sleep_sec?: number;
    wait_for_desktop?: boolean;
    execution_timeout_sec?: number;
  };
  source_mode?: 'declarative' | 'custom';
  custom_source?: string;
}
export interface ResponsePolicy {
  max_retries: number;
  base_backoff_ms: number;
  max_backoff_ms: number;
  jitter: boolean;
}
export interface TransportProfileConfig {
  schema_version: 4;
  builtin?: boolean;
  transport?: string;
  method?: string;
  path?: string;
  headers?: Record<string, string>;
  user_agent?: string;
  codec: 'raw' | 'json_b64' | 'form_b64';
  response?: ResponsePolicy;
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
export interface PackagingProfileConfig {
  schema_version: 4;
  metadata: {
    icon_attachment_id?: string;
    resources_attachment_id?: string;
    strip_manifest?: boolean;
    signature_attachment_id?: string;
    version_info?: {
      file_description?: string; product_name?: string; company_name?: string;
      file_version?: string; product_version?: string; original_filename?: string;
    };
  };
  delivery: DeliveryProfileConfig;
}

export type ProfileKind = 'behavior' | 'transport' | 'packaging';
export type ResourceKind = ProfileKind | 'recipe';

export interface ProfileRecord<C = unknown> {
  id: string;
  kind: ProfileKind;
  name: string;
  description: string;
  revision: number;
  schema_version: number;
  builtin?: boolean;
  config: C;
  created_at: number | null;
  updated_at: number | null;
}
export type BehaviorProfile = ProfileRecord<BehaviorProfileConfig>;
export type TransportProfile = ProfileRecord<TransportProfileConfig>;
export type PackagingProfile = ProfileRecord<PackagingProfileConfig>;

export interface ResourceRef {
  id: string;
  revision?: number;
  pin: 'pinned' | 'latest';
}
export interface RecipeRefs {
  behavior: ResourceRef;
  packaging: ResourceRef;
  transport?: ResourceRef | null;
}
export interface EndpointBinding {
  listener_id?: string;
  callback_host?: string;
  callback_port?: number;
}
export interface BuildRecipe {
  id: string;
  name: string;
  description: string;
  revision: number;
  arch: 'x64' | 'x86';
  refs: RecipeRefs;
  endpoint: EndpointBinding;
  output_name: string;
  created_at: number | null;
  updated_at: number | null;
}
export interface RevisionSummary {
  kind: ResourceKind;
  resource_id: string;
  revision: number;
  name: string;
  description: string;
  content_sha256: string;
  config?: unknown;
  note?: string;
  created_by?: string;
  created_at: number | null;
}
export interface RevisionChange {
  op: 'add' | 'remove' | 'replace';
  path: string;
  from?: unknown;
  to?: unknown;
}
export interface RevisionDiff {
  kind: ResourceKind;
  id: string;
  from: number;
  to: number;
  changes: RevisionChange[];
}
export interface BuildRecord {
  id: string;
  recipe_id: string;
  recipe_revision: number;
  arch: string;
  build_kind?: string;
  campaign_id: string;
  target_id: string;
  target_label: string;
  payload_id: string;
  result: string;
  error_message: string;
  duration_ms: number;
  hit_tier?: string;
  stage_timings_json: string;
  snapshot_json: string;
  output_kind: string;
  artifact_filename: string;
  artifact_sha256: string;
  manifest_json: string;
  created_at: number | null;
}
export interface IssuedPayload {
  payload_id: string; build_id: string; recipe_id: string; campaign_id: string; target_id: string;
  target_label: string; source: string; key_id: string; output_kind: string; artifact_filename: string;
  artifact_sha256: string; manifest_json: string;
  behavior_snapshot_json?: string; transport_snapshot_json?: string;
  packaging_snapshot_json?: string; recipe_snapshot_json?: string;
  artifact_password?: string; status: string; revoked_at?: number | null; expires_at?: number | null;
  created_at: number | null;
}
export interface PaginatedResponse<T> { data: T[]; total: number; page: number; page_size: number }

export interface SaveProfileRequest<C> {
  name: string;
  description?: string;
  config: C;
  expected_revision?: number;
  note?: string;
}
export interface SaveRecipeRequest {
  name: string;
  description?: string;
  arch?: string;
  refs: RecipeRefs;
  endpoint: EndpointBinding;
  output_name?: string;
  expected_revision?: number;
  note?: string;
}
export interface BuilderBuildRequest {
  recipe_id: string; listener_id?: string; callback_host?: string; callback_port?: number;
  campaign_id?: string; target_id?: string; target_label?: string; source?: string; output_name?: string;
  expires_in_sec?: number;
}
export interface KeyringKey { key_id: string; active: boolean }
export interface KeyringResponse { active_key_id: string; keys: KeyringKey[] }
export interface BuildCheckResponse {
  ok: boolean; error?: string; callback_host?: string; callback_port?: number; arch?: string;
  key_id?: string; output_name?: string; cache_warm?: boolean; cache_tier?: string; estimated_hit_tier?: string;
  p50_stage_ms?: Record<string, number>; p50_total_ms?: number;
  behavior_revision?: number; transport_revision?: number; packaging_revision?: number; recipe_revision?: number;
}
export interface BuildArtifactMeta {
  blob: Blob; filename: string; payloadId: string; buildId: string; sha256: string;
  buildKind: string; durationMs: number; manifest: unknown; password: string; headers: Headers; hitTier: string;
}
export interface SignatureCheckResponse { signed: boolean; size: number }
export interface AIDraftRequest {
  kind: ResourceKind;
  prompt: string;
  current?: unknown;
  config_id?: string;
  model?: string;
}
export interface AIDraftResponse {
  draft: unknown;
  validation_warnings: string[];
  repaired: boolean;
  model: string;
}
export interface GenerateSourceRequest {
  prompt: string;
  config_id?: string;
  model?: string;
}
export interface GenerateSourceResponse {
  source: string;
}

const PROFILE_ENDPOINTS: Record<ProfileKind, { list: EndpointKey; create: EndpointKey; update: EndpointKey; delete: EndpointKey }> = {
  behavior: {
    list: 'builderBehaviorProfilesList', create: 'builderBehaviorProfilesCreate',
    update: 'builderBehaviorProfileUpdate', delete: 'builderBehaviorProfileDelete',
  },
  transport: {
    list: 'builderTransportProfilesList', create: 'builderTransportProfilesCreate',
    update: 'builderTransportProfileUpdate', delete: 'builderTransportProfileDelete',
  },
  packaging: {
    list: 'builderPackagingProfilesList', create: 'builderPackagingProfilesCreate',
    update: 'builderPackagingProfileUpdate', delete: 'builderPackagingProfileDelete',
  },
};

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
export const getBuilderSchema = (kind: ResourceKind) =>
  apiRequest<Record<string, unknown>>('builderSchema', { params: { kind } });
export const getBuilderDefaults = apiCall<{
  behavior_profile: BehaviorProfileConfig;
  transport_profile: TransportProfileConfig;
  packaging_profile: PackagingProfileConfig;
  recipe: Partial<BuildRecipe>;
  builtin_transports: TransportPreset[];
}>('builderDefaults');

export async function checkMingw(): Promise<MingwCheckResponse> {
  const res = await apiRequest<ToolchainResponse>('builderToolchain');
  const x64 = res.architectures?.x64;
  const x86 = res.architectures?.x86;
  if (x64?.ok) return { ok: true, error: '', compiler: x64.compiler };
  if (x86?.ok) return { ok: true, error: '', compiler: x86.compiler };
  return { ok: false, error: x64?.error || x86?.error || 'MinGW compiler unavailable', compiler: '' };
}

export function listProfiles<C = unknown>(kind: ProfileKind, page = 1, pageSize = 50, q = '') {
  return apiRequest<PaginatedResponse<ProfileRecord<C>>>(PROFILE_ENDPOINTS[kind].list, {
    query: { page, page_size: pageSize, q },
  });
}
export function createProfile<C = unknown>(kind: ProfileKind, body: SaveProfileRequest<C>) {
  return apiRequest<ProfileRecord<C>>(PROFILE_ENDPOINTS[kind].create, { body });
}
export function updateProfile<C = unknown>(kind: ProfileKind, id: string, body: SaveProfileRequest<C>) {
  return apiRequest<ProfileRecord<C>>(PROFILE_ENDPOINTS[kind].update, { params: { id }, body });
}
export function deleteProfile(kind: ProfileKind, id: string) {
  return apiRequest<void>(PROFILE_ENDPOINTS[kind].delete, { params: { id }, responseType: 'void' });
}

export const listRevisions = (kind: ResourceKind, id: string, page = 1, pageSize = 20) =>
  apiRequest<PaginatedResponse<RevisionSummary>>('builderRevisionsList', {
    params: { kind, id }, query: { page, page_size: pageSize },
  });
export const getRevision = (kind: ResourceKind, id: string, rev: number) =>
  apiRequest<RevisionSummary>('builderRevisionGet', { params: { kind, id, rev: String(rev) } });
export const diffRevisions = (kind: ResourceKind, id: string, from: number, to: number) =>
  apiRequest<RevisionDiff>('builderRevisionDiff', { params: { kind, id }, query: { from, to } });
export const restoreRevision = (kind: ResourceKind, id: string, revision: number, note = '') =>
  apiRequest<ProfileRecord | BuildRecipe>('builderRevisionRestore', {
    params: { kind, id }, body: { revision, note },
  });

export const listRecipes = (page = 1, pageSize = 50, q = '') =>
  apiRequest<PaginatedResponse<BuildRecipe>>('builderRecipesList', { query: { page, page_size: pageSize, q } });
export const createRecipe = (body: SaveRecipeRequest) =>
  apiRequest<BuildRecipe>('builderRecipesCreate', { body });
export const updateRecipe = (id: string, body: SaveRecipeRequest) =>
  apiRequest<BuildRecipe>('builderRecipeUpdate', { params: { id }, body });
export const deleteRecipe = (id: string) =>
  apiRequest<void>('builderRecipeDelete', { params: { id }, responseType: 'void' });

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
    hitTier: h.get('X-Build-Hit-Tier') || '',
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
export const aiDraft = (body: AIDraftRequest) =>
  apiRequest<AIDraftResponse>('builderAiDraft', { body, timeoutMs: 180_000 });
export const generateSource = (body: GenerateSourceRequest) =>
  apiRequest<GenerateSourceResponse>('builderGenerateSource', { body, timeoutMs: 180_000 });

export const listKeyring = apiCall<KeyringResponse>('builderKeyringList');
export const rotateKeyring = () =>
  apiRequest<{ active_key_id: string }>('builderKeyringRotate', { body: {} });
export const deleteKeyringKey = (keyID: string) =>
  apiRequest<void>('builderKeyringDelete', { params: { keyID }, responseType: 'void' });
