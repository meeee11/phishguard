import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { CheckCircle2, FlaskConical, Plus, ShieldAlert, Trash2, XCircle } from 'lucide-react';
import { toast } from 'sonner';
import {
  getAccessGuard, getUaFilters, updateAccessGuard, updateUaFilters,
  type AccessGuardConfig, type GuardRule, type UAFilterRule,
} from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import {
  Badge, Button, CardContent, DisclosurePanel, EmptyState, IconButton, Input,
  LoadErrorAlert, NumberInput, QueryBoundary, Skeleton, Switch,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { useAppMutation } from '@/lib/useAppMutation';
import { useSaveShortcut } from '@/lib/useSaveShortcut';
import { useUnsavedTabGuard } from '@/lib/useUnsavedChangesGuard';
import { useSavedFeedback, useSyncedDraft } from './settingsHooks';
import { SaveActions, SettingsCard, SettingsChangeBar, SettingsSummaryStrip, TextField } from './settingsUi';

type RuleKey = 'formTarget' | 'formIp' | 'c2Ip' | 'c2Payload' | 'anon';
const DEFAULT_FORM_TARGET: GuardRule = { enabled: true, max: 10, window_sec: 600, block_sec: 3600 };
const DEFAULT_FORM_IP: GuardRule = { enabled: true, max: 200, window_sec: 600, block_sec: 3600 };
const identityConfig = (c: AccessGuardConfig) => c;
const extractUaRules = (d: { rules?: UAFilterRule[] }): UAFilterRule[] => d.rules ?? [];

const RULE_GROUPS: ReadonlyArray<{
  headerKey: TranslationKey;
  first?: boolean;
  rows: ReadonlyArray<readonly [RuleKey, TranslationKey, TranslationKey, readonly [number, number, number]]>;
}> = [
  {
    headerKey: 'settings.sec.groupForm',
    first: true,
    rows: [
      ['formTarget', 'settings.sec.formTargetLimitTitle', 'settings.sec.formTargetHint', [3, 60, 60]],
      ['formIp', 'settings.sec.formIpLimitTitle', 'settings.sec.formIpHint', [30, 60, 60]],
    ],
  },
  {
    headerKey: 'settings.sec.groupC2',
    rows: [
      ['c2Ip', 'settings.sec.c2LimitTitle', 'settings.sec.c2IpHint', [1, 1, 1]],
      ['c2Payload', 'settings.sec.c2PayloadLimitTitle', 'settings.sec.c2PayloadHint', [1, 1, 1]],
    ],
  },
  {
    headerKey: 'settings.sec.groupAnon',
    rows: [['anon', 'settings.sec.anonLimitTitle', 'settings.sec.anonHint', [1, 1, 1]]],
  },
];

const ALL_RULE_KEYS: ReadonlyArray<RuleKey> = ['formTarget', 'formIp', 'c2Ip', 'c2Payload', 'anon'];

const getRule = (cfg: AccessGuardConfig, key: RuleKey): GuardRule =>
  key === 'formTarget' ? (cfg.form_submit?.target ?? DEFAULT_FORM_TARGET)
    : key === 'formIp' ? (cfg.form_submit?.ip ?? DEFAULT_FORM_IP)
      : key === 'c2Ip' ? cfg.c2.ip : key === 'c2Payload' ? cfg.c2.payload : cfg.anon_visit_log.ip;

const sameRule = (a: GuardRule, b: GuardRule) =>
  a.enabled === b.enabled && a.max === b.max && a.window_sec === b.window_sec && a.block_sec === b.block_sec;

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

export function ProtectionRulesSection() {
  const { t } = useT();
  const guardSavedFeedback = useSavedFeedback();
  const uaSavedFeedback = useSavedFeedback();

  // ── Rate-limit guard policy ──
  const guardQuery = useQuery({ queryKey: queryKeys.settings.accessGuard, queryFn: getAccessGuard });
  const { draft: guardCfg, setDraft: setGuardCfg, savedDraft: guardSaved, dirty: guardDirty, syncFrom: syncGuard, reset: resetGuard } = useSyncedDraft(guardQuery.data?.config, identityConfig);

  const saveGuardMutation = useAppMutation({
    mutationFn: () => updateAccessGuard(guardCfg!),
    invalidate: [queryKeys.settings.accessGuard],
    successToast: t('settings.sec.guardSavedToast'),
    onSuccess: saved => { syncGuard(saved); guardSavedFeedback.markSaved(); },
  });

  // ── UA scanner filter rules ──
  const uaQuery = useQuery({ queryKey: queryKeys.settings.uaFilters, queryFn: getUaFilters });
  const { draft: uaDraft, setDraft: setUaDraft, savedDraft: uaSaved, dirty: uaDirty, syncFrom: syncUa, reset: resetUa } = useSyncedDraft(uaQuery.data, extractUaRules);
  const uaRules = useMemo(() => uaDraft ?? [], [uaDraft]);
  const [newUaName, setNewUaName] = useState('');
  const [newUaPattern, setNewUaPattern] = useState('');
  const [uaTestSample, setUaTestSample] = useState('');

  const saveUaMutation = useAppMutation({
    mutationFn: (rules: UAFilterRule[]) => updateUaFilters(rules),
    invalidate: [queryKeys.settings.uaFilters],
    successToast: t('settings.sec.uaSavedToast'),
    onSuccess: (_res, rules) => { syncUa({ rules }); uaSavedFeedback.markSaved(); },
  });

  useUnsavedTabGuard(guardDirty || uaDirty);
  useSaveShortcut(
    Boolean((guardDirty && guardCfg && !saveGuardMutation.isPending) || (uaDirty && !uaQuery.isLoading && !uaQuery.isError && !saveUaMutation.isPending)),
    () => {
      if (guardDirty && guardCfg && !saveGuardMutation.isPending) saveGuardMutation.mutate();
      if (uaDirty && !uaQuery.isLoading && !uaQuery.isError && !saveUaMutation.isPending) saveUaMutation.mutate(uaRules);
    },
    { ignoreInDialog: true },
  );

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
    if (!guardCfg || !guardSaved) return [];
    const list: string[] = [];
    for (const group of RULE_GROUPS) {
      for (const [key, titleKey] of group.rows) {
        const cur = getRule(guardCfg, key), prev = getRule(guardSaved, key);
        if (sameRule(cur, prev)) continue;
        const parts: string[] = [];
        if (cur.enabled !== prev.enabled) parts.push(`${prev.enabled ? t('settings.ux.on') : t('settings.ux.off')} → ${cur.enabled ? t('settings.ux.on') : t('settings.ux.off')}`);
        if (cur.max !== prev.max) parts.push(`${t('settings.sec.maxHits')} ${prev.max}→${cur.max}`);
        if (cur.window_sec !== prev.window_sec) parts.push(`${t('settings.sec.windowSec')} ${prev.window_sec}→${cur.window_sec}`);
        if (cur.block_sec !== prev.block_sec) parts.push(`${t('settings.sec.blockSec')} ${prev.block_sec}→${cur.block_sec}`);
        list.push(`${t(titleKey)}: ${parts.join(' · ')}`);
      }
    }
    if (guardCfg.anon_visit_log.record !== guardSaved.anon_visit_log.record) {
      list.push(`${t('settings.sec.recordAnon')}: ${guardSaved.anon_visit_log.record ? t('settings.ux.on') : t('settings.ux.off')} → ${guardCfg.anon_visit_log.record ? t('settings.ux.on') : t('settings.ux.off')}`);
    }
    return list;
  }, [guardCfg, guardSaved, t]);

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

  const patchUaRule = (idx: number, patch: Partial<UAFilterRule>) =>
    setUaDraft(list => (list ?? []).map((it, i) => (i === idx ? { ...it, ...patch } : it)));

  const enabledGuardCount = guardCfg ? ALL_RULE_KEYS.filter(k => getRule(guardCfg, k).enabled).length : 0;
  const activeUaCount = uaRules.filter(r => r.enabled).length;
  const anonRecordModified = Boolean(guardCfg && guardSaved && guardCfg.anon_visit_log.record !== guardSaved.anon_visit_log.record);

  return (
    <div className="space-y-6">
      <SettingsSummaryStrip
        items={[
          {
            label: t('settings.ux.rulesGuardActive'),
            value: `${enabledGuardCount} / ${ALL_RULE_KEYS.length}`,
            tone: enabledGuardCount > 0 ? 'success' : 'neutral',
          },
          {
            label: t('settings.ux.filteringUa'),
            value: `${activeUaCount} / ${uaRules.length}`,
            tone: activeUaCount > 0 ? 'success' : 'neutral',
          },
        ]}
      />

      {guardQuery.isError && <LoadErrorAlert error={guardQuery.error} onRetry={() => void guardQuery.refetch()} />}

      <SettingsCard
        title={t('settings.sec.guardTitle')}
        description={t('settings.sec.guardDesc')}
        dirty={guardDirty}
        saving={saveGuardMutation.isPending}
        savedAt={guardSavedFeedback.savedAt}
        justSaved={guardSavedFeedback.justSaved}
        rawBody
        actions={
          guardCfg ? (
            <SaveActions
              dirty={guardDirty}
              onDiscard={() => { resetGuard(); toast.info(t('settings.ux.discardDone')); }}
              onSave={() => saveGuardMutation.mutate()}
              saveLabel={t('settings.sec.savePolicy')}
              disabled={!guardDirty}
              loading={saveGuardMutation.isPending}
            />
          ) : undefined
        }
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
                    const modified = Boolean(guardSaved && !sameRule(rule, getRule(guardSaved, key)));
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

        <QueryBoundary inline isLoading={uaQuery.isLoading} isError={uaQuery.isError} error={uaQuery.error} onRetry={() => void uaQuery.refetch()}>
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
                    <Switch checked={r.enabled} onCheckedChange={enabled => patchUaRule(idx, { enabled })} />
                    <Input value={r.name} aria-label={t('settings.sec.ruleName')} onChange={e => patchUaRule(idx, { name: e.target.value })} className="h-8 w-full text-xs sm:w-44 sm:shrink-0" />
                    <Input value={r.pattern} aria-label={t('settings.sec.rulePattern')} onChange={e => patchUaRule(idx, { pattern: e.target.value })} className="h-8 min-w-0 flex-1 font-mono text-xs" />
                    {isNew && <Badge size="sm" tone="brand">{t('settings.ux.addedTag')}</Badge>}
                    {isEdited && <Badge size="sm" tone="warning">{t('settings.ux.modifiedTag')}</Badge>}
                    <IconButton label={t('common.delete')} onClick={() => setUaDraft(list => (list ?? []).filter((_, i) => i !== idx))}><Trash2 className="h-3.5 w-3.5 text-danger" /></IconButton>
                  </div>
                );
              })}
            </div>
          )}
        </QueryBoundary>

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
