import { useEffect, useMemo, useState } from 'react';
import { Sparkles } from 'lucide-react';
import { toast } from 'sonner';
import {
  aiDraft, generateSource, type AIDraftResponse, type BehaviorProfileConfig, type ResourceKind,
} from '@/api/builder';
import { Alert, Badge, Button, CodeEditor, Field, Textarea } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { prettyJson } from '@/modules/builder/builderShared';
import { AiQuickPromptChips } from './AiStudio';
import { useGlobalAi, type BuilderAiContextData } from './globalAiStore';

const BUILDER_QUICK_PROMPTS: Partial<Record<ResourceKind, ReadonlyArray<{ labelKey: TranslationKey; promptKey: TranslationKey }>>> = {
  behavior: [
    { labelKey: 'builder.ai.sample.sysInfoLabel', promptKey: 'builder.ai.sample.sysInfoPrompt' },
    { labelKey: 'builder.ai.sample.screenCapLabel', promptKey: 'builder.ai.sample.screenCapPrompt' },
  ],
  packaging: [
    { labelKey: 'builder.ai.sample.decoyZipLabel', promptKey: 'builder.ai.sample.decoyZipPrompt' },
  ],
  transport: [
    { labelKey: 'builder.ai.sample.jsonRetryLabel', promptKey: 'builder.ai.sample.jsonRetryPrompt' },
  ],
};

export function GlobalAiBuilderView({ ctx }: { ctx: BuilderAiContextData }) {
  const { t } = useT();
  const { llmPref, intent, consumeIntent } = useGlobalAi();
  const kind = ctx.resourceKind;
  const isCppMode = kind === 'behavior';

  const [prompt, setPrompt] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [result, setResult] = useState<AIDraftResponse | null>(null);
  const [cppSource, setCppSource] = useState<string | null>(null);

  useEffect(() => {
    setError('');
    setResult(null);
    setCppSource(null);
  }, [kind]);

  useEffect(() => {
    if (!intent) return;
    if (intent.builderKind && intent.builderKind !== kind) {
      ctx.onSelectKind?.(intent.builderKind);
    }
    consumeIntent(intent.seq);
  }, [intent, kind, ctx, consumeIntent]);

  const hasCandidate = isCppMode ? cppSource !== null : result !== null;

  const quickPromptItems = useMemo(
    () => (BUILDER_QUICK_PROMPTS[kind] ?? []).map(item => ({
      id: item.labelKey,
      label: t(item.labelKey),
      onSelect: () => setPrompt(t(item.promptKey)),
    })),
    [kind, t],
  );

  const generate = async () => {
    if (!prompt.trim() || busy) return;
    setBusy(true);
    setError('');
    setResult(null);
    setCppSource(null);
    const trimmedModel = llmPref.model.trim();
    try {
      if (isCppMode) {
        const curBehavior = ctx.current && typeof ctx.current === 'object' ? (ctx.current as BehaviorProfileConfig) : undefined;
        const wsPaths = curBehavior?.files?.map(f => f.path).filter(Boolean);
        const res = await generateSource({
          prompt: prompt.trim(),
          ...(llmPref.configId ? { config_id: llmPref.configId } : {}),
          ...(trimmedModel ? { model: trimmedModel } : {}),
          ...(wsPaths && wsPaths.length > 0 ? { workspace_paths: wsPaths } : {}),
        });
        setCppSource(res.source);
      } else {
        const res = await aiDraft({
          kind,
          prompt: prompt.trim(),
          current: ctx.current,
          ...(llmPref.configId ? { config_id: llmPref.configId } : {}),
          ...(trimmedModel ? { model: trimmedModel } : {}),
        });
        setResult(res);
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : t('builder.opFailed'));
    } finally {
      setBusy(false);
    }
  };

  const adopt = () => {
    if (isCppMode) {
      if (cppSource === null) return;
      const draft: BehaviorProfileConfig = {
        schema_version: 4,
        custom_source: cppSource,
      };
      ctx.onAdopt(draft);
      toast.success(t('builder.v4.aiAdopted'));
      setCppSource(null);
      return;
    }
    if (!result) return;
    ctx.onAdopt(result.draft);
    toast.success(t('builder.v4.aiAdopted'));
    setResult(null);
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="min-h-0 flex-1 space-y-3.5 overflow-y-auto overscroll-contain p-4">
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge size="sm" tone="info">{isCppMode ? 'C++17' : kind}</Badge>
          {result && (
            <Badge size="sm" tone={result.repaired ? 'warning' : 'success'}>
              {result.repaired ? 'repaired' : 'valid'} · {result.model}
            </Badge>
          )}
        </div>

        <p className="text-xs leading-relaxed text-ink-secondary">
          {isCppMode ? t('builder.v4.aiCppDesc') : t('builder.v4.aiDraftDesc')}
        </p>

        {error && <Alert tone="danger" title={error} />}

        <AiQuickPromptChips
          variant="pill"
          label={t('builder.ai.samplesLabel')}
          items={quickPromptItems}
          disabled={busy}
        />

        <Field label={t('builder.v4.aiPrompt')}>
          <Textarea
            rows={4}
            value={prompt}
            disabled={busy}
            onChange={e => setPrompt(e.target.value)}
            onKeyDown={e => {
              if ((e.ctrlKey || e.metaKey) && e.key === 'Enter' && prompt.trim() && !busy) {
                e.preventDefault();
                void generate();
              }
            }}
            placeholder={isCppMode ? t('builder.ai.promptPh') : t('builder.v4.aiPromptPh')}
            className="text-xs"
          />
        </Field>

        {isCppMode && (
          <p className="rounded-lg border border-border bg-surface-muted/30 px-3 py-2 text-[11px] leading-relaxed text-ink-secondary">
            {t('builder.v4.cppGuideAiHint')}
          </p>
        )}

        {isCppMode && cppSource !== null && (
          <div className="space-y-2 rounded-xl border border-border bg-surface-muted/25 p-2.5">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-semibold text-ink">{t('builder.v4.aiCandidate')}</span>
              <Button size="xs" variant="ghost" onClick={() => setCppSource(null)}>
                {t('builder.v4.aiDiscard')}
              </Button>
            </div>
            <CodeEditor language="cpp" height="240px" value={cppSource} onChange={() => {}} readOnly />
          </div>
        )}

        {!isCppMode && result && (
          <div className="space-y-2 rounded-xl border border-border bg-surface-muted/25 p-2.5">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-semibold text-ink">{t('builder.v4.aiCandidate')}</span>
              <Button size="xs" variant="ghost" onClick={() => setResult(null)}>
                {t('builder.v4.aiDiscard')}
              </Button>
            </div>
            {result.validation_warnings.length > 0 && (
              <Alert tone="warning" title={result.validation_warnings.join('; ')} />
            )}
            <pre className="max-h-64 overflow-auto rounded-lg border border-border bg-surface p-2.5 font-mono text-[11px] text-ink-secondary">
              {prettyJson(result.draft)}
            </pre>
          </div>
        )}

        {!hasCandidate && (
          <p className="flex items-center gap-1.5 text-[11px] text-ink-muted">
            <Sparkles className="h-3.5 w-3.5 shrink-0" aria-hidden />
            {t('builder.v4.aiStageHint')}
          </p>
        )}
      </div>

      <div className="flex shrink-0 items-center justify-end gap-2 border-t border-border bg-surface-muted/30 p-3.5">
        {hasCandidate && (
          <Button
            size="sm"
            variant="secondary"
            disabled={busy || !prompt.trim()}
            onClick={() => void generate()}
          >
            {t('builder.v4.aiGenerate')}
          </Button>
        )}
        <Button
          size="sm"
          variant="primary"
          loading={busy}
          disabled={!hasCandidate && !prompt.trim()}
          onClick={() => (hasCandidate ? adopt() : void generate())}
        >
          <Sparkles className="h-3.5 w-3.5" />
          {hasCandidate ? t('builder.v4.aiAdopt') : t('builder.v4.aiGenerate')}
        </Button>
      </div>
    </div>
  );
}
