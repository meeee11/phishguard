import { useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Sparkles } from 'lucide-react';
import { toast } from 'sonner';
import {
  Alert, Badge, Button, CodeEditor, Field, Modal, ModalFooter, Select, Textarea,
} from '@/design-system';
import {
  aiDraft, generateSource, type AIDraftResponse, type BehaviorProfileConfig, type ResourceKind,
} from '@/api/builder';
import { listLlmConfigs } from '@/api/system';
import { useT } from '@/i18n';
import { prettyJson } from './builderShared';

interface AiDraftModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  kind: ResourceKind;
  current?: unknown;
  onAdopt: (draft: unknown) => void;
}

export function AiDraftModal({ open, onOpenChange, kind, current, onAdopt }: AiDraftModalProps) {
  const { t } = useT();
  const isCppMode = kind === 'behavior';
  const [prompt, setPrompt] = useState('');
  const [configId, setConfigId] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [result, setResult] = useState<AIDraftResponse | null>(null);
  const [cppSource, setCppSource] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setError('');
    setResult(null);
    setCppSource(null);
  }, [open, kind]);

  const llmQuery = useQuery({
    queryKey: ['llm-configs', 'builder-ai-draft'],
    queryFn: () => listLlmConfigs(1, 100),
    enabled: open,
    staleTime: 60_000,
  });
  const configs = llmQuery.data?.data ?? [];

  const hasCandidate = isCppMode ? cppSource !== null : result !== null;

  const generate = async () => {
    if (!prompt.trim()) return;
    setBusy(true);
    setError('');
    setResult(null);
    setCppSource(null);
    try {
      if (isCppMode) {
        const curBehavior = current && typeof current === 'object' ? (current as BehaviorProfileConfig) : undefined;
        const wsPaths = curBehavior?.files?.map(f => f.path).filter(Boolean);
        const res = await generateSource({
          prompt: prompt.trim(),
          ...(configId ? { config_id: configId } : {}),
          ...(wsPaths && wsPaths.length > 0 ? { workspace_paths: wsPaths } : {}),
        });
        setCppSource(res.source);
      } else {
        const res = await aiDraft({
          kind, prompt: prompt.trim(), current,
          ...(configId ? { config_id: configId } : {}),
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
      onAdopt(draft);
      toast.success(t('builder.v4.aiAdopted'));
      onOpenChange(false);
      return;
    }
    if (!result) return;
    onAdopt(result.draft);
    toast.success(t('builder.v4.aiAdopted'));
    onOpenChange(false);
  };

  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      size="xl"
      title={isCppMode ? t('builder.v4.aiCppTitle') : t('builder.v4.aiDraft')}
      description={isCppMode ? t('builder.v4.aiCppDesc') : t('builder.v4.aiDraftDesc')}
      footer={(
        <ModalFooter
          onCancel={() => onOpenChange(false)}
          onConfirm={() => (hasCandidate ? adopt() : void generate())}
          confirmLabel={hasCandidate ? t('builder.v4.aiAdopt') : t('builder.v4.aiGenerate')}
          confirmLoading={busy}
          confirmDisabled={!hasCandidate && !prompt.trim()}
        />
      )}
    >
      <div className="space-y-4">
        {error && <Alert tone="danger" title={error} />}
        <div className="flex flex-wrap items-center gap-2">
          <Badge size="sm" tone="info">{isCppMode ? 'C++17' : kind}</Badge>
          {result && (
            <Badge size="sm" tone={result.repaired ? 'warning' : 'success'}>
              {result.repaired ? 'repaired' : 'valid'} · {result.model}
            </Badge>
          )}
        </div>
        <Field label={t('builder.v4.aiModel')}>
          <Select
            size="sm"
            value={configId}
            onValueChange={setConfigId}
            options={[
              { value: '', label: t('builder.ai.defaultConfig') },
              ...configs.map(c => ({ value: c.id, label: c.name || c.model || c.id })),
            ]}
          />
        </Field>
        <Field label={t('builder.v4.aiPrompt')}>
          <Textarea
            rows={4}
            value={prompt}
            onChange={e => setPrompt(e.target.value)}
            placeholder={isCppMode ? t('builder.ai.promptPh') : t('builder.v4.aiPromptPh')}
          />
        </Field>
        {isCppMode && (
          <p className="rounded-lg border border-border bg-surface-muted/30 px-3 py-2 text-[11px] leading-relaxed text-ink-secondary">
            {t('builder.v4.cppGuideAiHint')}
          </p>
        )}
        {isCppMode && cppSource !== null && (
          <div className="space-y-2 rounded-xl border border-border bg-surface-muted/25 p-3">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-semibold text-ink">{t('builder.v4.aiCandidate')}</span>
              <Button size="xs" variant="ghost" onClick={() => setCppSource(null)}>
                {t('builder.v4.aiDiscard')}
              </Button>
            </div>
            <CodeEditor language="cpp" height="300px" value={cppSource} onChange={() => {}} readOnly />
          </div>
        )}
        {!isCppMode && result && (
          <div className="space-y-2 rounded-xl border border-border bg-surface-muted/25 p-3">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-semibold text-ink">{t('builder.v4.aiCandidate')}</span>
              <Button size="xs" variant="ghost" onClick={() => setResult(null)}>
                {t('builder.v4.aiDiscard')}
              </Button>
            </div>
            {result.validation_warnings.length > 0 && (
              <Alert tone="warning" title={result.validation_warnings.join('; ')} />
            )}
            <pre className="max-h-80 overflow-auto rounded-lg border border-border bg-surface p-3 font-mono text-[11px] text-ink-secondary">
              {prettyJson(result.draft)}
            </pre>
          </div>
        )}
        {!hasCandidate && (
          <p className="flex items-center gap-1.5 text-xs text-ink-muted">
            <Sparkles className="h-3.5 w-3.5" aria-hidden />
            {t('builder.v4.aiStageHint')}
          </p>
        )}
      </div>
    </Modal>
  );
}
