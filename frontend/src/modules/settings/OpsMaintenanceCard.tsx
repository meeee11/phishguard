import { useMemo } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ArchiveRestore, DatabaseBackup, Play, RotateCcw, Sparkles } from 'lucide-react';
import type { RetentionPolicy } from '@/api/generated';
import { downloadDbBackup, getRetentionPolicy, runRetentionNow, updateRetentionPolicy, vacuumDatabase } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Button, Field, Input } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatBytes } from '@/lib/format';
import { triggerBlobDownload, useConfirmAction, useFormSaveShortcut, useSavedFeedback, useSettingsMutation, useSettingsUnsavedGuard, useSyncedDraft } from './settingsHooks';
import { SaveActions, SettingsCard, SettingsChangeBar, SwitchBox } from './settingsUi';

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

export function OpsMaintenanceCard() {
  const { t } = useT();
  const qc = useQueryClient();
  const askConfirm = useConfirmAction();
  const savedFeedback = useSavedFeedback();

  const retentionQuery = useQuery({ queryKey: queryKeys.settings.retention, queryFn: getRetentionPolicy });
  const { draft: inputs, setDraft: setInputs, savedDraft, dirty, syncFrom, reset } = useSyncedDraft(retentionQuery.data, policyToInputs, retentionSig);
  const effectiveDraft = inputs ? inputsToPolicy(inputs) : null;

  const backupMutation = useSettingsMutation({
    mutationFn: async () => { const res = await downloadDbBackup(); triggerBlobDownload(res.blob, res.filename); },
    successToast: t('settings.ops.dbBackupDone'),
  });
  const vacuumMutation = useSettingsMutation({
    mutationFn: vacuumDatabase, invalidate: [queryKeys.ops.all],
    successToast: res => t('settings.ops.dbVacuumDone', { reclaimed: formatBytes(Math.max(0, res.reclaimed_bytes)), before: formatBytes(res.allocated_bytes_before), after: formatBytes(res.allocated_bytes_after) }),
  });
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
    <div className="grid gap-4 lg:grid-cols-2">
      <SettingsCard title={t('settings.ops.maintenanceTitle')} description={t('settings.ops.maintenanceDesc')} contentClassName="flex flex-wrap items-center gap-3">
        <Button size="sm" variant="primary" loading={backupMutation.isPending} onClick={() => backupMutation.mutate()}><DatabaseBackup className="h-3.5 w-3.5" />{t('settings.ops.dbBackup')}</Button>
        <Button size="sm" variant="secondary" loading={vacuumMutation.isPending} onClick={() => vacuumMutation.mutate()}><Sparkles className="h-3.5 w-3.5" />{t('settings.ops.dbVacuum')}</Button>
      </SettingsCard>

      <SettingsCard
        title={t('settings.ops.retentionTitle')} description={t('settings.ops.retentionDesc')}
        dirty={dirty} saving={saveRetentionMutation.isPending} savedAt={savedFeedback.savedAt} justSaved={savedFeedback.justSaved}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <Button
              size="sm" variant="dangerOutline"
              disabled={policyUnavailable || busy || dirty || !effectiveDraft}
              loading={runRetentionMutation.isPending}
              onClick={() => askConfirm({ title: t('settings.ops.retentionRunNow'), description: t('settings.ops.retentionWarning'), confirmLabel: t('settings.ops.retentionRunNow'), danger: true }, () => runRetentionMutation.mutate())}
            >
              <Play className="h-3.5 w-3.5" />{t('settings.ops.retentionRunNow')}
            </Button>
            {inputs && (
              <SaveActions
                disabled={!canSave}
                loading={saveRetentionMutation.isPending}
                onSave={() => { if (effectiveDraft) saveRetentionMutation.mutate(effectiveDraft); }}
              />
            )}
          </div>
        }
      >
        {retentionQuery.isError ? (
          <Alert tone="danger" action={<Button size="xs" variant="secondary" onClick={() => void retentionQuery.refetch()}>{t('common.retry')}</Button>}>
            {t('common.loadFailed')}
          </Alert>
        ) : inputs ? (
          <div className="space-y-3">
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
            <div className="grid gap-3 sm:grid-cols-2">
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
      </SettingsCard>
    </div>
  );
}
