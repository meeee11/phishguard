import { useEffect, useMemo, useState } from 'react';
import { SlidersHorizontal, Sparkles, X } from 'lucide-react';
import { Badge, Button, Segmented } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { useLlmConfigOptions } from '@/lib/useLlmConfigOptions';
import { AiLlmOverridePicker } from './AiStudio';
import { GlobalAiBuilderView } from './GlobalAiBuilderView';
import { GlobalAiChatView } from './GlobalAiChatView';
import { useGlobalAi, type GlobalAiTab } from './globalAiStore';
import { GlobalAiEmailView } from './GlobalAiEmailView';
import { GlobalAiScenarioFlowView } from './GlobalAiScenarioFlowView';
import { GlobalAiScenarioPageView } from './GlobalAiScenarioPageView';

export function GlobalAiPanel({ embedded = false }: { embedded?: boolean }) {
  const { t } = useT();
  const {
    setOpen, activeContext, llmPref, setLlmPref, intent, consumeIntent,
  } = useGlobalAi();

  const hasEditorContext =
    activeContext?.kind === 'email' ||
    activeContext?.kind === 'scenario-page' ||
    activeContext?.kind === 'builder';

  const defaultTab: GlobalAiTab = hasEditorContext
    ? 'context'
    : activeContext?.kind === 'scenarios-list'
      ? 'scenario-gen'
      : 'chat';

  const [selectedTab, setSelectedTab] = useState<GlobalAiTab>(defaultTab);
  const [modelSettingsOpen, setModelSettingsOpen] = useState(false);

  const contextKey = activeContext ? `${activeContext.kind}:${activeContext.id}` : 'global';
  useEffect(() => {
    setSelectedTab(defaultTab);
  }, [contextKey, defaultTab]);

  useEffect(() => {
    if (!intent?.panelTab) return;
    setSelectedTab(intent.panelTab);
    if (!intent.mode && !intent.builderKind) {
      consumeIntent(intent.seq);
    }
  }, [intent, consumeIntent]);

  const { options: llmOptions } = useLlmConfigOptions(true);
  const hasModelOverride = Boolean(llmPref.configId || llmPref.model.trim());

  const activeTab: GlobalAiTab = !hasEditorContext && selectedTab === 'context' ? defaultTab : selectedTab;

  const contextBadge = useMemo(() => {
    if (!activeContext) return { label: t('ai.global.ctxGlobal'), detail: '' };
    switch (activeContext.kind) {
      case 'email':
        return { label: t('ai.global.ctxEmail'), detail: activeContext.title || activeContext.subject };
      case 'scenario-page':
        return { label: t('ai.global.ctxScenarioPage'), detail: activeContext.path || activeContext.title };
      case 'builder':
        return {
          label: t('ai.global.ctxBuilder'),
          detail: activeContext.resourceKind === 'behavior' ? 'C++17' : activeContext.resourceName || activeContext.resourceKind,
        };
      case 'scenarios-list':
        return { label: t('ai.global.ctxScenariosList'), detail: '' };
    }
  }, [activeContext, t]);

  const tabOptions = useMemo(() => {
    if (hasEditorContext) {
      return [
        { value: 'context' as const, label: t('ai.global.tabContext') },
        { value: 'scenario-gen' as const, label: t('ai.global.tabScenarioGen') },
        { value: 'chat' as const, label: t('ai.global.tabChat') },
      ];
    }
    return activeContext?.kind === 'scenarios-list'
      ? [
          { value: 'scenario-gen' as const, label: t('ai.global.tabScenarioGen') },
          { value: 'chat' as const, label: t('ai.global.tabChat') },
        ]
      : [
          { value: 'chat' as const, label: t('ai.global.tabChat') },
          { value: 'scenario-gen' as const, label: t('ai.global.tabScenarioGen') },
        ];
  }, [hasEditorContext, activeContext?.kind, t]);

  return (
    <div className={cn('flex h-full min-h-0 flex-col bg-surface', embedded && 'rounded-xl')}>
      <div className="flex shrink-0 items-center justify-between gap-2 border-b border-border px-4 py-3">
        <div className="flex min-w-0 items-center gap-2">
          <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border border-brand-border/70 bg-brand-soft text-brand-ink">
            <Sparkles className="h-3.5 w-3.5" aria-hidden />
          </span>
          <div className="min-w-0">
            <div className="flex items-center gap-1.5">
              <span className="text-sm font-semibold text-ink">{t('ai.global.title')}</span>
              <Badge size="sm" tone={hasEditorContext ? 'brand' : 'neutral'} dot={hasEditorContext}>
                {contextBadge.label}
              </Badge>
            </div>
            {contextBadge.detail && (
              <div className="truncate font-mono text-[11px] text-ink-muted" title={contextBadge.detail}>
                {contextBadge.detail}
              </div>
            )}
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          {llmOptions.length > 0 && (
            <Button
              size="iconSm"
              variant={modelSettingsOpen || hasModelOverride ? 'soft' : 'ghost'}
              title={t('ai.global.modelSettings')}
              aria-label={t('ai.global.modelSettings')}
              aria-expanded={modelSettingsOpen}
              onClick={() => setModelSettingsOpen(v => !v)}
            >
              <SlidersHorizontal className="h-3.5 w-3.5" />
            </Button>
          )}
          <Button
            size="iconSm"
            variant="ghost"
            title={t('common.close')}
            aria-label={t('common.close')}
            onClick={() => setOpen(false)}
          >
            <X className="h-4 w-4" />
          </Button>
        </div>
      </div>

      {modelSettingsOpen && llmOptions.length > 0 && (
        <div className="shrink-0 space-y-2 border-b border-border bg-surface-muted/35 px-4 py-2.5">
          <div className="flex items-center justify-between gap-2 text-[11px] text-ink-muted">
            <span>{t('ai.global.modelSettingsDesc')}</span>
            {hasModelOverride && (
              <button
                type="button"
                onClick={() => setLlmPref({ configId: '', model: '' })}
                className="font-medium text-brand-ink hover:underline"
              >
                {t('ai.global.resetModel')}
              </button>
            )}
          </div>
          <AiLlmOverridePicker
            layout="inline"
            options={llmOptions}
            configId={llmPref.configId}
            onConfigIdChange={configId => setLlmPref({ configId })}
            model={llmPref.model}
            onModelChange={model => setLlmPref({ model })}
          />
        </div>
      )}

      <div className="shrink-0 border-b border-border bg-surface-muted/20 px-4 py-2">
        <Segmented<GlobalAiTab>
          size="sm"
          value={activeTab}
          onChange={setSelectedTab}
          options={tabOptions}
          className="w-full justify-between"
        />
      </div>

      {activeTab === 'context' && activeContext?.kind === 'email' && (
        <GlobalAiEmailView key={activeContext.id} ctx={activeContext} />
      )}
      {activeTab === 'context' && activeContext?.kind === 'scenario-page' && (
        <GlobalAiScenarioPageView key={activeContext.id} ctx={activeContext} />
      )}
      {activeTab === 'context' && activeContext?.kind === 'builder' && (
        <GlobalAiBuilderView key={activeContext.id} ctx={activeContext} />
      )}
      {activeTab === 'scenario-gen' && (
        <GlobalAiScenarioFlowView listCtx={activeContext?.kind === 'scenarios-list' ? activeContext : null} />
      )}
      {activeTab === 'chat' && <GlobalAiChatView />}
    </div>
  );
}
