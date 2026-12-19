import { useId, useState, type ReactNode } from 'react';
import { AlertCircle, Check, ChevronDown, Copy, RefreshCw, RotateCcw, Save, Trash2 } from 'lucide-react';
import { getErrorMessage } from '@/api/client';
import { Alert, Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle, Field, Input, Skeleton, Switch, type BadgeTone, type InputProps } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';

function formatShortClock(ts: number): string {
  const d = new Date(ts);
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}

export function LoadErrorAlert({ error, onRetry, title }: { error: unknown; onRetry: () => void; title?: string }) {
  const { t } = useT();
  return (
    <Alert tone="danger" title={title ?? t('common.loadFailed')} action={<Button size="xs" variant="secondary" onClick={onRetry}><RefreshCw className="h-3.5 w-3.5" />{t('common.retry')}</Button>}>
      {getErrorMessage(error)}
    </Alert>
  );
}

export function QueryBody({ isLoading, isError, error, onRetry, errorTitle, skeleton, children }: {
  isLoading: boolean; isError: boolean; error: unknown; onRetry: () => void; errorTitle?: string; skeleton?: ReactNode; children: ReactNode;
}) {
  if (isLoading) return <>{skeleton ?? <Skeleton className="h-24 w-full rounded-lg" />}</>;
  if (isError) return <LoadErrorAlert error={error} onRetry={onRetry} title={errorTitle} />;
  return <>{children}</>;
}

export function SettingsCard({ title, description, icon, badges, dirty, dirtyLabel, saving, savedAt, justSaved, instant, actions, contentClassName, rawBody, children }: {
  title: ReactNode; description?: ReactNode; icon?: ReactNode; badges?: ReactNode;
  dirty?: boolean; dirtyLabel?: string; saving?: boolean; savedAt?: number | null; justSaved?: boolean; instant?: boolean;
  actions?: ReactNode; contentClassName?: string; rawBody?: boolean; children?: ReactNode;
}) {
  const { t } = useT();
  const statusBadge = dirty
    ? <Badge size="sm" tone="warning" dot>{dirtyLabel ?? t('common.unsavedChanges')}</Badge>
    : saving
      ? <Badge size="sm" tone="info">{t('settings.ux.saving')}</Badge>
      : justSaved
        ? <Badge size="sm" tone="success"><Check className="h-3 w-3" />{t('settings.ux.justSaved')}</Badge>
        : savedAt
          ? <Badge size="sm" tone="success"><Check className="h-3 w-3" />{t('settings.ux.savedAt', { time: formatShortClock(savedAt) })}</Badge>
          : instant
            ? <Badge size="sm" tone="neutral">{t('settings.ux.instantSave')}</Badge>
            : null;

  return (
    <Card className={cn(dirty && 'border-warning-border/80')}>
      <CardHeader>
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2">
            {icon}
            <CardTitle>{title}</CardTitle>
            {badges}
            {statusBadge}
          </div>
          {description && <CardDescription className={icon ? 'mt-1' : undefined}>{description}</CardDescription>}
        </div>
        {actions}
      </CardHeader>
      {children !== undefined && (rawBody ? children : <CardContent className={contentClassName}>{children}</CardContent>)}
    </Card>
  );
}

export function SaveActions({ dirty, onDiscard, discardLabel, onSave, saveLabel, disabled, loading }: {
  dirty?: boolean; onDiscard?: () => void; discardLabel?: string; onSave: () => void; saveLabel?: string; disabled?: boolean; loading?: boolean;
}) {
  const { t } = useT();
  return (
    <div className="flex shrink-0 flex-wrap items-center gap-2">
      {dirty && onDiscard && (
        <Button size="sm" variant="secondary" disabled={loading} onClick={onDiscard}>
          <RotateCcw className="h-3.5 w-3.5" />{discardLabel ?? t('common.discard')}
        </Button>
      )}
      <Button size="sm" variant="primary" disabled={disabled} loading={loading} onClick={onSave}>
        <Save className="h-3.5 w-3.5" />{saveLabel ?? t('common.save')}
      </Button>
    </div>
  );
}

export function SettingsChangeBar({ dirty, changes, hasError, statusText, action, className }: {
  dirty: boolean; changes: ReadonlyArray<string>; hasError?: boolean; statusText?: string; action?: ReactNode; className?: string;
}) {
  const { t } = useT();
  if (!dirty) return null;
  const visible = changes.slice(0, 5);
  const extra = Math.max(0, changes.length - visible.length);

  return (
    <div
      className={cn(
        'rounded-lg border px-3.5 py-2.5 text-xs',
        hasError ? 'border-danger-border/75 bg-danger-soft/35' : 'border-warning-border/75 bg-warning-soft/35',
        className,
      )}
    >
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 space-y-1">
          <div role="status" className="flex flex-wrap items-center gap-2">
            <AlertCircle className={cn('h-3.5 w-3.5 shrink-0', hasError ? 'text-danger' : 'text-warning')} aria-hidden />
            <span className={cn('font-semibold', hasError ? 'text-danger-ink' : 'text-warning-ink')}>
              {statusText ?? t('settings.ux.unsavedCount', { count: Math.max(1, changes.length) })}
            </span>
            {!hasError && (
              <span className="hidden rounded border border-warning-border/60 bg-surface/70 px-1.5 py-0.5 font-mono text-[10px] text-ink-muted sm:inline">
                {t('settings.ux.shortcutSave')}
              </span>
            )}
          </div>
          <p className="text-[11px] leading-relaxed text-ink-secondary">
            {hasError ? t('settings.ux.invalidHint') : t('settings.ux.unsavedHint')}
          </p>
        </div>
        {action && <div className="shrink-0">{action}</div>}
      </div>
      {visible.length > 0 && (
        <div className="mt-2 flex flex-wrap items-center gap-1.5">
          {visible.map(item => (
            <span key={item} className="inline-flex max-w-full items-center rounded-md border border-border/80 bg-surface/85 px-2 py-0.5 text-[11px] text-ink">
              <span className="truncate">{item}</span>
            </span>
          ))}
          {extra > 0 && <Badge size="sm" tone="neutral">{t('settings.ux.moreChanges', { count: extra })}</Badge>}
        </div>
      )}
    </div>
  );
}

export function DisclosurePanel({
  title, summary, icon, badge, headerAction, defaultOpen = false, open: controlledOpen, onOpenChange, className, bodyClassName, children,
}: {
  title: ReactNode; summary?: ReactNode; icon?: ReactNode; badge?: ReactNode; headerAction?: ReactNode;
  defaultOpen?: boolean; open?: boolean; onOpenChange?: (open: boolean) => void;
  className?: string; bodyClassName?: string; children: ReactNode;
}) {
  const [innerOpen, setInnerOpen] = useState(defaultOpen);
  const open = controlledOpen ?? innerOpen;
  const toggle = () => {
    const next = !open;
    if (controlledOpen === undefined) setInnerOpen(next);
    onOpenChange?.(next);
  };
  const panelId = useId();

  return (
    <div className={cn('overflow-hidden rounded-xl border border-border bg-surface-muted/20', className)}>
      <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5">
        <button
          type="button"
          aria-expanded={open}
          aria-controls={panelId}
          onClick={toggle}
          className="group flex min-w-0 flex-1 items-center gap-2.5 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand/50 rounded-md"
        >
          {icon && <span className="shrink-0 text-ink-muted group-hover:text-brand transition-colors" aria-hidden>{icon}</span>}
          <span className="min-w-0 flex-1">
            <span className="flex flex-wrap items-center gap-2">
              <span className="text-xs font-semibold text-ink">{title}</span>
              {badge}
            </span>
            {summary && <span className="mt-0.5 block text-[11px] text-ink-muted">{summary}</span>}
          </span>
          <ChevronDown className={cn('h-4 w-4 shrink-0 text-ink-muted transition-transform duration-150 motion-reduce:transition-none', open && 'rotate-180')} aria-hidden />
        </button>
        {headerAction && <div className="shrink-0">{headerAction}</div>}
      </div>
      {open && <div id={panelId} className={cn('border-t border-border/70 bg-surface/65 p-3.5', bodyClassName)}>{children}</div>}
    </div>
  );
}

const DOT_TONES: Record<BadgeTone, string> = {
  neutral: 'bg-ink-muted/50',
  brand: 'bg-brand',
  info: 'bg-info',
  success: 'bg-success',
  warning: 'bg-warning',
  danger: 'bg-danger',
  risk: 'bg-danger',
};

export function SettingsSummaryStrip({ items, className }: {
  items: ReadonlyArray<{ label: string; value: ReactNode; sub?: ReactNode; tone?: BadgeTone }>;
  className?: string;
}) {
  return (
    <div className={cn('flex flex-wrap items-center gap-x-5 gap-y-2 rounded-xl border border-border bg-surface px-4 py-2.5 text-xs shadow-card', className)}>
      {items.map((item, idx) => (
        <div key={item.label} className={cn('flex items-center gap-2', idx > 0 && 'sm:border-l sm:border-border sm:pl-5')}>
          <span className={cn('h-2 w-2 shrink-0 rounded-full', DOT_TONES[item.tone ?? 'neutral'])} aria-hidden />
          <span className="text-ink-muted">{item.label}</span>
          <span className="font-mono font-semibold text-ink tnum">{item.value}</span>
          {item.sub && <span className="text-[11px] text-ink-muted">{item.sub}</span>}
        </div>
      ))}
    </div>
  );
}

export function TextField({ label, hint, error, required, fieldClassName, hasError, onChange, ...rest }: Omit<InputProps, 'onChange'> & {
  label: ReactNode; hint?: string; error?: string; required?: boolean; fieldClassName?: string; onChange: (val: string) => void;
}) {
  return (
    <Field label={label} hint={hint} error={error} required={required} className={fieldClassName}>
      <Input {...rest} hasError={hasError ?? Boolean(error)} onChange={e => onChange(e.target.value)} />
    </Field>
  );
}

export function MetricTile({ label, value, sub, className, labelClassName, valueClassName, subClassName }: {
  label: ReactNode; value: ReactNode; sub?: ReactNode; className?: string; labelClassName?: string; valueClassName?: string; subClassName?: string;
}) {
  return (
    <div className={cn('rounded-lg border border-border bg-surface-muted/35 p-3', className)}>
      <div className={cn('text-[11px] text-ink-muted', labelClassName)}>{label}</div>
      <div className={cn('mt-1 font-mono text-base font-semibold text-ink tnum', valueClassName)}>{value}</div>
      {sub !== undefined && <div className={cn('mt-1 text-[11px] text-ink-muted tnum', subClassName)}>{sub}</div>}
    </div>
  );
}

export function CopyButton({ copied, label, variant = 'secondary', size = 'xs', onClick }: {
  copied?: boolean; label: string; variant?: 'secondary' | 'soft'; size?: 'xs' | 'sm'; onClick: () => void;
}) {
  return (
    <Button size={size} variant={variant} onClick={onClick}>
      {copied ? <Check className="h-3.5 w-3.5 text-success" /> : <Copy className="h-3.5 w-3.5" />}{label}
    </Button>
  );
}

export function DeleteIconButton({ title, loading, disabled, onClick }: { title: string; loading?: boolean; disabled?: boolean; onClick: () => void }) {
  return (
    <Button size="iconSm" variant="ghost" title={title} aria-label={title} loading={loading} disabled={disabled} onClick={onClick}>
      <Trash2 className="h-3.5 w-3.5 text-danger" />
    </Button>
  );
}

export function SwitchBox({ checked, onCheckedChange, label, hint, className }: {
  checked: boolean; onCheckedChange: (checked: boolean) => void; label: string; hint: string; className?: string;
}) {
  return (
    <div className={cn('rounded-lg border border-border bg-surface-muted/30 p-3.5', className)}>
      <Switch checked={checked} onCheckedChange={onCheckedChange} label={label} />
      <p className="mt-1.5 text-xs leading-relaxed text-ink-muted">{hint}</p>
    </div>
  );
}
