import { useMemo } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Archive, ArchiveRestore, DatabaseBackup, Download, Play, RotateCcw, Sparkles } from 'lucide-react';
import type { RetentionPolicy } from '@/api/generated';
import { downloadDbBackup, getRetentionPolicy, runRetentionNow, updateRetentionPolicy, vacuumDatabase } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Button, CardContent, CardFooter, Field, Input } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatBytes } from '@/lib/format';
import { triggerBlobDownload, useConfirmAction, useFormSaveShortcut, useSavedFeedback, useSettingsMutation, useSettingsUnsavedGuard, useSyncedDraft } from './settingsHooks';
import { SaveActions, SettingsCard, SettingsChangeBar, SwitchBox } from './settingsUi';
import { LegalNoticeCard } from './LegalNoticeCard';

type RetentionDaysKey = 'audit_log_days' | 'visit_log_days' | 'event_archive_days' | 'notification_days';
type RetentionInputDraft = Record<RetentionDaysKey, string> & { auto_cleanup: boolean };

const RETENTION_FIELDS: ReadonlyArray<readonly [RetentionDaysKey, TranslationKey, number, number]> = [
  ['audit_log_days', 'settings.ops.retentionAuditDays', 7, 3650],
  ['visit_log_days', 'settings.ops.retentionVisitDays', 7, 3650],
  ['event_archive_days', 'settings.ops.retentionEventArchiveDays', 7, 3650],
  ['notification_days', 'settings.ops.retentionNotifDays', 1, 365],
];

const policyToInputs = (p: RetentionPolicy): RetentionInputDraft => ({
  auto_cleanup: Boolean(p.auto_cleanup),
  audit_log_days: String(p.audit_log_days), visit_log_days: String(p.visit_log_days),
  event_archive_days: String(p.event_archive_days), notification_days: String(p.notification_days),
});
const validDays = (raw: string, min: number, max: number) => /^\d+$/.test(raw) && Number(raw) >= min && Number(raw) <= max;
const inputsToPolicy = (d: RetentionInputDraft): RetentionPolicy | null =>
  RETENTION_FIELDS.every(([key, , min, max]) => validDays(d[key], min, max))
    ? {
        auto_cleanup: d.auto_cleanup,
        audit_log_days: Number(d.audit_log_days), visit_log_days: Number(d.visit_log_days),
        event_archive_days: Number(d.event_archive_days), notification_days: Number(d.notification_days),
      }
    : null;
const retentionSig = (d: RetentionInputDraft) => {
  const p = inputsToPolicy(d);
  return p ? JSON.stringify(p) : `invalid:${JSON.stringify(d)}`;
};

function DatabaseMaintenanceCard() {
  const { t } = useT();
  const backupMutation = useSettingsMutation({
    mutationFn: async () => { const res = await downloadDbBackup(); triggerBlobDownload(res.blob, res.filename); },
    successToast: t('settings.ops.dbBackupDone'),
  });
  const vacuumMutation = useSettingsMutation({
    mutationFn: vacuumDatabase, invalidate: [queryKeys.ops.all],
    successToast: res => t('settings.ops.dbVacuumDone', { reclaimed: formatBytes(Math.max(0, res.reclaimed_bytes)), before: formatBytes(res.allocated_bytes_before), after: formatBytes(res.allocated_bytes_after) }),
  });

  return (
    <SettingsCard
      icon={<DatabaseBackup className="size-4 text-brand-ink" aria-hidden />}
      title={t('settings.ops.maintenanceTitle')} description={t('settings.ops.maintenanceDesc')}
      contentClassName="flex flex-wrap items-center gap-2"
    >
      <Button size="sm" variant="secondary" loading={backupMutation.isPending} onClick={() => backupMutation.mutate()}>
        <Download className="size-3.5" aria-hidden />{t('settings.ops.dbBackup')}
      </Button>
      <Button size="sm" variant="secondary" loading={vacuumMutation.isPending} onClick={() => vacuumMutation.mutate()}>
        <Sparkles className="size-3.5" aria-hidden />{t('settings.ops.dbVacuum')}
      </Button>
    </SettingsCard>
  );
}

function RetentionCard() {
  const { t } = useT();
  const qc = useQueryClient();
  const askConfirm = useConfirmAction();
  const savedFeedback = useSavedFeedback();

  const retentionQuery = useQuery({ queryKey: queryKeys.settings.retention, queryFn: getRetentionPolicy });
  const { draft: inputs, setDraft: setInputs, savedDraft, dirty, syncFrom, reset } = useSyncedDraft(retentionQuery.data, policyToInputs, retentionSig);
  const effectiveDraft = inputs ? inputsToPolicy(inputs) : null;

  const saveRetentionMutation = useSettingsMutation({
    mutationFn: (policy: RetentionPolicy) => updateRetentionPolicy(policy), invalidate: [queryKeys.settings.retention],
    successToast: t('settings.ops.retentionSaved'),
    onSuccess: saved => { qc.setQueryData(queryKeys.settings.retention, saved); syncFrom(saved); savedFeedback.markSaved(); },
  });
  const runRetentionMutation = useSettingsMutation({
    mutationFn: runRetentionNow, invalidate: [queryKeys.ops.all],
    successToast: res => t('settings.ops.retentionRunDone', { audit: res.audit_logs_deleted, visit: res.visit_logs_deleted, notif: res.notifications_deleted, archived: res.events_archived }),
  });

  const policyUnavailable = !retentionQuery.isSuccess || retentionQuery.isFetching || !inputs;
  const busy = saveRetentionMutation.isPending || runRetentionMutation.isPending;
  const canSave = Boolean(dirty && effectiveDraft && !busy && !policyUnavailable);

  useSettingsUnsavedGuard(dirty);
  useFormSaveShortcut(canSave, () => { if (effectiveDraft) saveRetentionMutation.mutate(effectiveDraft); });

  const changes = useMemo(() => {
    if (!inputs || !savedDraft) return [];
    const list: string[] = [];
    if (inputs.auto_cleanup !== savedDraft.auto_cleanup) {
      const fmt = (v: boolean) => (v ? t('settings.ux.on') : t('settings.ux.off'));
      list.push(`${t('settings.ops.retentionAutoCleanup')}: ${fmt(savedDraft.auto_cleanup)} → ${fmt(inputs.auto_cleanup)}`);
    }
    for (const [key, labelKey] of RETENTION_FIELDS) {
      if (inputs[key] !== savedDraft[key]) {
        list.push(`${t(labelKey)}: ${savedDraft[key]} → ${inputs[key] || '—'}`);
      }
    }
    return list;
  }, [inputs, savedDraft, t]);

  return (
    <SettingsCard
      icon={<Archive className="size-4 text-brand-ink" aria-hidden />}
      title={t('settings.ops.retentionTitle')} description={t('settings.ops.retentionDesc')}
      dirty={dirty} saving={saveRetentionMutation.isPending} savedAt={savedFeedback.savedAt} justSaved={savedFeedback.justSaved}
      actions={inputs && !retentionQuery.isError && (
        <SaveActions
          disabled={!canSave}
          loading={saveRetentionMutation.isPending}
          onSave={() => { if (effectiveDraft) saveRetentionMutation.mutate(effectiveDraft); }}
        />
      )}
      rawBody
    >
      <CardContent className="@container/retention">
        {retentionQuery.isError ? (
          <Alert tone="danger" action={<Button size="xs" variant="secondary" onClick={() => void retentionQuery.refetch()}>{t('common.retry')}</Button>}>
            {t('common.loadFailed')}
          </Alert>
        ) : inputs ? (
          <div className="space-y-4">
            <SettingsChangeBar
              dirty={dirty}
              changes={changes}
              hasError={!effectiveDraft}
              statusText={t('settings.ops.retentionPending')}
              action={
                <Button size="xs" variant="secondary" disabled={busy} onClick={reset}>
                  <RotateCcw className="h-3 w-3" />{t('settings.ops.retentionRestore')}
                </Button>
              }
            />
            <SwitchBox
              checked={inputs.auto_cleanup}
              onCheckedChange={checked => setInputs(prev => prev && { ...prev, auto_cleanup: checked })}
              label={t('settings.ops.retentionAutoCleanup')}
              hint={t('settings.ops.retentionAutoCleanupHint')}
              className={cn(savedDraft !== null && inputs.auto_cleanup !== savedDraft.auto_cleanup && 'border-warning-border/60 bg-warning-soft/20')}
            />
            <div className="grid gap-4 @sm/retention:grid-cols-2">
              {RETENTION_FIELDS.map(([key, labelKey, min, max]) => {
                const isValid = validDays(inputs[key], min, max);
                const isChanged = savedDraft !== null && inputs[key] !== savedDraft[key];
                return (
                  <Field
                    key={key}
                    label={t(labelKey)}
                    error={isValid ? undefined : t('settings.ops.retentionInvalid', { min, max })}
                    className={cn(isChanged && isValid && 'rounded-lg bg-warning-soft/20 p-2 -m-2 ring-1 ring-warning-border/50')}
                  >
                    <Input
                      type="number" required min={min} max={max} step={1} disabled={busy} value={inputs[key]}
                      onChange={e => { const value = e.currentTarget.value; setInputs(prev => prev && { ...prev, [key]: value }); }}
                    />
                  </Field>
                );
              })}
            </div>
          </div>
        ) : (
          <div className="flex items-center gap-2 text-xs text-ink-muted"><ArchiveRestore className="h-3.5 w-3.5" />{t('common.loading')}</div>
        )}
      </CardContent>
      <CardFooter>
        <p className="min-w-0 flex-1 basis-48 text-xs leading-relaxed text-ink-secondary">{t('settings.ops.retentionManualHint')}</p>
        <Button
          size="sm" variant="dangerOutline"
          disabled={policyUnavailable || busy || dirty || !effectiveDraft}
          loading={runRetentionMutation.isPending}
          onClick={() => askConfirm({ title: t('settings.ops.retentionRunNow'), description: t('settings.ops.retentionWarning'), confirmLabel: t('settings.ops.retentionRunNow'), danger: true }, () => runRetentionMutation.mutate())}
        >
          <Play className="size-3.5" aria-hidden />{t('settings.ops.retentionRunNow')}
        </Button>
      </CardFooter>
    </SettingsCard>
  );
}

export function OpsMaintenanceCard() {
  return (
    <div className="grid items-start gap-4 @3xl/ops:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] @3xl/ops:grid-rows-[auto_1fr]">
      <DatabaseMaintenanceCard />
      <div className="min-w-0 @3xl/ops:row-span-2">
        <RetentionCard />
      </div>
      <LegalNoticeCard />
    </div>
  );
}
