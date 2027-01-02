import { useEffect, useMemo, useRef, useState } from 'react';
import { Paperclip, QrCode, Sparkles, Square, Wand2, Wrench } from 'lucide-react';
import { toast } from 'sonner';
import type { SpamCheckResponse } from '@/api/content';
import { generateLlmContentStream } from '@/api/system';
import { Badge, Button, Segmented, Textarea } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { useAiHtmlStream } from '@/lib/useAiHtmlStream';
import { AiQuickPromptChips, AiStagedCandidateBanner, AiUndoStrip } from './AiStudio';
import { useGlobalAi, type EmailAiContextData, type EmailAiMode } from './globalAiStore';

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

interface TurnEntry {
  id: number;
  mode: EmailAiMode;
  prompt: string;
}

export function GlobalAiEmailView({ ctx }: { ctx: EmailAiContextData }) {
  const { t, locale } = useT();
  const { llmPref, intent, consumeIntent } = useGlobalAi();
  const [mode, setMode] = useState<EmailAiMode>('generate');
  const [prompt, setPrompt] = useState('');
  const [includeQr, setIncludeQr] = useState(false);
  const [includePayload, setIncludePayload] = useState(false);
  const [turns, setTurns] = useState<TurnEntry[]>([]);
  const seqRef = useRef(0);

  const ai = useAiHtmlStream({
    currentHtml: ctx.htmlBody,
    onApplyHtml: ctx.onApplyHtml,
    onCandidateChange: ctx.onCandidateChange,
    successToast: t('templates.aiGenerated'),
    stoppedToast: t('templates.aiStoppedToast'),
  });
  const { streaming, staged, prevHtml } = ai;

  const runStream = async (overrideMode?: EmailAiMode, overridePrompt?: string) => {
    if (streaming) return;
    const activeMode = overrideMode ?? mode;
    const activePrompt = (overridePrompt ?? prompt).trim();
    if ((activeMode === 'generate' || activeMode === 'refine') && !activePrompt) return;
    if ((activeMode === 'refine' || activeMode === 'polish' || activeMode === 'fix') && !ctx.htmlBody.trim()) {
      toast.info(t('templates.ai.needCurrentHtml'));
      return;
    }

    seqRef.current += 1;
    const label = activePrompt || t(`templates.ai.mode.${activeMode}`);
    setTurns(prev => [...prev.slice(-7), { id: seqRef.current, mode: activeMode, prompt: label }]);

    const userPrompt = buildEmailAiUserPrompt({
      mode: activeMode,
      prompt: activePrompt,
      subject: ctx.subject,
      htmlBody: ctx.htmlBody,
      includeQr,
      includePayload,
      spamIssues: ctx.spamIssues,
      locale,
    });
    await ai.start(signal => generateLlmContentStream(userPrompt, signal, {
      config_id: llmPref.configId || undefined,
      model: llmPref.model.trim() || undefined,
      system_prompt: EMAIL_AI_SYSTEM_PROMPT,
      max_tokens: 4096,
    }));
  };

  const runStreamRef = useRef(runStream);
  useEffect(() => { runStreamRef.current = runStream; });

  useEffect(() => {
    if (!intent) return;
    if (intent.mode) setMode(intent.mode);
    const shouldRun = Boolean(intent.autoRun);
    const targetMode = intent.mode;
    consumeIntent(intent.seq);
    if (shouldRun && targetMode) {
      void runStreamRef.current(targetMode, '');
    }
  }, [intent, consumeIntent]);

  const handleAccept = () => {
    ai.accept();
    setMode('refine');
    setPrompt('');
  };

  const canRun = !streaming && (
    mode === 'polish' || mode === 'fix'
      ? Boolean(ctx.htmlBody.trim())
      : Boolean(prompt.trim())
  );

  const quickPromptItems = useMemo(
    () => QUICK_PROMPTS.map(item => {
      const label = t(item.key);
      return {
        id: item.key,
        label,
        onSelect: () => {
          setPrompt(label);
          if (item.qr !== undefined) setIncludeQr(item.qr);
          if (item.payload !== undefined) setIncludePayload(item.payload);
        },
      };
    }),
    [t],
  );

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="min-h-0 flex-1 space-y-3 overflow-y-auto overscroll-contain p-4">
        <Segmented<EmailAiMode>
          size="sm"
          value={mode}
          onChange={setMode}
          className="w-full justify-between"
          options={[
            { value: 'generate', label: t('templates.ai.mode.generate') },
            { value: 'refine', label: t('templates.ai.mode.refine') },
            { value: 'polish', label: t('templates.ai.mode.polish') },
            { value: 'fix', label: ctx.spamIssues.length > 0 ? `${t('templates.ai.mode.fix')} (${ctx.spamIssues.length})` : t('templates.ai.mode.fix') },
          ]}
        />

        {(mode === 'generate' || mode === 'refine') && (
          <div className="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              aria-pressed={includeQr}
              onClick={() => setIncludeQr(v => !v)}
              className={cn(
                'inline-flex items-center gap-1 rounded-md border px-2 py-1 text-[11px] font-medium transition-colors',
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
                'inline-flex items-center gap-1 rounded-md border px-2 py-1 text-[11px] font-medium transition-colors',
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

        <AiStagedCandidateBanner
          streaming={streaming}
          staged={staged}
          streamingText={t('templates.ai.streamingPreviewBanner')}
          readyText={t('templates.ai.stagedReadyBanner')}
          stoppedText={t('templates.ai.stagedStoppedBanner')}
          stopLabel={t('templates.aiStop')}
          acceptLabel={t('templates.ai.acceptCandidate')}
          discardLabel={t('templates.ai.discardCandidate')}
          onStop={ai.stop}
          onAccept={handleAccept}
          onDiscard={ai.discard}
        />

        {prevHtml !== null && !streaming && staged === null && (
          <AiUndoStrip hint={t('templates.aiReplacedHint')} undoLabel={t('templates.aiUndo')} onUndo={ai.undo} />
        )}

        {turns.length > 0 && (
          <div className="space-y-1.5">
            <div className="text-[11px] font-medium text-ink-muted">{t('ai.global.recentTurns')}</div>
            <div className="space-y-1.5">
              {turns.map(item => (
                <div key={item.id} className="rounded-lg border border-border bg-surface-muted/35 px-2.5 py-2 text-xs">
                  <div className="flex items-center gap-1.5">
                    <Badge size="sm" tone="brand">{t(`templates.ai.mode.${item.mode}`)}</Badge>
                    <span className="min-w-0 flex-1 truncate text-ink">{item.prompt}</span>
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}

        <AiQuickPromptChips
          variant="compact"
          label={t('templates.ai.quickPromptsLabel')}
          items={quickPromptItems}
          disabled={streaming}
        />
      </div>

      <div className="shrink-0 space-y-2 border-t border-border bg-surface-muted/30 p-3.5">
        <Textarea
          rows={3}
          value={prompt}
          disabled={streaming}
          onChange={e => setPrompt(e.target.value)}
          onKeyDown={e => {
            if ((e.ctrlKey || e.metaKey || !e.shiftKey) && e.key === 'Enter' && canRun) {
              e.preventDefault();
              void runStream();
            }
          }}
          placeholder={
            mode === 'polish' ? t('templates.ai.promptPlaceholderPolish')
              : mode === 'fix' ? t('templates.ai.promptPlaceholderFix')
                : mode === 'refine' ? t('templates.ai.promptPlaceholderRefine')
                  : t('templates.aiPromptPlaceholder')
          }
          className="bg-surface text-xs"
        />
        <div className="flex items-center justify-between gap-2">
          <span className="text-[11px] text-ink-muted">{t('ai.global.liveProjectHint')}</span>
          {streaming ? (
            <Button size="sm" variant="dangerOutline" onClick={ai.stop}>
              <Square className="h-3 w-3 fill-current" />{t('templates.aiStop')}
            </Button>
          ) : (
            <Button size="sm" variant="primary" disabled={!canRun} onClick={() => void runStream()}>
              {mode === 'polish' ? <Wand2 className="h-3.5 w-3.5" /> : mode === 'fix' ? <Wrench className="h-3.5 w-3.5" /> : <Sparkles className="h-3.5 w-3.5" />}
              {mode === 'polish' ? t('templates.ai.runPolish') : mode === 'fix' ? t('templates.ai.runFix') : t('templates.aiGenerate')}
            </Button>
          )}
        </div>
      </div>
    </div>
  );
}
