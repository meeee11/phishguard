import type { HTMLAttributes, ReactNode } from 'react';
import { ArrowUpRight } from 'lucide-react';
import { cn } from '@/lib/cn';

export interface CardProps extends HTMLAttributes<HTMLDivElement> { interactive?: boolean }

export function Card({ className, interactive = false, ...props }: CardProps) {
  return (
    <div
      className={cn(
        'overflow-hidden rounded-xl border border-border bg-surface shadow-card',
        interactive && 'transition-[border-color,box-shadow,transform] duration-150 hover:border-border-strong hover:shadow-card-hover active:scale-[0.992] motion-reduce:active:scale-100',
        className,
      )}
      {...props}
    />
  );
}

export function CardHeader({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('flex flex-wrap items-center justify-between gap-3 border-b border-border px-5 py-4 last:border-b-0', className)} {...props} />;
}
export function CardTitle({ className, ...props }: HTMLAttributes<HTMLHeadingElement>) {
  return <h3 className={cn('text-sm font-semibold tracking-[-0.01em] text-ink', className)} {...props} />;
}
export function CardDescription({ className, ...props }: HTMLAttributes<HTMLParagraphElement>) {
  return <p className={cn('mt-0.5 text-xs text-ink-muted', className)} {...props} />;
}
export function CardContent({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('p-5', className)} {...props} />;
}
export function CardFooter({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('flex flex-wrap items-center justify-between gap-3 border-t border-border bg-surface-muted/40 px-5 py-3 rounded-b-xl', className)} {...props} />;
}

export interface SectionCardProps {
  title: ReactNode;
  description?: ReactNode;
  icon?: ReactNode;
  badge?: ReactNode;
  actions?: ReactNode;
  className?: string;
  contentClassName?: string;
  children: ReactNode;
}

export function SectionCard({ icon, title, badge, description, actions, className, contentClassName, children }: SectionCardProps) {
  return (
    <Card className={className}>
      <CardHeader>
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2">
            <CardTitle className={icon ? 'flex items-center gap-2' : undefined}>{icon}{title}</CardTitle>
            {badge}
          </div>
          {description && <CardDescription>{description}</CardDescription>}
        </div>
        {actions}
      </CardHeader>
      <CardContent className={contentClassName}>{children}</CardContent>
    </Card>
  );
}

export type StatTone = 'brand' | 'success' | 'warning' | 'danger' | 'info' | 'risk' | 'neutral';

const STAT_ICON_STYLE: Record<StatTone, string> = {
  brand: 'bg-brand-soft text-brand-ink border-brand-border/60',
  success: 'bg-success-soft text-success-ink border-success-border/60',
  warning: 'bg-warning-soft text-warning-ink border-warning-border/60',
  danger: 'bg-danger-soft text-danger-ink border-danger-border/60',
  info: 'bg-info-soft text-info-ink border-info-border/60',
  risk: 'bg-risk-soft text-risk-ink border-risk-border/60',
  neutral: 'bg-surface-muted text-ink-secondary border-border',
};

export interface StatCardProps {
  label: string; value: ReactNode; sub?: ReactNode; icon?: ReactNode; tone?: StatTone;
  badge?: ReactNode; visual?: ReactNode; onClick?: () => void; className?: string; valueClassName?: string; grouped?: boolean;
}

export function StatCard({ label, value, sub, icon, tone = 'neutral', badge, visual, onClick, className, valueClassName, grouped }: StatCardProps) {
  return (
    <Card
      interactive={Boolean(onClick)} onClick={onClick}
      role={onClick ? 'button' : undefined} tabIndex={onClick ? 0 : undefined}
      onKeyDown={onClick ? e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); onClick(); } } : undefined}
      className={cn(
        'group/stat p-4', onClick && 'cursor-pointer focus-visible:outline-2 focus-visible:outline-brand',
        grouped && 'rounded-none border-0 p-3 shadow-none hover:shadow-none focus-visible:-outline-offset-2 @md/page:p-4',
        grouped && onClick && 'hover:bg-surface-hover',
        className,
      )}
    >
      {visual && !grouped ? (
        <div className="flex h-full flex-col justify-between gap-2.5">
          <div className="flex items-center justify-between gap-2">
            <div className="flex min-w-0 items-center gap-2">
              {icon && (
                <span className={cn('flex h-6 w-6 shrink-0 items-center justify-center rounded-md border', STAT_ICON_STYLE[tone])} aria-hidden>
                  {icon}
                </span>
              )}
              <span className="truncate text-[13px] font-medium text-ink-secondary">{label}</span>
              {badge}
            </div>
            {onClick && (
              <ArrowUpRight className="h-3.5 w-3.5 shrink-0 text-ink-placeholder opacity-0 transition-[opacity,transform] duration-150 group-hover/stat:translate-x-0.5 group-hover/stat:-translate-y-0.5 group-hover/stat:text-brand-ink group-hover/stat:opacity-100 group-focus-visible/stat:opacity-100" aria-hidden />
            )}
          </div>
          <div className="flex items-end justify-between gap-3">
            <div className="min-w-0 flex-1">
              <div className={cn('truncate text-[1.75rem] leading-none font-bold tracking-[-0.03em] text-ink tnum', valueClassName)}>
                {value}
              </div>
              {sub && <div className="mt-2 truncate text-xs text-ink-muted tnum">{sub}</div>}
            </div>
            <div className="shrink-0" aria-hidden>{visual}</div>
          </div>
        </div>
      ) : (
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-1.5">
              <span className={cn('text-xs font-medium tracking-[0.005em] text-ink-muted', grouped ? 'text-ink-secondary' : 'truncate')}>{label}</span>
              {badge}
              {onClick && (
                <ArrowUpRight className="h-3 w-3 shrink-0 text-ink-placeholder opacity-0 transition-[opacity,transform] duration-150 group-hover/stat:translate-x-0.5 group-hover/stat:-translate-y-0.5 group-hover/stat:text-brand-ink group-hover/stat:opacity-100 group-focus-visible/stat:opacity-100" aria-hidden />
              )}
            </div>
            <div className={cn('mt-2 truncate text-[1.625rem] leading-none font-semibold tracking-[-0.025em] text-ink tnum', valueClassName)}>
              {value}
            </div>
            {sub && <div className={cn('mt-1.5 text-xs text-ink-muted', grouped ? 'text-pretty leading-relaxed' : 'truncate')}>{sub}</div>}
          </div>
          {icon && (
            <div className={cn('flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border shadow-xs', STAT_ICON_STYLE[tone], grouped && 'hidden @xl/page:flex')} aria-hidden>
              {icon}
            </div>
          )}
        </div>
      )}
    </Card>
  );
}
