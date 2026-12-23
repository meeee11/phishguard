import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Activity, Plus, ShieldBan, Unlock } from 'lucide-react';
import { toast } from 'sonner';
import { addAccessGuardBan, getAccessGuard, removeAccessGuardBan, unbanAccessGuard, updateAccessGuard, type AccessGuardConfig, type GuardRule } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, CardContent, DisclosurePanel, EmptyState, Field, LoadErrorAlert, NumberInput, Skeleton, Switch } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatDateTime, formatNumber, formatRelativeTime } from '@/lib/format';
import { useLiveInvalidation } from '@/lib/sse';
import { useAppMutation } from '@/lib/useAppMutation';
import { useConfirmAction } from '@/lib/useConfirmAction';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { useSaveShortcut } from '@/lib/useSaveShortcut';
import { useUnsavedTabGuard } from '@/lib/useUnsavedChangesGuard';
import { useSavedFeedback, useSyncedDraft } from './settingsHooks';
import { MetricTile, SaveActions, SettingsCard, SettingsChangeBar, TextField } from './settingsUi';

type RuleKey = 'formTarget' | 'formIp' | 'c2Ip' | 'c2Payload' | 'anon';
const DEFAULT_FORM_TARGET: GuardRule = { enabled: true, max: 10, window_sec: 600, block_sec: 3600 };
const DEFAULT_FORM_IP: GuardRule = { enabled: true, max: 200, window_sec: 600, block_sec: 3600 };
const identityConfig = (c: AccessGuardConfig) => c;

const RULE_GROUPS: ReadonlyArray<{ headerKey: TranslationKey; first?: boolean; rows: ReadonlyArray<readonly [RuleKey, TranslationKey, TranslationKey, readonly [number, number, number]]> }> = [
  { headerKey: 'settings.sec.groupForm', first: true, rows: [
    ['formTarget', 'settings.sec.formTargetLimitTitle', 'settings.sec.formTargetHint', [3, 60, 60]],
    ['formIp', 'settings.sec.formIpLimitTitle', 'settings.sec.formIpHint', [30, 60, 60]],
  ] },
  { headerKey: 'settings.sec.groupC2', rows: [
    ['c2Ip', 'settings.sec.c2LimitTitle', 'settings.sec.c2IpHint', [1, 1, 1]],
    ['c2Payload', 'settings.sec.c2PayloadLimitTitle', 'settings.sec.c2PayloadHint', [1, 1, 1]],
  ] },
  { headerKey: 'settings.sec.groupAnon', rows: [['anon', 'settings.sec.anonLimitTitle', 'settings.sec.anonHint', [1, 1, 1]]] },
];

const getRule = (cfg: AccessGuardConfig, key: RuleKey): GuardRule =>
  key === 'formTarget' ? (cfg.form_submit?.target ?? DEFAULT_FORM_TARGET)
    : key === 'formIp' ? (cfg.form_submit?.ip ?? DEFAULT_FORM_IP)
      : key === 'c2Ip' ? cfg.c2.ip : key === 'c2Payload' ? cfg.c2.payload : cfg.anon_visit_log.ip;

function GuardRuleRow({ title, hint, rule, mins, modified, onChange }: {
  title: string; hint: string; rule: GuardRule; mins: readonly [number, number, number]; modified?: boolean; onChange: (patch: Partial<GuardRule>) => void;
}) {
  const { t } = useT();
  const numFields = [
    ['max', t('settings.sec.maxHits'), mins[0]],
    ['window_sec', t('settings.sec.windowSec'), mins[1]],
    ['block_sec', t('settings.sec.blockSec'), mins[2]],
  ] as const;

  return (
    <div className={cn('grid grid-cols-[minmax(0,1fr)_auto] items-start gap-x-3 gap-y-3 px-5 py-3.5 transition-colors sm:grid-cols-[minmax(0,1fr)_96px_104px_104px_72px] sm:items-center', modified ? 'bg-warning-soft/20 ring-1 ring-inset ring-warning-border/50' : !rule.enabled && 'bg-surface-muted/15')}>
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-1.5 text-sm font-medium text-ink">
          <span>{title}</span>
          {modified && <Badge size="sm" tone="warning">{t('settings.ux.modifiedTag')}</Badge>}
        </div>
        <p className="mt-0.5 text-xs text-ink-muted">{hint}</p>
      </div>
      <div className="flex shrink-0 justify-end pt-0.5 sm:order-last sm:pt-0">
        <Switch checked={rule.enabled} onCheckedChange={enabled => onChange({ enabled })} aria-label={`${title} ${t('settings.sec.enableLabel')}`} />
      </div>
      <div className={cn('col-span-2 grid grid-cols-3 gap-2 sm:contents', !rule.enabled && 'opacity-55')}>
        {numFields.map(([k, label, min]) => (
          <div key={k}>
            <label className="mb-1 block text-[11px] text-ink-muted sm:hidden">{label}</label>
            <NumberInput min={min} fallback={min} aria-label={`${title} ${label}`} value={rule[k]} onValueChange={v => onChange({ [k]: v })} className="h-8 font-mono text-xs tnum" />
          </div>
        ))}
      </div>
    </div>
  );
}

const sameRule = (a: GuardRule, b: GuardRule) => a.enabled === b.enabled && a.max === b.max && a.window_sec === b.window_sec && a.block_sec === b.block_sec;

export function SecuritySection() {
  const { t, locale } = useT();
  const qc = useQueryClient();
  const askConfirm = useConfirmAction();
  const savedFeedback = useSavedFeedback();

  const guardQuery = useQuery({ queryKey: queryKeys.settings.accessGuard, queryFn: getAccessGuard });
  useLiveInvalidation({ topics: ['security'], debounceMs: 600, pollIntervalMs: 60_000, refresh: () => void qc.invalidateQueries({ queryKey: queryKeys.settings.accessGuard }) });

  const { draft: guardCfg, setDraft: setGuardCfg, savedDraft, dirty: guardDirty, syncFrom, reset } = useSyncedDraft(guardQuery.data?.config, identityConfig);
  const [banIp, setBanIp] = useState('');
  const [banNote, setBanNote] = useState('');
  const [banHours, setBanHours] = useState(24);
  const banErrs = useFieldErrors<'ip' | 'hours' | 'note'>();

  useUnsavedTabGuard(guardDirty);

  const guardKey = [queryKeys.settings.accessGuard];
  const saveGuardMutation = useAppMutation({
    mutationFn: () => updateAccessGuard(guardCfg!), invalidate: guardKey, successToast: t('settings.sec.guardSavedToast'),
    onSuccess: saved => { syncFrom(saved); savedFeedback.markSaved(); },
  });
  useSaveShortcut(Boolean(guardDirty && guardCfg && !saveGuardMutation.isPending), () => saveGuardMutation.mutate(), { ignoreInDialog: true });

  const addBanMutation = useAppMutation({
    mutationFn: () => addAccessGuardBan(banIp.trim(), banNote.trim(), Number(banHours) || 24),
    invalidate: guardKey, fieldErrors: banErrs, successToast: t('settings.sec.banAddedToast'), onSuccess: () => { setBanIp(''); setBanNote(''); },
  });
  const removeBanMutation = useAppMutation({ mutationFn: (ip: string) => removeAccessGuardBan(ip), invalidate: guardKey, successToast: t('settings.sec.banRemovedToast') });
  const unbanEventMutation = useAppMutation({ mutationFn: (ev: { rule: string; key: string }) => unbanAccessGuard(ev.rule, ev.key), invalidate: guardKey, successToast: t('settings.sec.unbannedToast') });

  const updateRule = (target: RuleKey, patch: Partial<GuardRule>) => {
    setGuardCfg(c => {
      if (!c) return c;
      if (target === 'anon') return { ...c, anon_visit_log: { ...c.anon_visit_log, ip: { ...c.anon_visit_log.ip, ...patch } } };
      if (target === 'c2Ip') return { ...c, c2: { ...c.c2, ip: { ...c.c2.ip, ...patch } } };
      if (target === 'c2Payload') return { ...c, c2: { ...c.c2, payload: { ...c.c2.payload, ...patch } } };
      const curForm = c.form_submit ?? { target: DEFAULT_FORM_TARGET, ip: DEFAULT_FORM_IP };
      return { ...c, form_submit: target === 'formTarget' ? { ...curForm, target: { ...curForm.target, ...patch } } : { ...curForm, ip: { ...curForm.ip, ...patch } } };
    });
  };

  const guardChanges = useMemo(() => {
    if (!guardCfg || !savedDraft) return [];
    const list: string[] = [];
    for (const group of RULE_GROUPS) {
      for (const [key, titleKey] of group.rows) {
        const cur = getRule(guardCfg, key), prev = getRule(savedDraft, key);
        if (sameRule(cur, prev)) continue;
        const parts: string[] = [];
        if (cur.enabled !== prev.enabled) parts.push(`${prev.enabled ? t('settings.ux.on') : t('settings.ux.off')} → ${cur.enabled ? t('settings.ux.on') : t('settings.ux.off')}`);
        if (cur.max !== prev.max) parts.push(`${t('settings.sec.maxHits')} ${prev.max}→${cur.max}`);
        if (cur.window_sec !== prev.window_sec) parts.push(`${t('settings.sec.windowSec')} ${prev.window_sec}→${cur.window_sec}`);
        if (cur.block_sec !== prev.block_sec) parts.push(`${t('settings.sec.blockSec')} ${prev.block_sec}→${cur.block_sec}`);
        list.push(`${t(titleKey)}: ${parts.join(' · ')}`);
      }
    }
    if (guardCfg.anon_visit_log.record !== savedDraft.anon_visit_log.record) {
      list.push(`${t('settings.sec.recordAnon')}: ${savedDraft.anon_visit_log.record ? t('settings.ux.on') : t('settings.ux.off')} → ${guardCfg.anon_visit_log.record ? t('settings.ux.on') : t('settings.ux.off')}`);
    }
    return list;
  }, [guardCfg, savedDraft, t]);

  const guardStats = guardQuery.data?.stats ?? {};
  const guardEvents = guardQuery.data?.events ?? [];
  const activeAutoBansCount = guardEvents.filter(e => e.active && !e.released).length;
  const manualBans = guardQuery.data?.manual_bans ?? [];
  const anonRecordModified = Boolean(guardCfg && savedDraft && guardCfg.anon_visit_log.record !== savedDraft.anon_visit_log.record);

  const statTiles = [
    { label: t('settings.sec.statFormDropped'), value: formatNumber(guardStats['form_submit'] ?? 0) },
    { label: t('settings.sec.statC2Dropped'), value: formatNumber(guardStats['c2_callback'] ?? 0) },
    { label: t('settings.sec.statAnonDropped'), value: formatNumber(guardStats['anon_visit_log'] ?? 0) },
    { label: t('settings.sec.activeAutoBans'), value: formatNumber(activeAutoBansCount), cls: activeAutoBansCount > 0 ? 'text-warning-ink' : 'text-ink' },
    { label: t('settings.sec.manualBansTitle'), value: formatNumber(manualBans.length), cls: manualBans.length > 0 ? 'text-brand-ink' : 'text-ink' },
  ];

  const handleDiscardGuard = () => { reset(); toast.info(t('settings.ux.discardDone')); };

  return (
    <div className="space-y-6">
      {guardQuery.isError && <LoadErrorAlert error={guardQuery.error} onRetry={() => void guardQuery.refetch()} />}
      {guardQuery.data && (
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-5">
          {statTiles.map(tile => <MetricTile key={tile.label} label={tile.label} value={tile.value} className="rounded-xl bg-surface px-4 py-3 shadow-card" labelClassName="font-medium" valueClassName={cn('text-lg', tile.cls)} />)}
        </div>
      )}

      <SettingsCard
        title={t('settings.sec.guardTitle')} description={t('settings.sec.guardDesc')}
        dirty={guardDirty} saving={saveGuardMutation.isPending} savedAt={savedFeedback.savedAt} justSaved={savedFeedback.justSaved} rawBody
        actions={guardCfg ? <SaveActions dirty={guardDirty} onDiscard={handleDiscardGuard} onSave={() => saveGuardMutation.mutate()} saveLabel={t('settings.sec.savePolicy')} disabled={!guardDirty} loading={saveGuardMutation.isPending} /> : undefined}
      >
        {guardQuery.isLoading ? (
          <CardContent><Skeleton className="h-56 w-full rounded-lg" /></CardContent>
        ) : guardCfg ? (
          <div>
            {guardDirty && (
              <div className="border-b border-border/80 px-5 py-3">
                <SettingsChangeBar dirty={guardDirty} changes={guardChanges} />
              </div>
            )}
            <div className="hidden grid-cols-[minmax(0,1fr)_96px_104px_104px_72px] items-center gap-3 border-b border-border bg-surface-muted/45 px-5 py-2 text-[11px] font-medium text-ink-muted sm:grid">
              <span>{t('settings.sec.colRule')}</span><span>{t('settings.sec.maxHits')}</span><span>{t('settings.sec.windowSec')}</span><span>{t('settings.sec.blockSec')}</span><span className="text-right">{t('settings.sec.enableLabel')}</span>
            </div>
            {RULE_GROUPS.map(group => (
              <div key={group.headerKey}>
                <div className={cn(group.first ? 'border-b' : 'border-y', 'border-border/70 bg-surface-muted/20 px-5 py-1.5 text-[11px] font-semibold tracking-wide text-ink-muted')}>{t(group.headerKey)}</div>
                <div className="divide-y divide-border/80">
                  {group.rows.map(([key, titleKey, hintKey, mins]) => {
                    const rule = getRule(guardCfg, key);
                    const modified = Boolean(savedDraft && !sameRule(rule, getRule(savedDraft, key)));
                    return <GuardRuleRow key={key} title={t(titleKey)} hint={t(hintKey)} rule={rule} mins={mins} modified={modified} onChange={patch => updateRule(key, patch)} />;
                  })}
                  {group.headerKey === 'settings.sec.groupAnon' && (
                    <div className={cn('flex flex-wrap items-center justify-between gap-3 px-5 py-3 transition-colors', anonRecordModified ? 'bg-warning-soft/20 ring-1 ring-inset ring-warning-border/50' : 'bg-surface-muted/15')}>
                      <div className="min-w-0">
                        <div className="flex items-center gap-1.5 text-xs font-medium text-ink">
                          <span>{t('settings.sec.recordAnon')}</span>
                          {anonRecordModified && <Badge size="sm" tone="warning">{t('settings.ux.modifiedTag')}</Badge>}
                        </div>
                        <p className="mt-0.5 text-[11px] text-ink-muted">{t('settings.sec.recordAnonHint')}</p>
                      </div>
                      <Switch checked={guardCfg.anon_visit_log.record} onCheckedChange={record => setGuardCfg(c => (c ? { ...c, anon_visit_log: { ...c.anon_visit_log, record } } : c))} aria-label={t('settings.sec.recordAnon')} />
                    </div>
                  )}
                </div>
              </div>
            ))}
          </div>
        ) : null}
      </SettingsCard>

      <SettingsCard
        title={t('settings.sec.bansCardTitle')} description={t('settings.sec.bansCardDesc')} contentClassName="space-y-5"
        badges={<>{manualBans.length > 0 && <Badge size="sm" tone="brand">{t('settings.sec.manualBansTitle')} {manualBans.length}</Badge>}{activeAutoBansCount > 0 && <Badge size="sm" tone="warning">{t('settings.sec.activeAutoBans')} {activeAutoBansCount}</Badge>}</>}
      >
        <div className="rounded-xl border border-border bg-surface-muted/25 p-3.5">
          <div className="flex flex-wrap items-start gap-2.5">
            <TextField label={t('settings.sec.ipCidrLabel')} fieldClassName="w-full sm:w-44" error={banErrs.errors.ip} value={banIp} onChange={v => { setBanIp(v); banErrs.clearField('ip'); }} placeholder="203.0.113.10" className="font-mono text-xs" />
            <Field label={t('settings.sec.banHoursLabel')} className="w-28" error={banErrs.errors.hours}>
              <NumberInput min={1} fallback={24} hasError={Boolean(banErrs.errors.hours)} value={banHours} onValueChange={v => { setBanHours(v); banErrs.clearField('hours'); }} />
            </Field>
            <TextField label={t('common.remark')} fieldClassName="min-w-44 flex-1" error={banErrs.errors.note} value={banNote} onChange={v => { setBanNote(v); banErrs.clearField('note'); }} placeholder={t('settings.sec.reasonPlaceholder')} />
            <Button size="md" variant="secondary" className="sm:mt-[22px]" disabled={!banIp.trim()} loading={addBanMutation.isPending} onClick={() => addBanMutation.mutate()}><Plus className="h-3.5 w-3.5" />{t('settings.sec.addBan')}</Button>
          </div>
        </div>

        <div className="space-y-2">
          <div className="text-xs font-semibold text-ink">{t('settings.sec.manualBansTitle')}</div>
          {manualBans.length === 0 ? (
            <EmptyState icon={<ShieldBan className="h-4 w-4" />} title={t('settings.sec.emptyManualBans')} className="py-5" />
          ) : (
            <div className="divide-y divide-border rounded-lg border border-border">
              {manualBans.map(b => (
                <div key={b.ip} className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-xs">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono font-medium text-ink">{b.ip}</span>
                    {b.note && <span className="text-ink-muted">{b.note}</span>}
                    {b.until && <Badge size="sm" tone="neutral" title={formatDateTime(b.until, true)}>{t('settings.sec.expiresUntil', { time: formatDateTime(b.until) })}</Badge>}
                  </div>
                  <Button size="xs" variant="ghost" onClick={() => askConfirm({ title: t('settings.sec.unbanConfirmTitle'), description: t('settings.sec.unbanConfirmDesc', { target: b.ip }), confirmLabel: t('settings.sec.unban') }, () => removeBanMutation.mutate(b.ip))}>
                    <Unlock className="h-3 w-3" />{t('settings.sec.unban')}
                  </Button>
                </div>
              ))}
            </div>
          )}
        </div>

        <DisclosurePanel
          key={activeAutoBansCount > 0 ? 'has-active' : 'no-active'}
          defaultOpen={activeAutoBansCount > 0}
          icon={<Activity className="h-4 w-4" />}
          title={t('settings.sec.recentEventsTitle', { count: guardEvents.length })}
          summary={t('settings.ux.eventsSummary', { active: activeAutoBansCount, total: guardEvents.length })}
          badge={activeAutoBansCount > 0 ? <Badge size="sm" tone="warning">{activeAutoBansCount}</Badge> : undefined}
        >
          {guardEvents.length === 0 ? (
            <p className="rounded-lg border border-dashed border-border px-3.5 py-4 text-center text-xs text-ink-muted">{t('settings.sec.emptyEvents')}</p>
          ) : (
            <div className="max-h-72 divide-y divide-border overflow-y-auto overscroll-contain rounded-lg border border-border bg-surface">
              {guardEvents.slice(0, 30).map(ev => {
                const isActive = ev.active && !ev.released;
                return (
                  <div key={ev.id} className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-xs">
                    <div className="flex flex-wrap items-center gap-2">
                      <Badge size="sm" tone={isActive ? 'warning' : ev.released ? 'info' : 'neutral'}>{isActive ? t('settings.sec.eventActive') : ev.released ? t('settings.sec.eventReleased') : t('settings.sec.eventExpired')}</Badge>
                      <Badge size="sm" tone="neutral">{ev.rule}</Badge>
                      <span className="font-mono text-ink">{ev.key}</span>
                      <span className="text-ink-muted">{t('settings.sec.hitCount', { count: ev.hits })}</span>
                      <span className="font-mono text-[11px] text-ink-muted tnum" title={formatDateTime(ev.at, true)}>{formatRelativeTime(ev.at, locale)}</span>
                    </div>
                    {isActive && <Button size="xs" variant="ghost" onClick={() => unbanEventMutation.mutate({ rule: ev.rule, key: ev.key })}><Unlock className="h-3 w-3" />{t('settings.sec.unban')}</Button>}
                  </div>
                );
              })}
            </div>
          )}
        </DisclosurePanel>
      </SettingsCard>
    </div>
  );
}
