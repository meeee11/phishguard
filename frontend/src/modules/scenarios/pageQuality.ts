export type PageQualitySeverity = 'error' | 'warning' | 'info';

export type PageQualityIssueCode =
  | 'empty_html'
  | 'truncated_html'
  | 'missing_viewport'
  | 'external_asset_dependency'
  | 'unknown_template_var'
  | 'form_missing_tag'
  | 'form_external_action'
  | 'form_submit_hijack'
  | 'form_input_missing_name'
  | 'form_missing_submit_btn'
  | 'retry_missing_error_slot'
  | 'delay_missing_countdown'
  | 'missing_action_trigger'
  | 'slop_transition_all'
  | 'slop_emoji_ui'
  | 'slop_gradient_blur'
  | 'missing_focus_visible';

export interface ClientPageQualityIssue {
  severity: PageQualitySeverity;
  code: PageQualityIssueCode;
  params?: Record<string, string>;
  quickFixable?: boolean;
}

export interface ClientPageQualityReport {
  score: number;
  errorCount: number;
  warningCount: number;
  infoCount: number;
  issues: ClientPageQualityIssue[];
}

export interface ClientPageQualityInput {
  pageType: string;
  htmlContent: string;
  submitPolicy?: string;
  hasInlineFeedback?: boolean;
  expectedActions?: string[];
}

const VALID_FIXED_VARS = new Set([
  '.page.Title', '.page.Path',
  '.target.DisplayName', '.target.Email', '.target.OrgPath', '.target.Tags',
  '.campaign.OrgName', '.campaign.Name',
  '.content', '.Content',
]);
const DYNAMIC_VAR_RE = /^\.(?:flow|var)\.[A-Za-z0-9_]+$/;

export function stripHtmlCodeFence(raw: string): string {
  let s = raw.trim();
  if (!s) return '';
  const wrapped = /^```(?:html|htm|xml)?\s*\r?\n([\s\S]*?)\r?\n```\s*$/i.exec(s);
  if (wrapped?.[1]) {
    s = wrapped[1].trim();
  } else {
    const inner = /```(?:html|htm|xml)?\s*\r?\n([\s\S]*?)\r?\n```/i.exec(s);
    if (inner?.[1] && inner[1].includes('<')) s = inner[1].trim();
  }
  const lower = s.toLowerCase();
  let start = lower.indexOf('<!doctype html');
  if (start < 0) start = lower.indexOf('<html');
  if (start >= 0) {
    const end = lower.lastIndexOf('</html>');
    return (end > start ? s.slice(start, end + 7) : s.slice(start)).trim();
  }
  return s;
}

export function applyQuickFixViewport(html: string): string {
  if (!html || /<meta\b[^>]*\bname\s*=\s*(?:"viewport"|'viewport'|viewport\b)/i.test(html)) return html;
  const tag = '\n  <meta name="viewport" content="width=device-width, initial-scale=1">';
  const charset = /<meta\b[^>]*charset[^>]*>/i.exec(html);
  if (charset) {
    const idx = charset.index + charset[0].length;
    return html.slice(0, idx) + tag + html.slice(idx);
  }
  const head = /<head\b[^>]*>/i.exec(html);
  if (head) {
    const idx = head.index + head[0].length;
    return html.slice(0, idx) + tag + html.slice(idx);
  }
  return html;
}

export function applyQuickFixErrorSlot(html: string): string {
  if (!html || /\bdata-flow-error\b|\bid\s*=\s*(?:"flow-error"|'flow-error'|flow-error\b)/i.test(html)) return html;
  const snippet = '\n      <div data-flow-error role="alert" style="display:none;margin:12px 0;padding:10px 12px;border-radius:10px;border:1px solid currentColor;font-size:13px"></div>';
  const submitBtn = /(<button\b[^>]*type\s*=\s*(?:"submit"|'submit'|submit)[^>]*>|<button\b(?![^>]*\btype\s*=)[^>]*>|<input\b[^>]*\btype\s*=\s*(?:"submit"|'submit'|submit)[^>]*>)/i.exec(html);
  if (submitBtn) {
    return html.slice(0, submitBtn.index) + snippet + '\n      ' + html.slice(submitBtn.index);
  }
  const formClose = /<\/form>/i.exec(html);
  if (formClose) {
    return html.slice(0, formClose.index) + snippet + '\n    ' + html.slice(formClose.index);
  }
  return `${html}${snippet}`;
}

function findUnknownVars(html: string, stripped: string): string[] {
  const bad: string[] = [];
  if (/\{\{\s*\.theme_css\s*\}\}/.test(html)) bad.push('{{.theme_css}}');
  const re = /\{\{([^{}\r\n]{1,80})\}\}/g;
  for (let m: RegExpExecArray | null; (m = re.exec(stripped)) !== null; ) {
    const expr = (m[1] ?? '').trim();
    if (!expr || expr === 'KIT_ACCENT') continue;
    if (VALID_FIXED_VARS.has(expr) || DYNAMIC_VAR_RE.test(expr)) continue;
    const tok = `{{${expr}}}`;
    if (!bad.includes(tok)) {
      bad.push(tok);
      if (bad.length >= 5) break;
    }
  }
  return bad;
}

function hasSubmitControl(scope: string): boolean {
  if (/<input\b[^>]*\btype\s*=\s*(?:"submit"|'submit'|submit\b)/i.test(scope)) return true;
  const btns = scope.match(/<button\b[^>]*>/gi) ?? [];
  return btns.some(tag => {
    const tm = /\btype\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))/i.exec(tag);
    const t = (tm?.[1] ?? tm?.[2] ?? tm?.[3] ?? '').trim().toLowerCase();
    return t === '' || t === 'submit';
  });
}

export function analyzePageQuality(input: ClientPageQualityInput): ClientPageQualityReport {
  const pt = input.pageType || 'form';
  if (pt !== 'form' && pt !== 'static' && pt !== 'delay') {
    return { score: 100, errorCount: 0, warningCount: 0, infoCount: 0, issues: [] };
  }
  let score = 100;
  let errorCount = 0;
  let warningCount = 0;
  let infoCount = 0;
  const issues: ClientPageQualityIssue[] = [];

  const add = (severity: PageQualitySeverity, code: PageQualityIssueCode, params?: Record<string, string>, quickFixable = false) => {
    issues.push({ severity, code, params, quickFixable });
    if (severity === 'error') { errorCount++; score -= 25; }
    else if (severity === 'warning') { warningCount++; score -= 10; }
    else { infoCount++; score -= 4; }
    if (score < 0) score = 0;
  };

  const raw = input.htmlContent.trim();
  if (!raw) {
    add('error', 'empty_html');
    return { score: 0, errorCount: 1, warningCount: 0, infoCount: 0, issues };
  }

  const lower = raw.toLowerCase();
  const isFullDoc = lower.includes('<html') || lower.includes('<!doctype');
  if (isFullDoc && !lower.includes('</html>')) {
    add('error', 'truncated_html');
  }
  if (isFullDoc && !/<meta\b[^>]*\bname\s*=\s*(?:"viewport"|'viewport'|viewport\b)/i.test(raw)) {
    add('warning', 'missing_viewport', undefined, true);
  }

  const extMatch = /<(?:script|img)\b[^>]*\bsrc\s*=\s*(?:"((?:https?:)?\/\/[^"]+)"|'((?:https?:)?\/\/[^']+)')|<link\b[^>]*\bhref\s*=\s*(?:"((?:https?:)?\/\/[^"]+)"|'((?:https?:)?\/\/[^']+)')/i.exec(raw);
  if (extMatch) {
    const url = extMatch[1] ?? extMatch[2] ?? extMatch[3] ?? extMatch[4] ?? '';
    add('warning', 'external_asset_dependency', { url });
  }

  // Strip <style> and <script> once and reuse across unknown-var + craft checks.
  const styleBlocks = raw.match(/<style\b[^>]*>[\s\S]*?<\/style>/gi) ?? [];
  const strippedBody = raw
    .replace(/<style\b[^>]*>[\s\S]*?<\/style>/gi, '')
    .replace(/<script\b[^>]*>[\s\S]*?<\/script>/gi, '');

  const badVars = findUnknownVars(raw, strippedBody);
  if (badVars.length > 0) {
    add('warning', 'unknown_template_var', { vars: badVars.join(', ') });
  }

  if (pt === 'form') {
    const forms = raw.match(/<form\b[^>]*>/gi) ?? [];
    if (forms.length === 0) {
      add('error', 'form_missing_tag');
    } else {
      if (forms.some(f => /\baction\s*=\s*(?:"(?:https?:)?\/\/[^"]+"|'(?:https?:)?\/\/[^']+'|(?:https?:)?\/\/[^\s>]+)/i.test(f))) {
        add('error', 'form_external_action');
      }
      const scriptBlocks = Array.from(raw.matchAll(/<script\b[^>]*>([\s\S]*?)<\/script>/gi)).map(m => m[1] ?? '');
      const hijacked = forms.some(f => /\bonsubmit\s*=/i.test(f)) ||
        scriptBlocks.some(js => /addEventListener\s*\(\s*['"]submit['"][\s\S]{0,400}preventDefault\s*\(/i.test(js));
      if (hijacked) {
        add('warning', 'form_submit_hijack');
      }

      const formBlocks = Array.from(raw.matchAll(/<form\b[^>]*>([\s\S]*?)<\/form>/gi)).map(m => m[1] ?? '');
      const formScope = formBlocks.length > 0 ? formBlocks.join('\n') : raw;
      const controls = formScope.match(/<(?:input|select|textarea)\b[^>]*>/gi) ?? [];
      let unnamed = 0;
      for (const ctrl of controls) {
        const tm = /\btype\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))/i.exec(ctrl);
        const t = (tm?.[1] ?? tm?.[2] ?? tm?.[3] ?? '').trim().toLowerCase();
        if (['hidden', 'submit', 'button', 'reset', 'image'].includes(t)) continue;
        if (!/\bname\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s>"']+))/i.test(ctrl)) unnamed++;
      }
      if (unnamed > 0) add('error', 'form_input_missing_name');
      if (!hasSubmitControl(formScope)) add('warning', 'form_missing_submit_btn');
    }

    if ((input.submitPolicy === 'allow_retry' || input.hasInlineFeedback) && !/\bdata-flow-error\b|\bid\s*=\s*(?:"flow-error"|'flow-error'|flow-error\b)/i.test(raw)) {
      add('warning', 'retry_missing_error_slot', undefined, true);
    }
  }

  if (pt === 'delay' && !/\bdata-flow-countdown\b|\bid\s*=\s*(?:"flow-countdown"|'flow-countdown'|flow-countdown\b)/i.test(raw)) {
    add('info', 'delay_missing_countdown');
  }

  if (input.expectedActions && input.expectedActions.length > 0) {
    const present = new Set<string>();
    for (const m of raw.matchAll(/\bdata-flow-action\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s>]+))/gi)) {
      const v = (m[1] ?? m[2] ?? m[3] ?? '').trim();
      if (v) present.add(v);
    }
    for (const want of input.expectedActions) {
      if (want && !present.has(want)) {
        add('warning', 'missing_action_trigger', { action: want });
      }
    }
  }

  // Lightweight anti-AI-slop & craft checks (info level).
  const allCss = styleBlocks.join('\n');

  if (/\btransition\s*:\s*all\b/i.test(raw)) {
    add('info', 'slop_transition_all');
  }
  if (/[🔒🔓🛡⚠✅❌📧📩🔑🚨📢📌✨🚀💡]/u.test(strippedBody)) {
    add('info', 'slop_emoji_ui');
  }
  if (/\bfilter\s*:\s*blur\s*\(|(?:linear|radial)-gradient\s*\([^)]*(?:#(?:6366f1|667eea|764ba2|7c3aed|8b5cf6|9333ea|a855f7|c084fc)\b|\b(?:purple|violet|fuchsia)\b)/i.test(allCss)) {
    add('info', 'slop_gradient_blur');
  }
  if (styleBlocks.length > 0 && /<(?:input|select|textarea|button)\b/i.test(strippedBody) && !allCss.toLowerCase().includes(':focus-visible')) {
    add('info', 'missing_focus_visible');
  }

  return { score, errorCount, warningCount, infoCount, issues };
}
