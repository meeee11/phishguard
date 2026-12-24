import { useEffect, useMemo, useRef, useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import {
  AlertTriangle, Check, CheckCircle2, ChevronDown, ChevronUp, FileText, Paperclip, QrCode,
  ShieldAlert, ShieldCheck, Sparkles, Square, Undo2, Wand2, Wrench, X,
} from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { spamCheckEmailTemplate, type SpamCheckResponse } from '@/api/content';
import { generateLlmContentStream } from '@/api/system';
import { Badge, Button, Input, Segmented, Select, type BadgeTone } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { stripHtmlCodeFence } from '@/lib/htmlUtils';
import { consumeThrottledStream } from '@/lib/sseStream';
import { useLlmConfigOptions } from '@/lib/useLlmConfigOptions';

type EmailAiMode = 'generate' | 'refine' | 'polish' | 'fix';

const LEVEL_META: Record<SpamCheckResponse['level'], { tone: BadgeTone; bar: string; label: TranslationKey }> = {
  low: { tone: 'success', bar: 'bg-success', label: 'templates.spam.low' },
  medium: { tone: 'warning', bar: 'bg-warning', label: 'templates.spam.medium' },
  high: { tone: 'danger', bar: 'bg-danger', label: 'templates.spam.high' },
};
const SEV_TONE: Record<'high' | 'medium' | 'low', BadgeTone> = { high: 'danger', medium: 'warning', low: 'info' };

const QUICK_PROMPTS: ReadonlyArray<{ key: TranslationKey; qr?: boolean; payload?: boolean }> = [
  { key: 'templates.ai.quickPrompt.verify' },
  { key: 'templates.ai.quickPrompt.qr', qr: true },
  { key: 'templates.ai.quickPrompt.policy' },
  { key: 'templates.ai.quickPrompt.payload', payload: true },
];

const EMAIL_AI_SYSTEM_PROMPT = `You are a Principal Email Design Engineer authoring internal enterprise security-awareness drill emails for PHISHGUARD.

NON-NEGOTIABLE OUTPUT & DELIVERABILITY RULES:
1. Output ONLY raw HTML (no markdown code fences, no backticks, no prose commentary before or after).
2. Email-client compatibility: use clean 600px-max table-based layout with inline CSS only (compatible with Outlook, Apple Mail, Gmail, Foxmail, QQ/163 Mail). ZERO <script>, <iframe>, <form>, <object>, <embed>, external stylesheets, or external image URLs.
3. Anti-spam & inbox craft:
   - Use natural, understated internal IT/HR/InfoSec wording — NEVER use clickbait ALL-CAPS, repeated punctuation (!!! / $$$), hidden/tiny fonts (0–2px / display:none), URL shorteners, bare IP links, or high-frequency spam phrases ("立即验证", "账号即将停用", "紧急通知", "逾期冻结", "限时点击", "act now", "verify immediately", "account suspended").
   - Maintain healthy text-to-image ratio (at least 80+ visible characters of authentic business copy) and balanced whitespace.
4. Use ONLY authoritative PHISHGUARD Go-template placeholders:
   - Identity & campaign: {{.DisplayName}}, {{.Email}}, {{.OrgName}}, {{.CampaignName}}
   - Primary tracked CTA link: {{.ClickURL}} (automatically adapts to custom site route prefixes and Landing Site Entry-Link default format; named site formats use {{.ClickURL:<format>}})
   - Inline CID QR code (optional): {{.QRCode}} (renders 160x160 <img>) or {{.QRCodeURL}}
   - Per-target encrypted payload attachment (optional): {{.AttachmentName}}, {{.AttachmentPassword}}
   - NEVER hand-write {{.TrackingPixel}} (injected automatically when track_pixel=1) and NEVER invent {{.URL}}, {{name}}, or {{email}}.
5. Authorized internal awareness drill scope: brand as the organization's own internal notice ({{.OrgName}}) and do NOT impersonate third-party consumer or banking brands.`;

function buildEmailAiUserPrompt(opts: {
  mode: EmailAiMode;
  prompt: string;
  subject: string;
  htmlBody: string;
  includeQr: boolean;
  includePayload: boolean;
  spamIssues: SpamCheckResponse['issues'];
  locale: string;
}): string {
  const lang = opts.locale.startsWith('en') ? 'English (en-US)' : 'Simplified Chinese (zh-CN)';
  const parts: string[] = [`Target email language: ${lang}.`];
  if (opts.subject.trim()) parts.push(`Current email subject: ${opts.subject.trim()}`);
  if (opts.includeQr) parts.push('Requirement: include a clean centered QR verification section containing {{.QRCode}}.');
  if (opts.includePayload) {
    parts.push('Requirement: include an encrypted attachment notice block displaying {{.AttachmentName}} and its per-target ZIP extraction password {{.AttachmentPassword}}.');
  }

  if (opts.mode === 'fix') {
    parts.push('\nTASK: Fix ALL anti-spam, deliverability, and PHISHGUARD placeholder issues in the current email HTML while preserving the core pretext and intent. Replace any invalid placeholder like {{.URL}} with {{.ClickURL}}, remove <form>/<script>/hidden CSS, soften spam trigger wording, and ensure sufficient authentic business text.');
    if (opts.spamIssues.length > 0) {
      parts.push('Detected spam/deliverability issues to fix:');
      for (const iss of opts.spamIssues) {
        parts.push(`- [${iss.code}] ${iss.message}${iss.hint ? ` (${iss.hint})` : ''}`);
      }
    }
    if (opts.prompt.trim()) parts.push(`Additional instructions: ${opts.prompt.trim()}`);
    parts.push(`\nCurrent HTML:\n${opts.htmlBody}`);
    return parts.join('\n');
  }

  if (opts.mode === 'polish') {
    parts.push('\nTASK: Upgrade the visual layout, typography hierarchy, email-client compatibility (600px table + inline CSS), and natural corporate tone of the current email HTML while keeping ALL PHISHGUARD template placeholders intact and minimizing spam risk.');
    if (opts.prompt.trim()) parts.push(`Style / copy direction: ${opts.prompt.trim()}`);
    parts.push(`\nCurrent HTML:\n${opts.htmlBody}`);
    return parts.join('\n');
  }

  if (opts.mode === 'refine') {
    parts.push('\nTASK: Revise the current email HTML according to the user instructions while keeping full email-client compatibility and valid PHISHGUARD template placeholders.');
    parts.push(`User instructions: ${opts.prompt.trim()}`);
    parts.push(`\nCurrent HTML:\n${opts.htmlBody}`);
    return parts.join('\n');
  }

  parts.push('\nTASK: Design and author a realistic, high-deliverability internal drill HTML email from scratch for this brief:');
  parts.push(opts.prompt.trim());
  return parts.join('\n');
}

export interface TemplateAiStudioBarProps {
  subject: string;
  htmlBody: string;
  textBody: string;
  onApplyHtml: (nextHtml: string) => void;
  onExtractPlainText: () => void;
  onCandidateChange: (candidateHtml: string | null) => void;
}

export function TemplateAiStudioBar({
  subject,
  htmlBody,
  textBody,
  onApplyHtml,
  onExtractPlainText,
  onCandidateChange,
}: TemplateAiStudioBarProps) {
  const { t, locale } = useT();
  const [aiOpen, setAiOpen] = useState(false);
  const [issuesOpen, setIssuesOpen] = useState(false);
  const [mode, setMode] = useState<EmailAiMode>('generate');
  const [prompt, setPrompt] = useState('');
  const [includeQr, setIncludeQr] = useState(false);
  const [includePayload, setIncludePayload] = useState(false);
  const [configId, setConfigId] = useState('');
  const [model, setModel] = useState('');
  const [streaming, setStreaming] = useState(false);
  const [staged, setStaged] = useState<{ html: string; stopped: boolean } | null>(null);
  const [prevHtml, setPrevHtml] = useState<string | null>(null);

  const abortRef = useRef<AbortController | null>(null);
  const stagedAccRef = useRef('');
  const onCandidateChangeRef = useRef(onCandidateChange);
  useEffect(() => { onCandidateChangeRef.current = onCandidateChange; }, [onCandidateChange]);

  useEffect(() => () => {
    abortRef.current?.abort();
    onCandidateChangeRef.current(null);
  }, []);

  const { options: llmConfigOptions } = useLlmConfigOptions(aiOpen);

  const effectiveHtml = staged?.html ?? htmlBody;
  const currentSig = useMemo(() => JSON.stringify([subject, effectiveHtml, textBody]), [subject, effectiveHtml, textBody]);
  const [checkedSig, setCheckedSig] = useState<string | null>(null);

  const checkMutation = useMutation({
    mutationFn: async (vars: { subject: string; htmlBody: string; textBody: string; sig: string }) => {
      const res = await spamCheckEmailTemplate({ subject: vars.subject, html_body: vars.htmlBody, text_body: vars.textBody });
      return { res, sig: vars.sig };
    },
    onSuccess: ({ res, sig }) => {
      setCheckedSig(sig);
      if (res.issues.length > 0) setIssuesOpen(true);
    },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const spamData = checkMutation.data?.res;
  const spamMeta = spamData ? LEVEL_META[spamData.level] : null;
  const isStale = Boolean(spamData && checkedSig !== null && checkedSig !== currentSig);
  const spamIssues = spamData?.issues ?? [];

  const runStream = async (overrideMode?: EmailAiMode, overridePrompt?: string) => {
    if (streaming) return;
    const activeMode = overrideMode ?? mode;
    const activePrompt = (overridePrompt ?? prompt).trim();
    if ((activeMode === 'generate' || activeMode === 'refine') && !activePrompt) return;
    if ((activeMode === 'refine' || activeMode === 'polish' || activeMode === 'fix') && !htmlBody.trim()) {
      toast.info(t('templates.ai.needCurrentHtml'));
      return;
    }

    abortRef.current?.abort();
    const ctrl = new AbortController();
    abortRef.current = ctrl;
    stagedAccRef.current = '';
    setStaged({ html: '', stopped: false });
    onCandidateChangeRef.current('');
    setStreaming(true);

    try {
      const userPrompt = buildEmailAiUserPrompt({
        mode: activeMode,
        prompt: activePrompt,
        subject,
        htmlBody,
        includeQr,
        includePayload,
        spamIssues,
        locale,
      });
      const stream = generateLlmContentStream(userPrompt, ctrl.signal, {
        config_id: configId || undefined,
        model: model.trim() || undefined,
        system_prompt: EMAIL_AI_SYSTEM_PROMPT,
        max_tokens: 4096,
      });
      const acc = await consumeThrottledStream(stream, {
        isActive: () => abortRef.current === ctrl && !ctrl.signal.aborted,
        onFlush: raw => {
          stagedAccRef.current = raw;
          const cleaned = stripHtmlCodeFence(raw);
          setStaged({ html: cleaned, stopped: false });
          onCandidateChangeRef.current(cleaned);
        },
      });
      if (abortRef.current === ctrl && !ctrl.signal.aborted) {
        const cleaned = stripHtmlCodeFence(acc);
        if (cleaned.trim()) {
          stagedAccRef.current = cleaned;
          setStaged({ html: cleaned, stopped: false });
          onCandidateChangeRef.current(cleaned);
          toast.success(t('templates.aiGenerated'));
        } else {
          setStaged(null);
          onCandidateChangeRef.current(null);
        }
      }
    } catch (err) {
      if ((err as { name?: string })?.name !== 'AbortError' && abortRef.current === ctrl) {
        toast.error(getErrorMessage(err));
        const partial = stripHtmlCodeFence(stagedAccRef.current);
        if (partial.trim()) {
          setStaged({ html: partial, stopped: true });
          onCandidateChangeRef.current(partial);
        } else {
          setStaged(null);
          onCandidateChangeRef.current(null);
        }
      }
    } finally {
      if (abortRef.current === ctrl) {
        abortRef.current = null;
        setStreaming(false);
      }
    }
  };

  const handleStopStream = () => {
    abortRef.current?.abort();
    abortRef.current = null;
    setStreaming(false);
    const partial = stripHtmlCodeFence(stagedAccRef.current);
    if (partial.trim()) {
      setStaged({ html: partial, stopped: true });
      onCandidateChangeRef.current(partial);
    } else {
      setStaged(null);
      onCandidateChangeRef.current(null);
    }
    toast.info(t('templates.aiStoppedToast'));
  };

  const handleAcceptCandidate = () => {
    if (!staged) return;
    setPrevHtml(htmlBody);
    onApplyHtml(staged.html);
    stagedAccRef.current = '';
    setStaged(null);
    onCandidateChangeRef.current(null);
  };

  const handleDiscardCandidate = () => {
    stagedAccRef.current = '';
    setStaged(null);
    onCandidateChangeRef.current(null);
  };

  const canRun = !streaming && (
    mode === 'polish' || mode === 'fix'
      ? Boolean(htmlBody.trim())
      : Boolean(prompt.trim())
  );

  return (
    <div className="space-y-2.5">
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface px-3.5 py-2.5 shadow-2xs">
        <div className="flex flex-wrap items-center gap-2">
          <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-brand" />
          {spamData && spamMeta ? (
            <>
              <Badge size="sm" tone={spamMeta.tone} className={cn('tnum', isStale && 'opacity-65')}>
                {t('templates.spam.score', { score: spamData.score, max: spamData.max_score })} · {t(spamMeta.label)}
              </Badge>
              {isStale && <Badge size="sm" tone="warning">{t('templates.spam.staleHint')}</Badge>}
              {spamIssues.length === 0 ? (
                <span className="inline-flex items-center gap-1 text-xs text-success-ink">
                  <CheckCircle2 className="h-3.5 w-3.5 shrink-0" />
                  {t('templates.spam.clean')}
                </span>
              ) : (
                <button
                  type="button"
                  onClick={() => setIssuesOpen(v => !v)}
                  className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-medium text-ink-secondary transition-colors hover:bg-surface-muted hover:text-ink"
                >
                  <AlertTriangle className="h-3.5 w-3.5 text-warning" />
                  <span>{t('templates.spam.issueSummary', { count: spamIssues.length })}</span>
                  {issuesOpen ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
                </button>
              )}
            </>
          ) : (
            <span className="text-xs font-medium text-ink-secondary">{t('templates.spam.title')}</span>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <Button
            size="xs"
            variant="secondary"
            loading={checkMutation.isPending}
            onClick={() => checkMutation.mutate({ subject, htmlBody: effectiveHtml, textBody, sig: currentSig })}
          >
            <ShieldAlert className="h-3 w-3" />{t('templates.spam.action')}
          </Button>
          {spamIssues.length > 0 && htmlBody.trim() && (
            <Button
              size="xs"
              variant="secondary"
              disabled={streaming}
              onClick={() => { setAiOpen(true); setMode('fix'); void runStream('fix', ''); }}
            >
              <Wrench className="h-3 w-3" />{t('templates.ai.fixAllBtn')}
            </Button>
          )}
          <Button
            size="xs"
            variant={aiOpen ? 'primary' : 'secondary'}
            onClick={() => setAiOpen(v => !v)}
          >
            <Sparkles className="h-3 w-3" />
            {t('templates.ai.studioToggle')}
            {aiOpen ? <ChevronUp className="h-3 w-3" /> : <ChevronDown className="h-3 w-3" />}
          </Button>
        </div>
      </div>

      {issuesOpen && spamData && spamMeta && spamIssues.length > 0 && (
        <div className={cn('space-y-2 rounded-xl border border-border bg-surface p-3 shadow-2xs transition-opacity', isStale && 'opacity-65')}>
          <div className="h-1.5 overflow-hidden rounded-full bg-surface-muted">
            <div className={`h-full ${spamMeta.bar}`} style={{ width: `${Math.min(100, Math.round((spamData.score / Math.max(1, spamData.max_score)) * 100))}%` }} />
          </div>
          <ul className="divide-y divide-border/70">
            {spamIssues.map(issue => (
              <li key={issue.code} className="flex flex-wrap items-start justify-between gap-2 py-2 first:pt-0 last:pb-0">
                <div className="min-w-0 flex-1 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-1.5 text-xs">
                    <Badge size="sm" tone={SEV_TONE[issue.severity]}>+{issue.points}</Badge>
                    <span className="font-medium text-ink">{issue.message}</span>
                    <span className="font-mono text-[10px] text-ink-muted">{issue.code}</span>
                  </div>
                  {issue.hint && <p className="text-[11px] text-ink-muted">{issue.hint}</p>}
                </div>
                {issue.code === 'missing_text_part' && htmlBody.trim() && (
                  <Button size="xs" variant="ghost" onClick={onExtractPlainText}>
                    <FileText className="h-3 w-3" />{t('templates.extractTextFromHtml')}
                  </Button>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}

      {aiOpen && (
        <div className="space-y-3 rounded-xl border border-brand-border/60 bg-brand-soft/30 p-3.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Segmented<EmailAiMode>
              size="sm"
              value={mode}
              onChange={setMode}
              options={[
                { value: 'generate', label: t('templates.ai.mode.generate') },
                { value: 'refine', label: t('templates.ai.mode.refine') },
                { value: 'polish', label: t('templates.ai.mode.polish') },
                { value: 'fix', label: spamIssues.length > 0 ? `${t('templates.ai.mode.fix')} (${spamIssues.length})` : t('templates.ai.mode.fix') },
              ]}
            />
            {(mode === 'generate' || mode === 'refine') && (
              <div className="flex flex-wrap items-center gap-1.5">
                <button
                  type="button"
                  aria-pressed={includeQr}
                  onClick={() => setIncludeQr(v => !v)}
                  className={cn(
                    'inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[11px] font-medium transition-colors',
                    includeQr
                      ? 'border-brand bg-brand-soft text-brand-ink'
                      : 'border-border bg-surface text-ink-secondary hover:border-brand-border hover:text-brand-ink',
                  )}
                >
                  <QrCode className="h-3 w-3" />
                  {t('templates.ai.optIncludeQr')}
                </button>
                <button
                  type="button"
                  aria-pressed={includePayload}
                  onClick={() => setIncludePayload(v => !v)}
                  className={cn(
                    'inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[11px] font-medium transition-colors',
                    includePayload
                      ? 'border-brand bg-brand-soft text-brand-ink'
                      : 'border-border bg-surface text-ink-secondary hover:border-brand-border hover:text-brand-ink',
                  )}
                >
                  <Paperclip className="h-3 w-3" />
                  {t('templates.ai.optIncludePayload')}
                </button>
              </div>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <Input
              value={prompt}
              onChange={e => setPrompt(e.target.value)}
              onKeyDown={e => { if (e.key === 'Enter' && canRun) { e.preventDefault(); void runStream(); } }}
              placeholder={
                mode === 'polish' ? t('templates.ai.promptPlaceholderPolish')
                  : mode === 'fix' ? t('templates.ai.promptPlaceholderFix')
                    : mode === 'refine' ? t('templates.ai.promptPlaceholderRefine')
                      : t('templates.aiPromptPlaceholder')
              }
              className="h-8 min-w-[220px] flex-1 bg-surface text-xs"
            />
            {streaming ? (
              <Button size="sm" variant="dangerOutline" onClick={handleStopStream}>
                <Square className="h-3 w-3 fill-current" />{t('templates.aiStop')}
              </Button>
            ) : (
              <Button size="sm" variant="primary" disabled={!canRun} onClick={() => void runStream()}>
                {mode === 'polish' ? <Wand2 className="h-3.5 w-3.5" /> : mode === 'fix' ? <Wrench className="h-3.5 w-3.5" /> : <Sparkles className="h-3.5 w-3.5" />}
                {mode === 'polish' ? t('templates.ai.runPolish') : mode === 'fix' ? t('templates.ai.runFix') : t('templates.aiGenerate')}
              </Button>
            )}
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-[11px] text-ink-muted">{t('templates.ai.quickPromptsLabel')}:</span>
              {QUICK_PROMPTS.map(item => {
                const text = t(item.key);
                return (
                  <button
                    key={item.key}
                    type="button"
                    onClick={() => {
                      setPrompt(text);
                      if (item.qr !== undefined) setIncludeQr(item.qr);
                      if (item.payload !== undefined) setIncludePayload(item.payload);
                    }}
                    className="rounded-md border border-border bg-surface px-2 py-0.5 text-[11px] text-ink-secondary transition-colors hover:border-brand-border hover:text-brand-ink"
                  >
                    {text}
                  </button>
                );
              })}
            </div>
            {llmConfigOptions.length > 0 && (
              <div className="flex flex-wrap items-center gap-2">
                <Select
                  size="sm"
                  value={configId}
                  onValueChange={setConfigId}
                  allowEmpty
                  emptyLabel={t('llm.overrideConfigDefault')}
                  className="w-44 bg-surface"
                  options={llmConfigOptions}
                />
                <Input
                  value={model}
                  onChange={e => setModel(e.target.value)}
                  placeholder={t('llm.overrideModelPlaceholder')}
                  className="h-8 w-40 bg-surface font-mono text-xs"
                />
              </div>
            )}
          </div>

          {prevHtml !== null && !streaming && staged === null && (
            <div className="flex items-center justify-between gap-2 border-t border-brand-border/40 pt-2 text-xs text-ink-secondary">
              <span>{t('templates.aiReplacedHint')}</span>
              <Button size="xs" variant="ghost" onClick={() => { onApplyHtml(prevHtml); setPrevHtml(null); }}>
                <Undo2 className="h-3 w-3" />{t('templates.aiUndo')}
              </Button>
            </div>
          )}
        </div>
      )}

      {(streaming || staged !== null) && (
        <div
          role="status"
          aria-live="polite"
          className={cn(
            'flex flex-wrap items-center justify-between gap-2.5 rounded-xl border px-3.5 py-2.5 text-xs shadow-2xs',
            streaming
              ? 'border-brand-border bg-brand-soft/45 text-brand-ink'
              : staged?.stopped
                ? 'border-warning-border bg-warning-soft/55 text-warning-ink'
                : 'border-success-border bg-success-soft/55 text-success-ink',
          )}
        >
          <div className="flex min-w-0 items-center gap-2">
            {streaming ? (
              <Sparkles className="h-3.5 w-3.5 shrink-0 animate-pulse text-brand" aria-hidden />
            ) : staged?.stopped ? (
              <AlertTriangle className="h-3.5 w-3.5 shrink-0 text-warning" aria-hidden />
            ) : (
              <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-success" aria-hidden />
            )}
            <span className="font-medium">
              {streaming
                ? t('templates.ai.streamingPreviewBanner')
                : staged?.stopped
                  ? t('templates.ai.stagedStoppedBanner')
                  : t('templates.ai.stagedReadyBanner')}
            </span>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            {streaming ? (
              <Button size="xs" variant="dangerOutline" onClick={handleStopStream}>
                <Square className="h-3 w-3 fill-current" />{t('templates.aiStop')}
              </Button>
            ) : (
              <>
                <Button size="xs" variant="secondary" onClick={handleDiscardCandidate}>
                  <X className="h-3 w-3" />{t('templates.ai.discardCandidate')}
                </Button>
                <Button size="xs" variant="primary" disabled={!staged?.html.trim()} onClick={handleAcceptCandidate}>
                  <Check className="h-3 w-3" />{t('templates.ai.acceptCandidate')}
                </Button>
              </>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
