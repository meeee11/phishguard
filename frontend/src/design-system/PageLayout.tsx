import type { HTMLAttributes, ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { ArrowLeft, Eye, EyeOff } from 'lucide-react';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';

export type PageWidthVariant = 'standard' | 'narrow' | 'full';
const WIDTH_CLASS: Record<PageWidthVariant, string> = {
  standard: 'max-w-[var(--content-max)]', narrow: 'max-w-[var(--content-narrow)]', full: 'max-w-none',
};

export interface PageContainerProps extends HTMLAttributes<HTMLDivElement> { variant?: PageWidthVariant }

export function PageContainer({ variant = 'standard', className, ...props }: PageContainerProps) {
  return <div className={cn('@container/page mx-auto w-full px-4 py-5 sm:px-8 sm:py-6', variant === 'full' && 'py-4', WIDTH_CLASS[variant], className)} {...props} />;
}

export interface PageHeaderProps {
  title: ReactNode; description?: ReactNode; backTo?: string; backLabel?: string;
  icon?: ReactNode; badge?: ReactNode; actions?: ReactNode; layout?: 'row' | 'stacked' | 'responsive'; className?: string;
}

export function PageHeader({ title, description, backTo, backLabel, icon, badge, actions, layout = 'row', className }: PageHeaderProps) {
  const { t } = useT();
  const resolvedBackLabel = backLabel ?? t('common.back');
  return (
    <header className={cn(
      'mb-5 flex flex-col gap-3',
      layout === 'row' && 'sm:flex-row sm:items-start sm:justify-between',
      layout === 'responsive' && '@4xl/page:flex-row @4xl/page:flex-wrap @4xl/page:items-center @4xl/page:justify-between',
      className,
    )}>
      <div className={cn('min-w-0', (backTo || icon) && 'flex items-start gap-3', layout === 'responsive' && '@4xl/page:flex-[1_1_23rem]')}>
        {icon && (
          <span aria-hidden className="mt-1 hidden size-11 shrink-0 items-center justify-center rounded-xl border border-brand-border/70 bg-brand-soft text-brand-ink @md/page:inline-flex">
            {icon}
          </span>
        )}
        {backTo && (
          <Link
            to={backTo} title={resolvedBackLabel} aria-label={resolvedBackLabel}
            className="mt-0.5 inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-border-strong/85 bg-surface text-ink-secondary shadow-xs transition-colors hover:border-border-strong hover:bg-surface-hover hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand"
          >
            <ArrowLeft className="h-4 w-4" aria-hidden />
          </Link>
        )}
        <div className="min-w-0 flex-1 space-y-1">
          <div className="flex flex-wrap items-center gap-2.5">
            <h1 className="text-[1.375rem] leading-8 font-semibold tracking-[-0.025em] text-ink">{title}</h1>
            {badge}
          </div>
          {description && <p className="text-[0.8125rem] leading-relaxed text-ink-secondary">{description}</p>}
        </div>
      </div>
      {actions && <div className={cn('flex shrink-0 flex-wrap items-center gap-2 sm:mt-0.5', layout === 'responsive' && 'max-w-full')}>{actions}</div>}
    </header>
  );
}

export function PrivacyToggle({ label, pressed, onChange }: { label: string; pressed: boolean; onChange: (pressed: boolean) => void }) {
  const Icon = pressed ? EyeOff : Eye;
  return (
    <button
      type="button" aria-pressed={pressed} onClick={() => onChange(!pressed)}
      className={cn(
        'inline-flex min-h-8 items-center gap-1.5 rounded-md border px-2 py-1 text-xs font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand',
        pressed ? 'border-brand-border bg-brand-soft text-brand-ink hover:border-brand' : 'border-border-strong bg-surface text-ink-secondary hover:bg-surface-hover',
      )}
    >
      <Icon className="size-3.5 shrink-0" aria-hidden />{label}
    </button>
  );
}

export interface DataSurfaceProps { toolbar?: ReactNode; footer?: ReactNode; children: ReactNode; className?: string }

export function DataSurface({ toolbar, footer, children, className }: DataSurfaceProps) {
  return (
    <div className={cn('overflow-hidden rounded-xl border border-border bg-surface shadow-card', className)}>
      {toolbar && <div className="flex min-w-0 flex-wrap items-center justify-between gap-3 border-b border-border bg-surface-muted/35 px-4 py-2.5 [&>*]:min-w-0">{toolbar}</div>}
      <div className="min-w-0">{children}</div>
      {footer && <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border bg-surface-muted/40 px-4 py-2.5 empty:hidden">{footer}</div>}
    </div>
  );
}
