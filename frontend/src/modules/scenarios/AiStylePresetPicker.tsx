import { Sparkles } from 'lucide-react';
import type { ScenarioAiStylePreset } from '@/api/content';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';

export type AiStyleOptionValue = 'auto' | ScenarioAiStylePreset;

interface StylePresetMeta {
  value: AiStyleOptionValue;
  labelKey: TranslationKey;
  hintKey: TranslationKey;
}

const ALL_STYLE_META: ReadonlyArray<StylePresetMeta> = [
  { value: 'auto', labelKey: 'scenarios.ai.style.auto', hintKey: 'scenarios.ai.styleHint.auto' },
  { value: 'corporate_portal', labelKey: 'scenarios.ai.style.corporatePortal', hintKey: 'scenarios.ai.styleHint.corporatePortal' },
  { value: 'security_notice', labelKey: 'scenarios.ai.style.securityNotice', hintKey: 'scenarios.ai.styleHint.securityNotice' },
  { value: 'verification_card', labelKey: 'scenarios.ai.style.verificationCard', hintKey: 'scenarios.ai.styleHint.verificationCard' },
  { value: 'awareness_debrief', labelKey: 'scenarios.ai.style.awarenessDebrief', hintKey: 'scenarios.ai.styleHint.awarenessDebrief' },
  { value: 'minimal_modern', labelKey: 'scenarios.ai.style.minimalModern', hintKey: 'scenarios.ai.styleHint.minimalModern' },
];

function WireframePreview({ kind, active }: { kind: AiStyleOptionValue; active: boolean }) {
  const frameCls = cn(
    'relative h-11 w-full overflow-hidden rounded-md border transition-colors',
    active ? 'border-brand/70' : 'border-border/90 group-hover/style:border-border-strong',
  );

  if (kind === 'auto') {
    return (
      <div className={cn(frameCls, 'flex items-center justify-center gap-1.5 bg-surface-muted/70 px-2')} aria-hidden>
        <div className="flex h-6 w-8 flex-col justify-between rounded-[3px] border border-border-strong/70 bg-surface p-1">
          <div className="h-1 w-4 rounded-xs bg-ink/35" />
          <div className="h-1.5 w-full rounded-xs bg-brand/60" />
        </div>
        <Sparkles className="h-3 w-3 shrink-0 text-brand" />
        <div className="grid h-6 w-8 grid-cols-3 overflow-hidden rounded-[3px] border border-border-strong/70 bg-surface">
          <div className="bg-ink/75" />
          <div className="col-span-2 flex flex-col justify-center gap-0.5 px-1">
            <div className="h-0.5 w-3 bg-ink/40" />
            <div className="h-1 w-full rounded-[1px] bg-ink/20" />
          </div>
        </div>
      </div>
    );
  }

  if (kind === 'corporate_portal') {
    return (
      <div className={cn(frameCls, 'grid grid-cols-12 bg-surface')} aria-hidden>
        <div className="col-span-5 flex flex-col justify-between bg-ink/85 p-1.5">
          <div className="h-1 w-5 rounded-xs bg-surface/80" />
          <div className="space-y-0.5">
            <div className="h-0.5 w-full bg-surface/35" />
            <div className="h-0.5 w-3/4 bg-surface/25" />
          </div>
        </div>
        <div className="col-span-7 flex flex-col justify-center gap-1 px-2">
          <div className="h-1 w-7 rounded-xs bg-ink/60" />
          <div className="h-1.5 w-full rounded-[2px] border border-border-strong bg-surface-muted/60" />
          <div className="h-1.5 w-8 rounded-[2px] bg-brand/85" />
        </div>
      </div>
    );
  }

  if (kind === 'security_notice') {
    return (
      <div className={cn(frameCls, 'flex flex-col bg-surface-muted/75')} aria-hidden>
        <div className="flex h-2.5 shrink-0 items-center justify-between bg-ink/85 px-1.5">
          <div className="h-0.5 w-5 bg-surface/80" />
          <div className="h-0.5 w-3 bg-surface/40" />
        </div>
        <div className="mx-auto my-1 flex w-4/5 flex-1 flex-col justify-between border border-border-strong/80 bg-surface px-1.5 py-1">
          <div className="flex items-center justify-between border-b border-border pb-0.5">
            <div className="h-1 w-7 bg-ink/65" />
            <div className="h-0.5 w-3 bg-ink-muted/45" />
          </div>
          <div className="h-1.5 w-7 rounded-[2px] bg-brand/85" />
        </div>
      </div>
    );
  }

  if (kind === 'verification_card') {
    return (
      <div className={cn(frameCls, 'flex flex-col items-center justify-center gap-0.5 bg-surface-muted/85 px-2.5 py-1')} aria-hidden>
        <div className="flex w-3/4 items-center gap-1">
          <div className="h-1.5 w-1.5 rounded-[2px] bg-ink/70" />
          <div className="h-0.5 w-6 bg-ink/55" />
        </div>
        <div className="flex w-3/4 flex-col gap-1 rounded-[3px] border border-border-strong bg-surface p-1">
          <div className="h-1.5 w-full rounded-[1px] border border-border bg-surface-muted/40" />
          <div className="h-1.5 w-full rounded-[1px] bg-info/80" />
        </div>
      </div>
    );
  }

  if (kind === 'awareness_debrief') {
    return (
      <div className={cn(frameCls, 'flex flex-col justify-center gap-1 bg-surface-muted/45 px-2.5 py-1.5')} aria-hidden>
        <div className="h-0.5 w-4 bg-success" />
        <div className="h-1 w-10 bg-ink/65" />
        <div className="space-y-0.5 border-t border-border pt-1">
          <div className="flex items-center gap-1">
            <span className="h-1 w-2 bg-success/75" />
            <span className="h-0.5 flex-1 bg-ink/30" />
          </div>
          <div className="flex items-center gap-1">
            <span className="h-1 w-2 bg-success/75" />
            <span className="h-0.5 w-4/5 bg-ink/25" />
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className={cn(frameCls, 'flex flex-col justify-between bg-surface px-2.5 py-1.5')} aria-hidden>
      <div className="flex items-center justify-between border-b border-border pb-0.5">
        <div className="h-0.5 w-6 bg-ink/50" />
        <div className="h-0.5 w-3 bg-ink-muted/40" />
      </div>
      <div className="space-y-1">
        <div className="h-1.5 w-full border border-border-strong/80" />
        <div className="h-1.5 w-9 bg-ink" />
      </div>
    </div>
  );
}

export function AiStylePresetPicker<T extends AiStyleOptionValue>({
  value,
  onChange,
  includeAuto = false,
  compact = false,
}: {
  value: T;
  onChange: (next: T) => void;
  includeAuto?: boolean;
  compact?: boolean;
}) {
  const { t } = useT();
  const items = includeAuto ? ALL_STYLE_META : ALL_STYLE_META.filter(item => item.value !== 'auto');

  return (
    <div
      role="radiogroup"
      aria-label={t('scenarios.aiModal.styleLabel')}
      className={cn(
        'grid gap-2',
        compact ? 'grid-cols-2 sm:grid-cols-5' : 'grid-cols-2 sm:grid-cols-3 lg:grid-cols-6',
      )}
    >
      {items.map((item, idx) => {
        const active = value === item.value;
        return (
          <button
            key={item.value}
            type="button"
            role="radio"
            aria-checked={active}
            tabIndex={active ? 0 : -1}
            title={t(item.hintKey)}
            onClick={() => onChange(item.value as T)}
            onKeyDown={e => {
              const nextIdx =
                e.key === 'ArrowRight' || e.key === 'ArrowDown' ? (idx + 1) % items.length
                : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? (idx - 1 + items.length) % items.length
                : e.key === 'Home' ? 0
                : e.key === 'End' ? items.length - 1 : null;
              if (nextIdx === null) return;
              e.preventDefault();
              onChange(items[nextIdx]!.value as T);
              e.currentTarget.parentElement?.querySelectorAll<HTMLButtonElement>('[role="radio"]')?.[nextIdx]?.focus();
            }}
            className={cn(
              'group/style flex flex-col gap-1.5 rounded-lg border p-1.5 text-left transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand',
              active
                ? 'border-brand bg-surface shadow-xs ring-1 ring-brand/20'
                : 'border-border bg-surface/85 hover:border-border-strong hover:bg-surface',
            )}
          >
            <WireframePreview kind={item.value} active={active} />
            <div className="min-w-0 px-0.5">
              <div className={cn('truncate text-[11px] font-semibold leading-tight', active ? 'text-brand-ink' : 'text-ink')}>
                {t(item.labelKey)}
              </div>
              {!compact && (
                <div className="mt-0.5 truncate text-[10px] leading-tight text-ink-muted">
                  {t(item.hintKey)}
                </div>
              )}
            </div>
          </button>
        );
      })}
    </div>
  );
}
