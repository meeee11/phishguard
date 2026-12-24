import { useMemo, useState } from 'react';
import { Sparkles, Wand2 } from 'lucide-react';
import { toast } from 'sonner';
import {
  Alert, Button, CodeEditor, CopyButton, Field, Modal, Select, Textarea,
} from '@/design-system';
import { generateSource } from '@/api/builder';
import { useT } from '@/i18n';
import { useLlmConfigOptions } from '@/lib/useLlmConfigOptions';

interface AiSourceModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onApplySource: (source: string) => void;
}

export function AiSourceModal({ open, onOpenChange, onApplySource }: AiSourceModalProps) {
  const { t } = useT();
  const llmOptions = useLlmConfigOptions(open);
  const [prompt, setPrompt] = useState('');
  const [llmConfigId, setLlmConfigId] = useState('');
  const [generatedSource, setGeneratedSource] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const selectOptions = useMemo(
    () => [
      { value: '', label: t('builder.ai.defaultConfig') },
      ...llmOptions.options.map(opt => ({ value: opt.value, label: opt.label })),
    ],
    [llmOptions.options, t],
  );

  const handleGenerate = async () => {
    if (!prompt.trim()) return;
    setBusy(true);
    setError('');
    try {
      const res = await generateSource({
        prompt,
        ...(llmConfigId ? { config_id: llmConfigId } : {}),
      });
      setGeneratedSource(res.source);
      toast.success(t('builder.ai.generated'));
    } catch (e) {
      setError(e instanceof Error ? e.message : t('builder.opFailed'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      size="xl"
      expandable
      title={(
        <span className="inline-flex items-center gap-2">
          <Sparkles className="h-4 w-4 text-brand" aria-hidden />
          {t('builder.ai.openBtn')}
        </span>
      )}
      description={t('builder.ai.modalDesc')}
      footer={(
        <div className="flex w-full flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            {generatedSource && <CopyButton text={generatedSource} label={t('builder.ai.copySource')} />}
          </div>
          <div className="flex items-center gap-2">
            <Button size="sm" variant="secondary" onClick={() => onOpenChange(false)}>
              {t('common.close')}
            </Button>
            {generatedSource && (
              <Button
                size="sm"
                variant="primary"
                onClick={() => {
                  onApplySource(generatedSource);
                  onOpenChange(false);
                }}
              >
                {t('builder.ai.applyToAgent')}
              </Button>
            )}
          </div>
        </div>
      )}
    >
      <div className="space-y-4">
        {error && <Alert tone="danger" title={error} />}

        <div className="grid gap-3 md:grid-cols-[minmax(0,1fr)_240px]">
          <Field label={t('builder.ai.openBtn')}>
            <Textarea
              rows={3}
              value={prompt}
              onChange={e => setPrompt(e.target.value)}
              placeholder={t('builder.ai.promptPh')}
            />
          </Field>
          <div className="flex flex-col justify-between gap-3">
            <Field label={t('builder.ai.config')}>
              <Select
                value={llmConfigId}
                onValueChange={setLlmConfigId}
                options={selectOptions}
                placeholder={t('builder.ai.defaultConfig')}
              />
            </Field>
            <Button
              size="sm"
              variant="primary"
              loading={busy}
              disabled={!prompt.trim()}
              onClick={() => void handleGenerate()}
              className="w-full"
            >
              <Wand2 className="h-3.5 w-3.5" />
              {t('builder.ai.generate')}
            </Button>
          </div>
        </div>

        {generatedSource && (
          <div className="overflow-hidden rounded-lg border border-border">
            <CodeEditor
              language="cpp"
              height="340px"
              value={generatedSource}
              onChange={setGeneratedSource}
            />
          </div>
        )}
      </div>
    </Modal>
  );
}
