import { useEffect, useMemo, useRef, useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import {
  ArrowLeft, ArrowRight, CheckCircle2, RefreshCw, ShieldCheck, Sparkles, Square, Wand2, Workflow,
} from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import {
  generateScenarioAi, importScenario, type ScenarioAIGeneratedResponse,
  type ScenarioAiStylePreset, type ScenarioImportRequest,
} from '@/api/content';
import {
  Alert, Badge, Button, Field, Input, Modal, ModalClose, Segmented, Select, Switch, Textarea,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { useLlmConfigOptions } from '@/lib/useLlmConfigOptions';
import { PREVIEW_CSP_POLICY } from '@/modules/templates/TemplatePreviewFrame';
import { ACTION_KEY, PAGE_TYPE_KEY, TRIGGER_KEY, composeScenarioPreviewHtml, labelOf } from './scenarioFlowUtils';
import { AiStylePresetPicker } from './AiStylePresetPicker';
import { ViewportSegmented } from './scenarioUi';

type ThemePreset = 'retry_verify' | 'multi_step_confirm' | 'policy_ack' | 'device_routing' | 'custom';
type StylePreset = 'auto' | ScenarioAiStylePreset;

const BRIEF_SAMPLES: ReadonlyArray<{ labelKey: TranslationKey; promptKey: TranslationKey; theme: ThemePreset; pages: number; retry: boolean }> = [
  { labelKey: 'scenarios.aiModal.sample.retryVerifyLabel', promptKey: 'scenarios.aiModal.sample.retryVerifyPrompt', theme: 'retry_verify', pages: 3, retry: true },
  { labelKey: 'scenarios.aiModal.sample.policyAckLabel', promptKey: 'scenarios.aiModal.sample.policyAckPrompt', theme: 'policy_ack', pages: 3, retry: true },
  { labelKey: 'scenarios.aiModal.sample.stagedOtpLabel', promptKey: 'scenarios.aiModal.sample.stagedOtpPrompt', theme: 'multi_step_confirm', pages: 4, retry: true },
  { labelKey: 'scenarios.aiModal.sample.deviceRouteLabel', promptKey: 'scenarios.aiModal.sample.deviceRoutePrompt', theme: 'device_routing', pages: 4, retry: false },
];

export function ScenarioAiGenerateModal({
  open, onOpenChange, onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (scenarioId: string, name: string, pageCount: number) => void;
}) {
  const { t, locale } = useT();
  const [prompt, setPrompt] = useState('');
  const [themePreset, setThemePreset] = useState<ThemePreset>('retry_verify');
  const [stylePreset, setStylePreset] = useState<StylePreset>('auto');
  const [pageCount, setPageCount] = useState<string>('3');
  const [language, setLanguage] = useState<string>(locale.startsWith('en') ? 'en-US' : 'zh-CN');
  const [includeRetry, setIncludeRetry] = useState(true);
  const [includeAwareness, setIncludeAwareness] = useState(true);
  const [configId, setConfigId] = useState('');
  const [model, setModel] = useState('');

  const [result, setResult] = useState<ScenarioAIGeneratedResponse | null>(null);
  const [draftName, setDraftName] = useState('');
  const [draftDesc, setDraftDesc] = useState('');
  const [selectedIdx, setSelectedIdx] = useState(0);
  const [previewViewport, setPreviewViewport] = useState<'desktop' | 'tablet' | 'mobile'>('desktop');
  const [elapsedSec, setElapsedSec] = useState(0);
  const abortRef = useRef<AbortController | null>(null);
  const abortedByUserRef = useRef(false);

  useEffect(() => {
    if (!open) {
      if (abortRef.current) {
        abortedByUserRef.current = true;
        abortRef.current.abort();
        abortRef.current = null;
      }
      return;
    }
    setLanguage(locale.startsWith('en') ? 'en-US' : 'zh-CN');
  }, [open, locale]);

  useEffect(() => () => {
    if (abortRef.current) {
      abortedByUserRef.current = true;
      abortRef.current.abort();
      abortRef.current = null;
    }
  }, []);

  const { options: llmConfigOptions } = useLlmConfigOptions(open);

  const generateMutation = useMutation({
    mutationFn: () => {
      abortRef.current?.abort();
      const ctrl = new AbortController();
      abortRef.current = ctrl;
      abortedByUserRef.current = false;
      return generateScenarioAi({
        prompt: prompt.trim(),
        theme_preset: themePreset,
        style_preset: stylePreset,
        page_count: Number(pageCount) || 3,
        include_retry: includeRetry,
        include_awareness: includeAwareness,
        language,
        config_id: configId || undefined,
        model: model.trim() || undefined,
      }, ctrl.signal);
    },
    onSuccess: res => {
      abortRef.current = null;
      setResult(res);
      setDraftName(res.scenario.name || '');
      setDraftDesc(res.scenario.description || '');
      setSelectedIdx(0);
      toast.success(t('scenarios.aiModal.generatedToast', { pages: res.scenario.pages.length, score: res.average_score }));
    },
    onError: err => {
      const wasAborted = abortedByUserRef.current || (err as { name?: string })?.name === 'AbortError';
      abortRef.current = null;
      if (!wasAborted) toast.error(getErrorMessage(err));
    },
  });

  useEffect(() => {
    if (!generateMutation.isPending) {
      setElapsedSec(0);
      return;
    }
    setElapsedSec(0);
    const id = window.setInterval(() => setElapsedSec(s => s + 1), 1000);
    return () => window.clearInterval(id);
  }, [generateMutation.isPending]);

  const handleStopGeneration = () => {
    abortedByUserRef.current = true;
    abortRef.current?.abort();
    abortRef.current = null;
    toast.info(t('scenarios.aiModal.stoppedToast'));
  };

  const createMutation = useMutation({
    mutationFn: async () => {
      if (!result) throw new Error('no generated scenario');
      const payload: ScenarioImportRequest = {
        ...result.scenario,
        name: draftName.trim() || result.scenario.name,
        description: draftDesc.trim(),
      };
      return importScenario(payload as unknown as Record<string, unknown>);
    },
    onSuccess: res => {
      onOpenChange(false);
      setResult(null);
      setPrompt('');
      onCreated(res.scenario.id, res.scenario.name, res.pages);
    },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const pages = result?.scenario.pages ?? [];
  const activePage = pages[selectedIdx] ?? pages[0];
  const activeQuality = result?.page_quality?.[selectedIdx];

  const previewHtml = useMemo(() => {
    if (!result || !activePage) return '';
    return composeScenarioPreviewHtml(
      {
        name: draftName || result.scenario.name,
        layout_html: result.scenario.layout_html || '',
        theme_css: result.scenario.theme_css || '',
      },
      { title: activePage.title, path: activePage.path, html_content: activePage.html_content },
      true,
    );
  }, [result, activePage, draftName]);

  const scoreTone = (score: number): 'success' | 'warning' | 'danger' =>
    score >= 85 ? 'success' : score >= 60 ? 'warning' : 'danger';

  const isDirty = Boolean((prompt.trim() || result) && !generateMutation.isPending && !createMutation.isPending);

  return (
    <Modal
      open={open}
      dirty={isDirty}
      dismissible={!generateMutation.isPending && !createMutation.isPending}
      onOpenChange={next => { if (!next && !generateMutation.isPending && !createMutation.isPending) onOpenChange(false); }}
      title={t('scenarios.aiModal.title')}
      description={t('scenarios.aiModal.desc')}
      size="xl"
      expandable
      footer={
        result ? (
          <div className="flex w-full flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Button variant="ghost" size="sm" disabled={generateMutation.isPending || createMutation.isPending} onClick={() => setResult(null)}>
                <ArrowLeft className="h-3.5 w-3.5" />{t('scenarios.aiModal.backEdit')}
              </Button>
              <Button variant="secondary" size="sm" loading={generateMutation.isPending} disabled={createMutation.isPending} onClick={() => generateMutation.mutate()}>
                <RefreshCw className="h-3.5 w-3.5" />{t('scenarios.aiModal.regenerate')}
              </Button>
            </div>
            <div className="flex items-center gap-2">
              {generateMutation.isPending ? (
                <Button variant="dangerOutline" size="sm" onClick={handleStopGeneration}>
                  <Square className="h-3 w-3 fill-current" />{t('scenarios.aiModal.stopBtn')}
                </Button>
              ) : (
                <ModalClose asChild><Button variant="secondary" size="sm" disabled={createMutation.isPending}>{t('common.cancel')}</Button></ModalClose>
              )}
              <Button variant="primary" size="sm" loading={createMutation.isPending} disabled={!draftName.trim() || generateMutation.isPending} onClick={() => createMutation.mutate()}>
                <Workflow className="h-3.5 w-3.5" />{t('scenarios.aiModal.createAndOpen')}
              </Button>
            </div>
          </div>
        ) : (
          <div className="flex w-full items-center justify-end gap-2">
            {generateMutation.isPending ? (
              <Button variant="dangerOutline" size="sm" onClick={handleStopGeneration}>
                <Square className="h-3 w-3 fill-current" />{t('scenarios.aiModal.stopBtn')}
              </Button>
            ) : (
              <ModalClose asChild><Button variant="secondary" size="sm">{t('common.cancel')}</Button></ModalClose>
            )}
            <Button variant="primary" size="sm" loading={generateMutation.isPending} disabled={!prompt.trim()} onClick={() => generateMutation.mutate()}>
              <Sparkles className="h-3.5 w-3.5" />{generateMutation.isPending ? t('scenarios.aiModal.generating') : t('scenarios.aiModal.generateBtn')}
            </Button>
          </div>
        )
      }
    >
      {!result ? (
        <div className="space-y-4">
          <div className="space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-medium text-ink-secondary">{t('scenarios.aiModal.samplesLabel')}</span>
              <span className="text-[11px] text-ink-muted">{t('scenarios.aiModal.authorizedScopeHint')}</span>
            </div>
            <div className="flex flex-wrap gap-1.5">
              {BRIEF_SAMPLES.map(s => (
                <button
                  key={s.labelKey}
                  type="button"
                  onClick={() => {
                    setPrompt(t(s.promptKey));
                    setThemePreset(s.theme);
                    setPageCount(String(s.pages));
                    setIncludeRetry(s.retry);
                  }}
                  className="inline-flex items-center gap-1 rounded-lg border border-border bg-surface-muted/45 px-2.5 py-1 text-xs font-medium text-ink-secondary transition-colors hover:border-brand-border hover:bg-brand-soft/45 hover:text-brand-ink"
                >
                  <Wand2 className="h-3 w-3 text-brand" />
                  <span>{t(s.labelKey)}</span>
                </button>
              ))}
            </div>
          </div>

          <Field label={t('scenarios.aiModal.promptLabel')} required>
            <Textarea
              rows={4}
              value={prompt}
              onChange={e => setPrompt(e.target.value)}
              placeholder={t('scenarios.aiModal.promptPlaceholder')}
            />
          </Field>

          <Field label={t('scenarios.aiModal.styleLabel')}>
            <AiStylePresetPicker value={stylePreset} onChange={setStylePreset} includeAuto />
          </Field>

          <div className="grid gap-3 sm:grid-cols-3">
            <Field label={t('scenarios.aiModal.themeLabel')}>
              <Select
                value={themePreset}
                onValueChange={v => setThemePreset(v as ThemePreset)}
                options={[
                  { value: 'retry_verify', label: t('scenarios.aiModal.theme.retryVerify') },
                  { value: 'multi_step_confirm', label: t('scenarios.aiModal.theme.multiStep') },
                  { value: 'policy_ack', label: t('scenarios.aiModal.theme.policyAck') },
                  { value: 'device_routing', label: t('scenarios.aiModal.theme.deviceRouting') },
                  { value: 'custom', label: t('scenarios.aiModal.theme.custom') },
                ]}
              />
            </Field>
            <Field label={t('scenarios.aiModal.pageCountLabel')}>
              <Segmented<string>
                size="sm"
                value={pageCount}
                onChange={setPageCount}
                options={[
                  { value: '2', label: '2' }, { value: '3', label: '3' }, { value: '4', label: '4' }, { value: '5', label: '5' },
                ]}
              />
            </Field>
            <Field label={t('scenarios.aiModal.langLabel')}>
              <Segmented<string>
                size="sm"
                value={language}
                onChange={setLanguage}
                options={[
                  { value: 'zh-CN', label: '中文' }, { value: 'en-US', label: 'English' },
                ]}
              />
            </Field>
          </div>

          <div className="flex flex-wrap items-center gap-6 rounded-xl border border-border bg-surface-muted/30 px-4 py-3">
            <Switch checked={includeRetry} onCheckedChange={setIncludeRetry} label={<span className="text-xs font-medium text-ink">{t('scenarios.aiModal.includeRetry')}</span>} />
            <Switch checked={includeAwareness} onCheckedChange={setIncludeAwareness} label={<span className="text-xs font-medium text-ink">{t('scenarios.aiModal.includeAwareness')}</span>} />
          </div>

          {llmConfigOptions.length > 0 && (
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t('llm.overrideConfigDefault')}>
                <Select
                  value={configId}
                  onValueChange={setConfigId}
                  allowEmpty
                  emptyLabel={t('llm.overrideConfigDefault')}
                  options={llmConfigOptions}
                />
              </Field>
              <Field label={t('llm.overrideModelPlaceholder')}>
                <Input value={model} onChange={e => setModel(e.target.value)} placeholder={t('llm.overrideModelPlaceholder')} className="font-mono text-xs" />
              </Field>
            </div>
          )}

          {generateMutation.isPending && (
            <Alert
              tone="info"
              title={
                <span className="inline-flex items-center gap-2">
                  <span>{t('scenarios.aiModal.generatingTitle')}</span>
                  <Badge size="sm" tone="info" className="font-mono tnum">{t('scenarios.aiModal.elapsedSec', { seconds: elapsedSec })}</Badge>
                </span>
              }
            >
              {t('scenarios.aiModal.generatingDesc')}
            </Alert>
          )}
        </div>
      ) : (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface-muted/35 px-3.5 py-2.5">
            <div className="flex flex-wrap items-center gap-2">
              <Badge tone={scoreTone(result.average_score)} size="sm" className="tnum">
                <ShieldCheck className="h-3 w-3" />
                {t('scenarios.aiModal.avgScore', { score: result.average_score })}
              </Badge>
              <Badge tone={result.validation.valid ? 'success' : 'warning'} size="sm">
                <CheckCircle2 className="h-3 w-3" />
                {t('scenarios.blueprints.pagesCount', { count: pages.length })} · {result.validation.trans_count} {t('scenarios.aiModal.transitionsUnit')}
              </Badge>
              {result.model && <Badge tone="neutral" size="sm" className="font-mono">{result.model}</Badge>}
            </div>
            {(result.repairs?.length ?? 0) > 0 && (
              <span className="text-[11px] text-ink-muted">
                {t('scenarios.aiModal.autoRepairedCount', { count: result.repairs!.length })}
              </span>
            )}
          </div>

          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t('scenarios.col.name')} required>
              <Input value={draftName} onChange={e => setDraftName(e.target.value)} />
            </Field>
            <Field label={t('common.description')}>
              <Input value={draftDesc} onChange={e => setDraftDesc(e.target.value)} />
            </Field>
          </div>

          <div className="flex items-stretch gap-2 overflow-x-auto pb-1">
            {pages.map((p, idx) => {
              const pq = result.page_quality?.[idx];
              const active = idx === selectedIdx;
              const isEntry = p.path === result.scenario.entry_page_path;
              const isDone = p.path === result.scenario.completion_path;
              return (
                <div key={p.path} className="flex items-center gap-1.5">
                  <button
                    type="button"
                    onClick={() => setSelectedIdx(idx)}
                    className={cn(
                      'min-w-[168px] rounded-xl border p-2.5 text-left transition-colors',
                      active ? 'border-brand bg-brand-soft/45 shadow-xs' : 'border-border bg-surface hover:border-border-strong',
                    )}
                  >
                    <div className="flex items-center justify-between gap-1.5">
                      <span className="font-mono text-[11px] text-ink-muted">/{p.path}</span>
                      {pq && <Badge size="sm" tone={scoreTone(pq.score)} className="tnum">{pq.score}</Badge>}
                    </div>
                    <div className="mt-1 truncate text-xs font-semibold text-ink">{p.title}</div>
                    <div className="mt-1.5 flex flex-wrap items-center gap-1">
                      <Badge size="sm" tone="neutral">{labelOf(t, PAGE_TYPE_KEY, p.page_type)}</Badge>
                      {isEntry && <Badge size="sm" tone="info">{t('scenarios.aiModal.entryTag')}</Badge>}
                      {isDone && <Badge size="sm" tone="success">{t('scenarios.aiModal.endTag')}</Badge>}
                    </div>
                  </button>
                  {idx < pages.length - 1 && <ArrowRight className="h-3.5 w-3.5 shrink-0 text-ink-muted" />}
                </div>
              );
            })}
          </div>

          {activePage && (
            <div className="space-y-2.5 rounded-xl border border-border bg-surface p-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-xs font-semibold text-ink">{activePage.title}</span>
                  <code className="rounded bg-surface-muted px-1.5 py-0.5 font-mono text-[11px] text-ink-secondary">/{activePage.path}</code>
                  {activeQuality && (
                    <Badge size="sm" tone={scoreTone(activeQuality.score)} className="tnum">
                      {t('scenarios.quality.scoreLabel', { score: activeQuality.score })}
                    </Badge>
                  )}
                </div>
                <ViewportSegmented value={previewViewport} onChange={setPreviewViewport} />
              </div>

              {activePage.transitions.length > 0 && (
                <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                  <span className="font-medium text-ink-muted">{t('scenarios.aiModal.pageTransitions')}:</span>
                  {activePage.transitions.map((tr, i) => (
                    <span key={i} className="rounded-md border border-border bg-surface-muted/50 px-2 py-0.5 text-ink-secondary">
                      {labelOf(t, TRIGGER_KEY, tr.trigger_type)} → {labelOf(t, ACTION_KEY, tr.action_type)}
                    </span>
                  ))}
                </div>
              )}

              <div className="flex justify-center rounded-lg border border-border bg-surface-muted/45 p-2.5">
                <iframe
                  title={`AI Scenario Page Preview - ${activePage.path}`}
                  sandbox=""
                  referrerPolicy="no-referrer"
                  srcDoc={PREVIEW_CSP_POLICY + previewHtml}
                  className={cn(
                    'h-[380px] w-full rounded-lg border border-border-strong bg-white shadow-xs transition-[max-width] duration-200',
                    previewViewport === 'mobile' ? 'max-w-[390px]' : '',
                  )}
                />
              </div>
            </div>
          )}
        </div>
      )}
    </Modal>
  );
}
