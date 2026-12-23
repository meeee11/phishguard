import type { SiteCallbackCaptureRule } from '@/api/infra';
import { splitTokenList } from '@/lib/format';

export interface RuleDraft {
  path: string;
  methods: string[];
  capture_body: boolean;
  max_body_bytes: string;
  capture_headers: string;
  token_param: string;
  cors_allow_origin: string;
  redirect_url: string;
  response_status: string;
  note: string;
}

export function ruleToDraft(r: SiteCallbackCaptureRule): RuleDraft {
  return {
    path: r.path || '',
    methods: r.methods?.length ? [...r.methods] : ['GET', 'POST'],
    capture_body: Boolean(r.capture_body),
    max_body_bytes: String(r.max_body_bytes || 4096),
    capture_headers: (r.capture_headers ?? []).join(', '),
    token_param: r.token_param || 't',
    cors_allow_origin: r.cors_allow_origin || '',
    redirect_url: r.redirect_url || '',
    response_status: r.response_status ? String(r.response_status) : '',
    note: r.note || '',
  };
}

export function draftToRule(d: RuleDraft): SiteCallbackCaptureRule {
  const hdrs = splitTokenList(d.capture_headers);
  const maxBody = Math.min(16384, Math.max(0, parseInt(d.max_body_bytes, 10) || 4096));
  const status = parseInt(d.response_status, 10) || 0;
  return {
    path: d.path.trim(),
    methods: d.methods.length ? d.methods : ['GET', 'POST'],
    capture_body: d.capture_body,
    max_body_bytes: d.capture_body ? maxBody : 0,
    capture_headers: hdrs.length ? hdrs : undefined,
    token_param: d.token_param.trim() || 't',
    cors_allow_origin: d.cors_allow_origin.trim() || undefined,
    redirect_url: d.redirect_url.trim() || undefined,
    response_status: status || undefined,
    note: d.note.trim() || undefined,
  };
}
