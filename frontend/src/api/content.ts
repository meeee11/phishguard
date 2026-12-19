import {
  apiBatchIds, apiById, apiCall, apiDelById, apiDownloadBlob, apiIdBody, apiPaged, apiRequest,
  apiWithBody, downloadEndpointFile, fileFormData,
} from './client';
import { ENDPOINTS } from './endpoints';
import { streamAiSseChunks } from '@/lib/sseStream';
import type {
  Attachment, BatchResultResponse, CanvasNodePos, CreateDynamicAttachmentRequest,
  CreateEmailTemplateRequest, DocxTemplateSpec, EmailTemplate, ICSInviteSpec, PDFDocSpec,
  PaginatedResponse, PreviewAttachmentRequest, SandboxRequest, SandboxResult, Scenario,
  ScenarioBlueprintsResponse, ScenarioDetailResponse, ScenarioImportResponse, ScenarioListItem,
  ScenarioPage, ScenarioPreviewResponse, ScenarioPublishStatusResponse, ScenarioSingleResponse,
  ScenarioStats, ScenarioTransition, ScenarioValidationIssue, ScenarioValidationResponse,
  UpdateAttachmentRequest, UpdateEmailTemplateRequest,
} from './generated';

export interface SpamCheckIssue { code: string; severity: 'high' | 'medium' | 'low'; points: number; message: string; hint: string }
export interface SpamCheckResponse { score: number; max_score: number; level: 'low' | 'medium' | 'high'; issues: SpamCheckIssue[] }

export const listEmailTemplates = (
  page = 1, pageSize = 20,
  opts: { q?: string; type?: string; status?: string; sortBy?: string; sortDir?: 'asc' | 'desc' | '' } = {},
) => apiRequest<PaginatedResponse<EmailTemplate>>('templatesList', {
  query: { page, page_size: pageSize, q: opts.q, type: opts.type, status: opts.status, sort_by: opts.sortBy, sort_dir: opts.sortDir },
});
export const createEmailTemplate = apiWithBody<EmailTemplate, Partial<CreateEmailTemplateRequest> & { name: string }>('templatesCreate');
export const updateEmailTemplate = apiIdBody<EmailTemplate, Partial<UpdateEmailTemplateRequest>>('templatesUpdate');
export const deleteEmailTemplate = apiDelById('templatesDelete');
export const batchDeleteEmailTemplates = apiBatchIds<BatchResultResponse>('templatesBatchDelete');
export const spamCheckEmailTemplate = apiWithBody<SpamCheckResponse, { subject: string; html_body: string; text_body: string }>('templatesSpamCheck');
export const cloneEmailTemplate = apiById<EmailTemplate>('templatesClone');
export const exportEmailTemplate = apiById<Record<string, unknown>>('templatesExport');
export const importEmailTemplates = apiWithBody<{ imported: EmailTemplate[]; count: number }, Record<string, unknown>>('templatesImport');
export const fetchSampleQrBlob = (text?: string) =>
  apiRequest<Blob>('templatesQrPreview', { query: text ? { text } : undefined, responseType: 'blob' });

export type { PDFDocSpec, ICSInviteSpec, DocxTemplateSpec };

export function parseAttachmentSpec<T>(specJson?: string): T | null {
  if (!specJson || !specJson.trim()) return null;
  try {
    return JSON.parse(specJson) as T;
  } catch {
    return null;
  }
}

export const listAttachments = apiPaged<Attachment>('attachmentsList');
export const uploadAttachment = (file: File, opts?: { kind?: 'static' | 'docx_template' }) => {
  const fd = fileFormData(file);
  if (opts?.kind) fd.append('kind', opts.kind);
  return apiRequest<Attachment>('attachmentsUpload', { formData: fd });
};
export const createDynamicAttachment = apiWithBody<Attachment, CreateDynamicAttachmentRequest>('attachmentsCreateDynamic');
export const updateAttachment = apiIdBody<Attachment, UpdateAttachmentRequest>('attachmentsUpdate');
export const deleteAttachment = apiDelById('attachmentsDelete');
export const batchDeleteAttachments = apiBatchIds<BatchResultResponse>('attachmentsBatchDelete');
export const downloadAttachmentFile = (id: string, fallbackFilename = 'attachment') =>
  downloadEndpointFile('attachmentsDownload', { params: { id }, fallbackFilename });
export const fetchAttachmentBlob = (id: string) =>
  apiDownloadBlob('attachmentsDownload', { params: { id } }).then(r => r.blob);
export const previewAttachmentBlob = (id: string, body: PreviewAttachmentRequest = {}, download = false) =>
  apiDownloadBlob('attachmentsPreview', { params: { id }, query: download ? { download: 1 } : undefined, body });

export type ScenarioWithPages = ScenarioDetailResponse;
export type ScenarioValidationResult = ScenarioValidationResponse;
export type { ScenarioValidationIssue, ScenarioImportResponse, ScenarioPreviewResponse, ScenarioSingleResponse };

export const listScenarioCatalog = (page = 1, pageSize = 20, q = '', status = '') =>
  apiRequest<PaginatedResponse<ScenarioListItem>>('scenariosCatalog', { query: { page, page_size: pageSize, q, status } });
export const getScenarioStats = apiCall<ScenarioStats>('scenariosStats');
export const listScenarios = apiPaged<Scenario>('scenariosList', 50);
export const getScenario = apiById<ScenarioWithPages>('scenariosGet');
export const createScenario = apiWithBody<Scenario, Partial<Scenario>>('scenariosCreate');
export const updateScenario = apiIdBody<Scenario, Partial<Scenario>>('scenariosUpdate');
export const deleteScenario = apiDelById('scenariosDelete');
export const batchDeleteScenarios = apiBatchIds<BatchResultResponse>('scenariosBatchDelete');
export const duplicateScenario = apiById<{ scenario: Scenario }>('scenariosDuplicate');
export const validateScenario = apiById<ScenarioValidationResult>('scenariosValidate');
export const previewScenario = apiById<ScenarioPreviewResponse>('scenariosPreview');
export const renderScenarioSandbox = (id: string, body: SandboxRequest = {}) =>
  apiRequest<SandboxResult>('scenariosSandboxRender', { params: { id }, body });
export const exportScenario = apiById<Record<string, unknown>>('scenariosExport');
export const importScenario = apiWithBody<{ scenario: Scenario; pages: number }, Record<string, unknown>>('scenariosImport');
export const listScenarioBlueprints = apiCall<ScenarioBlueprintsResponse>('scenariosBlueprints');
export const createScenarioFromBlueprint = (blueprint_id: string, name?: string) =>
  apiRequest<Scenario>('scenariosCreateFromBlueprint', { body: name?.trim() ? { blueprint_id, name: name.trim() } : { blueprint_id } });
export const publishScenario = apiById<ScenarioPublishStatusResponse>('scenariosPublish');
export const updateScenarioLayout = (id: string, canvas_layout: Record<string, CanvasNodePos>) =>
  apiRequest<{ ok: boolean }>('scenariosLayoutUpdate', { params: { id }, body: { canvas_layout } });
export const createScenarioPage = apiIdBody<ScenarioPage, Partial<ScenarioPage>>('scenarioPagesCreate');
export const updateScenarioPage = (id: string, pid: string, body: Partial<ScenarioPage>) =>
  apiRequest<ScenarioPage>('scenarioPageUpdate', { params: { id, pid }, body });
export const deleteScenarioPage = (id: string, pid: string) =>
  apiRequest<void>('scenarioPageDelete', { params: { id, pid }, responseType: 'void' });
export const reorderScenarioPages = (id: string, pageIds: string[]) =>
  apiRequest<{ page_ids: string[] }>('scenarioPagesReorder', { params: { id }, body: { page_ids: pageIds } });
export const createScenarioTransition = (id: string, pid: string, body: Partial<ScenarioTransition>) =>
  apiRequest<ScenarioTransition>('scenarioTransitionsCreate', { params: { id, pid }, body });
export const updateScenarioTransition = (id: string, pid: string, tid: string, body: Partial<ScenarioTransition>) =>
  apiRequest<ScenarioTransition>('scenarioTransitionUpdate', { params: { id, pid, tid }, body });
export const deleteScenarioTransition = (id: string, pid: string, tid: string) =>
  apiRequest<void>('scenarioTransitionDelete', { params: { id, pid, tid }, responseType: 'void' });

export interface PageQualityIssue {
  severity: 'error' | 'warning' | 'info';
  code: string;
  message: string;
  params?: Record<string, string>;
  hint?: string;
}

export interface PageQualityReport {
  path: string;
  title: string;
  score: number;
  error_count: number;
  warning_count: number;
  info_count: number;
  issues: PageQualityIssue[];
}

export interface ScenarioAISiblingPage {
  path: string;
  title: string;
  page_type: string;
}

export type ScenarioPageAiMode = 'generate' | 'refine' | 'polish' | 'fix';
export type ScenarioAiStylePreset = 'corporate_portal' | 'security_notice' | 'verification_card' | 'awareness_debrief' | 'minimal_modern';

export interface GenerateScenarioPageAIRequest {
  prompt: string;
  mode?: ScenarioPageAiMode;
  page_type?: string;
  page_title?: string;
  page_path?: string;
  submit_policy?: string;
  style_preset?: ScenarioAiStylePreset;
  language?: string;
  current_html?: string;
  quality_issues?: string[];
  scenario_name?: string;
  theme_css?: string;
  sibling_pages?: ScenarioAISiblingPage[];
  config_id?: string;
  model?: string;
}

export interface GenerateScenarioAIRequest {
  prompt: string;
  theme_preset?: 'retry_verify' | 'multi_step_confirm' | 'policy_ack' | 'device_routing' | 'custom';
  page_count?: number;
  include_retry?: boolean;
  include_awareness?: boolean;
  style_preset?: 'auto' | ScenarioAiStylePreset;
  language?: string;
  config_id?: string;
  model?: string;
}

export interface GeneratedScenarioTransition {
  trigger_type: string;
  trigger_config?: unknown;
  conditions_json?: unknown;
  priority?: number;
  action_type: string;
  action_config?: unknown;
}

export interface GeneratedScenarioPage {
  path: string;
  title: string;
  page_type: string;
  html_content: string;
  config_json?: unknown;
  require_token?: number;
  sort_order?: number;
  transitions?: GeneratedScenarioTransition[];
}

export interface GeneratedScenarioTransfer {
  format_version?: string;
  name: string;
  description: string;
  layout_html?: string;
  theme_css?: string;
  entry_page_path: string;
  access_policy?: string;
  completion_path?: string;
  config?: {
    reentry_policy?: string;
    canvas_layout?: Record<string, CanvasNodePos>;
  };
  pages: GeneratedScenarioPage[];
}

export interface ScenarioAIGeneratedResponse {
  scenario: GeneratedScenarioTransfer;
  validation: ScenarioValidationResponse;
  page_quality: PageQualityReport[];
  average_score: number;
  model?: string;
  repairs?: string[];
}

export const generateScenarioAi = (body: GenerateScenarioAIRequest) =>
  apiRequest<ScenarioAIGeneratedResponse>('scenariosAiGenerate', { body, timeoutMs: 130_000 });

export async function* generateScenarioPageAiStream(
  body: GenerateScenarioPageAIRequest,
  signal?: AbortSignal,
): AsyncGenerator<string> {
  yield* streamAiSseChunks(
    ENDPOINTS.scenariosAiGeneratePageStream.path,
    ENDPOINTS.scenariosAiGeneratePageStream.method,
    body,
    signal,
  );
}
