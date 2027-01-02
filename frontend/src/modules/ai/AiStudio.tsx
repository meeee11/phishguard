import {
  AlertTriangle, Check, CheckCircle2, Sparkles, Square, Undo2, Wand2, X,
} from 'lucide-react';
import {
  Button, Field, Input, Select, type SelectOption,
} from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import type { StagedHtmlCandidate } from '@/lib/useAiHtmlStream';

export interface AiQuickPromptItem {
  id: string;
  label: string;
  onSelect: () => void;
}

export function AiLlmOverridePicker({
  options,
  configId,
  onConfigIdChange,
  model,
  onModelChange,
  layout = 'grid',
  disabled = false,
  className,
}: {
  options: SelectOption[];
  configId: string;
  onConfigIdChange: (value: string) => void;
  model?: string;
  onModelChange?: (value: string) => void;
  layout?: 'inline' | 'grid';
  disabled?: boolean;
  className?: string;
}) {
  const { t } = useT();
  const showModel = onModelChange !== undefined;

  if (options.length === 0) return null;

  if (layout === 'inline') {
    return (
      <div className={cn('flex flex-wrap items-center gap-2', className)}>
        <Select
          size="sm"
          value={configId}
          onValueChange={onConfigIdChange}
          disabled={disabled}
          allowEmpty
          emptyLabel={t('llm.overrideConfigDefault')}
          className="min-w-0 flex-1 bg-surface"
          options={options}
        />
        {showModel && (
          <Input
            value={model ?? ''}
            disabled={disabled}
            onChange={e => onModelChange(e.target.value)}
            placeholder={t('llm.overrideModelPlaceholder')}
            className="h-8 min-w-0 flex-1 bg-surface font-mono text-xs"
          />
        )}
      </div>
    );
  }

  return (
    <div className={cn('grid gap-2.5', showModel && 'sm:grid-cols-2', className)}>
      <Field label={t('llm.overrideConfigDefault')}>
        <Select
          size="sm"
          value={configId}
          onValueChange={onConfigIdChange}
          disabled={disabled}
          allowEmpty
          emptyLabel={t('llm.overrideConfigDefault')}
          options={options}
        />
      </Field>
      {showModel && (
        <Field label={t('llm.overrideModelPlaceholder')}>
          <Input
            value={model ?? ''}
            disabled={disabled}
            onChange={e => onModelChange(e.target.value)}
            placeholder={t('llm.overrideModelPlaceholder')}
            className="h-8 font-mono text-xs"
          />
        </Field>
      )}
    </div>
  );
}

export function AiQuickPromptChips({
  label,
  hint,
  items,
  variant = 'pill',
  disabled = false,
  className,
}: {
  label: string;
  hint?: string;
  items: ReadonlyArray<AiQuickPromptItem>;
  variant?: 'compact' | 'pill';
  disabled?: boolean;
  className?: string;
}) {
  if (items.length === 0) return null;

  if (variant === 'pill') {
    return (
      <div className={cn('space-y-1.5', className)}>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-[11px] font-medium text-ink-secondary">{label}</span>
          {hint && <span className="text-[11px] text-ink-muted">{hint}</span>}
        </div>
        <div className="flex flex-wrap gap-1.5">
          {items.map(item => (
            <button
              key={item.id}
              type="button"
              disabled={disabled}
              onClick={item.onSelect}
              className="inline-flex items-center gap-1 rounded-lg border border-border bg-surface-muted/45 px-2.5 py-1 text-left text-[11px] font-medium text-ink-secondary transition-colors hover:border-brand-border hover:bg-brand-soft/45 hover:text-brand-ink disabled:cursor-not-allowed disabled:opacity-50"
            >
              <Wand2 className="h-3 w-3 shrink-0 text-brand" aria-hidden />
              <span>{item.label}</span>
            </button>
          ))}
        </div>
      </div>
    );
  }

  return (
    <div className={cn('space-y-1.5', className)}>
      <span className="block text-[11px] font-medium text-ink-muted">{label}</span>
      <div className="flex flex-wrap gap-1.5">
        {items.map(item => (
          <button
            key={item.id}
            type="button"
            disabled={disabled}
            onClick={item.onSelect}
            className="rounded-md border border-border bg-surface px-2 py-1 text-left text-[11px] leading-snug text-ink-secondary transition-colors hover:border-brand-border hover:text-brand-ink disabled:cursor-not-allowed disabled:opacity-50"
          >
            {item.label}
          </button>
        ))}
      </div>
    </div>
  );
}

export function AiStagedCandidateBanner({
  streaming,
  staged,
  streamingText,
  readyText,
  stoppedText,
  stopLabel,
  acceptLabel,
  discardLabel,
  onStop,
  onAccept,
  onDiscard,
}: {
  streaming: boolean;
  staged: StagedHtmlCandidate | null;
  streamingText: string;
  readyText: string;
  stoppedText: string;
  stopLabel: string;
  acceptLabel: string;
  discardLabel: string;
  onStop: () => void;
  onAccept: () => void;
  onDiscard: () => void;
}) {
  if (!streaming && staged === null) return null;

  return (
    <div
      role="status"
      aria-live="polite"
      className={cn(
        'space-y-2 rounded-xl border px-3 py-2.5 text-xs shadow-2xs',
        streaming
          ? 'border-brand-border bg-brand-soft/45 text-brand-ink'
          : staged?.stopped
            ? 'border-warning-border bg-warning-soft/55 text-warning-ink'
            : 'border-success-border bg-success-soft/55 text-success-ink',
      )}
    >
      <div className="flex items-start gap-2">
        {streaming ? (
          <Sparkles className="mt-0.5 h-3.5 w-3.5 shrink-0 animate-pulse text-brand" aria-hidden />
        ) : staged?.stopped ? (
          <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-warning" aria-hidden />
        ) : (
          <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0 text-success" aria-hidden />
        )}
        <span className="leading-relaxed font-medium">
          {streaming ? streamingText : staged?.stopped ? stoppedText : readyText}
        </span>
      </div>
      <div className="flex flex-wrap items-center justify-end gap-1.5">
        {streaming ? (
          <Button size="xs" variant="dangerOutline" onClick={onStop}>
            <Square className="h-3 w-3 fill-current" />{stopLabel}
          </Button>
        ) : (
          <>
            <Button size="xs" variant="secondary" onClick={onDiscard}>
              <X className="h-3 w-3" />{discardLabel}
            </Button>
            <Button size="xs" variant="primary" disabled={!staged?.html.trim()} onClick={onAccept}>
              <Check className="h-3 w-3" />{acceptLabel}
            </Button>
          </>
        )}
      </div>
    </div>
  );
}

export function AiUndoStrip({
  hint,
  undoLabel,
  onUndo,
}: {
  hint: string;
  undoLabel: string;
  onUndo: () => void;
}) {
  return (
    <div className="flex items-center justify-between gap-2 rounded-lg border border-border bg-surface-muted/35 px-3 py-2 text-xs text-ink-secondary">
      <span className="truncate">{hint}</span>
      <Button size="xs" variant="ghost" onClick={onUndo}>
        <Undo2 className="h-3 w-3" />{undoLabel}
      </Button>
    </div>
  );
}
