import { useEffect, useMemo, useRef, useState } from 'react';
import { Sparkles, Square, Wand2, Wrench } from 'lucide-react';
import { toast } from 'sonner';
import {
  generateScenarioPageAiStream, type ScenarioAiStylePreset, type ScenarioPageAiMode,
} from '@/api/content';
import { Badge, Button, Segmented, Textarea } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { useAiHtmlStream } from '@/lib/useAiHtmlStream';
import { AiStylePresetPicker } from '@/modules/scenarios/AiStylePresetPicker';
import { AiQuickPromptChips, AiStagedCandidateBanner, AiUndoStrip } from './AiStudio';
import { useGlobalAi, type ScenarioPageAiContextData } from './globalAiStore';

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

interface TurnEntry {
  id: number;
  mode: ScenarioPageAiMode;
  prompt: string;
}

export function GlobalAiScenarioPageView({ ctx }: { ctx: ScenarioPageAiContextData }) {
  const { t, locale } = useT();
  const { llmPref, intent, consumeIntent } = useGlobalAi();
  const [mode, setMode] = useState<ScenarioPageAiMode>('generate');
  const [stylePreset, setStylePreset] = useState<ScenarioAiStylePreset>(
    ctx.pageType === 'static' ? 'awareness_debrief' : 'corporate_portal',
  );
  const [prompt, setPrompt] = useState('');
  const [turns, setTurns] = useState<TurnEntry[]>([]);
  const seqRef = useRef(0);

  const ai = useAiHtmlStream({
    currentHtml: ctx.htmlContent,
    onApplyHtml: ctx.onApplyHtml,
    onCandidateChange: ctx.onCandidateChange,
    successToast: t('scenarios.ai.pageGeneratedToast'),
    stoppedToast: t('templates.aiStoppedToast'),
  });
  const { streaming, staged, prevHtml } = ai;

  const runStream = async (overrideMode?: ScenarioPageAiMode, overridePrompt?: string) => {
    if (ctx.disabled || streaming) return;
    const activeMode = overrideMode ?? mode;
    const activePrompt = (overridePrompt ?? prompt).trim();
    if ((activeMode === 'generate' || activeMode === 'refine') && !activePrompt) return;
    if ((activeMode === 'refine' || activeMode === 'polish' || activeMode === 'fix') && !ctx.htmlContent.trim()) {
      toast.info(t('scenarios.ai.needCurrentHtml'));
      return;
    }

    seqRef.current += 1;
    const label = activePrompt || t(`scenarios.ai.mode.${activeMode}`);
    setTurns(prev => [...prev.slice(-7), { id: seqRef.current, mode: activeMode, prompt: label }]);

    await ai.start(signal => generateScenarioPageAiStream({
      prompt: activePrompt,
      mode: activeMode,
      page_type: ctx.pageType,
      page_title: ctx.title,
      page_path: ctx.path,
      submit_policy: ctx.submitPolicy,
      style_preset: stylePreset,
      language: locale,
      current_html: activeMode === 'generate' ? undefined : ctx.htmlContent,
      quality_issues: activeMode === 'fix' ? ctx.qualityIssues : undefined,
      scenario_name: ctx.scenarioName,
      theme_css: ctx.themeCss,
      sibling_pages: ctx.siblingPages,
      config_id: llmPref.configId || undefined,
      model: llmPref.model.trim() || undefined,
    }, signal));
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

  const canRun = !ctx.disabled && !streaming && (
    mode === 'polish' || mode === 'fix'
      ? Boolean(ctx.htmlContent.trim())
      : Boolean(prompt.trim())
  );

  const quickPrompts = QUICK_PROMPTS_BY_TYPE[ctx.pageType] ?? QUICK_PROMPTS_BY_TYPE.form!;
  const quickPromptItems = useMemo(
    () => quickPrompts.map(key => {
      const label = t(key);
      return { id: key, label, onSelect: () => setPrompt(label) };
    }),
    [quickPrompts, t],
  );

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="min-h-0 flex-1 space-y-3 overflow-y-auto overscroll-contain p-4">
        <Segmented<ScenarioPageAiMode>
          size="sm"
          value={mode}
          onChange={setMode}
          className="w-full justify-between"
          options={[
            { value: 'generate', label: t('scenarios.ai.mode.generate') },
            { value: 'refine', label: t('scenarios.ai.mode.refine') },
            { value: 'polish', label: t('scenarios.ai.mode.polish') },
            { value: 'fix', label: ctx.qualityIssues.length > 0 ? `${t('scenarios.ai.mode.fix')} (${ctx.qualityIssues.length})` : t('scenarios.ai.mode.fix') },
          ]}
        />

        <div className="space-y-1.5">
          <span className="block text-[11px] font-medium text-ink-muted">{t('scenarios.aiModal.styleLabel')}</span>
          <AiStylePresetPicker value={stylePreset} onChange={setStylePreset} compact />
        </div>

        {!ctx.disabled && (
          <AiStagedCandidateBanner
            streaming={streaming}
            staged={staged}
            streamingText={t('scenarios.ai.streamingPreviewBanner')}
            readyText={t('scenarios.ai.stagedReadyBanner')}
            stoppedText={t('scenarios.ai.stagedStoppedBanner')}
            stopLabel={t('templates.aiStop')}
            acceptLabel={t('scenarios.ai.acceptCandidate')}
            discardLabel={t('scenarios.ai.discardCandidate')}
            onStop={ai.stop}
            onAccept={handleAccept}
            onDiscard={ai.discard}
          />
        )}

        {prevHtml !== null && !streaming && staged === null && (
          <AiUndoStrip hint={t('scenarios.ai.replacedHint')} undoLabel={t('templates.aiUndo')} onUndo={ai.undo} />
        )}

        {turns.length > 0 && (
          <div className="space-y-1.5">
            <div className="text-[11px] font-medium text-ink-muted">{t('ai.global.recentTurns')}</div>
            <div className="space-y-1.5">
              {turns.map(item => (
                <div key={item.id} className="rounded-lg border border-border bg-surface-muted/35 px-2.5 py-2 text-xs">
                  <div className="flex items-center gap-1.5">
                    <Badge size="sm" tone="brand">{t(`scenarios.ai.mode.${item.mode}`)}</Badge>
                    <span className="min-w-0 flex-1 truncate text-ink">{item.prompt}</span>
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}

        <AiQuickPromptChips
          variant="compact"
          label={t('scenarios.ai.quickPromptsLabel')}
          items={quickPromptItems}
          disabled={ctx.disabled || streaming}
        />
      </div>

      <div className="shrink-0 space-y-2 border-t border-border bg-surface-muted/30 p-3.5">
        <Textarea
          rows={3}
          value={prompt}
          disabled={ctx.disabled || streaming}
          onChange={e => setPrompt(e.target.value)}
          onKeyDown={e => {
            if ((e.ctrlKey || e.metaKey || !e.shiftKey) && e.key === 'Enter' && canRun) {
              e.preventDefault();
              void runStream();
            }
          }}
          placeholder={
            mode === 'polish' ? t('scenarios.ai.promptPlaceholderPolish')
              : mode === 'fix' ? t('scenarios.ai.promptPlaceholderFix')
                : mode === 'refine' ? t('scenarios.ai.promptPlaceholderRefine')
                  : t('scenarios.ai.promptPlaceholderGenerate')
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
              {mode === 'polish' ? t('scenarios.ai.runPolish') : mode === 'fix' ? t('scenarios.ai.runFix') : t('scenarios.ai.runGenerate')}
            </Button>
          )}
        </div>
      </div>
    </div>
  );
}
