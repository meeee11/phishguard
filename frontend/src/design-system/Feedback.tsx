import type { ReactNode } from 'react';
import { AlertCircle, CheckCircle2, Info, Loader2, RefreshCw, TriangleAlert } from 'lucide-react';
import { getErrorMessage } from '@/api/errors';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { Button } from './Button';

export type AlertTone = 'info' | 'success' | 'warning' | 'danger';

const ALERT_STYLES: Record<AlertTone, { box: string; icon: ReactNode }> = {
  info: { box: 'border-info-border bg-info-soft text-info-ink', icon: <Info className="h-4 w-4 shrink-0" aria-hidden /> },
  success: { box: 'border-success-border bg-success-soft text-success-ink', icon: <CheckCircle2 className="h-4 w-4 shrink-0" aria-hidden /> },
  warning: { box: 'border-warning-border bg-warning-soft text-warning-ink', icon: <TriangleAlert className="h-4 w-4 shrink-0" aria-hidden /> },
  danger: { box: 'border-danger-border bg-danger-soft text-danger-ink', icon: <AlertCircle className="h-4 w-4 shrink-0" aria-hidden /> },
};

export interface AlertProps { tone?: AlertTone; title?: ReactNode; children?: ReactNode; action?: ReactNode; className?: string }

export function Alert({ tone = 'info', title, children, action, className }: AlertProps) {
  const style = ALERT_STYLES[tone];
  return (
    <div role={tone === 'danger' ? 'alert' : 'status'} className={cn('flex items-start gap-2.5 rounded-lg border px-3.5 py-2.5 text-xs', style.box, className)}>
      <span className="mt-0.5">{style.icon}</span>
      <div className="min-w-0 flex-1 space-y-0.5">
        {title && <div className="font-semibold">{title}</div>}
        {children && <div className="leading-relaxed opacity-95">{children}</div>}
      </div>
      {action && <div className="shrink-0">{action}</div>}
    </div>
  );
}

export interface EmptyStateProps { icon?: ReactNode; title: string; description?: string; action?: ReactNode; headingAs?: 'h1' | 'h2' | 'h3'; className?: string }

export function EmptyState({ icon, title, description, action, headingAs = 'h3', className }: EmptyStateProps) {
  const Heading = headingAs;
  return (
    <div className={cn('empty-state-surface flex flex-col items-center justify-center px-6 py-16 text-center', className)}>
      <div className="relative z-10 flex flex-col items-center">
        {icon && (
          <div className="mb-4 flex h-12 w-12 items-center justify-center rounded-xl border border-border-strong bg-surface text-ink-secondary shadow-card ring-4 ring-surface-muted/80" aria-hidden>
            {icon}
          </div>
        )}
        <Heading className="text-[15px] font-semibold tracking-[-0.015em] text-ink">{title}</Heading>
        {description && <p className="mt-1.5 max-w-md text-[13px] leading-relaxed text-ink-secondary">{description}</p>}
        {action && <div className="mt-5 flex flex-wrap items-center justify-center gap-2">{action}</div>}
      </div>
    </div>
  );
}

export function Skeleton({ className }: { className?: string }) {
  return <div className={cn('animate-pulse rounded-md bg-surface-muted', className)} aria-hidden />;
}

export function Spinner({ size = 20, className }: { size?: number; className?: string }) {
  return <Loader2 size={size} className={cn('animate-spin text-brand', className)} aria-hidden />;
}

export interface LoadErrorAlertProps {
  error?: unknown;
  title?: ReactNode;
  message?: ReactNode;
  onRetry?: () => void;
  className?: string;
}

export function LoadErrorAlert({ error, title, message, onRetry, className }: LoadErrorAlertProps) {
  const { t } = useT();
  const body = message ?? (error !== undefined ? getErrorMessage(error, t('common.loadFailed')) : undefined);
  return (
    <Alert
      tone="danger"
      className={className}
      title={title ?? (body ? t('common.loadFailed') : undefined)}
      action={onRetry && (
        <Button size="xs" variant="secondary" onClick={onRetry}>
          <RefreshCw className="h-3.5 w-3.5" />{t('common.retry')}
        </Button>
      )}
    >
      {body ?? t('common.loadFailed')}
    </Alert>
  );
}

/** Omit raw server errors and potentially sensitive request details. */
export function LoadNotice({ label, stale, onRetry, className }: {
  label: string; stale?: boolean; onRetry: () => void; className?: string;
}) {
  const { t } = useT();
  return (
    <Alert
      className={className} tone={stale ? 'warning' : 'danger'}
      title={t(stale ? 'common.refreshFailedFor' : 'common.loadFailedFor', { label })}
      action={<Button size="xs" variant="secondary" onClick={onRetry}>{t('common.retry')}</Button>}
    >
      {t(stale ? 'common.staleDataHint' : 'common.loadFailedHint')}
    </Alert>
  );
}

export interface QueryBoundaryProps<T = unknown> {
  isLoading: boolean;
  isError?: boolean;
  error: unknown;
  data?: T;
  onRetry?: () => void;
  errorTitle?: string;
  inline?: boolean;
  loadingFallback?: ReactNode;
  errorFallback?: ReactNode;
  children: ReactNode | ((data: T) => ReactNode);
}

export function QueryBoundary<T = unknown>({
  isLoading, isError, error, data, onRetry, errorTitle, inline, loadingFallback, errorFallback, children,
}: QueryBoundaryProps<T>) {
  const { t } = useT();
  const hasError = isError ?? Boolean(error);
  const isRenderProp = typeof children === 'function';

  if (isLoading && (isRenderProp ? data === undefined : true)) {
    if (inline) return <>{loadingFallback ?? <Skeleton className="h-24 w-full rounded-lg" />}</>;
    return (
      <div className="animate-delayed-reveal">
        {loadingFallback ?? (
          <div className="space-y-3 p-6">
            <Skeleton className="h-6 w-48" /><Skeleton className="h-24 w-full" /><Skeleton className="h-24 w-full" />
          </div>
        )}
      </div>
    );
  }
  const defaultError = (tone: AlertTone) => (
    <Alert
      tone={tone} title={errorTitle ?? t('common.loadFailed')}
      action={onRetry && <Button size="xs" variant="secondary" onClick={onRetry}><RefreshCw className="h-3 w-3" />{t('common.retry')}</Button>}
    >
      {getErrorMessage(error, t('common.loadFailed'))}
    </Alert>
  );
  if (hasError && (!isRenderProp || data === undefined)) {
    if (errorFallback) return <>{errorFallback}</>;
    return inline ? defaultError('danger') : <div className="p-5">{defaultError('danger')}</div>;
  }
  if (isRenderProp) {
    if (data === undefined) return null;
    if (hasError) return <div className="space-y-4">{errorFallback ?? defaultError('warning')}{children(data)}</div>;
    return <>{children(data)}</>;
  }
  return <>{children}</>;
}
