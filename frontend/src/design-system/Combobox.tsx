import { useMemo, useRef, useState } from 'react';
import * as PopoverPrimitive from '@radix-ui/react-popover';
import { Command } from 'cmdk';
import { Check, ChevronDown, Search, X } from 'lucide-react';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { useFieldContext } from './fieldContext';

export interface ComboboxOption {
  value: string; label: string; description?: string; badge?: string; keywords?: string[]; disabled?: boolean;
}
export interface ComboboxProps {
  value: string; onValueChange: (value: string) => void; options: ComboboxOption[];
  placeholder?: string; searchPlaceholder?: string; emptyText?: string; allowEmpty?: boolean;
  emptyLabel?: string; disabled?: boolean; hasError?: boolean; size?: 'sm' | 'md';
  className?: string; ariaLabel?: string;
  onSearchChange?: (search: string) => void;
  shouldFilter?: boolean;
}

const LARGE_OPTIONS_THRESHOLD = 120;
const MAX_VISIBLE_OPTIONS = 80;

export function Combobox({
  value, onValueChange, options, placeholder, searchPlaceholder, emptyText,
  allowEmpty = false, emptyLabel, disabled = false, hasError, size = 'md', className, ariaLabel,
  onSearchChange, shouldFilter = true,
}: ComboboxProps) {
  const { t } = useT();
  const field = useFieldContext();
  const resolvedError = hasError ?? field?.hasError ?? false;
  const resolvedPlaceholder = placeholder ?? t('common.selectPlaceholder');
  const resolvedEmptyLabel = emptyLabel ?? t('common.all');
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState('');
  const searchInputRef = useRef<HTMLInputElement>(null);
  const handleSearchChange = (next: string) => {
    setSearch(next);
    onSearchChange?.(next);
  };
  const largeList = shouldFilter && options.length > LARGE_OPTIONS_THRESHOLD;

  const selected = useMemo(() => options.find(opt => opt.value === value) ?? null, [options, value]);
  const indexedOptions = useMemo(() => {
    if (!open) return [];
    return options.map(opt => {
      const searchValue = [opt.value, opt.label, opt.description, opt.badge, ...(opt.keywords ?? [])].filter(Boolean).join(' ');
      return { opt, searchValue, searchLower: largeList ? searchValue.toLowerCase() : '' };
    });
  }, [open, options, largeList]);

  const { renderedOptions, truncatedCount } = useMemo(() => {
    if (!largeList) return { renderedOptions: indexedOptions, truncatedCount: 0 };
    const needle = search.trim().toLowerCase();
    const matched = needle ? indexedOptions.filter(item => item.searchLower.includes(needle)) : indexedOptions;
    if (matched.length <= MAX_VISIBLE_OPTIONS) return { renderedOptions: matched, truncatedCount: 0 };
    return { renderedOptions: matched.slice(0, MAX_VISIBLE_OPTIONS), truncatedCount: matched.length - MAX_VISIBLE_OPTIONS };
  }, [largeList, indexedOptions, search]);

  const displayLabel = selected ? selected.label : value === '' && allowEmpty ? resolvedEmptyLabel : '';
  const showClear = allowEmpty && value !== '' && !disabled;
  const chevron = <ChevronDown className={cn('h-3.5 w-3.5 shrink-0 text-ink-muted transition-transform duration-150', open && 'rotate-180')} aria-hidden />;

  return (
    <PopoverPrimitive.Root open={open} onOpenChange={next => { setOpen(next); if (!next) handleSearchChange(''); }}>
      <div className={cn('relative flex w-full items-center', className)}>
        <PopoverPrimitive.Trigger asChild>
          <button
            id={field?.id} type="button" role="combobox" title={displayLabel || undefined}
            aria-expanded={open} aria-label={ariaLabel} aria-invalid={resolvedError ? true : undefined}
            aria-describedby={field?.describedBy} disabled={disabled}
            className={cn(
              'flex w-full items-center justify-between gap-2 rounded-lg border border-border-strong bg-surface text-left text-ink shadow-xs transition-colors hover:border-ink-placeholder/65',
              'focus:border-brand focus:outline-none focus:ring-2 focus:ring-brand/15 disabled:cursor-not-allowed disabled:opacity-55',
              size === 'sm' ? 'h-8 px-2.5 text-xs' : 'h-9 px-3 text-sm',
              showClear && 'pr-12',
              resolvedError && 'border-danger focus:border-danger focus:ring-danger/15',
            )}
          >
            <span className={cn('min-w-0 truncate', !displayLabel && 'text-ink-placeholder')}>{displayLabel || resolvedPlaceholder}</span>
            {!showClear && chevron}
          </button>
        </PopoverPrimitive.Trigger>
        {showClear && (
          <div className="pointer-events-none absolute right-2 flex items-center gap-1">
            <button
              type="button" title={t('a11y.clearSelection')} aria-label={t('a11y.clearSelection')}
              onClick={e => { e.stopPropagation(); onValueChange(''); }}
              className="hit-target pointer-events-auto rounded p-0.5 text-ink-muted transition-colors hover:bg-surface-hover hover:text-ink focus-visible:outline-2 focus-visible:outline-brand"
            >
              <X className="h-3 w-3" />
            </button>
            {chevron}
          </div>
        )}
      </div>
      <PopoverPrimitive.Portal>
        <PopoverPrimitive.Content align="start" sideOffset={4} collisionPadding={12} className="animate-pop-in z-[60] w-[var(--radix-popover-trigger-width)] min-w-[220px] max-w-[calc(100vw-2rem)] overflow-hidden rounded-lg border border-border-strong bg-surface shadow-popover">
          <Command label={ariaLabel ?? resolvedPlaceholder} shouldFilter={shouldFilter && !largeList} className="flex flex-col">
            <div className="flex items-center gap-2 border-b border-border px-2.5">
              <Search className="h-3.5 w-3.5 shrink-0 text-ink-muted" aria-hidden />
              <Command.Input
                ref={searchInputRef}
                value={search}
                onValueChange={handleSearchChange}
                placeholder={searchPlaceholder ?? t('common.searchOptions')}
                className="h-9 w-full bg-transparent text-xs text-ink placeholder:text-ink-placeholder focus:outline-none"
              />
              {search && (
                <button
                  type="button"
                  onMouseDown={e => e.preventDefault()}
                  onClick={() => { handleSearchChange(''); searchInputRef.current?.focus(); }}
                  title={t('a11y.clearSearch')}
                  aria-label={t('a11y.clearSearch')}
                  className="hit-target shrink-0 rounded p-0.5 text-ink-muted transition-colors hover:bg-surface-hover hover:text-ink focus-visible:outline-2 focus-visible:outline-brand"
                >
                  <X className="h-3 w-3" />
                </button>
              )}
            </div>
            <Command.List onWheel={e => e.stopPropagation()} onTouchMove={e => e.stopPropagation()} className="max-h-60 overflow-y-auto overscroll-contain p-1">
              <Command.Empty className="py-6 text-center text-xs text-ink-muted">{emptyText ?? t('common.noMatches')}</Command.Empty>
              {allowEmpty && (!largeList || !search.trim() || resolvedEmptyLabel.toLowerCase().includes(search.trim().toLowerCase())) && (
                <Command.Item
                  value={`__empty__ ${resolvedEmptyLabel}`}
                  onSelect={() => { onValueChange(''); handleSearchChange(''); setOpen(false); }}
                  className="relative flex cursor-pointer items-center justify-between rounded-md px-2.5 py-1.5 text-xs text-ink-secondary outline-none select-none data-[selected=true]:bg-surface-hover data-[selected=true]:text-ink"
                >
                  <span>{resolvedEmptyLabel}</span>
                  {value === '' && <Check className="h-3.5 w-3.5 shrink-0 text-brand" />}
                </Command.Item>
              )}
              {renderedOptions.map(({ opt, searchValue }) => (
                <Command.Item
                  key={opt.value} value={searchValue} disabled={opt.disabled}
                  onSelect={() => { if (!opt.disabled) { onValueChange(opt.value); handleSearchChange(''); setOpen(false); } }}
                  className="relative flex cursor-pointer items-start justify-between gap-2 rounded-md px-2.5 py-1.5 text-xs text-ink outline-none select-none data-[disabled=true]:pointer-events-none data-[disabled=true]:opacity-45 data-[selected=true]:bg-surface-hover"
                >
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5">
                      <span className="truncate font-medium">{opt.label}</span>
                      {opt.badge && <span className="shrink-0 rounded bg-surface-muted px-1.5 py-0.5 text-[10px] font-medium text-ink-muted">{opt.badge}</span>}
                    </div>
                    {opt.description && <div className="mt-0.5 truncate text-[11px] text-ink-muted">{opt.description}</div>}
                  </div>
                  {opt.value === value && <Check className="mt-0.5 h-3.5 w-3.5 shrink-0 text-brand" />}
                </Command.Item>
              ))}
              {truncatedCount > 0 && (
                <div className="px-2.5 py-1.5 text-center text-[11px] text-ink-muted">
                  +{truncatedCount} · {searchPlaceholder ?? t('common.searchOptions')}
                </div>
              )}
            </Command.List>
          </Command>
        </PopoverPrimitive.Content>
      </PopoverPrimitive.Portal>
    </PopoverPrimitive.Root>
  );
}
