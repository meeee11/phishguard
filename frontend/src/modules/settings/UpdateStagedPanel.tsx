import {
  AlertTriangle, ArrowRight, ArrowUpCircle, CheckCircle2, ShieldCheck, Trash2,
} from 'lucide-react';
import type { SystemUpdateStaged } from '@/api/generated';
import { Alert, Badge, Button, Checkbox, Field, PasswordInput } from '@/design-system';
import { useT } from '@/i18n';
import { formatBytes } from '@/lib/format';

interface UpdateStagedPanelProps {
  currentVersion: string;
  staged: SystemUpdateStaged;
  password: string;
  allowDowngrade: boolean;
  canApply: boolean;
  needsDowngradeAck: boolean;
  hasActiveWorkloads: boolean;
  discardPending: boolean;
  applyPending: boolean;
  restarting: boolean;
  onPasswordChange: (value: string) => void;
  onAllowDowngradeChange: (value: boolean) => void;
  onDiscard: () => void;
  onApply: () => void;
}

export function UpdateStagedPanel({
  currentVersion, staged, password, allowDowngrade, canApply,
  needsDowngradeAck, hasActiveWorkloads, discardPending, applyPending, restarting,
  onPasswordChange, onAllowDowngradeChange, onDiscard, onApply,
}: UpdateStagedPanelProps) {
  const { t } = useT();

  return (
    <div className="space-y-4 rounded-xl border border-brand-border/70 bg-surface-muted/25 p-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <span className="rounded-md border border-border bg-surface px-2.5 py-1 font-mono text-sm font-semibold text-ink-secondary">
            {currentVersion}
          </span>
          <ArrowRight className="size-4 text-brand-ink" aria-hidden />
          <span className="rounded-md border border-brand-border bg-brand-soft px-2.5 py-1 font-mono text-sm font-semibold text-brand-ink">
            {staged.manifest.version}
          </span>
          <span className="text-xs text-ink-muted">
            {staged.filename} · {formatBytes(staged.manifest.binary_size)}
          </span>
        </div>
        <Button
          size="xs"
          variant="ghost"
          loading={discardPending}
          disabled={applyPending || restarting}
          onClick={onDiscard}
        >
          <Trash2 className="size-3.5" />{t('settings.update.discardBtn')}
        </Button>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <Badge size="sm" tone="success"><ShieldCheck className="size-3" />{t('settings.update.checkSig')}</Badge>
        <Badge size="sm" tone="success"><CheckCircle2 className="size-3" />{t('settings.update.checkPlatform')} ({staged.manifest.os}/{staged.manifest.arch})</Badge>
        <Badge size="sm" tone="success"><CheckCircle2 className="size-3" />{t('settings.update.checkSha')}</Badge>
        <Badge size="sm" tone="success"><CheckCircle2 className="size-3" />{t('settings.update.checkProbe')}</Badge>
      </div>

      <div className="grid gap-1.5 rounded-lg border border-border/80 bg-surface px-3 py-2 font-mono text-[11px] text-ink-secondary">
        <div className="break-all">SHA-256: {staged.manifest.binary_sha256}</div>
        {staged.preflight.disk_available_bytes > 0 && (
          <div className="font-sans text-ink-muted">
            {t('settings.update.diskAvail', { size: formatBytes(staged.preflight.disk_available_bytes) })}
          </div>
        )}
      </div>

      {staged.manifest.notes && (
        <div className="space-y-1">
          <div className="text-xs font-medium text-ink-secondary">{t('settings.update.notesLabel')}</div>
          <pre className="max-h-40 overflow-y-auto rounded-lg border border-border bg-surface p-3 font-sans text-xs leading-relaxed whitespace-pre-wrap text-ink">
            {staged.manifest.notes}
          </pre>
        </div>
      )}

      {hasActiveWorkloads && (
        <Alert tone="warning">
          <span className="inline-flex items-center gap-1.5">
            <AlertTriangle className="size-3.5 shrink-0" aria-hidden />
            {t('settings.update.activeWorkloadWarn', {
              campaigns: staged.preflight.running_campaigns,
              sites: staged.preflight.running_sites,
              listeners: staged.preflight.running_listeners,
            })}
          </span>
        </Alert>
      )}

      <div className="space-y-3 border-t border-border pt-3">
        <Field label={t('settings.update.passwordLabel')} required>
          <PasswordInput
            showCapsLockHint
            autoComplete="current-password"
            value={password}
            onChange={e => onPasswordChange(e.target.value)}
            placeholder={t('settings.update.passwordPh')}
            wrapperClassName="max-w-sm"
            className="bg-surface"
          />
        </Field>

        {needsDowngradeAck && (
          <Checkbox
            checked={allowDowngrade}
            onCheckedChange={onAllowDowngradeChange}
            label={t('settings.update.allowDowngradeLabel')}
          />
        )}

        <div className="flex flex-wrap items-center gap-2">
          <Button
            size="sm"
            variant="primary"
            disabled={!canApply}
            loading={applyPending}
            onClick={onApply}
          >
            <ArrowUpCircle className="size-3.5" />
            {applyPending ? t('settings.update.applyingBtn') : t('settings.update.applyBtn')}
          </Button>
        </div>
      </div>
    </div>
  );
}
