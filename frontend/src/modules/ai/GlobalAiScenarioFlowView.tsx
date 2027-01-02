import { useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import {
  ArrowLeft, CheckCircle2, Maximize2, RefreshCw, ShieldCheck, Sparkles, Square, Workflow,
} from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import {
  generateScenarioAi, importScenario, type ScenarioAIGeneratedResponse,
  type ScenarioAiStylePreset, type ScenarioImportRequest,
} from '@/api/content';
import { queryKeys } from '@/api/queryKeys';
import {
  Alert, Badge, Button, Field, Input, Modal, ModalFooter, Segmented, Select, Switch, Textarea,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { AiStylePresetPicker } from '@/modules/scenarios/AiStylePresetPicker';
import { ACTION_KEY, PAGE_TYPE_KEY, TRIGGER_KEY, composeScenarioPreviewHtml, labelOf } from '@/modules/scenarios/scenarioFlowUtils';
import { ViewportSegmented } from '@/modules/scenarios/scenarioUi';
import { PREVIEW_CSP_POLICY } from '@/modules/templates/TemplatePreviewFrame';
import { AiQuickPromptChips } from './AiStudio';
import { useGlobalAi, type ScenariosListAiContextData } from './globalAiStore';

type ThemePreset = 'retry_verify' | 'multi_step_confirm' | 'policy_ack' | 'device_routing' | 'custom';
type StylePreset = 'auto' | ScenarioAiStylePreset;

const BRIEF_SAMPLES: ReadonlyArray<{ labelKey: TranslationKey; promptKey: TranslationKey; theme: ThemePreset; pages: number; retry: boolean }> = [
  { labelKey: 'scenarios.aiModal.sample.retryVerifyLabel', promptKey: 'scenarios.aiModal.sample.retryVerifyPrompt', theme: 'retry_verify', pages: 3, retry: true },
  { labelKey: 'scenarios.aiModal.sample.policyAckLabel', promptKey: 'scenarios.aiModal.sample.policyAckPrompt', theme: 'policy_ack', pages: 3, retry: true },
  { labelKey: 'scenarios.aiModal.sample.stagedOtpLabel', promptKey: 'scenarios.aiModal.sample.stagedOtpPrompt', theme: 'multi_step_confirm', pages: 4, retry: true },
  { labelKey: 'scenarios.aiModal.sample.deviceRouteLabel', promptKey: 'scenarios.aiModal.sample.deviceRoutePrompt', theme: 'device_routing', pages: 4, retry: false },
];

export function GlobalAiScenarioFlowView({ listCtx }: { listCtx: ScenariosListAiContextData | null }) {
  const { t, locale } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { llmPref, setOpen } = useGlobalAi();

  const [prompt, setPrompt] = useState('');
  const [themePreset, setThemePreset] = useState<ThemePreset>('retry_verify');
  const [stylePreset, setStylePreset] = useState<StylePreset>('auto');
  const [pageCount, setPageCount] = useState<string>('3');
  const [language, setLanguage] = useState<string>(locale.startsWith('en') ? 'en-US' : 'zh-CN');
  const [includeRetry, setIncludeRetry] = useState(true);
  const [includeAwareness, setIncludeAwareness] = useState(true);

  const [result, setResult] = useState<ScenarioAIGeneratedResponse | null>(null);
  const [draftName, setDraftName] = useState('');
  const [draftDesc, setDraftDesc] = useState('');
  const [selectedIdx, setSelectedIdx] = useState(0);
  const [previewModalOpen, setPreviewModalOpen] = useState(false);
  const [previewViewport, setPreviewViewport] = useState<'desktop' | 'tablet' | 'mobile'>('desktop');
  const [elapsedSec, setElapsedSec] = useState(0);
  const abortRef = useRef<AbortController | null>(null);
  const abortedByUserRef = useRef(false);

  useEffect(() => () => {
    if (abortRef.current) {
      abortedByUserRef.current = true;
      abortRef.current.abort();
      abortRef.current = null;
    }
  }, []);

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
        config_id: llmPref.configId || undefined,
        model: llmPref.model.trim() || undefined,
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

  const handleStop = () => {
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
      setResult(null);
      setPrompt('');
      setOpen(false);
      if (listCtx) {
        listCtx.onCreated(res.scenario.id, res.scenario.name, res.pages);
      } else {
        toast.success(t('scenarios.importedToast', { name: res.scenario.name, pages: res.pages }));
        void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all });
        void navigate(`/scenarios/${res.scenario.id}`);
      }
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

  if (!result) {
    return (
      <div className="flex min-h-0 flex-1 flex-col">
        <div className="min-h-0 flex-1 space-y-3.5 overflow-y-auto overscroll-contain p-4">
          <p className="text-xs leading-relaxed text-ink-secondary">{t('scenarios.aiModal.desc')}</p>

          <AiQuickPromptChips
            variant="pill"
            label={t('scenarios.aiModal.samplesLabel')}
            hint={t('scenarios.aiModal.authorizedScopeHint')}
            disabled={generateMutation.isPending}
            items={BRIEF_SAMPLES.map(s => ({
              id: s.labelKey,
              label: t(s.labelKey),
              onSelect: () => {
                setPrompt(t(s.promptKey));
                setThemePreset(s.theme);
                setPageCount(String(s.pages));
                setIncludeRetry(s.retry);
              },
            }))}
          />

          <Field label={t('scenarios.aiModal.promptLabel')} required>
            <Textarea
              rows={4}
              value={prompt}
              disabled={generateMutation.isPending}
              onChange={e => setPrompt(e.target.value)}
              placeholder={t('scenarios.aiModal.promptPlaceholder')}
              className="text-xs"
            />
          </Field>

          <Field label={t('scenarios.aiModal.styleLabel')}>
            <AiStylePresetPicker value={stylePreset} onChange={setStylePreset} includeAuto compact />
          </Field>

          <div className="grid gap-3">
            <Field label={t('scenarios.aiModal.themeLabel')}>
              <Select
                size="sm"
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
            <div className="grid grid-cols-2 gap-3">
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
                    { value: 'zh-CN', label: '中文' }, { value: 'en-US', label: 'EN' },
                  ]}
                />
              </Field>
            </div>
          </div>

          <div className="space-y-2 rounded-xl border border-border bg-surface-muted/30 p-3">
            <Switch checked={includeRetry} onCheckedChange={setIncludeRetry} label={<span className="text-xs font-medium text-ink">{t('scenarios.aiModal.includeRetry')}</span>} />
            <Switch checked={includeAwareness} onCheckedChange={setIncludeAwareness} label={<span className="text-xs font-medium text-ink">{t('scenarios.aiModal.includeAwareness')}</span>} />
          </div>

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

        <div className="flex shrink-0 items-center justify-end gap-2 border-t border-border bg-surface-muted/30 p-3.5">
          {generateMutation.isPending ? (
            <Button variant="dangerOutline" size="sm" onClick={handleStop}>
              <Square className="h-3 w-3 fill-current" />{t('scenarios.aiModal.stopBtn')}
            </Button>
          ) : (
            <Button variant="primary" size="sm" disabled={!prompt.trim()} onClick={() => generateMutation.mutate()}>
              <Sparkles className="h-3.5 w-3.5" />{t('scenarios.aiModal.generateBtn')}
            </Button>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="min-h-0 flex-1 space-y-3.5 overflow-y-auto overscroll-contain p-4">
        <div className="flex flex-wrap items-center gap-1.5 rounded-xl border border-border bg-surface-muted/35 px-3 py-2">
          <Badge tone={scoreTone(result.average_score)} size="sm" className="tnum">
            <ShieldCheck className="h-3 w-3" />
            {t('scenarios.aiModal.avgScore', { score: result.average_score })}
          </Badge>
          <Badge tone={result.validation.valid ? 'success' : 'warning'} size="sm">
            <CheckCircle2 className="h-3 w-3" />
            {t('scenarios.blueprints.pagesCount', { count: pages.length })} · {result.validation.trans_count} {t('scenarios.aiModal.transitionsUnit')}
          </Badge>
          {result.model && <Badge tone="neutral" size="sm" className="font-mono">{result.model}</Badge>}
          {(result.repairs?.length ?? 0) > 0 && (
            <span className="text-[11px] text-ink-muted">
              {t('scenarios.aiModal.autoRepairedCount', { count: result.repairs!.length })}
            </span>
          )}
        </div>

        <div className="grid gap-2.5">
          <Field label={t('scenarios.col.name')} required>
            <Input value={draftName} onChange={e => setDraftName(e.target.value)} className="h-8 text-xs" />
          </Field>
          <Field label={t('common.description')}>
            <Input value={draftDesc} onChange={e => setDraftDesc(e.target.value)} className="h-8 text-xs" />
          </Field>
        </div>

        <div className="space-y-1.5">
          {pages.map((p, idx) => {
            const pq = result.page_quality?.[idx];
            const active = idx === selectedIdx;
            const isEntry = p.path === result.scenario.entry_page_path;
            const isDone = p.path === result.scenario.completion_path;
            return (
              <button
                key={p.path}
                type="button"
                onClick={() => setSelectedIdx(idx)}
                className={cn(
                  'w-full rounded-xl border px-3 py-2 text-left transition-colors',
                  active ? 'border-brand bg-brand-soft/45 shadow-2xs' : 'border-border bg-surface hover:border-border-strong',
                )}
              >
                <div className="flex items-center justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-1.5">
                    <span className="font-mono text-[11px] text-ink-muted">/{p.path}</span>
                    <span className="truncate text-xs font-semibold text-ink">{p.title}</span>
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
                    {isEntry && <Badge size="sm" tone="info">{t('scenarios.aiModal.entryTag')}</Badge>}
                    {isDone && <Badge size="sm" tone="success">{t('scenarios.aiModal.endTag')}</Badge>}
                    {pq && <Badge size="sm" tone={scoreTone(pq.score)} className="tnum">{pq.score}</Badge>}
                  </div>
                </div>
                <div className="mt-1 flex flex-wrap items-center gap-1 text-[11px] text-ink-muted">
                  <Badge size="sm" tone="neutral">{labelOf(t, PAGE_TYPE_KEY, p.page_type)}</Badge>
                  {p.transitions.map((tr, i) => (
                    <span key={i} className="rounded border border-border bg-surface-muted/40 px-1.5 py-0.5 text-[10px] text-ink-secondary">
                      {labelOf(t, TRIGGER_KEY, tr.trigger_type)} → {labelOf(t, ACTION_KEY, tr.action_type)}
                    </span>
                  ))}
                </div>
              </button>
            );
          })}
        </div>

        {activePage && (
          <div className="space-y-2 rounded-xl border border-border bg-surface p-2.5">
            <div className="flex items-center justify-between gap-2">
              <div className="flex min-w-0 items-center gap-1.5">
                <span className="truncate text-xs font-semibold text-ink">{activePage.title}</span>
                {activeQuality && <Badge size="sm" tone={scoreTone(activeQuality.score)} className="tnum">{activeQuality.score}</Badge>}
              </div>
              <Button size="iconSm" variant="ghost" title={t('common.fullscreenPreview')} aria-label={t('common.fullscreenPreview')} onClick={() => setPreviewModalOpen(true)}>
                <Maximize2 className="h-3.5 w-3.5" />
              </Button>
            </div>
            <iframe
              title={`AI Scenario Page Preview - ${activePage.path}`}
              sandbox=""
              referrerPolicy="no-referrer"
              srcDoc={PREVIEW_CSP_POLICY + previewHtml}
              className="h-[240px] w-full rounded-lg border border-border-strong bg-white shadow-2xs"
            />
          </div>
        )}
      </div>

      <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-t border-border bg-surface-muted/30 p-3.5">
        <div className="flex items-center gap-1.5">
          <Button variant="ghost" size="xs" disabled={generateMutation.isPending || createMutation.isPending} onClick={() => setResult(null)}>
            <ArrowLeft className="h-3.5 w-3.5" />{t('scenarios.aiModal.backEdit')}
          </Button>
          <Button variant="secondary" size="xs" loading={generateMutation.isPending} disabled={createMutation.isPending} onClick={() => generateMutation.mutate()}>
            <RefreshCw className="h-3.5 w-3.5" />{t('scenarios.aiModal.regenerate')}
          </Button>
        </div>
        <Button variant="primary" size="sm" loading={createMutation.isPending} disabled={!draftName.trim() || generateMutation.isPending} onClick={() => createMutation.mutate()}>
          <Workflow className="h-3.5 w-3.5" />{t('scenarios.aiModal.createAndOpen')}
        </Button>
      </div>

      <Modal
        open={previewModalOpen}
        onOpenChange={setPreviewModalOpen}
        title={`${t('scenarios.aiModal.title')} · ${activePage?.title ?? ''}`}
        description={activePage ? `/${activePage.path}` : undefined}
        size="xl"
        expandable
        footer={<ModalFooter closeOnly />}
      >
        <div className="space-y-3">
          <div className="flex justify-end">
            <ViewportSegmented value={previewViewport} onChange={setPreviewViewport} includeTablet />
          </div>
          <div className="flex justify-center rounded-xl border border-border bg-surface-muted/45 p-3">
            <iframe
              title="AI Scenario Page Fullscreen Preview"
              sandbox=""
              referrerPolicy="no-referrer"
              srcDoc={PREVIEW_CSP_POLICY + previewHtml}
              className={cn(
                'h-[520px] w-full rounded-lg border border-border-strong bg-white shadow-xs',
                previewViewport === 'mobile' ? 'max-w-[390px]' : previewViewport === 'tablet' ? 'max-w-[768px]' : '',
              )}
            />
          </div>
        </div>
      </Modal>
    </div>
  );
}
