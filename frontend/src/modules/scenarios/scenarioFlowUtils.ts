import type { Scenario, ScenarioPage, ScenarioTransition } from '@/api/generated';
import type { TranslationKey } from '@/i18n';

type TFn = (key: TranslationKey, params?: Record<string, string | number>) => string;
type Obj = Record<string, unknown>;

export const ACCESS_POLICY_KEY: Record<string, TranslationKey> = {
  visited_or_current: 'scenarios.policy.visitedOrCurrent', current_only: 'scenarios.policy.currentOnly', open: 'scenarios.policy.open',
};
export const REENTRY_POLICY_KEY: Record<string, TranslationKey> = {
  '': 'scenarios.reentry.default', reuse_session: 'scenarios.reentry.reuseSession',
  new_session_on_completed: 'scenarios.reentry.newOnCompleted', always_fresh: 'scenarios.reentry.alwaysFresh',
};
export const SUBMIT_POLICY_KEY: Record<string, TranslationKey> = {
  once: 'scenarios.submitPolicy.once', allow_retry: 'scenarios.submitPolicy.allowRetry', unlimited: 'scenarios.submitPolicy.unlimited',
};
export const FEEDBACK_MODE_KEY: Record<string, TranslationKey> = {
  inline: 'scenarios.feedback.inline', toast: 'scenarios.feedback.toast', alert: 'scenarios.feedback.alert',
};
export const PAGE_TYPE_KEY: Record<string, TranslationKey> = {
  landing: 'scenarios.pageType.landing', form: 'scenarios.pageType.form', verify: 'scenarios.pageType.verify',
  complete: 'scenarios.pageType.complete', download: 'scenarios.pageType.download', custom: 'scenarios.pageType.custom',
  static: 'scenarios.pageType.static', redirect: 'scenarios.pageType.redirect', delay: 'scenarios.pageType.delay',
  external: 'scenarios.pageType.external', proxy: 'scenarios.pageType.proxy',
};
export const TRIGGER_KEY: Record<string, TranslationKey> = {
  form_submit: 'scenarios.trigger.formSubmit', button_click: 'scenarios.trigger.buttonClick',
  auto_timer: 'scenarios.trigger.autoTimer', page_load: 'scenarios.trigger.pageLoad',
};
export const ACTION_KEY: Record<string, TranslationKey> = {
  navigate: 'scenarios.actionType.navigate', redirect: 'scenarios.actionType.redirect',
  landing: 'scenarios.actionType.landing', alert: 'scenarios.actionType.alert',
  feedback: 'scenarios.actionType.feedback', webhook: 'scenarios.actionType.webhook',
  end_flow: 'scenarios.actionType.endFlow', pipeline: 'scenarios.actionType.pipeline',
};
export const PIPELINE_STEP_KEY: Record<string, TranslationKey> = {
  set_var: 'scenarios.pipeline.step.setVar', webhook: 'scenarios.pipeline.step.webhook',
  decision_http: 'scenarios.pipeline.step.decisionHttp', navigate: 'scenarios.pipeline.step.navigate',
  feedback: 'scenarios.pipeline.step.feedback', landing: 'scenarios.pipeline.step.landing',
  end_flow: 'scenarios.pipeline.step.endFlow', redirect: 'scenarios.pipeline.step.redirect',
};
export const STATUS_KEY: Record<string, TranslationKey> = {
  active: 'scenarios.status.active', draft: 'scenarios.status.draft', archived: 'scenarios.status.archived',
};
export const VALIDATION_ISSUE_KEY: Record<string, TranslationKey> = {
  no_pages: 'scenarios.validate.no_pages', no_entry: 'scenarios.validate.no_entry', orphan: 'scenarios.validate.orphan',
  entry_missing: 'scenarios.validate.entry_missing', entry_dead_end: 'scenarios.validate.entry_dead_end',
  no_exit: 'scenarios.validate.no_exit', completion_target_missing: 'scenarios.validate.completion_target_missing',
  missing_terminal_page: 'scenarios.validate.missing_terminal_page', completion_path_missing: 'scenarios.validate.completion_path_missing',
  decision_host_not_allowed: 'scenarios.validate.decision_host_not_allowed',
  retry_feedback_on_once_page: 'scenarios.validate.retry_feedback_on_once_page',
  auto_timer_missing_seconds: 'scenarios.validate.auto_timer_missing_seconds',
  page_empty_html: 'scenarios.validate.page_empty_html',
  page_truncated_html: 'scenarios.validate.page_truncated_html',
  page_form_missing_tag: 'scenarios.validate.page_form_missing_tag',
  page_form_external_action: 'scenarios.validate.page_form_external_action',
  page_form_input_missing_name: 'scenarios.validate.page_form_input_missing_name',
  page_form_submit_hijack: 'scenarios.validate.page_form_submit_hijack',
  page_retry_missing_error_slot: 'scenarios.validate.page_retry_missing_error_slot',
  page_external_asset_dependency: 'scenarios.validate.page_external_asset_dependency',
  page_unknown_template_var: 'scenarios.validate.page_unknown_template_var',
  page_missing_action_trigger: 'scenarios.validate.page_missing_action_trigger',
};
export const PIPELINE_STEP_TYPES = [
  'set_var', 'webhook', 'decision_http', 'navigate', 'feedback', 'landing', 'end_flow', 'redirect',
] as const;
export const TRACK_BEHAVIOR_OPTIONS = [
  'focus', 'blur', 'input', 'heartbeat', 'page_leave', 'link_click', 'download', 'button_click',
] as const;
export type TrackBehaviorKey = (typeof TRACK_BEHAVIOR_OPTIONS)[number];
export const TRACK_BEHAVIOR_LABEL_KEY: Record<TrackBehaviorKey, TranslationKey> = {
  focus: 'scenarios.pageEditor.behavior.focus', blur: 'scenarios.pageEditor.behavior.blur',
  input: 'scenarios.pageEditor.behavior.input', heartbeat: 'scenarios.pageEditor.behavior.heartbeat',
  page_leave: 'scenarios.pageEditor.behavior.page_leave', link_click: 'scenarios.pageEditor.behavior.link_click',
  download: 'scenarios.pageEditor.behavior.download', button_click: 'scenarios.pageEditor.behavior.button_click',
};

export const labelOf = (t: TFn, map: Record<string, TranslationKey>, key: string) => (map[key] ? t(map[key]) : key);
export const selectOpts = (t: TFn, keys: readonly string[], map: Record<string, TranslationKey>) =>
  keys.map(value => ({ value, label: labelOf(t, map, value) }));
export const statusTone = (s: string): 'success' | 'warning' | 'neutral' =>
  s === 'active' ? 'success' : s === 'draft' ? 'warning' : 'neutral';
export const str = (v: unknown, fallback = '') => (typeof v === 'string' && v ? v : fallback);
export const strRaw = (v: unknown) => (typeof v === 'string' ? v : '');
export const posInt = (v: unknown, fallback: number) => (typeof v === 'number' && v > 0 ? v : fallback);
export const splitCsv = (raw: string) => raw.split(/[,，]/).map(s => s.trim()).filter(Boolean);
export const normPath = (raw: string) => raw.trim().replace(/^\/+/, '');
export const isPageTargetAction = (a: string) => a === 'navigate' || a === 'landing' || a === 'end_flow';
export const supportsHtmlPageType = (pt: string) => pt === 'form' || pt === 'static' || pt === 'delay';

export function parseJsonObj(raw: string | undefined): Obj {
  if (!raw) return {};
  try {
    const v = JSON.parse(raw) as unknown;
    return v && typeof v === 'object' ? (v as Obj) : {};
  } catch { return {}; }
}

function parseJsonMapSafe(raw: string): Record<string, string> | undefined {
  const s = raw.trim();
  if (!s || s === '{}') return undefined;
  try {
    const p = JSON.parse(s) as unknown;
    if (!p || typeof p !== 'object' || Array.isArray(p)) return undefined;
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(p as Obj)) {
      if (k.trim()) out[k.trim()] = typeof v === 'string' ? v : typeof v === 'number' || typeof v === 'boolean' ? String(v) : JSON.stringify(v ?? '');
    }
    return Object.keys(out).length ? out : undefined;
  } catch { return undefined; }
}

// ── Transition & Pipeline Drafts ───────────────────────────────────────

export const emptyPipelineStep = (type = 'set_var') => ({
  type, when_json: '{}', key: '', value: '', target_page_id: '', path: '', url: '', method: 'POST',
  field_map_json: '{}', extract_json: '{}', timeout_ms: 2000, message: '', feedback_mode: 'inline',
  error_selector: '', clear_fields: '', focus_field: '', delay_ms: 0,
});
export type PipelineStepDraft = ReturnType<typeof emptyPipelineStep>;

export const newTransitionDraft = (fromPageId: string, targetPath: string, targetPageId: string) => ({
  from_page_id: fromPageId, trigger_type: 'form_submit', seconds: 5, silent: false, form_id: '', button_action: '',
  action_type: 'navigate', target_page_id: targetPageId, target_path: targetPath, url: '', fallback: '',
  message: '', feedback_mode: 'inline', error_selector: '', clear_fields: '', focus_field: '', delay_ms: 0,
  custom_event: '', priority: 10, conditions_json: '{}', pipeline_steps: [] as PipelineStepDraft[],
});
export type TransitionDraft = ReturnType<typeof newTransitionDraft> & { id?: string };

const parseFeedback = (obj: Obj, defaultMode: string) => ({
  message: strRaw(obj.message),
  feedback_mode: str(obj.feedback_mode, defaultMode),
  error_selector: strRaw(obj.error_selector),
  clear_fields: Array.isArray(obj.clear_fields) ? obj.clear_fields.map(String).join(', ') : '',
  focus_field: strRaw(obj.focus_field),
  delay_ms: posInt(obj.delay_ms, 0),
});

function parsePipelineSteps(act: Obj): PipelineStepDraft[] {
  if (!Array.isArray(act.steps)) return [];
  return act.steps.flatMap(raw => {
    if (!raw || typeof raw !== 'object') return [];
    const st = raw as Obj;
    return [{
      ...emptyPipelineStep(str(st.type, 'set_var')),
      when_json: st.when && typeof st.when === 'object' ? JSON.stringify(st.when) : '{}',
      key: strRaw(st.key), value: strRaw(st.value), target_page_id: strRaw(st.target_page_id),
      path: strRaw(st.path), url: strRaw(st.url), method: str(st.method, 'POST'),
      field_map_json: st.field_map && typeof st.field_map === 'object' ? JSON.stringify(st.field_map) : '{}',
      extract_json: st.extract && typeof st.extract === 'object' ? JSON.stringify(st.extract) : '{}',
      timeout_ms: posInt(st.timeout_ms, 2000),
      ...parseFeedback(st, 'inline'),
    }];
  });
}

export function transitionToDraft(tr: ScenarioTransition): TransitionDraft {
  const trig = parseJsonObj(tr.trigger_config);
  const act = parseJsonObj(tr.action_config);
  return {
    id: tr.id, from_page_id: tr.from_page_id, trigger_type: tr.trigger_type || 'form_submit',
    seconds: typeof trig.seconds === 'number' ? trig.seconds : 5, silent: Boolean(trig.silent),
    form_id: strRaw(trig.form_id), button_action: strRaw(trig.action),
    action_type: tr.action_type || 'navigate', target_page_id: strRaw(act.target_page_id),
    target_path: strRaw(act.path), url: strRaw(act.url), fallback: strRaw(act.fallback),
    custom_event: strRaw(act.custom_event), priority: tr.priority ?? 10,
    conditions_json: tr.conditions_json || '{}', pipeline_steps: parsePipelineSteps(act),
    ...parseFeedback(act, tr.action_type === 'alert' ? 'alert' : 'inline'),
  };
}

export function countTransitionAdvanced(d: TransitionDraft | null): number {
  if (!d) return 0;
  let n = Number(d.priority !== 0) + Number(d.delay_ms > 0) +
    Number(d.trigger_type === 'form_submit' && Boolean(d.form_id.trim())) +
    Number(d.trigger_type === 'button_click' && Boolean(d.button_action.trim())) +
    Number(d.trigger_type === 'auto_timer' && d.silent) +
    Number(d.action_type === 'webhook' && Boolean(d.fallback.trim()));
  if (d.action_type === 'alert' || d.action_type === 'feedback') {
    const def = d.action_type === 'feedback' ? 'inline' : 'alert';
    n += Number(Boolean(d.feedback_mode && d.feedback_mode !== def)) +
      [d.clear_fields, d.focus_field, d.error_selector, d.custom_event].filter(v => v.trim()).length;
  }
  return n;
}

function serializeFeedback(src: { message: string; feedback_mode: string; error_selector: string; clear_fields: string; focus_field: string; delay_ms: number; custom_event?: string }): Obj {
  const cf = splitCsv(src.clear_fields);
  return {
    message: src.message.trim(),
    ...(src.feedback_mode ? { feedback_mode: src.feedback_mode } : {}),
    ...(src.error_selector.trim() ? { error_selector: src.error_selector.trim() } : {}),
    ...(cf.length ? { clear_fields: cf } : {}),
    ...(src.focus_field.trim() ? { focus_field: src.focus_field.trim() } : {}),
    ...(src.delay_ms > 0 ? { delay_ms: src.delay_ms } : {}),
    ...(src.custom_event?.trim() ? { custom_event: src.custom_event.trim() } : {}),
  };
}

export function serializeTransitionDraft(d: TransitionDraft): Partial<ScenarioTransition> {
  const trig: Obj = d.trigger_type === 'auto_timer'
    ? { seconds: Math.max(1, d.seconds || 5), ...(d.silent ? { silent: true } : {}) }
    : d.trigger_type === 'form_submit' && d.form_id.trim() ? { form_id: d.form_id.trim() }
      : d.trigger_type === 'button_click' && d.button_action.trim() ? { action: d.button_action.trim() } : {};

  let act: Obj = {};
  if (isPageTargetAction(d.action_type)) {
    act = { ...(d.target_path ? { path: d.target_path } : {}), ...(d.target_page_id ? { target_page_id: d.target_page_id } : {}), ...(d.delay_ms > 0 ? { delay_ms: d.delay_ms } : {}) };
  } else if (d.action_type === 'redirect') {
    act = { url: d.url.trim(), ...(d.delay_ms > 0 ? { delay_ms: d.delay_ms } : {}) };
  } else if (d.action_type === 'webhook') {
    const fb = d.fallback.trim();
    act = { url: d.url.trim(), ...(fb ? { fallback: fb.startsWith('/') ? fb : `/${fb}` } : {}) };
  } else if (d.action_type === 'alert' || d.action_type === 'feedback') {
    act = serializeFeedback(d);
  } else if (d.action_type === 'pipeline') {
    act = {
      steps: d.pipeline_steps.map(st => {
        const out: Obj = { type: st.type };
        if (st.when_json.trim() && st.when_json.trim() !== '{}') {
          try { out.when = JSON.parse(st.when_json) as unknown; } catch { /* validated server-side */ }
        }
        if (st.type === 'set_var') Object.assign(out, { key: st.key.trim(), value: st.value });
        else if (st.type === 'webhook' || st.type === 'redirect') out.url = st.url.trim();
        else if (st.type === 'decision_http') {
          const fm = parseJsonMapSafe(st.field_map_json);
          const ex = parseJsonMapSafe(st.extract_json);
          Object.assign(out, { url: st.url.trim(), method: st.method || 'POST', timeout_ms: Math.min(3000, Math.max(100, st.timeout_ms || 2000)), ...(fm ? { field_map: fm } : {}), ...(ex ? { extract: ex } : {}) });
        } else if (isPageTargetAction(st.type)) {
          Object.assign(out, { ...(st.path ? { path: st.path } : {}), ...(st.target_page_id ? { target_page_id: st.target_page_id } : {}), ...(st.delay_ms > 0 ? { delay_ms: st.delay_ms } : {}) });
        } else if (st.type === 'feedback') Object.assign(out, serializeFeedback(st));
        return out;
      }),
    };
  }
  return {
    trigger_type: d.trigger_type, trigger_config: JSON.stringify(trig), action_type: d.action_type,
    action_config: JSON.stringify(act), conditions_json: d.conditions_json || '{}', priority: d.priority, status: 'active',
  };
}

// ── Page Tracking Config & DOM Scanner ─────────────────────────────────

export type PageTrackingMode = 'all_except' | 'only_selected';
export type PageTrackingRuleKind = 'link' | 'download' | 'button' | 'selector' | 'url';
export type PageTrackingRuleMatch = 'href' | 'id' | 'text' | 'selector' | 'url_contains' | 'url_prefix';
export interface PageTrackingRule {
  kind: PageTrackingRuleKind; match: PageTrackingRuleMatch; value: string; track: boolean; label?: string; goal?: boolean;
}
export interface PageTrackingConfig {
  mode: PageTrackingMode; rules: PageTrackingRule[]; exclude_fields: string[]; preserve_token_on_excluded: boolean;
}

export const defaultPageTrackingConfig = (): PageTrackingConfig => ({
  mode: 'all_except', rules: [], exclude_fields: [], preserve_token_on_excluded: true,
});
const VALID_KINDS = new Set<string>(['link', 'download', 'button', 'selector', 'url']);
const VALID_MATCHES = new Set<string>(['href', 'id', 'text', 'selector', 'url_contains', 'url_prefix']);

export function parsePageTrackingConfig(rawConfig: Obj): PageTrackingConfig {
  const raw = rawConfig.tracking;
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return defaultPageTrackingConfig();
  const obj = raw as Obj;
  const rules: PageTrackingRule[] = Array.isArray(obj.rules) ? obj.rules.flatMap(item => {
    if (!item || typeof item !== 'object') return [];
    const r = item as Obj;
    const kind = strRaw(r.kind).trim().toLowerCase();
    const match = strRaw(r.match).trim().toLowerCase();
    const value = strRaw(r.value).trim();
    if (!VALID_KINDS.has(kind) || !VALID_MATCHES.has(match) || !value) return [];
    const label = strRaw(r.label).trim();
    return [{ kind: kind as PageTrackingRuleKind, match: match as PageTrackingRuleMatch, value, track: Boolean(r.track), ...(label ? { label } : {}), ...(r.goal ? { goal: true } : {}) }];
  }) : [];
  const seen = new Set<string>();
  const exclude_fields = (Array.isArray(obj.exclude_fields) ? obj.exclude_fields : []).flatMap(f => {
    const trimmed = typeof f === 'string' ? f.trim() : '';
    if (!trimmed || seen.has(trimmed.toLowerCase())) return [];
    seen.add(trimmed.toLowerCase());
    return [trimmed];
  });
  return {
    mode: obj.mode === 'only_selected' ? 'only_selected' : 'all_except',
    rules, exclude_fields,
    preserve_token_on_excluded: typeof obj.preserve_token_on_excluded === 'boolean' ? obj.preserve_token_on_excluded : true,
  };
}

export const isDefaultPageTrackingConfig = (c: PageTrackingConfig) =>
  c.mode === 'all_except' && !c.rules.length && !c.exclude_fields.length && c.preserve_token_on_excluded;

export function serializePageTrackingConfig(c: PageTrackingConfig): Obj | undefined {
  if (isDefaultPageTrackingConfig(c)) return undefined;
  return {
    ...(c.mode !== 'all_except' ? { mode: c.mode } : {}),
    ...(c.rules.length ? { rules: c.rules.map(r => ({ kind: r.kind, match: r.match, value: r.value.trim(), track: r.track, ...(r.label?.trim() ? { label: r.label.trim() } : {}), ...(r.goal ? { goal: true } : {}) })) } : {}),
    ...(c.exclude_fields.length ? { exclude_fields: c.exclude_fields } : {}),
    ...(!c.preserve_token_on_excluded ? { preserve_token_on_excluded: false } : {}),
  };
}

export const pageTrackingEquals = (a: PageTrackingConfig, b: PageTrackingConfig) =>
  a.mode === b.mode && a.preserve_token_on_excluded === b.preserve_token_on_excluded &&
  a.exclude_fields.length === b.exclude_fields.length && a.rules.length === b.rules.length &&
  a.exclude_fields.every((f, i) => f === b.exclude_fields[i]) &&
  a.rules.every((r, i) => {
    const o = b.rules[i]!;
    return r.kind === o.kind && r.match === o.match && r.value === o.value && r.track === o.track && (r.label || '') === (o.label || '') && Boolean(r.goal) === Boolean(o.goal);
  });

export type ScannedElementCategory = 'link' | 'download' | 'button' | 'input';
export type ScannedLinkKind = 'external' | 'internal' | 'download' | 'mailto' | 'tel';
export interface ScannedTrackableElement {
  key: string; category: ScannedElementCategory; linkKind?: ScannedLinkKind; match: 'href' | 'id' | 'text' | 'field';
  value: string; displayText: string; href?: string; fieldType?: string;
  inlineNoTrack: boolean; inlineTrack: boolean; inlineLabel: string; inlineGoal: boolean; count: number; internalPath?: string;
}

const DOWNLOAD_EXT_RE = /\.(pdf|docx?|xlsx?|pptx?|zip|rar|7z|tar|gz|csv|txt|rtf|dmg|pkg|msi)(\?.*)?$/i;

function classifyLink(rawHref: string, hasDownload: boolean): { kind: ScannedLinkKind; internalPath?: string } {
  if (/^mailto:/i.test(rawHref)) return { kind: 'mailto' };
  if (/^tel:/i.test(rawHref)) return { kind: 'tel' };
  const isAbs = /^[a-z][a-z0-9+.-]*:\/\//i.test(rawHref) || rawHref.startsWith('//');
  const clean = rawHref.split('#')[0]?.split('?')[0] ?? rawHref;
  if (hasDownload || (!isAbs && clean.startsWith('/assets/')) || DOWNLOAD_EXT_RE.test(clean)) return { kind: 'download' };
  return isAbs ? { kind: 'external' } : { kind: 'internal', internalPath: normPath(clean) };
}

const readTrackAttrs = (el: Element) => {
  const dt = el.getAttribute('data-track');
  const g = el.getAttribute('data-track-goal');
  return {
    inlineNoTrack: el.hasAttribute('data-no-track'),
    inlineTrack: Boolean(dt && dt !== '0' && dt !== 'false'),
    inlineLabel: (el.getAttribute('data-track-label') ?? el.getAttribute('aria-label') ?? '').trim(),
    inlineGoal: g === '1' || g === 'true',
  };
};

export function scanTrackableElements(html: string): ScannedTrackableElement[] {
  if (!html?.trim() || typeof DOMParser === 'undefined') return [];
  const doc = new DOMParser().parseFromString(html, 'text/html');
  const byKey = new Map<string, ScannedTrackableElement>();
  const upsert = (el: ScannedTrackableElement) => {
    const prev = byKey.get(el.key);
    if (!prev) { byKey.set(el.key, el); return; }
    prev.count += 1;
    if (!prev.displayText && el.displayText) prev.displayText = el.displayText;
    if (!prev.inlineLabel && el.inlineLabel) prev.inlineLabel = el.inlineLabel;
    if (el.inlineGoal) prev.inlineGoal = true;
  };
  for (const a of Array.from(doc.querySelectorAll('a[href]'))) {
    if (a.closest('[data-flow-action],[data-flow-navigate]')) continue;
    const rawHref = (a.getAttribute('href') ?? '').trim();
    if (!rawHref || rawHref.startsWith('#') || /^javascript:/i.test(rawHref)) continue;
    const { kind, internalPath } = classifyLink(rawHref, a.hasAttribute('download'));
    const attrs = readTrackAttrs(a);
    const category: ScannedElementCategory = kind === 'download' ? 'download' : 'link';
    upsert({ key: `${category}:href:${rawHref}`, category, linkKind: kind, match: 'href', value: rawHref, displayText: (a.textContent ?? '').replace(/\s+/g, ' ').trim() || attrs.inlineLabel || rawHref, href: rawHref, count: 1, internalPath, ...attrs });
  }
  for (const btn of Array.from(doc.querySelectorAll('button,input[type="button"]'))) {
    if (btn.closest('[data-flow-action],[data-flow-navigate]')) continue;
    if (btn.tagName === 'BUTTON' && (!(btn.getAttribute('type') ?? '') || (btn.getAttribute('type') ?? '').toLowerCase() === 'submit') && btn.closest('form')) continue;
    const id = (btn.getAttribute('id') ?? '').trim();
    const text = btn.tagName === 'INPUT' ? (btn.getAttribute('value') ?? '').trim() : (btn.textContent ?? '').replace(/\s+/g, ' ').trim();
    const value = id || text;
    if (!value) continue;
    const match: 'id' | 'text' = id ? 'id' : 'text';
    upsert({ key: `button:${match}:${value}`, category: 'button', match, value, displayText: text || id, count: 1, ...readTrackAttrs(btn) });
  }
  for (const field of Array.from(doc.querySelectorAll('input[name],textarea[name],select[name]'))) {
    const name = (field.getAttribute('name') ?? '').trim();
    if (!name) continue;
    const fType = field.tagName === 'INPUT' ? (field.getAttribute('type') ?? 'text').toLowerCase() : field.tagName.toLowerCase();
    if (['hidden', 'submit', 'button', 'reset'].includes(fType)) continue;
    const ph = (field.getAttribute('placeholder') ?? field.getAttribute('aria-label') ?? '').trim();
    upsert({ key: `input:field:${name.toLowerCase()}`, category: 'input', match: 'field', value: name, displayText: ph ? `${name} (${ph})` : name, fieldType: fType, inlineNoTrack: field.hasAttribute('data-no-track'), inlineTrack: false, inlineLabel: '', inlineGoal: false, count: 1 });
  }
  return Array.from(byKey.values());
}

export interface EvaluatedElementState {
  tracked: boolean; label: string; goal: boolean; categoryDisabled: boolean;
  explicitRule?: PageTrackingRule; matchedBroadRule?: PageTrackingRule;
  reason: 'data-no-track' | 'behavior_off' | 'rule_include' | 'rule_exclude' | 'data-track' | 'whitelist' | 'default';
}

export function evaluateScannedElement(el: ScannedTrackableElement, cfg: PageTrackingConfig, effectiveBehaviors: readonly TrackBehaviorKey[]): EvaluatedElementState {
  const bSet = new Set<string>(effectiveBehaviors);
  const baseLabel = el.inlineLabel || el.displayText || el.value;
  if (el.category === 'input') {
    const catOn = bSet.has('focus') || bSet.has('blur') || bSet.has('input');
    const excluded = cfg.exclude_fields.some(f => f.toLowerCase() === el.value.toLowerCase());
    const reason = el.inlineNoTrack ? 'data-no-track' : !catOn ? 'behavior_off' : excluded ? 'rule_exclude' : 'default';
    return { tracked: reason === 'default', label: baseLabel, goal: false, categoryDisabled: !catOn, reason };
  }
  const catOn = el.category === 'download' ? bSet.has('download') : el.category === 'link' ? bSet.has('link_click') : bSet.has('button_click');
  const explicitRule = cfg.rules.find(r => r.match === el.match && r.value === el.value);
  const matchedBroadRule = explicitRule ? undefined : cfg.rules.find(r => (r.match === 'url_contains' && el.href?.includes(r.value)) || (r.match === 'url_prefix' && el.href?.startsWith(r.value)));
  const activeRule = explicitRule ?? matchedBroadRule;
  const label = activeRule?.label || baseLabel;
  const goal = Boolean(el.inlineGoal || activeRule?.goal);
  const shared = { label, goal, categoryDisabled: !catOn, explicitRule, matchedBroadRule };
  if (el.inlineNoTrack) return { ...shared, tracked: false, reason: 'data-no-track' };
  if (!catOn) return { ...shared, tracked: false, categoryDisabled: true, reason: 'behavior_off' };
  if (activeRule) return { ...shared, tracked: activeRule.track, reason: activeRule.track ? 'rule_include' : 'rule_exclude' };
  if (el.inlineTrack) return { label, goal, categoryDisabled: false, tracked: true, reason: 'data-track' };
  return { label, goal, categoryDisabled: false, tracked: cfg.mode !== 'only_selected', reason: cfg.mode === 'only_selected' ? 'whitelist' : 'default' };
}

export function applyTrackingPatch(
  cfg: PageTrackingConfig,
  items: ReadonlyArray<{ el: ScannedTrackableElement; patch: { track?: boolean; label?: string; goal?: boolean } }>,
): PageTrackingConfig {
  const nextRules = [...cfg.rules];
  let nextExclude = [...cfg.exclude_fields];
  const defaultTracked = cfg.mode !== 'only_selected';
  for (const { el, patch } of items) {
    if (el.category === 'input') {
      if (patch.track === undefined) continue;
      const lower = el.value.toLowerCase();
      if (patch.track) nextExclude = nextExclude.filter(f => f.toLowerCase() !== lower);
      else if (!nextExclude.some(f => f.toLowerCase() === lower)) nextExclude.push(el.value);
      continue;
    }
    const idx = nextRules.findIndex(r => r.match === el.match && r.value === el.value);
    const prev = idx >= 0 ? nextRules[idx] : undefined;
    const track = patch.track ?? prev?.track ?? defaultTracked;
    const label = (patch.label !== undefined ? patch.label : (prev?.label ?? '')).trim();
    const goal = patch.goal !== undefined ? patch.goal : Boolean(prev?.goal);
    if (track === defaultTracked && !label && !goal) { if (idx >= 0) nextRules.splice(idx, 1); }
    else {
      const rule: PageTrackingRule = { kind: el.category === 'download' ? 'download' : el.category === 'button' ? 'button' : 'link', match: el.match as PageTrackingRuleMatch, value: el.value, track, ...(label ? { label } : {}), ...(goal ? { goal: true } : {}) };
      if (idx >= 0) nextRules[idx] = rule;
      else nextRules.unshift(rule);
    }
  }
  return { ...cfg, rules: nextRules, exclude_fields: nextExclude };
}

// ── Page Draft Snapshot & Config Serialization ─────────────────────────

export const emptyPageDraft = (path = '') => ({
  title: '', path, pageType: 'form', requireToken: true, htmlContent: '', configUrl: '',
  configSandbox: 'allow-scripts allow-forms', configDelaySeconds: '5', configDelayMessage: '',
  submitPolicy: 'once', maxSubmits: '5', maxSubmitMessage: '', redactPasswords: false, customBehaviors: false,
  selectedBehaviors: [] as TrackBehaviorKey[], trackingConfig: defaultPageTrackingConfig() as PageTrackingConfig | undefined,
});
export type PageDraftSnapshot = ReturnType<typeof emptyPageDraft>;

export const normalizePageDraft = (s: PageDraftSnapshot): PageDraftSnapshot => ({
  ...s, submitPolicy: s.submitPolicy || 'once', maxSubmits: s.maxSubmits || '5', maxSubmitMessage: s.maxSubmitMessage || '',
  redactPasswords: Boolean(s.redactPasswords),
  selectedBehaviors: [...s.selectedBehaviors], trackingConfig: s.trackingConfig ?? defaultPageTrackingConfig(),
});

export function buildPageDraftFromServer(page: ScenarioPage): PageDraftSnapshot {
  const cfg = parseJsonObj(page.config_json);
  let customBehaviors = false;
  let selectedBehaviors: TrackBehaviorKey[] = [...TRACK_BEHAVIOR_OPTIONS];
  if (page.track_behaviors) {
    try {
      const parsed = JSON.parse(page.track_behaviors) as unknown;
      if (Array.isArray(parsed)) {
        customBehaviors = true;
        selectedBehaviors = parsed.filter((b): b is TrackBehaviorKey => (TRACK_BEHAVIOR_OPTIONS as readonly string[]).includes(String(b)));
      }
    } catch { /* defaults */ }
  }
  return {
    title: page.title, path: page.path, pageType: page.page_type, requireToken: page.require_token === 1,
    htmlContent: page.html_content, configUrl: page.page_type === 'proxy' ? strRaw(cfg.target_url) : strRaw(cfg.url),
    configSandbox: str(cfg.sandbox, 'allow-scripts allow-forms'),
    configDelaySeconds: String(posInt(cfg.delay_seconds, 5)), configDelayMessage: strRaw(cfg.message),
    submitPolicy: str(cfg.submit_policy, 'once'), maxSubmits: String(posInt(cfg.max_submits, 5)),
    maxSubmitMessage: strRaw(cfg.max_submit_message), redactPasswords: Boolean(cfg.redact_passwords), customBehaviors, selectedBehaviors,
    trackingConfig: parsePageTrackingConfig(cfg),
  };
}

export const pageDraftEquals = (a: PageDraftSnapshot, b: PageDraftSnapshot) =>
  a.title === b.title && a.path === b.path && a.pageType === b.pageType && a.requireToken === b.requireToken &&
  a.htmlContent === b.htmlContent && a.configUrl === b.configUrl && a.configSandbox === b.configSandbox &&
  a.configDelaySeconds === b.configDelaySeconds && a.configDelayMessage === b.configDelayMessage &&
  (a.submitPolicy || 'once') === (b.submitPolicy || 'once') && (a.maxSubmits || '5') === (b.maxSubmits || '5') &&
  (a.maxSubmitMessage || '') === (b.maxSubmitMessage || '') && Boolean(a.redactPasswords) === Boolean(b.redactPasswords) && a.customBehaviors === b.customBehaviors &&
  a.selectedBehaviors.length === b.selectedBehaviors.length && a.selectedBehaviors.every((v, i) => v === b.selectedBehaviors[i]) &&
  pageTrackingEquals(a.trackingConfig ?? defaultPageTrackingConfig(), b.trackingConfig ?? defaultPageTrackingConfig());

export function isValidPageDraft(raw: unknown): raw is PageDraftSnapshot {
  if (!raw || typeof raw !== 'object') return false;
  const d = raw as Obj;
  return ['title', 'path', 'pageType', 'htmlContent', 'configUrl', 'configSandbox', 'configDelaySeconds', 'configDelayMessage'].every(k => typeof d[k] === 'string') &&
    ['submitPolicy', 'maxSubmits', 'maxSubmitMessage'].every(k => d[k] === undefined || typeof d[k] === 'string') &&
    typeof d.requireToken === 'boolean' && typeof d.customBehaviors === 'boolean' && Array.isArray(d.selectedBehaviors);
}

export function buildPageConfigJson(d: PageDraftSnapshot, opts?: { existingConfigJson?: string; omitDefaultOnce?: boolean }): string {
  const tracking = d.trackingConfig ? serializePageTrackingConfig(d.trackingConfig) : undefined;
  if (d.pageType === 'form') {
    const sp = d.submitPolicy || 'once';
    if (opts?.omitDefaultOnce && sp === 'once' && !d.redactPasswords && !tracking) return '{}';
    const out: Obj = { submit_policy: sp };
    if (sp === 'allow_retry') {
      out.max_submits = Math.min(50, Math.max(1, parseInt(d.maxSubmits, 10) || 5));
      if (d.maxSubmitMessage.trim()) out.max_submit_message = d.maxSubmitMessage.trim();
    }
    if (d.redactPasswords) out.redact_passwords = true;
    if (tracking) out.tracking = tracking;
    return JSON.stringify(out);
  }
  if (d.pageType === 'redirect') return JSON.stringify({ url: d.configUrl.trim() });
  if (d.pageType === 'external') return JSON.stringify({ url: d.configUrl.trim(), sandbox: d.configSandbox.trim() || 'allow-scripts allow-forms' });
  if (d.pageType === 'proxy') return JSON.stringify({ target_url: d.configUrl.trim() });
  if (d.pageType === 'delay') return JSON.stringify({ delay_seconds: Math.max(1, parseInt(d.configDelaySeconds, 10) || 5), message: d.configDelayMessage.trim(), ...(tracking ? { tracking } : {}) });
  if (opts?.existingConfigJson === undefined && !tracking) return '{}';
  const existing = parseJsonObj(opts?.existingConfigJson);
  if (tracking) existing.tracking = tracking; else delete existing.tracking;
  return JSON.stringify(existing);
}

// ── Graph Targets, HTML Extraction, Preview & Canvas Layout ────────────

export function getTransitionTargetPaths(tr: ScenarioTransition): Array<{ path: string; targetPageId?: string; action: string }> {
  const obj = parseJsonObj(tr.action_config);
  const toRef = (src: Obj, action: string) => {
    const path = strRaw(src.path);
    const targetPageId = typeof src.target_page_id === 'string' ? src.target_page_id : undefined;
    return path || targetPageId ? [{ path, targetPageId, action }] : [];
  };
  if (isPageTargetAction(tr.action_type)) return toRef(obj, tr.action_type);
  if (tr.action_type === 'webhook' && typeof obj.fallback === 'string' && obj.fallback.trim().startsWith('/')) {
    return [{ path: obj.fallback.trim(), action: 'webhook' }];
  }
  if (tr.action_type === 'pipeline' && Array.isArray(obj.steps)) {
    return obj.steps.flatMap(item => (item && typeof item === 'object' && isPageTargetAction(strRaw((item as Obj).type)) ? toRef(item as Obj, strRaw((item as Obj).type)) : []));
  }
  return [];
}

function matchAttrValues(html: string, re: RegExp): string[] {
  const set = new Set<string>();
  for (let m: RegExpExecArray | null; (m = re.exec(html)) !== null; ) {
    const v = (m[1] ?? m[2] ?? m[3] ?? '').trim();
    if (v) set.add(v);
  }
  return Array.from(set);
}

export const extractPageInteractiveTargets = (html: string | undefined) => html ? {
  fields: matchAttrValues(html, /<(?:input|select|textarea)\b[^>]*?\bname\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s>]+))/gi),
  formIds: matchAttrValues(html, /<form\b[^>]*?(?:\bdata-flow-form|\bid)\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s>]+))/gi),
  actions: matchAttrValues(html, /\bdata-flow-action\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s>]+))/gi),
} : { fields: [] as string[], formIds: [] as string[], actions: [] as string[] };

export function hasActiveConditions(raw: string | undefined): boolean {
  if (!raw?.trim() || raw.trim() === '{}') return false;
  try {
    const p = JSON.parse(raw) as { field?: string; op?: string; rules?: unknown[] };
    return Boolean(p && typeof p === 'object' && ((Array.isArray(p.rules) && p.rules.length > 0) || (p.field && p.op)));
  } catch { return false; }
}

export const escapeHtmlText = (v: string) =>
  v.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

export function composeScenarioPreviewHtml(
  scenario: Pick<Scenario, 'name' | 'layout_html' | 'theme_css'>,
  page: Pick<ScenarioPage, 'title' | 'path' | 'html_content'>,
  withSampleVars = true,
): string {
  let content = page.html_content || '';
  if (!content) return '';
  const safeTitle = escapeHtmlText(page.title || '');
  if (withSampleVars) {
    const vars: Record<string, string> = {
      '{{.target.DisplayName}}': 'Alice Zhang', '{{.target.Email}}': 'alice@example.com', '{{.target.OrgPath}}': 'Engineering',
      '{{.target.Tags}}': 'staff', '{{.campaign.Name}}': escapeHtmlText(scenario.name || 'Security Drill'), '{{.campaign.OrgName}}': 'Acme Corp',
      '{{.page.Title}}': safeTitle, '{{.page.Path}}': escapeHtmlText(page.path || '/'), '{{.flow.username}}': 'alice@example.com',
      '{{.flow.email}}': 'alice@example.com', '{{.flow.page_submit_count}}': '1', '{{.var.stage}}': 'verified',
    };
    for (const [k, v] of Object.entries(vars)) content = content.split(k).join(v);
  }
  if (scenario.layout_html) {
    const slot = scenario.layout_html.includes('{{.content}}') ? '{{.content}}' : scenario.layout_html.includes('{{.Content}}') ? '{{.Content}}' : '';
    if (slot) content = scenario.layout_html.split(slot).join(content);
    content = content.split('{{.page.Title}}').join(safeTitle);
  }
  if (scenario.theme_css) {
    const safeCss = scenario.theme_css.replace(/<\/style/gi, '<\\/style');
    const style = `<style>${safeCss}</style>`;
    content = /<\/head>/i.test(content) ? content.replace(/<\/head>/i, () => `${style}</head>`) : `${style}${content}`;
  }
  return content;
}

export type PositionMap = Record<string, { x: number; y: number }>;
const layoutKey = (id: string) => `fishtool:v3:scenario-layout:${id}`;
export const positionsEqual = (a: PositionMap, b: PositionMap) =>
  Object.keys(a).length === Object.keys(b).length && Object.keys(a).every(k => a[k]?.x === b[k]?.x && a[k]?.y === b[k]?.y);
export const readSavedPositions = (id: string): PositionMap => {
  try { const p = JSON.parse(window.localStorage.getItem(layoutKey(id)) || 'null') as unknown; return p && typeof p === 'object' ? (p as PositionMap) : {}; } catch { return {}; }
};
export const writeSavedPositions = (id: string, pos: PositionMap) => { try { window.localStorage.setItem(layoutKey(id), JSON.stringify(pos)); } catch { /* ignore */ } };
export const clearSavedPositions = (id: string) => { try { window.localStorage.removeItem(layoutKey(id)); } catch { /* ignore */ } };

export function computeScenarioGraph(scenario: Scenario, pages: ScenarioPage[], savedPos: PositionMap, t: TFn) {
  const sortedPages = [...pages].sort((a, b) => a.sort_order - b.sort_order);
  const pathToId = new Map(sortedPages.map(p => [normPath(p.path), p.id]));
  const idSet = new Set(sortedPages.map(p => p.id));
  const adj = new Map<string, string[]>();
  const rawEdges: Array<{ id: string; tr: ScenarioTransition; source: string; target: string; pairKey: string; hasCondition: boolean; labelText: string }> = [];
  const pairTotals = new Map<string, number>();
  const pushEdge = (id: string, tr: ScenarioTransition, source: string, target: string, hasCondition: boolean, labelText: string) => {
    const pairKey = source <= target ? `${source}::${target}` : `${target}::${source}`;
    pairTotals.set(pairKey, (pairTotals.get(pairKey) ?? 0) + 1);
    rawEdges.push({ id, tr, source, target, pairKey, hasCondition, labelText });
  };

  for (const p of sortedPages) {
    const targets: string[] = [];
    for (const tr of [...(p.transitions ?? [])].sort((a, b) => (b.priority ?? 0) - (a.priority ?? 0))) {
      const hasCond = hasActiveConditions(tr.conditions_json);
      const condSuffix = hasCond ? ` · ${t('scenarios.condition.badge')}` : '';
      const resolved = getTransitionTargetPaths(tr)
        .map(ref => (ref.targetPageId && idSet.has(ref.targetPageId) ? ref.targetPageId : pathToId.get(normPath(ref.path))))
        .filter((tid): tid is string => Boolean(tid));
      if (resolved.length > 0) {
        const seen = new Set<string>();
        let idx = 0;
        for (const tid of resolved) {
          if (seen.has(tid)) continue;
          seen.add(tid);
          targets.push(tid);
          const actPart = tr.action_type === 'pipeline' || tr.action_type === 'webhook' ? ` · ${labelOf(t, ACTION_KEY, tr.action_type)}` : '';
          pushEdge(idx === 0 ? tr.id : `${tr.id}::${idx}`, tr, p.id, tid, hasCond, `${labelOf(t, TRIGGER_KEY, tr.trigger_type)}${actPart}${condSuffix}`);
          idx++;
        }
      } else {
        const steps = parseJsonObj(tr.action_config).steps;
        const isSelfFeedback = tr.action_type === 'alert' || tr.action_type === 'feedback' ||
          (tr.action_type === 'pipeline' && Array.isArray(steps) && steps.some(s => s && typeof s === 'object' && (s as { type?: string }).type === 'feedback'));
        if (isSelfFeedback) pushEdge(tr.id, tr, p.id, p.id, hasCond, `${labelOf(t, TRIGGER_KEY, tr.trigger_type)} · ${labelOf(t, ACTION_KEY, tr.action_type)}${condSuffix}`);
      }
    }
    adj.set(p.id, targets);
  }

  const pairSeen = new Map<string, number>();
  const edges = rawEdges.map(item => {
    const parallelIndex = pairSeen.get(item.pairKey) ?? 0;
    pairSeen.set(item.pairKey, parallelIndex + 1);
    return {
      id: item.id, source: item.source, target: item.target, transition: item.tr, labelText: item.labelText,
      parallelIndex, parallelCount: pairTotals.get(item.pairKey) ?? 1, isSelfLoop: item.source === item.target, hasCondition: item.hasCondition,
    };
  });

  const depth = new Map<string, number>();
  const entryId = sortedPages.find(p => p.id === scenario.entry_page_id)?.id ?? sortedPages[0]?.id ?? '';
  if (entryId) {
    const q = [entryId];
    depth.set(entryId, 0);
    while (q.length) {
      const cur = q.shift()!;
      for (const nxt of adj.get(cur) ?? []) if (!depth.has(nxt)) { depth.set(nxt, (depth.get(cur) ?? 0) + 1); q.push(nxt); }
    }
  }
  const maxReachable = Math.max(0, ...Array.from(depth.values()));
  const cols = new Map<number, string[]>();
  for (const p of sortedPages) {
    const col = depth.get(p.id) ?? maxReachable + 1;
    cols.set(col, [...(cols.get(col) ?? []), p.id]);
  }
  const positions: PositionMap = {};
  for (const [col, ids] of cols.entries()) {
    ids.forEach((pid, rowIdx) => { positions[pid] = savedPos[pid] ?? { x: 60 + col * 440, y: 60 + rowIdx * 230 }; });
  }
  return { sortedPages, positions, edges };
}
