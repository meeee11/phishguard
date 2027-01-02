import type { ApiRowError } from '@/api/client';
import { Alert, Badge, Combobox, Field, Segmented, Switch, type ComboboxOption } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatDateTime, formatRelativeTime, toDate } from '@/lib/format';
import type { SenderKind } from './campaignHelpers';
import { campaignStatusKey, campaignStatusTone } from './statusMeta';

export function CampaignStatusBadge({ status, size, className }: { status: string; size?: 'sm' | 'md'; className?: string }) {
  const { t } = useT();
  return (
    <Badge tone={campaignStatusTone(status)} dot pulse={status === 'running'} size={size} className={className}>
      {t(campaignStatusKey(status))}
    </Badge>
  );
}

export function TargetCell({ email, sub, truncateEmail }: { email: string; sub?: string; truncateEmail?: boolean }) {
  return (
    <div className="min-w-0">
      <div className={cn('font-mono text-xs font-medium text-ink', truncateEmail && 'truncate')} title={truncateEmail ? email : undefined}>{email}</div>
      {sub && <div className={cn('text-[11px] text-ink-muted', truncateEmail && 'truncate')}>{sub}</div>}
    </div>
  );
}

export function MonoTimeCell({ value, withSeconds, className }: { value: number | string | null | undefined; withSeconds?: boolean; className?: string }) {
  const { locale } = useT();
  const tooltip = toDate(value) ? `${formatDateTime(value, true)} (${formatRelativeTime(value, locale)})` : undefined;
  return <span className={cn('font-mono text-xs whitespace-nowrap text-ink-secondary tnum', className)} title={tooltip}>{formatDateTime(value, withSeconds)}</span>;
}

export function StackedBar({ layers, heightClass = 'h-1.5' }: { layers: Array<{ pct: number; cls: string }>; heightClass?: string }) {
  return (
    <div className={cn('relative w-full overflow-hidden rounded-full bg-surface-muted', heightClass)}>
      {layers.map((l, i) => (
        <div key={i} className={cn('absolute inset-y-0 left-0 rounded-full', l.cls)} style={{ width: `${Math.min(100, Math.max(0, l.pct))}%` }} />
      ))}
    </div>
  );
}

export function RowErrorsAlert({ errors, titled }: { errors: ApiRowError[]; titled?: boolean }) {
  const { t } = useT();
  if (errors.length === 0) return null;
  return (
    <Alert tone="danger" title={titled ? t('audience.csv.errorTitle', { count: errors.length }) : undefined}>
      <ul className={cn('max-h-32 space-y-0.5 overflow-y-auto overscroll-contain font-mono text-[11px]', titled ? 'mt-1' : 'list-disc pl-4')}>
        {(titled ? errors : errors.slice(0, 10)).map((r, i) => (
          <li key={`${r.line}-${r.email ?? ''}-${i}`}>
            {titled ? `${t('audience.csv.errorLine', { line: r.line })} ${r.email ? `(${r.email})` : ''}: ${r.message}` : `#${r.line} ${r.email ? `${r.email}: ` : ''}${r.message}`}
          </li>
        ))}
      </ul>
    </Alert>
  );
}

export function ResourceComboField({
  label, hint, error, value, onChange, emptyLabel, searchPlaceholder, options,
}: {
  label: string; hint?: string; error?: string; value: string; onChange: (v: string) => void;
  emptyLabel: string; searchPlaceholder: string; options: ComboboxOption[];
}) {
  return (
    <Field label={label} hint={hint} error={error}>
      <Combobox value={value} hasError={Boolean(error)} onValueChange={onChange} allowEmpty emptyLabel={emptyLabel} searchPlaceholder={searchPlaceholder} options={options} />
    </Field>
  );
}

export function SenderPickerBox({
  senderKind, onSenderKindChange, smtpAccountId, onSmtpAccountChange, smtpPoolId, onSmtpPoolChange,
  smtpOptions, poolOptions, emptyLabel, accountError, poolError,
}: {
  senderKind: SenderKind; onSenderKindChange: (v: SenderKind) => void;
  smtpAccountId: string; onSmtpAccountChange: (v: string) => void;
  smtpPoolId: string; onSmtpPoolChange: (v: string) => void;
  smtpOptions: ComboboxOption[]; poolOptions: ComboboxOption[];
  emptyLabel: string; accountError?: string; poolError?: string;
}) {
  const { t } = useT();
  const isAcct = senderKind === 'account';
  return (
    <div className="space-y-3 rounded-lg border border-border bg-surface-muted/30 p-3.5">
      <Field label={t('campaign.wizard.senderKind')}>
        <Segmented<SenderKind>
          size="sm"
          value={senderKind}
          onChange={onSenderKindChange}
          options={[{ value: 'account', label: t('campaign.wizard.senderAccount') }, { value: 'pool', label: t('campaign.wizard.senderPool') }]}
        />
      </Field>
      <ResourceComboField
        label={t(isAcct ? 'campaign.wizard.smtpAccount' : 'campaign.wizard.smtpPool')}
        error={isAcct ? accountError : poolError}
        value={isAcct ? smtpAccountId : smtpPoolId}
        onChange={isAcct ? onSmtpAccountChange : onSmtpPoolChange}
        emptyLabel={emptyLabel}
        searchPlaceholder={t(isAcct ? 'campaign.wizard.searchSmtp' : 'campaign.wizard.searchPool')}
        options={isAcct ? smtpOptions : poolOptions}
      />
    </div>
  );
}

export function CampaignTrackingPrivacyBox({
  trackPixel,
  onTrackPixelChange,
  redactPasswords,
  onRedactPasswordsChange,
}: {
  trackPixel: boolean;
  onTrackPixelChange: (v: boolean) => void;
  redactPasswords: boolean;
  onRedactPasswordsChange: (v: boolean) => void;
}) {
  const { t } = useT();
  return (
    <div className="divide-y divide-border rounded-xl border border-border bg-surface-muted/35">
      <div className="flex items-start justify-between gap-4 p-3.5">
        <div className="space-y-1">
          <div className="text-sm font-medium text-ink">{t('campaign.schedule.trackPixel')}</div>
          <p className="text-xs leading-relaxed text-ink-muted">{t('campaign.privacy.trackPixelHint')}</p>
        </div>
        <Switch checked={trackPixel} aria-label={t('campaign.schedule.trackPixel')} onCheckedChange={onTrackPixelChange} />
      </div>
      <div className="flex items-start justify-between gap-4 p-3.5">
        <div className="space-y-1">
          <div className="text-sm font-medium text-ink">{t('campaign.privacy.redactPasswords')}</div>
          <p className="text-xs leading-relaxed text-ink-muted">{t('campaign.privacy.redactPasswordsHint')}</p>
        </div>
        <Switch checked={redactPasswords} aria-label={t('campaign.privacy.redactPasswords')} onCheckedChange={onRedactPasswordsChange} />
      </div>
    </div>
  );
}
