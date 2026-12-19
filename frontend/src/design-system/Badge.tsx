import type { HTMLAttributes } from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from '@/lib/cn';

const badgeVariants = cva('inline-flex items-center gap-1.5 rounded-md border font-medium whitespace-nowrap tnum', {
  variants: {
    tone: {
      neutral: 'border-border bg-surface-muted text-ink-secondary',
      brand: 'border-brand-border bg-brand-soft text-brand-ink',
      success: 'border-success-border bg-success-soft text-success-ink',
      warning: 'border-warning-border bg-warning-soft text-warning-ink',
      danger: 'border-danger-border bg-danger-soft text-danger-ink',
      info: 'border-info-border bg-info-soft text-info-ink',
      risk: 'border-risk-border bg-risk-soft text-risk-ink',
    },
    size: { sm: 'px-1.5 py-0.5 text-[11px] leading-4', md: 'px-2 py-0.5 text-xs leading-5' },
  },
  defaultVariants: { tone: 'neutral', size: 'md' },
});

const DOT_COLOR: Record<BadgeTone, string> = {
  neutral: 'bg-ink-muted', brand: 'bg-brand', success: 'bg-success',
  warning: 'bg-warning', danger: 'bg-danger', info: 'bg-info', risk: 'bg-risk',
};

export type BadgeTone = NonNullable<VariantProps<typeof badgeVariants>['tone']>;
export interface BadgeProps extends HTMLAttributes<HTMLSpanElement>, VariantProps<typeof badgeVariants> {
  dot?: boolean; pulse?: boolean;
}

export function Badge({ className, tone = 'neutral', size = 'md', dot = false, pulse = false, children, ...props }: BadgeProps) {
  const safeTone = tone ?? 'neutral';
  return (
    <span className={cn(badgeVariants({ tone: safeTone, size }), className)} {...props}>
      {dot && (
        <span className="relative flex h-1.5 w-1.5 shrink-0" aria-hidden>
          {pulse && <span className={cn('absolute inline-flex h-full w-full animate-ping rounded-full opacity-60', DOT_COLOR[safeTone])} />}
          <span className={cn('relative inline-flex h-1.5 w-1.5 rounded-full', DOT_COLOR[safeTone])} />
        </span>
      )}
      {children}
    </span>
  );
}
