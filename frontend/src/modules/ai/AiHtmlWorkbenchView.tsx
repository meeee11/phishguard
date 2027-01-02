import type { ReactNode } from 'react';
import { useEffect, useRef, useState } from 'react';
import { Sparkles, Square, Wand2, Wrench } from 'lucide-react';
import { toast } from 'sonner';
import { Badge, Button, Segmented, Textarea } from '@/design-system';
import { useT } from '@/i18n';
import { useAiHtmlStream } from '@/lib/useAiHtmlStream';
import { AiQuickPromptChips, AiStagedCandidateBanner, AiUndoStrip } from './AiStudio';
import { useGlobalAi, type EmailAiMode } from './globalAiStore';

interface AiWorkbenchQuickPromptItem {
  id: string;
  label: string;
  onSelect: (setPrompt: (value: string) => void) => void;
}

interface AiHtmlWorkbenchLabels {
  modeLabels: Record<EmailAiMode, string>;
  fixBadgeCount: number;
  needCurrentHtml: string;
  successToast: string;
  stoppedToast: string;
  streamingText: string;
  readyText: string;
  stoppedText: string;
  stopLabel: string;
  acceptLabel: string;
  discardLabel: string;
  undoHint: string;
  undoLabel: string;
  quickPromptsLabel: string;
  placeholders: Record<EmailAiMode, string>;
  runLabels: { generate: string; polish: string; fix: string };
}

interface TurnEntry {
  id: number;
  mode: EmailAiMode;
  prompt: string;
}

interface AiHtmlWorkbenchViewProps {
  currentHtml: string;
  disabled?: boolean;
  onApplyHtml: (nextHtml: string) => void;
  onCandidateChange: (candidateHtml: string | null) => void;
  createStream: (opts: { mode: EmailAiMode; prompt: string; signal: AbortSignal }) => AsyncIterable<string>;
  renderOptions?: (mode: EmailAiMode) => ReactNode;
  quickPrompts: ReadonlyArray<AiWorkbenchQuickPromptItem>;
  labels: AiHtmlWorkbenchLabels;
}

/**
 * Shared HTML workbench UI for Email and Scenario Page AI drawers.
 * Owns mode switching, staged-candidate review, undo banner, turn history,
 * quick prompt chips, intent auto-run, and streaming prompt submission.
 */
export function AiHtmlWorkbenchView({
  currentHtml,
  disabled = false,
  onApplyHtml,
  onCandidateChange,
  createStream,
  renderOptions,
  quickPrompts,
  labels,
}: AiHtmlWorkbenchViewProps) {
  const { t } = useT();
  const { intent, consumeIntent } = useGlobalAi();
  const [mode, setMode] = useState<EmailAiMode>('generate');
  const [prompt, setPrompt] = useState('');
  const [turns, setTurns] = useState<TurnEntry[]>([]);
  const seqRef = useRef(0);

  const ai = useAiHtmlStream({
    currentHtml,
    onApplyHtml,
    onCandidateChange,
    successToast: labels.successToast,
    stoppedToast: labels.stoppedToast,
  });
  const { streaming, staged, prevHtml } = ai;

  const runStream = async (overrideMode?: EmailAiMode, overridePrompt?: string) => {
    if (disabled || streaming) return;
    const activeMode = overrideMode ?? mode;
    const activePrompt = (overridePrompt ?? prompt).trim();
    if ((activeMode === 'generate' || activeMode === 'refine') && !activePrompt) return;
    if ((activeMode === 'refine' || activeMode === 'polish' || activeMode === 'fix') && !currentHtml.trim()) {
      toast.info(labels.needCurrentHtml);
      return;
    }

    seqRef.current += 1;
    const label = activePrompt || labels.modeLabels[activeMode];
    setTurns(prev => [...prev.slice(-7), { id: seqRef.current, mode: activeMode, prompt: label }]);

    await ai.start(signal => createStream({ mode: activeMode, prompt: activePrompt, signal }));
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

  const canRun = !disabled && !streaming && (
    mode === 'polish' || mode === 'fix'
      ? Boolean(currentHtml.trim())
      : Boolean(prompt.trim())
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
            { value: 'generate', label: labels.modeLabels.generate },
            { value: 'refine', label: labels.modeLabels.refine },
            { value: 'polish', label: labels.modeLabels.polish },
            {
              value: 'fix',
              label: labels.fixBadgeCount > 0 ? `${labels.modeLabels.fix} (${labels.fixBadgeCount})` : labels.modeLabels.fix,
            },
          ]}
        />

        {renderOptions?.(mode)}

        {!disabled && (
          <AiStagedCandidateBanner
            streaming={streaming}
            staged={staged}
            streamingText={labels.streamingText}
            readyText={labels.readyText}
            stoppedText={labels.stoppedText}
            stopLabel={labels.stopLabel}
            acceptLabel={labels.acceptLabel}
            discardLabel={labels.discardLabel}
            onStop={ai.stop}
            onAccept={handleAccept}
            onDiscard={ai.discard}
          />
        )}

        {prevHtml !== null && !streaming && staged === null && (
          <AiUndoStrip hint={labels.undoHint} undoLabel={labels.undoLabel} onUndo={ai.undo} />
        )}

        {turns.length > 0 && (
          <div className="space-y-1.5">
            <div className="text-[11px] font-medium text-ink-muted">{t('ai.global.recentTurns')}</div>
            <div className="space-y-1.5">
              {turns.map(item => (
                <div key={item.id} className="rounded-lg border border-border bg-surface-muted/35 px-2.5 py-2 text-xs">
                  <div className="flex items-center gap-1.5">
                    <Badge size="sm" tone="brand">{labels.modeLabels[item.mode]}</Badge>
                    <span className="min-w-0 flex-1 truncate text-ink">{item.prompt}</span>
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}

        <AiQuickPromptChips
          variant="compact"
          label={labels.quickPromptsLabel}
          items={quickPrompts.map(item => ({
            id: item.id,
            label: item.label,
            onSelect: () => item.onSelect(setPrompt),
          }))}
          disabled={disabled || streaming}
        />
      </div>

      <div className="shrink-0 space-y-2 border-t border-border bg-surface-muted/30 p-3.5">
        <Textarea
          rows={3}
          value={prompt}
          disabled={disabled || streaming}
          onChange={e => setPrompt(e.target.value)}
          onKeyDown={e => {
            if ((e.ctrlKey || e.metaKey || !e.shiftKey) && e.key === 'Enter' && canRun) {
              e.preventDefault();
              void runStream();
            }
          }}
          placeholder={labels.placeholders[mode]}
          className="bg-surface text-xs"
        />
        <div className="flex items-center justify-between gap-2">
          <span className="text-[11px] text-ink-muted">{t('ai.global.liveProjectHint')}</span>
          {streaming ? (
            <Button size="sm" variant="dangerOutline" onClick={ai.stop}>
              <Square className="h-3 w-3 fill-current" />{labels.stopLabel}
            </Button>
          ) : (
            <Button size="sm" variant="primary" disabled={!canRun} onClick={() => void runStream()}>
              {mode === 'polish' ? <Wand2 className="h-3.5 w-3.5" /> : mode === 'fix' ? <Wrench className="h-3.5 w-3.5" /> : <Sparkles className="h-3.5 w-3.5" />}
              {mode === 'polish' ? labels.runLabels.polish : mode === 'fix' ? labels.runLabels.fix : labels.runLabels.generate}
            </Button>
          )}
        </div>
      </div>
    </div>
  );
}
