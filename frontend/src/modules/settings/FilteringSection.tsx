import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { CheckCircle2, FlaskConical, Plus, ShieldAlert, Trash2, XCircle } from 'lucide-react';
import { toast } from 'sonner';
import { addBlockedEmail, getUaFilters, listBlockedEmails, removeBlockedEmail, updateUaFilters, type UAFilterRule } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, DisclosurePanel, EmptyState, IconButton, Input, Skeleton, Switch } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { useAppMutation } from '@/lib/useAppMutation';
import { useConfirmAction } from '@/lib/useConfirmAction';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { useSaveShortcut } from '@/lib/useSaveShortcut';
import { useUnsavedTabGuard } from '@/lib/useUnsavedChangesGuard';
import { BounceSuppressionCard } from './BounceSuppressionCard';
import { useSavedFeedback, useSyncedDraft } from './settingsHooks';
import { QueryBody, SaveActions, SettingsCard, SettingsChangeBar, SettingsSummaryStrip, TextField } from './settingsUi';

const extractUaRules = (d: { rules?: UAFilterRule[] }): UAFilterRule[] => d.rules ?? [];

export function FilteringSection() {
  const { t } = useT();
  const askConfirm = useConfirmAction();
  const uaSavedFeedback = useSavedFeedback();

  const blockedQuery = useQuery({ queryKey: queryKeys.settings.blockedEmails, queryFn: listBlockedEmails });
  const uaQuery = useQuery({ queryKey: queryKeys.settings.uaFilters, queryFn: getUaFilters });

  const [newEmail, setNewEmail] = useState('');
  const [newEmailNote, setNewEmailNote] = useState('');
  const emailErrs = useFieldErrors<'email' | 'note'>();

  const { draft: uaDraft, setDraft: setUaDraft, savedDraft: uaSaved, dirty: uaDirty, syncFrom: syncUa, reset: resetUa } = useSyncedDraft(uaQuery.data, extractUaRules);
  const uaRules = useMemo(() => uaDraft ?? [], [uaDraft]);
  const [newUaName, setNewUaName] = useState('');
  const [newUaPattern, setNewUaPattern] = useState('');
  const [uaTestSample, setUaTestSample] = useState('');

  useUnsavedTabGuard(uaDirty);

  const addEmailMutation = useAppMutation({
    mutationFn: () => addBlockedEmail(newEmail.trim(), newEmailNote.trim()),
    invalidate: [queryKeys.settings.blockedEmails], fieldErrors: emailErrs, successToast: t('settings.sec.emailAddedToast'),
    onSuccess: () => { setNewEmail(''); setNewEmailNote(''); },
  });
  const removeEmailMutation = useAppMutation({
    mutationFn: (email: string) => removeBlockedEmail(email),
    invalidate: [queryKeys.settings.blockedEmails], successToast: t('settings.sec.emailRemovedToast'),
  });
  const saveUaMutation = useAppMutation({
    mutationFn: (rules: UAFilterRule[]) => updateUaFilters(rules),
    invalidate: [queryKeys.settings.uaFilters], successToast: t('settings.sec.uaSavedToast'),
    onSuccess: (_res, rules) => { syncUa({ rules }); uaSavedFeedback.markSaved(); },
  });

  useSaveShortcut(Boolean(uaDirty && !uaQuery.isLoading && !uaQuery.isError && !saveUaMutation.isPending), () => saveUaMutation.mutate(uaRules), { ignoreInDialog: true });

  const savedUaMap = useMemo(() => new Map((uaSaved ?? []).map(r => [r.id, r])), [uaSaved]);
  const uaChanges = useMemo(() => {
    if (!uaSaved || !uaDirty) return [];
    const curIds = new Set(uaRules.map(r => r.id));
    let added = 0, removed = 0, edited = 0;
    for (const r of uaRules) {
      const prev = savedUaMap.get(r.id);
      if (!prev) added++;
      else if (prev.enabled !== r.enabled || prev.name !== r.name || prev.pattern !== r.pattern) edited++;
    }
    for (const prev of uaSaved) { if (!curIds.has(prev.id)) removed++; }
    const out: string[] = [];
    if (added > 0) out.push(t('settings.ux.uaRulesAdded', { count: added }));
    if (edited > 0) out.push(t('settings.ux.uaRulesEdited', { count: edited }));
    if (removed > 0) out.push(t('settings.ux.uaRulesRemoved', { count: removed }));
    return out;
  }, [uaSaved, uaDirty, uaRules, savedUaMap, t]);

  const matchedUaRules = useMemo(() => {
    const sample = uaTestSample.trim().toLowerCase();
    return sample ? uaRules.filter(r => r.enabled && r.pattern.trim() && sample.includes(r.pattern.trim().toLowerCase())) : [];
  }, [uaTestSample, uaRules]);

  const handleAddUaRule = () => {
    const name = newUaName.trim(), pattern = newUaPattern.trim();
    if (!name || !pattern) return;
    if (uaRules.some(r => r.pattern.trim().toLowerCase() === pattern.toLowerCase())) {
      toast.warning(t('settings.sec.uaDuplicatePattern'));
      return;
    }
    setUaDraft(prev => [...(prev ?? []), { id: `custom-${Date.now()}`, name, pattern, enabled: true }]);
    setNewUaName('');
    setNewUaPattern('');
  };

  const patchRule = (idx: number, patch: Partial<UAFilterRule>) =>
    setUaDraft(list => (list ?? []).map((it, i) => (i === idx ? { ...it, ...patch } : it)));

  const blockedEmails = blockedQuery.data?.emails ?? [];
  const activeUaCount = uaRules.filter(r => r.enabled).length;

  return (
    <div className="space-y-6">
      <SettingsSummaryStrip
        items={[
          { label: t('settings.ux.filteringBlocked'), value: blockedEmails.length, sub: t('settings.ux.filteringDropped', { count: blockedQuery.data?.dropped ?? 0 }), tone: blockedEmails.length > 0 ? 'brand' : 'neutral' },
          { label: t('settings.ux.filteringUa'), value: `${activeUaCount} / ${uaRules.length}`, tone: activeUaCount > 0 ? 'success' : 'neutral' },
        ]}
      />

      <SettingsCard
        title={t('settings.sec.blockedEmailTitle')}
        description={t('settings.sec.blockedEmailDesc', { count: blockedQuery.data?.dropped ?? 0 })}
        badges={blockedEmails.length > 0 ? <Badge size="sm" tone="neutral">{blockedEmails.length}</Badge> : undefined}
        contentClassName="space-y-4"
      >
        <div className="flex flex-wrap items-start gap-2.5">
          <TextField label={t('settings.sec.emailAddrLabel')} fieldClassName="w-full sm:w-60" type="email" error={emailErrs.errors.email} value={newEmail} onChange={v => { setNewEmail(v); emailErrs.clearField('email'); }} placeholder="ceo@company.com" className="font-mono text-xs" />
          <TextField label={t('settings.sec.reasonPlaceholder')} fieldClassName="min-w-44 flex-1" error={emailErrs.errors.note} value={newEmailNote} onChange={v => { setNewEmailNote(v); emailErrs.clearField('note'); }} placeholder={t('settings.sec.emailReasonPlaceholder')} />
          <Button size="md" variant="secondary" className="sm:mt-[22px]" disabled={!newEmail.trim()} loading={addEmailMutation.isPending} onClick={() => addEmailMutation.mutate()}>
            <Plus className="h-3.5 w-3.5" />{t('common.add')}
          </Button>
        </div>

        <QueryBody isLoading={blockedQuery.isLoading} isError={blockedQuery.isError} error={blockedQuery.error} onRetry={() => void blockedQuery.refetch()} skeleton={<Skeleton className="h-20 w-full rounded-lg" />}>
          {blockedEmails.length === 0 ? (
            <EmptyState icon={<ShieldAlert className="h-4 w-4" />} title={t('settings.sec.emptyBlockedEmails')} className="py-6" />
          ) : (
            <div className="divide-y divide-border rounded-lg border border-border">
              {blockedEmails.map(item => (
                <div key={item.email} className="flex items-center justify-between gap-2 px-3.5 py-2.5 text-xs">
                  <div className="min-w-0">
                    <span className="font-mono font-medium text-ink">{item.email}</span>
                    {item.note && <span className="ml-2 text-ink-muted">{item.note}</span>}
                  </div>
                  <IconButton
                    label={t('common.delete')}
                    onClick={() => askConfirm({ title: t('common.confirmDeleteTitle'), description: t('settings.sec.removeEmailConfirm', { email: item.email }), confirmLabel: t('common.delete'), danger: true }, () => removeEmailMutation.mutate(item.email))}
                  >
                    <Trash2 className="h-3.5 w-3.5 text-danger" />
                  </IconButton>
                </div>
              ))}
            </div>
          )}
        </QueryBody>
      </SettingsCard>

      <BounceSuppressionCard />

      <SettingsCard
        title={t('settings.sec.uaTitle')}
        description={t('settings.sec.uaDesc')}
        dirty={uaDirty}
        dirtyLabel={t('settings.sec.uaUnsaved')}
        saving={saveUaMutation.isPending}
        savedAt={uaSavedFeedback.savedAt}
        justSaved={uaSavedFeedback.justSaved}
        actions={
          <SaveActions
            dirty={uaDirty}
            onDiscard={() => { resetUa(); toast.info(t('settings.ux.discardDone')); }}
            onSave={() => saveUaMutation.mutate(uaRules)}
            saveLabel={t('settings.sec.saveRules')}
            disabled={!uaDirty || uaQuery.isLoading || uaQuery.isError}
            loading={saveUaMutation.isPending}
          />
        }
        contentClassName="space-y-4"
      >
        <SettingsChangeBar dirty={uaDirty} changes={uaChanges} />

        <div className="flex flex-wrap items-start gap-2.5">
          <TextField label={t('settings.sec.ruleName')} fieldClassName="w-full sm:w-44" value={newUaName} onChange={setNewUaName} placeholder={t('settings.sec.ruleNamePlaceholder')} />
          <TextField
            label={t('settings.sec.rulePattern')} fieldClassName="min-w-52 flex-1" value={newUaPattern} onChange={setNewUaPattern} placeholder="Microsoft Office" className="font-mono text-xs"
            onKeyDown={e => { if (e.key === 'Enter' && newUaName.trim() && newUaPattern.trim()) { e.preventDefault(); handleAddUaRule(); } }}
          />
          <Button size="md" variant="secondary" className="sm:mt-[22px]" disabled={!newUaName.trim() || !newUaPattern.trim()} onClick={handleAddUaRule}>
            <Plus className="h-3.5 w-3.5" />{t('settings.sec.addRule')}
          </Button>
        </div>

        <QueryBody isLoading={uaQuery.isLoading} isError={uaQuery.isError} error={uaQuery.error} onRetry={() => void uaQuery.refetch()}>
          {uaRules.length === 0 ? (
            <EmptyState icon={<ShieldAlert className="h-4 w-4" />} title={t('settings.sec.uaEmpty')} className="py-6" />
          ) : (
            <div className="divide-y divide-border rounded-lg border border-border">
              {uaRules.map((r, idx) => {
                const prev = savedUaMap.get(r.id);
                const isNew = Boolean(uaSaved && !prev);
                const isEdited = Boolean(prev && (prev.enabled !== r.enabled || prev.name !== r.name || prev.pattern !== r.pattern));
                return (
                  <div key={r.id || idx} className={cn('flex flex-wrap items-center gap-2 px-3 py-2 text-xs sm:flex-nowrap', (isNew || isEdited) && 'bg-warning-soft/20')}>
                    <Switch checked={r.enabled} onCheckedChange={enabled => patchRule(idx, { enabled })} />
                    <Input value={r.name} aria-label={t('settings.sec.ruleName')} onChange={e => patchRule(idx, { name: e.target.value })} className="h-8 w-full text-xs sm:w-44 sm:shrink-0" />
                    <Input value={r.pattern} aria-label={t('settings.sec.rulePattern')} onChange={e => patchRule(idx, { pattern: e.target.value })} className="h-8 min-w-0 flex-1 font-mono text-xs" />
                    {isNew && <Badge size="sm" tone="brand">{t('settings.ux.addedTag')}</Badge>}
                    {isEdited && <Badge size="sm" tone="warning">{t('settings.ux.modifiedTag')}</Badge>}
                    <IconButton label={t('common.delete')} onClick={() => setUaDraft(list => (list ?? []).filter((_, i) => i !== idx))}><Trash2 className="h-3.5 w-3.5 text-danger" /></IconButton>
                  </div>
                );
              })}
            </div>
          )}
        </QueryBody>

        <DisclosurePanel
          title={t('settings.sec.uaTesterTitle')}
          icon={<FlaskConical className="h-4 w-4 text-brand" />}
          summary={t('settings.ux.uaTesterSummary')}
          bodyClassName="space-y-2.5"
        >
          <Input value={uaTestSample} onChange={e => setUaTestSample(e.target.value)} placeholder={t('settings.sec.uaTesterPlaceholder')} className="font-mono text-xs" />
          {uaTestSample.trim() && (
            <div className="flex flex-wrap items-center gap-2 text-xs">
              {matchedUaRules.length > 0 ? (
                <>
                  <XCircle className="h-3.5 w-3.5 shrink-0 text-warning" />
                  <span className="font-medium text-warning-ink">{t('settings.sec.uaTesterMatched', { count: matchedUaRules.length })}</span>
                  {matchedUaRules.map(m => <Badge key={m.id} size="sm" tone="warning">{m.name} ({m.pattern})</Badge>)}
                </>
              ) : (
                <>
                  <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-success" />
                  <span className="text-success-ink">{t('settings.sec.uaTesterNoMatch')}</span>
                </>
              )}
            </div>
          )}
        </DisclosurePanel>
      </SettingsCard>
    </div>
  );
}
