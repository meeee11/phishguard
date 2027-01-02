import { withAdminApiPath } from '@/lib/adminPath';
import { ENDPOINTS, resolveEndpointPath, type EndpointKey } from './endpoints';
import {
  ApiError, extractFieldErrors, getErrorMessage, parseErrorEnvelope, resolveErrorMessage,
  type ApiRowError, type ErrorEnvelope, type QueryParams,
} from './errors';
import type { PaginatedResponse } from './generated';
import {
  getApiLocale, registerApiLocaleProvider, registerServerMessageResolver,
} from './localeBridge';

export {
  ApiError, extractFieldErrors, getErrorMessage, parseErrorEnvelope,
  registerApiLocaleProvider, registerServerMessageResolver, resolveErrorMessage,
  type ApiRowError, type ErrorEnvelope, type QueryParams,
};

const DEFAULT_TIMEOUT_MS = 30_000;

type UnauthorizedListener = () => void;
let onUnauthorized: UnauthorizedListener | null = null;

export const registerUnauthorizedHandler = (fn: UnauthorizedListener | null): void => { onUnauthorized = fn; };
export const notifyUnauthorized = (): void => { onUnauthorized?.(); };

const inflightGets = new Map<string, Promise<unknown>>();

function buildUrl(path: string, query?: QueryParams): string {
  const url = withAdminApiPath(path);
  if (!query) return url;
  const search = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) {
    if (v === undefined || v === null || v === '') continue;
    if (Array.isArray(v)) for (const item of v) search.append(k, String(item));
    else search.append(k, String(v));
  }
  const qs = search.toString();
  return qs ? `${url}?${qs}` : url;
}

function parseRetryAfter(res: Response): number | undefined {
  const raw = res.headers.get('Retry-After')?.trim();
  if (!raw) return undefined;
  if (/^\d+$/.test(raw)) return Number(raw);
  const at = Date.parse(raw);
  return Number.isNaN(at) ? undefined : Math.max(0, Math.ceil((at - Date.now()) / 1000));
}

export interface RequestOptions {
  params?: Record<string, string | number>;
  query?: QueryParams;
  body?: unknown;
  formData?: FormData;
  signal?: AbortSignal;
  timeoutMs?: number;
  responseType?: 'json' | 'blob' | 'text' | 'void';
  skipUnauthorizedEvent?: boolean;
  acceptStatuses?: readonly number[];
}

export interface BlobDownloadResult { blob: Blob; filename: string; warning?: string }

async function withEndpointFetch<T>(
  endpointKey: EndpointKey,
  options: RequestOptions,
  defaultTimeoutMs: number,
  isDownload: boolean,
  onResponse: (res: Response) => Promise<T>,
): Promise<T> {
  const def = ENDPOINTS[endpointKey];
  const url = buildUrl(resolveEndpointPath(def.path, options.params), options.query);
  const controller = new AbortController();
  const timeoutMs = options.timeoutMs ?? defaultTimeoutMs;
  let timedOut = false;
  const timer = window.setTimeout(() => { timedOut = true; controller.abort(); }, timeoutMs);
  const onExternalAbort = () => controller.abort();
  options.signal?.addEventListener('abort', onExternalAbort, { once: true });

  const locale = getApiLocale();
  const headers = new Headers({ 'Accept-Language': locale });
  let bodyInit: BodyInit | undefined;
  if (options.formData) {
    bodyInit = options.formData;
  } else if (options.body !== undefined) {
    headers.set('Content-Type', 'application/json');
    bodyInit = JSON.stringify(options.body);
  }

  try {
    const res = await fetch(url, { method: def.method, credentials: 'same-origin', headers, body: bodyInit, signal: controller.signal });
    const accepted = res.ok || Boolean(options.acceptStatuses?.includes(res.status));
    if (!accepted) {
      const envelope = await parseErrorEnvelope(res);
      if (res.status === 401 && !options.skipUnauthorizedEvent && (isDownload || (endpointKey !== 'authLogin' && endpointKey !== 'authMe'))) {
        onUnauthorized?.();
      }
      throw new ApiError(res.status, resolveErrorMessage(res.status, envelope), envelope, parseRetryAfter(res));
    }
    return await onResponse(res);
  } catch (err) {
    if (timedOut) {
      const secs = Math.round(timeoutMs / 1000);
      const msg = locale === 'en-US'
        ? `${isDownload ? 'Download' : 'Request'} timed out after ${secs}s`
        : `${isDownload ? '下载' : '请求'}超时（超过 ${secs} 秒），请稍后重试`;
      throw new ApiError(408, msg, { detail: msg });
    }
    throw err;
  } finally {
    window.clearTimeout(timer);
    options.signal?.removeEventListener('abort', onExternalAbort);
  }
}

export async function apiRequest<T>(endpointKey: EndpointKey, options: RequestOptions = {}): Promise<T> {
  const def = ENDPOINTS[endpointKey];
  const mode = options.responseType ?? 'json';
  const dedupKey = def.method === 'GET' && !options.signal && mode === 'json'
    ? `${getApiLocale()}:${buildUrl(resolveEndpointPath(def.path, options.params), options.query)}`
    : null;
  if (dedupKey) {
    const existing = inflightGets.get(dedupKey);
    if (existing) return existing as Promise<T>;
  }

  const run = () => withEndpointFetch<T>(endpointKey, options, DEFAULT_TIMEOUT_MS, false, async res => {
    if (mode === 'void' || res.status === 204) return undefined as T;
    if (mode === 'blob') return (await res.blob()) as T;
    if (mode === 'text') return (await res.text()) as T;
    const text = await res.text();
    return (text ? JSON.parse(text) : undefined) as T;
  });

  if (!dedupKey) return run();
  const promise = run().finally(() => { inflightGets.delete(dedupKey); });
  inflightGets.set(dedupKey, promise);
  return promise;
}

export function endpointUrl(endpointKey: EndpointKey, params?: Record<string, string | number>, query?: QueryParams): string {
  return buildUrl(resolveEndpointPath(ENDPOINTS[endpointKey].path, params), { ...query, lang: getApiLocale() });
}

function parseContentDispositionFilename(header: string | null, fallback: string): string {
  if (!header) return fallback;
  const utf8 = header.match(/filename\*=UTF-8''([^;]+)/i)?.[1]?.trim();
  if (utf8) {
    try { return decodeURIComponent(utf8); } catch { return utf8; }
  }
  const plain = header.match(/filename="([^"]+)"|filename=([^;]+)/i);
  return (plain?.[1] ?? plain?.[2])?.trim() || fallback;
}

export async function apiDownloadBlob(
  endpointKey: EndpointKey,
  options: Omit<RequestOptions, 'responseType'> & { fallbackFilename?: string } = {},
): Promise<BlobDownloadResult> {
  const { blob, filename, headers } = await apiBinaryResponse(endpointKey, options);
  const warning = headers.get('X-Process-Warning') ?? undefined;
  return warning ? { blob, filename, warning } : { blob, filename };
}

export interface BinaryApiResult extends BlobDownloadResult { headers: Headers }

export function apiBinaryResponse(
  endpointKey: EndpointKey,
  options: Omit<RequestOptions, 'responseType'> & { fallbackFilename?: string } = {},
): Promise<BinaryApiResult> {
  return withEndpointFetch(endpointKey, options, 5 * 60_000, true, async res => {
    const blob = await res.blob();
    const filename = parseContentDispositionFilename(res.headers.get('Content-Disposition'), options.fallbackFilename ?? 'download.bin');
    return { blob, filename, headers: res.headers };
  });
}

export function triggerBlobDownload(blob: Blob, filename: string): void {
  const objectUrl = URL.createObjectURL(blob);
  const anchor = document.createElement('a');
  anchor.href = objectUrl;
  anchor.download = filename;
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  window.setTimeout(() => URL.revokeObjectURL(objectUrl), 60_000);
}

export async function downloadEndpointFile(
  endpointKey: EndpointKey,
  options: Omit<RequestOptions, 'responseType'> & { fallbackFilename?: string } = {},
): Promise<void> {
  const { blob, filename } = await apiDownloadBlob(endpointKey, options);
  triggerBlobDownload(blob, filename);
}

export const apiCall = <T>(key: EndpointKey, opts?: RequestOptions) => () => apiRequest<T>(key, opts);
export const apiVoid = (key: EndpointKey) => () => apiRequest<void>(key, { responseType: 'void' });
export const apiById = <T>(key: EndpointKey, opts?: Omit<RequestOptions, 'params'>) => (id: string) => apiRequest<T>(key, { ...opts, params: { id } });
export const apiDelById = (key: EndpointKey) => (id: string) => apiRequest<void>(key, { params: { id }, responseType: 'void' });
export const apiWithBody = <T, B = unknown>(key: EndpointKey, opts?: Omit<RequestOptions, 'body'>) => (body: B) => apiRequest<T>(key, { ...opts, body });
export const apiIdBody = <T, B = unknown>(key: EndpointKey, opts?: Omit<RequestOptions, 'params' | 'body'>) => (id: string, body: B) => apiRequest<T>(key, { ...opts, params: { id }, body });
export const apiBatchIds = <T>(key: EndpointKey) => (ids: string[]) => apiRequest<T>(key, { body: { ids } });
export const apiPaged = <T>(key: EndpointKey, defaultSize = 20) => (page = 1, pageSize = defaultSize, q = '') =>
  apiRequest<PaginatedResponse<T>>(key, { query: { page, page_size: pageSize, q } });

export function fileFormData(file: File, field = 'file'): FormData {
  const fd = new FormData();
  fd.append(field, file, file.name);
  return fd;
}
