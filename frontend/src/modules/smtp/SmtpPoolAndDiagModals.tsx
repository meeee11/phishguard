import { useEffect, useMemo, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CheckCircle2, Globe, RefreshCw, Send, ShieldAlert, X, XCircle } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { SMTP_POOL_STRATEGIES, type DNSRecordCheck, type SMTPAccountResponse, type SmtpPool, type SmtpPoolMemberRequest } from '@/api/generated';
import { checkSmtpAccountDns, createSmtpPool, listSmtpAccounts, testSmtpAccount, testSmtpPool, updateSmtpPool } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, Combobox, Field, IconButton, Input, Modal, ModalClose, NumberInput, Select, Textarea, type BadgeTone } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { useSaveShortcut } from '@/lib/useSaveShortcut';
import { ListSection, ProbeStateView } from './smtpUi';
import { POOL_STRATEGY_KEY, useGuardedProbe } from './smtpUtils';

type KeyedMember = SmtpPoolMemberRequest & { _key: number };

const patchRow = <T extends { _key: number }>(list: T[], key: number, p: Partial<T>) =>
  list.map(it => (it._key === key ? { ...it, ...p } : it));

const MEMBER_GRID_SIMPLE = 'sm:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)_28px]';
const MEMBER_GRID_WITH_PARAM = 'sm:grid-cols-[minmax(0,1.5fr)_72px_minmax(0,1fr)_28px]';
const MEMBER_ROW_BASE = 'items-center gap-2 rounded-lg border border-border/70 bg-surface-muted/25 p-2 sm:border-0 sm:bg-transparent sm:p-0';
const STRATEGY_DESC_KEY: Record<string, TranslationKey> = {
  round_robin: 'smtp.strategy.desc.roundRobin',
  weighted: 'smtp.strategy.desc.weighted',
  failover: 'smtp.strategy.desc.failover',
};

const DNS_STATUS: Record<string, { tone: BadgeTone; key: TranslationKey }> = {
  pass: { tone: 'success', key: 'smtp.dns.pass' },
  warn: { tone: 'warning', key: 'smtp.dns.warn' },
  fail: { tone: 'danger', key: 'smtp.dns.fail' },
};

function DnsStatusIcon({ status }: { status: string }) {
  if (status === 'pass') return <CheckCircle2 className="h-4 w-4 shrink-0 text-success" />;
  if (status === 'warn') return <ShieldAlert className="h-4 w-4 shrink-0 text-warning" />;
  if (status === 'fail') return <XCircle className="h-4 w-4 shrink-0 text-danger" />;
  return <Globe className="h-4 w-4 shrink-0 text-ink-muted" />;
}

export function SmtpPoolModal({ open, onOpenChange, editingPool }: { open: boolean; onOpenChange: (o: boolean) => void; editingPool: SmtpPool | null }) {
  const { t } = useT();
  const qc = useQueryClient();
  const poolErrs = useFieldErrors<'name' | 'strategy' | 'members' | 'notes'>();
  const keySeq = useRef(1);
  const nextKey = () => keySeq.current++;

  const [name, setName] = useState('');
  const [strategy, setStrategy] = useState('round_robin');
  const [notes, setNotes] = useState('');
  const [members, setMembers] = useState<KeyedMember[]>([]);
  const [initialSig, setInitialSig] = useState('');

  const buildPoolSig = (n: string, s: string, no: string, ms: SmtpPoolMemberRequest[]) =>
    JSON.stringify({
      name: n.trim(), strategy: s, notes: no.trim(),
      members: ms.map(({ smtp_account_id, priority, weight }) => ({
        smtp_account_id, priority, weight,
      })),
    });

  useEffect(() => {
    if (!open) return;
    const initName = editingPool?.name ?? '';
    const initStrategy = editingPool?.strategy || 'round_robin';
    const initNotes = editingPool?.notes ?? '';
    const initMembers = (editingPool?.members ?? []).map(m => ({
      _key: nextKey(), smtp_account_id: m.smtp_account_id, priority: m.priority, weight: m.weight,
    }));
    setName(initName);
    setStrategy(initStrategy);
    setNotes(initNotes);
    setMembers(initMembers);
    setInitialSig(buildPoolSig(initName, initStrategy, initNotes, initMembers));
    poolErrs.clearAll();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, editingPool]);

  const allAccountsQuery = useQuery({
    queryKey: queryKeys.smtp.accountsPicker,
    queryFn: () => fetchAllPages((p, s) => listSmtpAccounts(p, s), { pageSize: 100, maxPages: 20 }),
    enabled: open,
  });

  const savePoolMutation = useMutation({
    mutationFn: () => {
      const body = {
        name: name.trim(), strategy, notes: notes.trim(),
        members: members.filter(m => m.smtp_account_id).map(({ smtp_account_id, priority, weight }) => ({
          smtp_account_id, priority, weight,
        })),
      };
      return editingPool ? updateSmtpPool(editingPool.id, body) : createSmtpPool(body);
    },
    onSuccess: () => { poolErrs.clearAll(); toast.success(t('common.saved')); onOpenChange(false); void qc.invalidateQueries({ queryKey: queryKeys.smtp.pools }); },
    onError: err => { poolErrs.setFromError(err); toast.error(getErrorMessage(err)); },
  });

  const accountById = useMemo(() => new Map((allAccountsQuery.data ?? []).map(a => [a.id, a])), [allAccountsQuery.data]);
  const accountOptions = useMemo(() => (allAccountsQuery.data ?? []).map(a => ({ value: a.id, label: `${a.name} (${a.from_address})` })), [allAccountsQuery.data]);
  const usedMemberIds = useMemo(() => new Set(members.map(m => m.smtp_account_id)), [members]);

  const throughputPreview = useMemo(() => {
    const valid = members.filter(m => m.smtp_account_id);
    if (valid.length === 0) return null;
    const defaultIntervalSec = 25;
    const intervals = valid.map(m => {
      const acct = accountById.get(m.smtp_account_id);
      return acct && acct.min_interval_sec > 0 ? acct.min_interval_sec : defaultIntervalSec;
    });
    const peakRate = strategy === 'failover'
      ? 60 / Math.max(1, intervals[0] ?? defaultIntervalSec)
      : intervals.reduce((sum, sec) => sum + 60 / Math.max(1, sec), 0);
    const totalWeight = valid.reduce((sum, m) => sum + Math.max(1, m.weight), 0);
    const shares = strategy === 'weighted' && totalWeight > 0
      ? valid.map(m => {
          const nameLabel = accountById.get(m.smtp_account_id)?.name || m.smtp_account_id;
          const pct = Math.round((Math.max(1, m.weight) / totalWeight) * 100);
          return `${nameLabel} ${pct}%`;
        }).join(' · ')
      : '';
    return { count: valid.length, rate: peakRate.toFixed(1), shares };
  }, [members, strategy, accountById]);

  const showPriority = strategy === 'failover';
  const showWeight = strategy === 'weighted';
  const memberGridCols = showPriority || showWeight ? MEMBER_GRID_WITH_PARAM : MEMBER_GRID_SIMPLE;

  const isDirty = open && initialSig !== '' && buildPoolSig(name, strategy, notes, members) !== initialSig;
  const canSave = Boolean(name.trim() && members.length > 0);
  useSaveShortcut(Boolean(open && canSave && !savePoolMutation.isPending), () => savePoolMutation.mutate(), { active: open });

  return (
    <Modal
      open={open} dirty={isDirty && !savePoolMutation.isPending} onOpenChange={onOpenChange} title={t(editingPool ? 'smtp.poolModal.editTitle' : 'smtp.poolModal.createTitle')} size="lg"
      footer={
        <>
          {isDirty && <Badge size="sm" tone="warning" className="mr-auto">{t('common.unsavedChanges')}</Badge>}
          <ModalClose asChild><Button variant="secondary" size="sm">{t('common.cancel')}</Button></ModalClose>
          <Button variant="primary" size="sm" disabled={!canSave} loading={savePoolMutation.isPending} onClick={() => savePoolMutation.mutate()}>{t('common.save')}</Button>
        </>
      }
    >
      <div className="space-y-4">
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t('smtp.col.poolName')} required error={poolErrs.errors.name}>
            <Input value={name} hasError={Boolean(poolErrs.errors.name)} onChange={e => { setName(e.target.value); poolErrs.clearField('name'); }} placeholder={t('smtp.poolModal.namePlaceholder')} />
          </Field>
          <Field label={t('smtp.col.strategy')} hint={STRATEGY_DESC_KEY[strategy] ? t(STRATEGY_DESC_KEY[strategy]) : undefined} error={poolErrs.errors.strategy}>
            <Select value={strategy} onValueChange={v => { setStrategy(v); poolErrs.clearField('strategy'); }} options={SMTP_POOL_STRATEGIES.map(s => { const k = POOL_STRATEGY_KEY[s]; return { value: s, label: k ? t(k) : s }; })} />
          </Field>
        </div>
        <Field label={t('common.remark')} error={poolErrs.errors.notes}><Textarea rows={2} value={notes} onChange={e => setNotes(e.target.value)} /></Field>

        <ListSection
          title={t('smtp.col.members')} hint={t('smtp.poolModal.membersCapHint')} addLabel={t('smtp.poolModal.addMember')} addDisabled={accountOptions.length === 0 || members.length >= accountOptions.length}
          error={poolErrs.errors.members} empty={members.length === 0} emptyHint={t('smtp.poolModal.emptyMembersHint')}
          headerGridClassName={memberGridCols}
          onAdd={() => setMembers(prev => {
            const used = new Set(prev.map(m => m.smtp_account_id));
            const nextAcct = accountOptions.find(a => !used.has(a.value))?.value ?? '';
            if (!nextAcct) return prev;
            const maxP = prev.reduce((acc, m) => Math.max(acc, m.priority), 0);
            return [...prev, { _key: nextKey(), smtp_account_id: nextAcct, priority: prev.length === 0 ? 1 : maxP + 1, weight: 1 }];
          })}
          headers={
            <>
              <span>{t('smtp.poolModal.colAccount')}</span>
              {showPriority && <span>{t('smtp.poolModal.colPriority')}</span>}
              {showWeight && <span>{t('smtp.poolModal.colWeight')}</span>}
              <span>{t('smtp.poolModal.colAccountCaps')}</span>
              <span />
            </>
          }
        >
          {members.map(m => {
            const acct = accountById.get(m.smtp_account_id);
            const caps: string[] = [];
            if (acct && acct.daily_cap > 0) caps.push(t('smtp.dailyCapSuffix', { cap: acct.daily_cap }));
            if (acct && acct.hourly_cap > 0) caps.push(t('smtp.hourlyCapSuffix', { cap: acct.hourly_cap }));
            if (acct && acct.min_interval_sec > 0) caps.push(t('smtp.intervalSuffix', { sec: acct.min_interval_sec }));
            return (
              <div key={m._key} className={`grid grid-cols-1 ${MEMBER_ROW_BASE} ${memberGridCols}`}>
                <div>
                  <Combobox value={m.smtp_account_id} size="sm" searchPlaceholder={t('smtp.poolModal.searchAccount')} onValueChange={v => setMembers(l => patchRow(l, m._key, { smtp_account_id: v }))} options={accountOptions.filter(o => o.value === m.smtp_account_id || !usedMemberIds.has(o.value))} />
                </div>
                {showPriority && (
                  <NumberInput min={0} fallback={0} value={m.priority} className="h-8 border-brand/60 text-xs" placeholder={t('smtp.poolModal.colPriority')} title={t('smtp.poolModal.colPriority')} onValueChange={priority => setMembers(l => patchRow(l, m._key, { priority }))} />
                )}
                {showWeight && (
                  <NumberInput min={1} fallback={1} value={m.weight} className="h-8 border-brand/60 text-xs" placeholder={t('smtp.poolModal.colWeight')} title={t('smtp.poolModal.colWeight')} onValueChange={weight => setMembers(l => patchRow(l, m._key, { weight }))} />
                )}
                <div className="flex flex-wrap items-center gap-1">
                  {caps.length > 0 ? (
                    caps.map(c => <Badge key={c} size="sm" tone="neutral">{c}</Badge>)
                  ) : (
                    <span className="text-[11px] text-ink-muted">{t('smtp.poolModal.noAccountCap')}</span>
                  )}
                </div>
                <IconButton size="icon" className="justify-self-end" label={t('common.delete')} onClick={() => setMembers(l => l.filter(it => it._key !== m._key))}><X className="h-3.5 w-3.5" /></IconButton>
              </div>
            );
          })}
        </ListSection>

        {throughputPreview && (
          <div className="space-y-1 rounded-lg border border-border/70 bg-surface-muted/35 px-3 py-2 text-[11px] text-ink-secondary">
            <div className="font-medium text-ink">{t('smtp.poolModal.previewTitle')}</div>
            <div>{t('smtp.poolModal.previewSummary', { count: throughputPreview.count, rate: throughputPreview.rate })}</div>
            {throughputPreview.shares && <div className="text-ink-muted">{t('smtp.poolModal.previewShares', { shares: throughputPreview.shares })}</div>}
          </div>
        )}

        <p className="rounded-lg border border-border/60 bg-surface-muted/25 px-3 py-2 text-[11px] leading-relaxed text-ink-muted">
          {t('smtp.poolModal.routesMovedHint')}
        </p>
      </div>
    </Modal>
  );
}

export function SmtpTestModal({ target, onClose }: { target: SMTPAccountResponse | null; onClose: () => void }) {
  const { t } = useT();
  const qc = useQueryClient();
  const testErrs = useFieldErrors<'to' | 'email' | 'test_email'>();
  const [testEmail, setTestEmail] = useState('');
  const [testResult, setTestResult] = useState<{ ok: boolean; message: string } | null>(null);

  useEffect(() => {
    if (target) { setTestEmail(''); setTestResult(null); testErrs.clearAll(); }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [target]);

  const testMutation = useMutation({
    mutationFn: () => testSmtpAccount(target!.id, testEmail.trim()),
    onSuccess: res => {
      testErrs.clearAll();
      const message = res.message || t(res.success ? 'smtp.testSuccess' : 'smtp.testFailed');
      setTestResult({ ok: Boolean(res.success), message });
      if (res.success) toast.success(message); else toast.error(message);
      void qc.invalidateQueries({ queryKey: queryKeys.smtp.all });
    },
    onError: err => { testErrs.setFromError(err); const message = getErrorMessage(err); setTestResult({ ok: false, message }); toast.error(message); },
  });

  const errorText = testErrs.errors.to || testErrs.errors.email || testErrs.errors.test_email;

  return (
    <Modal
      open={target !== null} onOpenChange={o => { if (!o) onClose(); }} title={t('smtp.testModal.title', { name: target?.name ?? '' })} size="sm"
      footer={
        <>
          <Button variant="secondary" size="sm" onClick={onClose}>{t('common.close')}</Button>
          <Button variant="primary" size="sm" disabled={!testEmail.trim()} loading={testMutation.isPending} onClick={() => { setTestResult(null); testMutation.mutate(); }}>{t('smtp.testModal.sendBtn')}</Button>
        </>
      }
    >
      <div className="space-y-4">
        <Field label={t('smtp.testModal.emailLabel')} required error={errorText}>
          <Input
            type="email" value={testEmail} hasError={Boolean(errorText)} placeholder="admin@company.com" className="font-mono" autoFocus
            onChange={e => { setTestEmail(e.target.value); testErrs.clearAll(); }}
            onKeyDown={e => { if (e.key === 'Enter' && testEmail.trim() && !testMutation.isPending) { e.preventDefault(); setTestResult(null); testMutation.mutate(); } }}
          />
        </Field>
        {testResult && (
          <Alert tone={testResult.ok ? 'success' : 'danger'} title={t(testResult.ok ? 'smtp.testSuccess' : 'smtp.testFailed')}>
            <span className="font-mono text-xs break-all">{testResult.message}</span>
          </Alert>
        )}
      </div>
    </Modal>
  );
}

export function SmtpDnsCheckModal({ account, onClose }: { account: SMTPAccountResponse | null; onClose: () => void }) {
  const { t } = useT();
  const probe = useGuardedProbe(account?.id ?? null, id => checkSmtpAccountDns(id), { autoArg: undefined });
  const data = probe.result;
  const meta = (s: string) => DNS_STATUS[s] ?? { tone: 'neutral' as BadgeTone, key: 'smtp.dns.skipped' as TranslationKey };
  const rows: Array<{ label: string; check: DNSRecordCheck }> = data
    ? [{ label: 'MX', check: data.mx }, { label: 'SPF', check: data.spf }, { label: 'DMARC', check: data.dmarc }, { label: 'DKIM', check: data.dkim }]
    : [];

  return (
    <Modal
      open={account !== null} onOpenChange={o => { if (!o) onClose(); }}
      title={t('smtp.dns.title')} description={account ? `${account.name} · ${account.from_address}` : ''} size="lg"
      footer={
        <>
          <Button variant="secondary" size="sm" onClick={onClose}>{t('common.close')}</Button>
          {account && <Button variant="primary" size="sm" loading={probe.isPending} onClick={() => probe.run(account.id, undefined)}><RefreshCw className="h-3.5 w-3.5" />{t('smtp.dns.recheck')}</Button>}
        </>
      }
    >
      <ProbeStateView isPending={probe.isPending} pendingText={t('smtp.dns.checking')} skeletonCount={3} skeletonHeight="h-16" error={probe.error} errorTitle={t('common.opFailed')}>
        {data && (
          <div className="space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-surface-muted/35 px-3.5 py-2.5 text-xs">
              <div className="flex items-center gap-2"><span className="text-ink-muted">{t('smtp.dns.domain')}:</span><span className="font-mono font-semibold text-ink">{data.domain}</span></div>
              <div className="flex items-center gap-2"><span className="text-ink-muted">{t('smtp.dns.overall')}:</span><Badge size="sm" tone={meta(data.overall_status).tone} dot>{t(meta(data.overall_status).key)}</Badge></div>
            </div>
            <div className="space-y-2.5">
              {rows.map(({ label, check }) => (
                <div key={label} className="space-y-1.5 rounded-lg border border-border bg-surface p-3 text-xs">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <DnsStatusIcon status={check.status} />
                      <span className="font-mono font-semibold text-ink">{label}</span>
                      {check.query && <span className="font-mono text-[11px] text-ink-muted">{check.query}</span>}
                    </div>
                    <Badge size="sm" tone={meta(check.status).tone}>{t(meta(check.status).key)}</Badge>
                  </div>
                  {check.detail && <div className="text-ink-secondary">{check.detail}</div>}
                  {check.records && check.records.length > 0 && (
                    <div className="space-y-1 rounded-md border border-border bg-surface-muted/45 p-2 font-mono text-[11px] text-ink">
                      {check.records.map((rec, i) => <div key={i} className="break-all">{rec}</div>)}
                    </div>
                  )}
                </div>
              ))}
            </div>
          </div>
        )}
      </ProbeStateView>
    </Modal>
  );
}

export function SmtpPoolTestModal({ pool, onClose }: { pool: SmtpPool | null; onClose: () => void }) {
  const { t } = useT();
  const qc = useQueryClient();
  const fieldErrs = useFieldErrors<'test_email'>();
  const [testEmail, setTestEmail] = useState('');

  const probe = useGuardedProbe(pool?.id ?? null, (id, email: string) => testSmtpPool(id, email), {
    onSuccess: () => { fieldErrs.clearAll(); void qc.invalidateQueries({ queryKey: queryKeys.smtp.all }); },
    onError: err => { fieldErrs.setFromError(err); },
    onReset: () => { fieldErrs.clearAll(); },
  });

  const handleRun = () => { if (pool && testEmail.trim()) { fieldErrs.clearAll(); probe.run(pool.id, testEmail.trim()); } };

  return (
    <Modal
      open={pool !== null} onOpenChange={o => { if (!o) onClose(); }} title={t('smtp.poolTest.title')} description={pool?.name ?? ''} size="md"
      footer={
        <>
          <Button variant="secondary" size="sm" onClick={onClose}>{t('common.close')}</Button>
          {pool && (
            <Button variant="primary" size="sm" disabled={!testEmail.trim()} loading={probe.isPending} onClick={handleRun}>
              {probe.result ? <RefreshCw className="h-3.5 w-3.5" /> : <Send className="h-3.5 w-3.5" />}
              {t(probe.result ? 'smtp.dns.recheck' : 'smtp.poolTest.runBtn')}
            </Button>
          )}
        </>
      }
    >
      <div className="space-y-4">
        <Field label={t('smtp.poolTest.emailLabel')} hint={t('smtp.poolTest.emailHint')} error={fieldErrs.errors.test_email} required>
          <Input
            type="email" value={testEmail} hasError={Boolean(fieldErrs.errors.test_email)}
            placeholder={t('smtp.poolTest.emailPlaceholder')} className="font-mono text-xs" autoFocus
            onChange={e => { setTestEmail(e.target.value); fieldErrs.clearField('test_email'); }}
            onKeyDown={e => { if (e.key === 'Enter' && testEmail.trim() && !probe.isPending) { e.preventDefault(); handleRun(); } }}
          />
        </Field>
        <ProbeStateView isPending={probe.isPending} pendingText={t('smtp.poolTest.running')} skeletonCount={2} skeletonHeight="h-12" error={probe.error} errorTitle={t('common.opFailed')}>
          {probe.result && (
            <div className="space-y-3">
              <div className="rounded-lg border border-border bg-surface-muted/35 px-3.5 py-2 text-xs font-medium text-ink">
                {t('smtp.poolTest.summary', { total: probe.result.total, succeeded: probe.result.succeeded, failed: probe.result.failed })}
              </div>
              <div className="divide-y divide-border rounded-lg border border-border">
                {(probe.result.results ?? []).map(item => (
                  <div key={item.smtp_account_id} className="flex flex-wrap items-start justify-between gap-2 px-3.5 py-2.5 text-xs">
                    <div className="min-w-0 flex-1 space-y-0.5">
                      <div className="flex items-center gap-1.5">
                        {item.success ? <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-success" /> : <XCircle className="h-3.5 w-3.5 shrink-0 text-danger" />}
                        <span className="font-medium text-ink">{item.name || item.smtp_account_id}</span>
                      </div>
                      {item.message && <div className="pl-5 font-mono text-[11px] break-all text-ink-muted">{item.message}</div>}
                    </div>
                    <Badge size="sm" tone={item.success ? 'success' : 'danger'}>{t('smtp.poolTest.latency', { ms: item.latency_ms })}</Badge>
                  </div>
                ))}
              </div>
            </div>
          )}
        </ProbeStateView>
      </div>
    </Modal>
  );
}
