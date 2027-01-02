import type { PrecheckItem } from './generated';
import { getApiLocale, resolveServerMessage } from './localeBridge';

export type QueryParams = Record<string, string | number | boolean | string[] | undefined | null>;
export interface ApiRowError { line: number; email?: string; message: string }
export interface ErrorEnvelope {
  type?: string; title?: string; status?: number; detail?: string; error?: string; request_id?: string;
  code?: string; key?: string; params?: Record<string, string | number>;
  fields?: Record<string, string[]>; ready?: boolean; blockers?: number;
  warnings?: number; items?: PrecheckItem[]; rows?: ApiRowError[];
}

export class ApiError extends Error {
  readonly status: number;
  readonly code?: string;
  readonly key?: string;
  readonly params?: Record<string, string | number>;
  readonly fields?: Record<string, string[]>;
  readonly requestId?: string;
  readonly retryAfter?: number;
  readonly precheckItems?: PrecheckItem[];
  readonly rowErrors?: ApiRowError[];
  readonly raw: ErrorEnvelope;

  constructor(status: number, message: string, raw: ErrorEnvelope = {}, retryAfter?: number) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = raw.code;
    this.key = raw.key;
    this.params = raw.params;
    this.fields = raw.fields;
    this.requestId = raw.request_id;
    this.retryAfter = retryAfter;
    this.precheckItems = raw.items;
    this.rowErrors = raw.rows;
    this.raw = raw;
  }
}

export async function parseErrorEnvelope(res: Response): Promise<ErrorEnvelope> {
  try {
    const data: unknown = await res.json();
    if (data && typeof data === 'object') return data;
  } catch { /* non-JSON */ }
  return {};
}

export function resolveErrorMessage(status: number, body: ErrorEnvelope): string {
  if (body.key) {
    const localized = resolveServerMessage(body.key, body.params);
    if (localized) return localized;
  }
  if (body.detail) return body.detail;
  if (body.error) return body.error;
  const en = getApiLocale() === 'en-US';
  if (status === 401) return en ? 'Authentication required' : '请先登录';
  if (status === 403) return en ? 'Forbidden' : '无权限执行此操作';
  if (status === 429) return en ? 'Too many requests' : '请求过于频繁，请稍后重试';
  return en ? `Request failed (${status})` : `请求失败 (${status})`;
}

export function extractFieldErrors(err: unknown): Record<string, string> {
  if (!(err instanceof ApiError) || !err.fields) return {};
  const out: Record<string, string> = {};
  for (const [field, messages] of Object.entries(err.fields)) {
    const first = Array.isArray(messages) ? messages[0] : undefined;
    if (first) out[field] = first;
  }
  return out;
}

export function getErrorMessage(err: unknown, fallback?: string): string {
  if (err instanceof ApiError) {
    if (err.key) {
      const localized = resolveServerMessage(err.key, err.params);
      if (localized) return localized;
    }
    return err.message;
  }
  if (err instanceof Error && err.message) return err.message;
  return fallback ?? (getApiLocale() === 'en-US' ? 'Operation failed' : '操作失败');
}
