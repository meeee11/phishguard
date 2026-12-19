import type { ReactNode } from 'react';
import { cn } from '@/lib/cn';

export interface SegmentedOption<T extends string> {
  value: T; label: ReactNode; count?: number; icon?: ReactNode; ariaLabel?: string; title?: string;
}
export interface SegmentedProps<T extends string> {
  value: T; onChange: (value: T) => void; options: readonly SegmentedOption<T>[];
  size?: 'sm' | 'md'; className?: string; ariaLabel?: string;
}

export function Segmented<T extends string>({ value, onChange, options, size = 'md', className, ariaLabel }: SegmentedProps<T>) {
  const handleKeyDown = (e: React.KeyboardEvent<HTMLButtonElement>, idx: number) => {
    const count = options.length;
    if (!count) return;
    const nextIdx =
      e.key === 'ArrowRight' || e.key === 'ArrowDown' ? (idx + 1) % count
      : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? (idx - 1 + count) % count
      : e.key === 'Home' ? 0
      : e.key === 'End' ? count - 1 : null;
    if (nextIdx === null) return;
    e.preventDefault();
    onChange(options[nextIdx]!.value);
    e.currentTarget.parentElement?.querySelectorAll<HTMLButtonElement>('[role="radio"]')?.[nextIdx]?.focus();
  };

  const hasActiveMatch = options.some(opt => opt.value === value);
  return (
    <div role="radiogroup" aria-label={ariaLabel} className={cn('inline-flex max-w-full items-center overflow-x-auto overscroll-x-contain rounded-lg border border-border bg-surface-muted/90 p-[3px] [scrollbar-width:none] [&::-webkit-scrollbar]:hidden', className)}>
      {options.map((opt, idx) => {
        const active = opt.value === value;
        return (
          <button
            key={opt.value} type="button" role="radio" aria-checked={active}
            aria-label={opt.ariaLabel} title={opt.title ?? opt.ariaLabel}
            tabIndex={active || (!hasActiveMatch && idx === 0) ? 0 : -1}
            onClick={() => onChange(opt.value)} onKeyDown={e => handleKeyDown(e, idx)}
            className={cn(
              'inline-flex shrink-0 items-center gap-1.5 rounded-md font-medium whitespace-nowrap transition-[background-color,color,box-shadow] duration-150',
              'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-brand/60',
              size === 'sm' ? 'px-2.5 py-1 text-xs' : 'px-3 py-1.5 text-xs',
              active ? 'bg-segment-active text-ink shadow-xs ring-1 ring-segment-active-border' : 'text-ink-muted hover:text-ink',
            )}
          >
            {opt.icon}
            <span>{opt.label}</span>
            {opt.count !== undefined && <span className={cn('text-[11px] tnum', active ? 'text-brand-ink' : 'text-ink-muted')}>{opt.count}</span>}
          </button>
        );
      })}
    </div>
  );
}
