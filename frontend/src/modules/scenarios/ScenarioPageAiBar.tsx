import { useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle, Check, CheckCircle2, ChevronDown, ChevronUp, ShieldCheck, Sparkles, Square, Undo2, Wand2, Wrench, X,
} from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import {
  generateScenarioPageAiStream, type ScenarioAISiblingPage, type ScenarioAiStylePreset, type ScenarioPageAiMode,
} from '@/api/content';
import { Badge, Button, Input, Segmented, Select } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { consumeThrottledStream } from '@/lib/sseStream';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { useLlmConfigOptions } from '@/lib/useLlmConfigOptions';
import { AiStylePresetPicker } from './AiStylePresetPicker';
import {
  analyzePageQuality, applyQuickFixErrorSlot, applyQuickFixViewport, stripHtmlCodeFence,
  type ClientPageQualityIssue, type PageQualityIssueCode,
} from './pageQuality';

const QUICK_PROMPTS_BY_TYPE: Record<string, ReadonlyArray<TranslationKey>> = {
  form: [
    'scenarios.ai.quickPrompt.formVerify',
    'scenarios.ai.quickPrompt.formOtp',
    'scenarios.ai.quickPrompt.formPolicyAck',
  ],
  static: [
    'scenarios.ai.quickPrompt.staticAwareness',
    'scenarios.ai.quickPrompt.staticBulletin',
  ],
  delay: [
    'scenarios.ai.quickPrompt.delayCheck',
  ],
};

const ISSUE_TITLE_KEY: Record<PageQualityIssueCode, TranslationKey> = {
  empty_html: 'scenarios.quality.issue.empty_html',
  truncated_html: 'scenarios.quality.issue.truncated_html',
  missing_viewport: 'scenarios.quality.issue.missing_viewport',
  external_asset_dependency: 'scenarios.quality.issue.external_asset_dependency',
  unknown_template_var: 'scenarios.quality.issue.unknown_template_var',
  form_missing_tag: 'scenarios.quality.issue.form_missing_tag',
  form_external_action: 'scenarios.quality.issue.form_external_action',
  form_submit_hijack: 'scenarios.quality.issue.form_submit_hijack',
  form_input_missing_name: 'scenarios.quality.issue.form_input_missing_name',
  form_missing_submit_btn: 'scenarios.quality.issue.form_missing_submit_btn',
  retry_missing_error_slot: 'scenarios.quality.issue.retry_missing_error_slot',
  delay_missing_countdown: 'scenarios.quality.issue.delay_missing_countdown',
  missing_action_trigger: 'scenarios.quality.issue.missing_action_trigger',
  slop_transition_all: 'scenarios.quality.issue.slop_transition_all',
  slop_emoji_ui: 'scenarios.quality.issue.slop_emoji_ui',
  slop_gradient_blur: 'scenarios.quality.issue.slop_gradient_blur',
  missing_focus_visible: 'scenarios.quality.issue.missing_focus_visible',
};

const ISSUE_HINT_KEY: Record<PageQualityIssueCode, TranslationKey> = {
  empty_html: 'scenarios.quality.hint.empty_html',
  truncated_html: 'scenarios.quality.hint.truncated_html',
  missing_viewport: 'scenarios.quality.hint.missing_viewport',
  external_asset_dependency: 'scenarios.quality.hint.external_asset_dependency',
  unknown_template_var: 'scenarios.quality.hint.unknown_template_var',
  form_missing_tag: 'scenarios.quality.hint.form_missing_tag',
  form_external_action: 'scenarios.quality.hint.form_external_action',
  form_submit_hijack: 'scenarios.quality.hint.form_submit_hijack',
  form_input_missing_name: 'scenarios.quality.hint.form_input_missing_name',
  form_missing_submit_btn: 'scenarios.quality.hint.form_missing_submit_btn',
  retry_missing_error_slot: 'scenarios.quality.hint.retry_missing_error_slot',
  delay_missing_countdown: 'scenarios.quality.hint.delay_missing_countdown',
  missing_action_trigger: 'scenarios.quality.hint.missing_action_trigger',
  slop_transition_all: 'scenarios.quality.hint.slop_transition_all',
  slop_emoji_ui: 'scenarios.quality.hint.slop_emoji_ui',
  slop_gradient_blur: 'scenarios.quality.hint.slop_gradient_blur',
  missing_focus_visible: 'scenarios.quality.hint.missing_focus_visible',
};

export interface ScenarioPageAiBarProps {
  htmlContent: string;
  pageType: string;
  pageTitle: string;
  pagePath: string;
  submitPolicy: string;
  hasInlineFeedback: boolean;
  expectedActions: string[];
  scenarioName: string;
  themeCss: string;
  siblingPages: ScenarioAISiblingPage[];
  disabled: boolean;
  onApplyHtml: (nextHtml: string) => void;
  onCandidateChange?: (candidateHtml: string | null) => void;
}

export function ScenarioPageAiBar({
  htmlContent, pageType, pageTitle, pagePath, submitPolicy, hasInlineFeedback,
  expectedActions, scenarioName, themeCss, siblingPages, disabled, onApplyHtml, onCandidateChange,
}: ScenarioPageAiBarProps) {
  const { t, locale } = useT();
  const [aiOpen, setAiOpen] = useState(false);
  const [issuesOpen, setIssuesOpen] = useState(false);
  const [mode, setMode] = useState<ScenarioPageAiMode>('generate');
  const [stylePreset, setStylePreset] = useState<ScenarioAiStylePreset>(
    pageType === 'static' ? 'awareness_debrief' : 'corporate_portal',
  );
  const [prompt, setPrompt] = useState('');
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
    onCandidateChangeRef.current?.(null);
  }, []);

  const { options: llmConfigOptions } = useLlmConfigOptions(aiOpen);

  const effectiveHtml = staged?.html ?? htmlContent;
  const debouncedQualityHtml = useDebouncedValue(effectiveHtml, 250);
  const quality = useMemo(
    () => analyzePageQuality({ pageType, htmlContent: debouncedQualityHtml, submitPolicy, hasInlineFeedback, expectedActions }),
    [pageType, debouncedQualityHtml, submitPolicy, hasInlineFeedback, expectedActions],
  );

  const scoreTone: 'success' | 'warning' | 'danger' =
    quality.score >= 85 && quality.errorCount === 0 ? 'success' : quality.score >= 60 ? 'warning' : 'danger';

  const quickPrompts = QUICK_PROMPTS_BY_TYPE[pageType] ?? QUICK_PROMPTS_BY_TYPE.form!;

  const describeIssue = (iss: ClientPageQualityIssue) => t(ISSUE_TITLE_KEY[iss.code], iss.params);

  const runStream = async (overrideMode?: ScenarioPageAiMode, overridePrompt?: string) => {
    if (disabled || streaming) return;
    const activeMode = overrideMode ?? mode;
    const activePrompt = (overridePrompt ?? prompt).trim();
    if ((activeMode === 'generate' || activeMode === 'refine') && !activePrompt) return;
    if ((activeMode === 'refine' || activeMode === 'polish' || activeMode === 'fix') && !htmlContent.trim()) {
      toast.info(t('scenarios.ai.needCurrentHtml'));
      return;
    }

    abortRef.current?.abort();
    const ctrl = new AbortController();
    abortRef.current = ctrl;
    stagedAccRef.current = '';
    setStaged({ html: '', stopped: false });
    onCandidateChangeRef.current?.('');
    setStreaming(true);
    try {
      const stream = generateScenarioPageAiStream({
        prompt: activePrompt,
        mode: activeMode,
        page_type: pageType,
        page_title: pageTitle,
        page_path: pagePath,
        submit_policy: submitPolicy,
        style_preset: stylePreset,
        language: locale,
        current_html: activeMode === 'generate' ? undefined : htmlContent,
        quality_issues: activeMode === 'fix' ? quality.issues.map(describeIssue) : undefined,
        scenario_name: scenarioName,
        theme_css: themeCss,
        sibling_pages: siblingPages,
        config_id: configId || undefined,
        model: model.trim() || undefined,
      }, ctrl.signal);
      const acc = await consumeThrottledStream(stream, {
        isActive: () => abortRef.current === ctrl && !ctrl.signal.aborted,
        onFlush: raw => {
          stagedAccRef.current = raw;
          const cleaned = stripHtmlCodeFence(raw);
          setStaged({ html: cleaned, stopped: false });
          onCandidateChangeRef.current?.(cleaned);
        },
      });
      if (abortRef.current === ctrl && !ctrl.signal.aborted) {
        const cleaned = stripHtmlCodeFence(acc);
        if (cleaned.trim()) {
          stagedAccRef.current = cleaned;
          setStaged({ html: cleaned, stopped: false });
          onCandidateChangeRef.current?.(cleaned);
          toast.success(t('scenarios.ai.pageGeneratedToast'));
        } else {
          setStaged(null);
          onCandidateChangeRef.current?.(null);
        }
      }
    } catch (err) {
      if ((err as { name?: string })?.name !== 'AbortError' && abortRef.current === ctrl) {
        toast.error(getErrorMessage(err));
        const partial = stripHtmlCodeFence(stagedAccRef.current);
        if (partial.trim()) {
          setStaged({ html: partial, stopped: true });
          onCandidateChangeRef.current?.(partial);
        } else {
          setStaged(null);
          onCandidateChangeRef.current?.(null);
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
      onCandidateChangeRef.current?.(partial);
    } else {
      setStaged(null);
      onCandidateChangeRef.current?.(null);
    }
    toast.info(t('templates.aiStoppedToast'));
  };

  const handleAcceptCandidate = () => {
    if (!staged) return;
    setPrevHtml(htmlContent);
    onApplyHtml(staged.html);
    stagedAccRef.current = '';
    setStaged(null);
    onCandidateChangeRef.current?.(null);
  };

  const handleDiscardCandidate = () => {
    stagedAccRef.current = '';
    setStaged(null);
    onCandidateChangeRef.current?.(null);
  };

  const handleQuickFix = (code: PageQualityIssueCode) => {
    if (disabled || streaming || staged !== null) return;
    const next = code === 'missing_viewport'
      ? applyQuickFixViewport(htmlContent)
      : code === 'retry_missing_error_slot'
        ? applyQuickFixErrorSlot(htmlContent)
        : htmlContent;
    if (next !== htmlContent) {
      onApplyHtml(next);
      toast.success(t('scenarios.quality.quickFixedToast'));
    }
  };

  const canRun = !disabled && !streaming && (
    mode === 'polish' || mode === 'fix'
      ? Boolean(htmlContent.trim())
      : Boolean(prompt.trim())
  );

  return (
    <div className="mb-4 space-y-2.5">
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface px-3.5 py-2.5 shadow-2xs">
        <div className="flex flex-wrap items-center gap-2">
          <Badge tone={scoreTone} size="sm" className="tnum">
            {quality.issues.length === 0 ? <CheckCircle2 className="h-3 w-3" /> : <ShieldCheck className="h-3 w-3" />}
            {t('scenarios.quality.scoreLabel', { score: quality.score })}
          </Badge>
          {quality.issues.length === 0 ? (
            <span className="text-xs text-ink-muted">{t('scenarios.quality.allPassed')}</span>
          ) : (
            <button
              type="button"
              onClick={() => setIssuesOpen(v => !v)}
              className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-medium text-ink-secondary transition-colors hover:bg-surface-muted hover:text-ink"
            >
              <AlertTriangle className="h-3.5 w-3.5 text-warning" />
              <span>{t('scenarios.quality.issueSummary', { count: quality.issues.length })}</span>
              {issuesOpen ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
            </button>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          {quality.issues.length > 0 && !disabled && (
            <Button
              size="xs"
              variant="secondary"
              disabled={streaming || !htmlContent.trim()}
              onClick={() => { setAiOpen(true); setMode('fix'); void runStream('fix', ''); }}
            >
              <Wrench className="h-3 w-3" />{t('scenarios.quality.aiFixAll')}
            </Button>
          )}
          <Button
            size="xs"
            variant={aiOpen ? 'primary' : 'secondary'}
            disabled={disabled}
            onClick={() => setAiOpen(v => !v)}
          >
            <Sparkles className="h-3 w-3" />
            {t('scenarios.ai.pageStudioToggle')}
            {aiOpen ? <ChevronUp className="h-3 w-3" /> : <ChevronDown className="h-3 w-3" />}
          </Button>
        </div>
      </div>

      {issuesOpen && quality.issues.length > 0 && (
        <div className="rounded-xl border border-border bg-surface p-3 shadow-2xs">
          <ul className="divide-y divide-border/70">
            {quality.issues.map((iss, idx) => (
              <li key={`${iss.code}-${idx}`} className="flex flex-wrap items-start justify-between gap-2 py-2 first:pt-0 last:pb-0">
                <div className="min-w-0 flex-1 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-1.5 text-xs font-medium text-ink">
                    <Badge size="sm" tone={iss.severity === 'error' ? 'danger' : iss.severity === 'warning' ? 'warning' : 'info'}>
                      {iss.severity === 'error' ? t('scenarios.quality.severity.error') : iss.severity === 'warning' ? t('scenarios.quality.severity.warning') : t('scenarios.quality.severity.info')}
                    </Badge>
                    <span>{describeIssue(iss)}</span>
                  </div>
                  <p className="text-[11px] leading-relaxed text-ink-muted">{t(ISSUE_HINT_KEY[iss.code])}</p>
                </div>
                {iss.quickFixable && !disabled && (
                  <Button size="xs" variant="ghost" onClick={() => handleQuickFix(iss.code)}>
                    <Wand2 className="h-3 w-3" />{t('scenarios.quality.quickFix')}
                  </Button>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}

      {aiOpen && !disabled && (
        <div className="space-y-3 rounded-xl border border-brand-border/60 bg-brand-soft/30 p-3.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Segmented<ScenarioPageAiMode>
              size="sm"
              value={mode}
              onChange={setMode}
              options={[
                { value: 'generate', label: t('scenarios.ai.mode.generate') },
                { value: 'refine', label: t('scenarios.ai.mode.refine') },
                { value: 'polish', label: t('scenarios.ai.mode.polish') },
                { value: 'fix', label: quality.issues.length > 0 ? `${t('scenarios.ai.mode.fix')} (${quality.issues.length})` : t('scenarios.ai.mode.fix') },
              ]}
            />
            <span className="text-[11px] text-ink-muted">{t('scenarios.aiModal.styleLabel')}</span>
          </div>

          <AiStylePresetPicker value={stylePreset} onChange={setStylePreset} compact />

          <div className="flex flex-wrap items-center gap-2">
            <Input
              value={prompt}
              onChange={e => setPrompt(e.target.value)}
              onKeyDown={e => { if (e.key === 'Enter' && canRun) { e.preventDefault(); void runStream(); } }}
              placeholder={
                mode === 'polish' ? t('scenarios.ai.promptPlaceholderPolish')
                  : mode === 'fix' ? t('scenarios.ai.promptPlaceholderFix')
                    : mode === 'refine' ? t('scenarios.ai.promptPlaceholderRefine')
                      : t('scenarios.ai.promptPlaceholderGenerate')
              }
              className="h-8 min-w-[220px] flex-1 bg-surface text-xs"
            />
            {streaming ? (
              <Button size="sm" variant="dangerOutline" onClick={handleStopStream}>
                <Square className="h-3 w-3 fill-current" />{t('templates.aiStop')}
              </Button>
            ) : (
              <Button size="sm" variant="primary" disabled={!canRun} onClick={() => void runStream()}>
                <Sparkles className="h-3.5 w-3.5" />
                {mode === 'polish' ? t('scenarios.ai.runPolish') : mode === 'fix' ? t('scenarios.ai.runFix') : t('scenarios.ai.runGenerate')}
              </Button>
            )}
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-[11px] text-ink-muted">{t('scenarios.ai.quickPromptsLabel')}:</span>
              {quickPrompts.map(key => {
                const text = t(key);
                return (
                  <button
                    key={key}
                    type="button"
                    onClick={() => setPrompt(text)}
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
              <span>{t('scenarios.ai.replacedHint')}</span>
              <Button size="xs" variant="ghost" onClick={() => { onApplyHtml(prevHtml); setPrevHtml(null); }}>
                <Undo2 className="h-3 w-3" />{t('templates.aiUndo')}
              </Button>
            </div>
          )}
        </div>
      )}

      {(streaming || staged !== null) && !disabled && (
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
                ? t('scenarios.ai.streamingPreviewBanner')
                : staged?.stopped
                  ? t('scenarios.ai.stagedStoppedBanner')
                  : t('scenarios.ai.stagedReadyBanner')}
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
                  <X className="h-3 w-3" />{t('scenarios.ai.discardCandidate')}
                </Button>
                <Button size="xs" variant="primary" disabled={!staged?.html.trim()} onClick={handleAcceptCandidate}>
                  <Check className="h-3 w-3" />{t('scenarios.ai.acceptCandidate')}
                </Button>
              </>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
