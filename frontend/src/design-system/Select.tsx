import * as SelectPrimitive from '@radix-ui/react-select';
import { Check, ChevronDown } from 'lucide-react';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { useFieldContext } from './fieldContext';

const SELECT_TRIGGER_BASE =
  'w-full rounded-lg border border-border-strong bg-surface text-sm text-ink placeholder:text-ink-placeholder shadow-xs transition-colors hover:border-ink-placeholder/65 focus:border-brand focus:outline-none focus:ring-2 focus:ring-brand/15 disabled:cursor-not-allowed disabled:opacity-55';
const EMPTY_SENTINEL = '__phishguard_empty__';

export interface SelectOption { value: string; label: string; description?: string; disabled?: boolean }
export interface SelectProps {
  value: string; onValueChange: (value: string) => void; options: SelectOption[];
  placeholder?: string; disabled?: boolean; hasError?: boolean; size?: 'sm' | 'md';
  className?: string; ariaLabel?: string; allowEmpty?: boolean; emptyLabel?: string;
}

export function Select({
  value, onValueChange, options, placeholder, disabled, hasError, size = 'md',
  className, ariaLabel, allowEmpty = false, emptyLabel,
}: SelectProps) {
  const { t } = useT();
  const field = useFieldContext();
  const resolvedError = hasError ?? field?.hasError ?? false;
  const resolvedEmptyLabel = emptyLabel ?? t('common.all');
  const hasExplicitEmpty = options.some(opt => opt.value === '');
  const supportsEmpty = allowEmpty || hasExplicitEmpty;
  const internalValue = value === '' ? (supportsEmpty ? EMPTY_SENTINEL : undefined) : value;
  const selectedLabel = value === ''
    ? supportsEmpty ? (options.find(opt => opt.value === '')?.label ?? resolvedEmptyLabel) : undefined
    : options.find(opt => opt.value === value)?.label;

  return (
    <SelectPrimitive.Root value={internalValue} onValueChange={v => onValueChange(v === EMPTY_SENTINEL ? '' : v)} disabled={disabled}>
      <SelectPrimitive.Trigger
        id={field?.id} title={selectedLabel} aria-label={ariaLabel}
        aria-invalid={resolvedError ? true : undefined} aria-describedby={field?.describedBy}
        className={cn(
          SELECT_TRIGGER_BASE,
          'group flex items-center justify-between gap-2 text-left [&>span]:min-w-0 [&>span]:truncate data-[placeholder]:text-ink-placeholder',
          size === 'sm' ? 'h-8 px-2.5 text-xs' : 'h-9 px-3 text-sm',
          resolvedError && 'border-danger focus:border-danger focus:ring-danger/15',
          className,
        )}
      >
        <SelectPrimitive.Value placeholder={placeholder ?? t('common.selectPlaceholder')} />
        <SelectPrimitive.Icon asChild><ChevronDown className="h-3.5 w-3.5 shrink-0 text-ink-muted transition-transform duration-150 group-data-[state=open]:rotate-180" /></SelectPrimitive.Icon>
      </SelectPrimitive.Trigger>
      <SelectPrimitive.Portal>
        <SelectPrimitive.Content position="popper" sideOffset={4} collisionPadding={12} className="animate-pop-in z-[60] max-h-64 min-w-[var(--radix-select-trigger-width)] max-w-[calc(100vw-2rem)] overflow-hidden rounded-lg border border-border-strong bg-surface p-1 shadow-popover">
          <SelectPrimitive.Viewport className="overscroll-contain p-0.5">
            {allowEmpty && !hasExplicitEmpty && (
              <SelectPrimitive.Item value={EMPTY_SENTINEL} className="relative flex cursor-pointer items-center rounded-md py-1.5 pr-8 pl-2.5 text-sm text-ink-secondary outline-none select-none data-[highlighted]:bg-surface-hover data-[highlighted]:text-ink">
                <SelectPrimitive.ItemText>{resolvedEmptyLabel}</SelectPrimitive.ItemText>
                <SelectPrimitive.ItemIndicator className="absolute right-2"><Check className="h-3.5 w-3.5 text-brand" /></SelectPrimitive.ItemIndicator>
              </SelectPrimitive.Item>
            )}
            {options.map(opt => {
              const itemValue = opt.value === '' ? EMPTY_SENTINEL : opt.value;
              return (
                <SelectPrimitive.Item
                  key={itemValue} value={itemValue} disabled={opt.disabled}
                  className="relative flex cursor-pointer flex-col rounded-md py-1.5 pr-8 pl-2.5 text-sm text-ink outline-none select-none data-[disabled]:pointer-events-none data-[disabled]:opacity-45 data-[highlighted]:bg-surface-hover"
                >
                  <SelectPrimitive.ItemText>{opt.label}</SelectPrimitive.ItemText>
                  {opt.description && <span className="text-[11px] text-ink-muted">{opt.description}</span>}
                  <SelectPrimitive.ItemIndicator className={cn('absolute right-2', opt.description ? 'top-2' : 'top-1/2 -translate-y-1/2')}>
                    <Check className="h-3.5 w-3.5 text-brand" />
                  </SelectPrimitive.ItemIndicator>
                </SelectPrimitive.Item>
              );
            })}
          </SelectPrimitive.Viewport>
        </SelectPrimitive.Content>
      </SelectPrimitive.Portal>
    </SelectPrimitive.Root>
  );
}
