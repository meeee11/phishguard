import { apiById, apiCall, apiDelById, apiDownloadBlob, apiIdBody, apiPaged, apiRequest, apiWithBody, type BlobDownloadResult } from './client';
import type {
  BuildAudit, CodeTemplateResponse, CodeTemplateSummary, CreateCodeTemplateRequest,
  GenerateCodeRequest, GenerateCodeResponse, PaginatedResponse, PostProcessProfile,
  UpdateCodeTemplateRequest,
} from './generated';

export type {
  BuildAudit, CodeTemplateResponse, CodeTemplateSummary, CreateCodeTemplateRequest,
  GenerateCodeRequest, GenerateCodeResponse, PaginatedResponse, PostProcessProfile,
  UpdateCodeTemplateRequest,
};
export interface StepConfig { step: string; params?: Record<string, unknown>; _key?: string }
export interface StepDefinitionMeta {
  name: string; label: string; description: string; params: Record<string, unknown>;
  requires: string[]; template_vars: string[];
}
export interface PostProcessStepsResponse { steps: StepDefinitionMeta[] }
export interface CreateProfileRequest { name: string; template?: string; config?: string }
export interface UpdateProfileRequest { name?: string; template?: string; config?: string }
export interface MingwCheckResponse { ok: boolean; error: string; compiler: string }
export interface ConnectivityResponse { reachable: boolean; message: string }
export interface DefaultTemplateResponse { code: string }
export interface SignatureCheckResponse { signed: boolean; size: number }
export interface CompileFormDataInput {
  codeTemplateId: string; serverIp: string; serverPort: number; outputName: string;
  targetLabel: string; listenerId?: string; profileId?: string; inlineSteps?: StepConfig[];
}
export type BuildAuditResultFilter = '' | 'success' | 'failure';
export interface PeFileField { key: 'file' | 'source' | 'target' | 'sig' | 'icon'; file: File }

const COMPILE_TIMEOUT_MS = 5 * 60_000;
const PE_OP_TIMEOUT_MS = 120_000;

export const stripStepKeys = (steps: StepConfig[]): Record<string, unknown>[] =>
  steps.map(s => (s.params && Object.keys(s.params).length > 0 ? { step: s.step, params: s.params } : { step: s.step }));

export function buildCompileFormData(input: CompileFormDataInput): FormData {
  const fd = new FormData();
  fd.append('code_template_id', input.codeTemplateId);
  if (input.listenerId) fd.append('listener_id', input.listenerId);
  fd.append('server_ip', input.serverIp);
  fd.append('server_port', String(input.serverPort));
  fd.append('target_label', input.targetLabel.trim() || 'test');
  if (input.outputName) fd.append('output_name', input.outputName);
  if (input.profileId !== undefined) fd.append('post_process_profile_id', input.profileId);
  if (input.inlineSteps !== undefined && !input.profileId) {
    fd.append('post_process', JSON.stringify(stripStepKeys(input.inlineSteps)));
  }
  return fd;
}

export const generateExe = (formData: FormData, commandId: string): Promise<BlobDownloadResult> =>
  apiDownloadBlob('exetoolsGenerateExe', { formData, query: { command_id: commandId }, timeoutMs: COMPILE_TIMEOUT_MS, fallbackFilename: 'beacon.exe' });
export const checkMingw = apiCall<MingwCheckResponse>('exetoolsMingwCheck');
export const checkConnectivity = (host: string, port: number) =>
  apiRequest<ConnectivityResponse>('exetoolsCheckConnectivity', { body: { host, port }, timeoutMs: 15_000 });
export const getDefaultTemplate = apiCall<DefaultTemplateResponse>('exetoolsDefaultTemplate');
export const listCodeTemplates = apiPaged<CodeTemplateSummary>('exetoolsCodeTemplatesList', 50);
export const getCodeTemplate = apiById<CodeTemplateResponse>('exetoolsCodeTemplateGet');
export const createCodeTemplate = apiWithBody<CodeTemplateResponse, CreateCodeTemplateRequest>('exetoolsCodeTemplatesCreate');
export const updateCodeTemplate = apiIdBody<CodeTemplateResponse, UpdateCodeTemplateRequest>('exetoolsCodeTemplateUpdate');
export const deleteCodeTemplate = apiDelById('exetoolsCodeTemplateDelete');
export const generateCode = apiWithBody<GenerateCodeResponse, GenerateCodeRequest>('exetoolsGenerateCode', { timeoutMs: PE_OP_TIMEOUT_MS });
export const listPostProcessSteps = apiCall<PostProcessStepsResponse>('exetoolsPostProcessSteps');
export const listProfiles = (page = 1, pageSize = 50) =>
  apiRequest<PaginatedResponse<PostProcessProfile>>('exetoolsPostProcessProfilesList', { query: { page, page_size: pageSize } });
export const createProfile = apiWithBody<PostProcessProfile, CreateProfileRequest>('exetoolsPostProcessProfilesCreate');
export const updateProfile = apiIdBody<PostProcessProfile, UpdateProfileRequest>('exetoolsPostProcessProfileUpdate');
export const deleteProfile = apiDelById('exetoolsPostProcessProfileDelete');
export const listBuildAudits = (
  page = 1, pageSize = 20, codeTemplateId = '', result: BuildAuditResultFilter = '', q = '',
) => apiRequest<PaginatedResponse<BuildAudit>>('exetoolsBuildAudits', {
  query: { page, page_size: pageSize, code_template_id: codeTemplateId, result, q },
});

function peFormData(fields: PeFileField[]): FormData {
  const fd = new FormData();
  for (const { key, file } of fields) fd.append(key, file, file.name);
  return fd;
}
type PeDownloadKey =
  | 'exetoolsExtractSignature' | 'exetoolsRemoveSignature' | 'exetoolsCopySignature' | 'exetoolsAddSignature'
  | 'exetoolsReplaceIcon' | 'exetoolsCopyResources' | 'exetoolsStripManifest' | 'exetoolsFullProcess';
const peDownload = (endpointKey: PeDownloadKey, fields: PeFileField[], fallbackFilename: string): Promise<BlobDownloadResult> =>
  apiDownloadBlob(endpointKey, { formData: peFormData(fields), timeoutMs: PE_OP_TIMEOUT_MS, fallbackFilename });

export const extractSignature = (file: File) => peDownload('exetoolsExtractSignature', [{ key: 'file', file }], 'signature.sig');
export const removeSignature = (file: File) => peDownload('exetoolsRemoveSignature', [{ key: 'file', file }], 'unsigned.exe');
export const copySignature = (source: File, target: File) =>
  peDownload('exetoolsCopySignature', [{ key: 'source', file: source }, { key: 'target', file: target }], 'signed.exe');
export const addSignature = (file: File, sig: File) =>
  peDownload('exetoolsAddSignature', [{ key: 'file', file }, { key: 'sig', file: sig }], 'signed.exe');
export const replaceIcon = (file: File, icon: File) =>
  peDownload('exetoolsReplaceIcon', [{ key: 'file', file }, { key: 'icon', file: icon }], 'iconed.exe');
export const copyResources = (file: File, source: File) =>
  peDownload('exetoolsCopyResources', [{ key: 'file', file }, { key: 'source', file: source }], 'resources.exe');
export const stripManifest = (file: File) => peDownload('exetoolsStripManifest', [{ key: 'file', file }], 'stripped.exe');
export const fullProcess = (file: File, icon: File, source?: File) =>
  peDownload('exetoolsFullProcess', [{ key: 'file', file }, { key: 'icon', file: icon }, ...(source ? [{ key: 'source' as const, file: source }] : [])], 'processed.exe');
export const checkSignature = (file: File) =>
  apiRequest<SignatureCheckResponse>('exetoolsCheckSignature', { formData: peFormData([{ key: 'file', file }]), timeoutMs: PE_OP_TIMEOUT_MS });
