import { useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import * as Collapsible from '@radix-ui/react-collapsible';
import {
  AlertTriangle, ArrowRight, CheckCircle2, ChevronDown, Clock, FileText, Layers,
  MailCheck, Plus, RotateCcw, Save, Send, Shield, Trash2, Users, XCircle, Zap,
} from 'lucide-react';
import { toast } from 'sonner';
import { listOrgUnits } from '@/api/audience';
import { getCampaignPrecheck, listCampaignTargets, retryFailedTargets, sendCampaignEmails, updateCampaign } from '@/api/campaigns';
import { getErrorMessage } from '@/api/client';
import type { Campaign, CampaignFunnel, PrecheckItem } from '@/api/generated';
import { listSmtpAccounts, listSmtpPools } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import {
  Alert, Badge, Button, Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle,
  Checkbox, DateTimePicker, EmptyState, Field, Input, LoadErrorAlert, Modal, NumberInput, SearchInput, Skeleton, Switch, useConfirm, type ComboboxOption,
} from '@/design-system';
import { useT } from '@/i18n';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { formatDateTime, formatPercent, toDatetimeLocalValue, toRFC3339 } from '@/lib/format';
import { useAppMutation } from '@/lib/useAppMutation';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { useSaveShortcut } from '@/lib/useSaveShortcut';
import { useUnsavedChangesGuard } from '@/lib/useUnsavedChangesGuard';
import { generateUUID } from '@/lib/uuid';
import { toOrgOptions } from '@/modules/audience/audienceUtils';
import { POOL_STRATEGY_KEY } from '@/modules/smtp/smtpUtils';
import { nextWaveKey, parseBatchSchedule, routesFromApi, routesSig, routesToApi, serializeBatchSchedule, validateBatchWaves, type BatchWaveRow, type SenderRouteRow } from './campaignHelpers';
import { CampaignCanaryCard } from './CampaignCanaryCard';
import { CampaignSenderRoutesEditor } from './CampaignSenderRoutesEditor';
import { CampaignTestSendModal } from './CampaignTestSendModal';

type DeliveryMode = 'immediate' | 'scheduled' | 'waves';
interface DeliveryForm {
  mode: DeliveryMode; scheduledAt: string; waves: BatchWaveRow[]; routes: SenderRouteRow[];
  batchSize: string; intervalSec: string; perEmailMin: string; perEmailMax: string; trackPixel: boolean;
}

const formFromCampaign = (c: Campaign): DeliveryForm => {
  const waves = parseBatchSchedule(c.batch_schedule);
  return {
    waves,
    routes: routesFromApi(c.sender_routes),
    mode: waves.length > 0 ? 'waves' : c.scheduled_at ? 'scheduled' : 'immediate',
    scheduledAt: toDatetimeLocalValue(c.scheduled_at),
    batchSize: String(c.send_batch_size || 50),
    intervalSec: String(c.send_interval_seconds ?? 60),
    perEmailMin: String(c.send_per_email_interval_seconds || 0),
    perEmailMax: String(c.send_per_email_interval_max_seconds || 0),
    trackPixel: c.track_pixel !== 0,
  };
};

const formConfigSig = (f: DeliveryForm) =>
  JSON.stringify({
    batchSize: f.batchSize, intervalSec: f.intervalSec, perEmailMin: f.perEmailMin, perEmailMax: f.perEmailMax, trackPixel: f.trackPixel,
    scheduledAt: f.mode === 'scheduled' ? f.scheduledAt : '', batchSchedule: f.mode === 'waves' ? serializeBatchSchedule(f.waves) : '',
    senderRoutes: routesSig(f.routes),
  });

const configSig = (c: Campaign) => formConfigSig(formFromCampaign(c));

const precheckFixLink = (item: PrecheckItem, c: Campaign): string | null =>
  item.status === 'passed' ? null : ({ smtp: '/smtp', templates: '/templates', sites: c.site_service_id ? `/sites/${c.site_service_id}` : '/sites', targets: `/campaigns/${c.id}?tab=targets`, schedule: '#schedule' }[item.owner ?? ''] ?? null);

export function CampaignDeliveryTab({ campaign, funnel, onOpenLogs }: { campaign: Campaign; funnel?: CampaignFunnel; onOpenLogs?: () => void }) {
  const { t, locale } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const fieldErrs = useFieldErrors<
    'scheduled_at' | 'batch_schedule' | 'sender_routes' | 'send_batch_size' | 'send_interval_seconds' | 'send_per_email_interval_seconds' | 'send_per_email_interval_max_seconds'
  >();

  const [cfg, setCfg] = useState<DeliveryForm>(() => formFromCampaign(campaign));
  const patch = <K extends keyof DeliveryForm>(k: K, v: DeliveryForm[K]) => setCfg(prev => ({ ...prev, [k]: v }));
  const updateWaves = (fn: (prev: BatchWaveRow[]) => BatchWaveRow[]) => setCfg(prev => ({ ...prev, waves: fn(prev.waves) }));

  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [showPassedChecks, setShowPassedChecks] = useState(false);
  const [testSendOpen, setTestSendOpen] = useState(false);
  const scheduleCardRef = useRef<HTMLDivElement>(null);
  const [editingWaveIdx, setEditingWaveIdx] = useState<number | null>(null);
  const [waveTargetSearch, setWaveTargetSearch] = useState('');
  const debouncedWaveTargetSearch = useDebouncedValue(waveTargetSearch, 250);
  const activeWaveTargetIds = useMemo(() => new Set(editingWaveIdx !== null ? (cfg.waves[editingWaveIdx]?.targetIds ?? []) : []), [editingWaveIdx, cfg.waves]);

  const serverConfigSig = useMemo(
    () => configSig(campaign),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [campaign.send_batch_size, campaign.send_interval_seconds, campaign.send_per_email_interval_seconds, campaign.send_per_email_interval_max_seconds, campaign.track_pixel, campaign.scheduled_at, campaign.batch_schedule, campaign.sender_routes],
  );
  const localConfigSig = useMemo(() => formConfigSig(cfg), [cfg]);

  const [syncedSig, setSyncedSig] = useState(serverConfigSig);
  const lastCampaignIdRef = useRef(campaign.id);
  const isConfigDirty = localConfigSig !== syncedSig;

  useEffect(() => {
    const switched = lastCampaignIdRef.current !== campaign.id;
    if (!switched && (serverConfigSig === syncedSig || isConfigDirty)) return;
    lastCampaignIdRef.current = campaign.id;
    setSyncedSig(serverConfigSig);
    setCfg(formFromCampaign(campaign));
  }, [campaign, serverConfigSig, syncedSig, isConfigDirty]);

  const precheckQuery = useQuery({ queryKey: queryKeys.campaigns.precheck(campaign.id), queryFn: () => getCampaignPrecheck(campaign.id), enabled: !campaign.archived_at });
  const orgUnitsQuery = useQuery({ queryKey: queryKeys.orgUnits.picker, queryFn: () => listOrgUnits(false), enabled: !campaign.archived_at });
  const smtpAccountsQuery = useQuery({
    queryKey: queryKeys.smtp.accountsPicker,
    queryFn: () => fetchAllPages((p, s) => listSmtpAccounts(p, s), { pageSize: 100, maxPages: 20 }),
    enabled: !campaign.archived_at,
  });
  const smtpPoolsQuery = useQuery({
    queryKey: queryKeys.smtp.poolsPicker,
    queryFn: listSmtpPools,
    enabled: !campaign.archived_at && Boolean(campaign.smtp_pool_id),
  });
  const waveTargetsQuery = useQuery({
    queryKey: queryKeys.campaigns.waveTargetsPicker(campaign.id, debouncedWaveTargetSearch),
    queryFn: () => listCampaignTargets(campaign.id, 1, 100, debouncedWaveTargetSearch),
    enabled: editingWaveIdx !== null, placeholderData: prev => prev,
  });

  const orgOptions = useMemo<ComboboxOption[]>(
    () => toOrgOptions(orgUnitsQuery.data?.units ?? [], u => ({ badge: t('campaign.wizard.memberCount', { count: u.member_count }) })),
    [orgUnitsQuery.data?.units, t],
  );
  const smtpOptions = useMemo<ComboboxOption[]>(() => (smtpAccountsQuery.data ?? []).map(a => {
    const caps: string[] = [];
    if (a.daily_cap > 0) caps.push(t('smtp.dailyCapSuffix', { cap: a.daily_cap }));
    if (a.hourly_cap > 0) caps.push(t('smtp.hourlyCapSuffix', { cap: a.hourly_cap }));
    if (a.min_interval_sec > 0) caps.push(t('smtp.intervalSuffix', { sec: a.min_interval_sec }));
    const desc = caps.length > 0 ? `${a.from_address} · ${caps.join(' · ')}` : a.from_address;
    return { value: a.id, label: a.name, description: desc, badge: t(a.mode === 'direct_mx' ? 'smtp.mode.directMx' : 'smtp.mode.relay') };
  }), [smtpAccountsQuery.data, t]);

  const boundChannel = useMemo(() => {
    const accts = smtpAccountsQuery.data ?? [];
    if (campaign.smtp_pool_id) {
      const pool = (smtpPoolsQuery.data ?? []).find(p => p.id === campaign.smtp_pool_id);
      if (!pool) return null;
      const sk = POOL_STRATEGY_KEY[pool.strategy];
      const memberBadges = (pool.members ?? []).map(m => {
        const parts: string[] = [];
        if (m.daily_cap > 0) parts.push(t('smtp.dailyCapSuffix', { cap: m.daily_cap }));
        if (m.hourly_cap > 0) parts.push(t('smtp.hourlyCapSuffix', { cap: m.hourly_cap }));
        if (m.min_interval_sec > 0) parts.push(t('smtp.intervalSuffix', { sec: m.min_interval_sec }));
        return {
          key: m.smtp_account_id,
          label: `${m.account_name || m.smtp_account_id}${parts.length > 0 ? ` (${parts.join(' · ')})` : ''}`,
        };
      });
      return {
        kind: 'pool' as const,
        title: t('campaign.delivery.guardrailPoolLabel', { name: pool.name, count: pool.members?.length ?? 0 }),
        strategyLabel: sk ? t(sk) : pool.strategy,
        badges: memberBadges,
        floorSec: 0,
        editUrl: '/smtp?tab=pools',
      };
    }
    if (campaign.smtp_account_id) {
      const acct = accts.find(a => a.id === campaign.smtp_account_id);
      if (!acct) return null;
      const badges: Array<{ key: string; label: string }> = [];
      if (acct.daily_cap > 0) badges.push({ key: 'daily', label: t('smtp.rateLimit.badgeDaily', { cap: acct.daily_cap }) });
      if (acct.hourly_cap > 0) badges.push({ key: 'hourly', label: t('smtp.rateLimit.badgeHourly', { cap: acct.hourly_cap }) });
      if (acct.min_interval_sec > 0) badges.push({ key: 'interval', label: t('smtp.rateLimit.badgeInterval', { sec: acct.min_interval_sec }) });
      return {
        kind: 'account' as const,
        title: t('campaign.delivery.guardrailAccountLabel', { name: acct.name }),
        strategyLabel: '',
        badges,
        floorSec: acct.min_interval_sec || 0,
        editUrl: '/smtp',
      };
    }
    return null;
  }, [campaign.smtp_pool_id, campaign.smtp_account_id, smtpAccountsQuery.data, smtpPoolsQuery.data, t]);

  const saveMutation = useMutation({
    mutationFn: () => {
      if (cfg.mode === 'waves') {
        const err = validateBatchWaves(cfg.waves);
        if (err) throw new Error(t(err.reason === 'time' ? 'campaign.schedule.waveNeedTime' : 'campaign.schedule.waveNeedSize', { n: err.index + 1 }));
      }
      return updateCampaign(campaign.id, {
        expected_revision: campaign.updated_at ?? undefined,
        send_batch_size: Math.max(1, Number(cfg.batchSize) || 50),
        send_interval_seconds: Math.max(0, Number(cfg.intervalSec) || 0),
        send_per_email_interval_seconds: Math.max(0, Number(cfg.perEmailMin) || 0),
        send_per_email_interval_max_seconds: Math.max(0, Number(cfg.perEmailMax) || 0),
        track_pixel: cfg.trackPixel ? 1 : 0,
        scheduled_at: cfg.mode === 'scheduled' && cfg.scheduledAt ? toRFC3339(cfg.scheduledAt) : '',
        batch_schedule: cfg.mode === 'waves' ? serializeBatchSchedule(cfg.waves) : '',
        sender_routes: routesToApi(cfg.routes),
      });
    },
    onSuccess: updated => {
      fieldErrs.clearAll();
      setCfg(formFromCampaign(updated));
      setSyncedSig(configSig(updated));
      toast.success(t('common.saved'));
      void qc.invalidateQueries({ queryKey: queryKeys.campaigns.detail(campaign.id) });
      void qc.invalidateQueries({ queryKey: queryKeys.campaigns.precheck(campaign.id) });
    },
    onError: err => {
      const m = fieldErrs.setFromError(err);
      if (m.send_batch_size || m.send_interval_seconds || m.send_per_email_interval_seconds || m.send_per_email_interval_max_seconds) setAdvancedOpen(true);
      toast.error(getErrorMessage(err, t('common.opFailed')));
    },
  });

  const deliveryInv = [
    queryKeys.campaigns.detail(campaign.id), queryKeys.campaigns.listAll, queryKeys.dashboard.summary,
  ] as const;
  const sendMutation = useAppMutation({
    mutationFn: () => sendCampaignEmails(campaign.id, generateUUID()),
    successToast: r => t('campaign.delivery.queuedToast', { count: r.queued }),
    errorFallback: t('common.opFailed'),
    invalidate: deliveryInv,
  });
  const retryMutation = useAppMutation({
    mutationFn: () => retryFailedTargets(campaign.id),
    successToast: r => t('campaign.delivery.retriedToast', { count: r.retried }),
    errorFallback: t('common.opFailed'),
    invalidate: deliveryInv,
  });

  const precheck = precheckQuery.data;
  const totalTargets = funnel?.target_total ?? campaign.target_count ?? 0;
  const sentCount = funnel?.sent ?? 0;
  const pendingCount = funnel?.pending ?? Math.max(0, totalTargets - sentCount);
  const failedCount = funnel?.failed ?? 0;
  const isTerminal = campaign.status === 'completed' || campaign.status === 'cancelled' || Boolean(campaign.archived_at);

  useUnsavedChangesGuard({ dirty: !isTerminal && isConfigDirty, blockSearchChange: true, title: t('common.unsavedTitle'), description: t('common.unsavedDesc'), confirmLabel: t('common.discard') });

  useSaveShortcut(!isTerminal && isConfigDirty && !saveMutation.isPending, () => saveMutation.mutate(), { ignoreInDialog: true });

  const discardConfig = () => {
    setCfg(formFromCampaign(campaign));
    fieldErrs.clearAll();
  };

  const selectDeliveryMode = (value: DeliveryMode) => {
    setCfg(prev => ({
      ...prev, mode: value,
      waves: value === 'waves' && prev.waves.length === 0 ? [{ _key: nextWaveKey(), time: toDatetimeLocalValue(Date.now() + 30 * 60_000), targetIds: [], batchSize: Math.max(1, Number(prev.batchSize) || 20) }] : prev.waves,
    }));
  };

  const handleTriggerSend = async () => {
    if (isConfigDirty) {
      if (!(await confirm({ title: t('campaign.delivery.unsavedSendTitle'), description: t('campaign.delivery.unsavedSendDesc', { name: campaign.name }), confirmLabel: t('campaign.delivery.saveAndSend') }))) return;
      try { await saveMutation.mutateAsync(); } catch { return; }
      sendMutation.mutate();
      return;
    }
    if (await confirm({ title: t('campaign.delivery.confirmTitle'), description: t('campaign.delivery.confirmDesc', { name: campaign.name }), confirmLabel: t('campaign.schedule.sendNow') })) sendMutation.mutate();
  };

  const precheckItems = precheck?.items ?? [];
  const attentionItems = precheckItems.filter(i => i.status !== 'passed');
  const passedItems = precheckItems.filter(i => i.status === 'passed');

  const advancedFields = [
    { key: 'send_batch_size' as const, field: 'batchSize' as const, label: t('campaign.schedule.batchSize'), min: 1 },
    { key: 'send_interval_seconds' as const, field: 'intervalSec' as const, label: t('campaign.schedule.batchInterval'), min: 0 },
    { key: 'send_per_email_interval_seconds' as const, field: 'perEmailMin' as const, label: t('campaign.schedule.perEmailMin'), min: 0 },
    { key: 'send_per_email_interval_max_seconds' as const, field: 'perEmailMax' as const, label: t('campaign.schedule.perEmailMax'), min: 0 },
  ];
  const modeOptions = [
    { value: 'immediate' as const, label: t('campaign.schedule.immediate'), desc: t('campaign.schedule.immediateDesc'), Icon: Zap },
    { value: 'scheduled' as const, label: t('campaign.schedule.scheduled'), desc: t('campaign.schedule.scheduledDesc'), Icon: Clock },
    { value: 'waves' as const, label: t('campaign.schedule.wavesMode'), desc: t('campaign.schedule.wavesModeDesc'), Icon: Layers },
  ];

  return (
    <div className="space-y-5">
      <CampaignCanaryCard
        campaign={campaign}
        precheckReady={Boolean(precheck?.ready)}
        onLaunchOfficial={() => void handleTriggerSend()}
        launchingOfficial={sendMutation.isPending}
      />
      <div className="grid items-start gap-5 @5xl/page:grid-cols-12">
        <div ref={scheduleCardRef} className={campaign.archived_at ? '@5xl/page:col-span-12' : '@5xl/page:col-span-7'}>
          <Card>
            <CardHeader>
              <div>
                <CardTitle>{t('campaign.delivery.title')}</CardTitle>
                <CardDescription>{t('campaign.delivery.progress', { sent: sentCount, total: totalTargets, pct: formatPercent(sentCount, totalTargets) })}</CardDescription>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                {onOpenLogs && <Button size="sm" variant="ghost" onClick={onOpenLogs}><FileText className="h-3.5 w-3.5" />{t('campaign.delivery.viewLogs')}</Button>}
                {!campaign.archived_at && <Button size="sm" variant="secondary" onClick={() => setTestSendOpen(true)}><MailCheck className="h-3.5 w-3.5" />{t('campaign.testSend.button')}</Button>}
                {!isTerminal && (
                  <>
                    <Button size="sm" variant="secondary" disabled={failedCount === 0} loading={retryMutation.isPending} onClick={() => void confirm({ title: t('campaign.delivery.retryConfirmTitle'), description: t('campaign.delivery.retryConfirmDesc', { count: failedCount }), confirmLabel: t('campaign.schedule.retryFailed') }).then(ok => { if (ok) retryMutation.mutate(); })}>
                      <RotateCcw className="h-3.5 w-3.5" />{t('campaign.schedule.retryFailed')}
                    </Button>
                    <Button size="sm" variant="primary" disabled={!precheck?.ready} loading={sendMutation.isPending} onClick={() => void handleTriggerSend()}>
                      <Send className="h-3.5 w-3.5" />{t('campaign.schedule.sendNow')}
                    </Button>
                  </>
                )}
              </div>
            </CardHeader>

            <CardContent className="space-y-5">
              <div className="space-y-2.5 rounded-xl border border-border bg-surface-muted/25 p-4">
                <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge size="sm" tone="brand">{t('campaign.delivery.sentPill', { count: sentCount })}</Badge>
                    <Badge size="sm" tone="neutral">{t('campaign.delivery.pendingPill', { count: pendingCount })}</Badge>
                    {failedCount > 0 && <Badge size="sm" tone="danger">{t('campaign.delivery.failedPill', { count: failedCount })}</Badge>}
                  </div>
                  <span className="font-mono text-xs font-semibold text-ink tnum">{formatPercent(sentCount, totalTargets)}</span>
                </div>
                <div className="flex h-2.5 w-full overflow-hidden rounded-full bg-surface-muted">
                  <div className="h-full bg-brand transition-[width] duration-300" style={{ width: `${totalTargets > 0 ? Math.min(100, (sentCount / totalTargets) * 100) : 0}%` }} />
                  {failedCount > 0 && <div className="h-full bg-danger transition-[width] duration-300" style={{ width: `${totalTargets > 0 ? Math.min(100, (failedCount / totalTargets) * 100) : 0}%` }} />}
                </div>
                {!isTerminal && precheck && !precheck.ready && (
                  <div className="flex items-center gap-1.5 pt-0.5 text-[11px] font-medium text-danger-ink"><AlertTriangle className="h-3.5 w-3.5 shrink-0" /><span>{t('campaign.delivery.blockedHint')}</span></div>
                )}
              </div>

              {boundChannel && !campaign.archived_at && (
                <div className="space-y-2 rounded-xl border border-border bg-surface-muted/20 px-3.5 py-3 text-xs">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                      <Shield className="h-3.5 w-3.5 shrink-0 text-brand" />
                      <span className="font-semibold text-ink">{t('campaign.delivery.guardrailTitle')}</span>
                      <span className="text-ink-secondary">· {boundChannel.title}</span>
                      {boundChannel.strategyLabel && <Badge size="sm" tone="brand">{boundChannel.strategyLabel}</Badge>}
                    </div>
                    <Button size="xs" variant="ghost" onClick={() => void navigate(boundChannel.editUrl)}>
                      {t('campaign.delivery.guardrailEditLink')}
                      <ArrowRight className="h-3 w-3" />
                    </Button>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5">
                    {boundChannel.badges.length > 0 ? (
                      boundChannel.badges.map(b => <Badge key={b.key} size="sm" tone="neutral">{b.label}</Badge>)
                    ) : (
                      <span className="text-[11px] text-ink-muted">{t('campaign.delivery.guardrailNone')}</span>
                    )}
                  </div>
                  <p className="text-[11px] leading-relaxed text-ink-muted">{t('campaign.delivery.guardrailFormula')}</p>
                </div>
              )}

              {!isTerminal && (
                <div className="space-y-4">
                  <Field label={t('campaign.schedule.simple')}>
                    <div role="radiogroup" aria-label={t('campaign.schedule.simple')} className="grid gap-2.5 sm:grid-cols-3">
                      {modeOptions.map(({ value, label, desc, Icon }, idx) => {
                        const active = cfg.mode === value;
                        return (
                          <button
                            key={value} type="button" role="radio" aria-checked={active} tabIndex={active ? 0 : -1}
                            onClick={() => selectDeliveryMode(value)}
                            onKeyDown={e => {
                              const nextIdx =
                                e.key === 'ArrowRight' || e.key === 'ArrowDown' ? (idx + 1) % modeOptions.length
                                : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? (idx - 1 + modeOptions.length) % modeOptions.length
                                : e.key === 'Home' ? 0
                                : e.key === 'End' ? modeOptions.length - 1 : null;
                              if (nextIdx === null) return;
                              e.preventDefault();
                              selectDeliveryMode(modeOptions[nextIdx]!.value);
                              e.currentTarget.parentElement?.querySelectorAll<HTMLButtonElement>('[role="radio"]')?.[nextIdx]?.focus();
                            }}
                            className={`flex flex-col items-start gap-2 rounded-xl border p-3 text-left transition-[border-color,background-color,box-shadow] duration-150 ${active ? 'border-brand bg-brand-soft/35 ring-1 ring-brand/25' : 'border-border bg-surface hover:border-border-strong hover:bg-surface-hover/50'}`}
                          >
                            <div className="flex w-full items-center justify-between gap-2">
                              <span className={`inline-flex h-7 w-7 items-center justify-center rounded-lg ${active ? 'bg-brand text-on-brand' : 'bg-surface-muted text-ink-secondary'}`}><Icon className="h-3.5 w-3.5" /></span>
                              <span className={`h-2 w-2 rounded-full ${active ? 'bg-brand' : 'bg-border-strong/60'}`} aria-hidden />
                            </div>
                            <div className="space-y-0.5">
                              <div className="text-xs font-semibold text-ink">{label}</div>
                              <div className="text-[11px] leading-snug text-ink-muted">{desc}</div>
                            </div>
                          </button>
                        );
                      })}
                    </div>
                  </Field>

                  {cfg.mode === 'scheduled' && (
                    <div className="rounded-xl border border-border bg-surface-muted/25 p-4">
                      <Field label={t('campaign.delivery.scheduledAt')} error={fieldErrs.errors.scheduled_at} className="max-w-xs">
                        <DateTimePicker value={cfg.scheduledAt} locale={locale} hasError={Boolean(fieldErrs.errors.scheduled_at)} onChange={v => { patch('scheduledAt', v); fieldErrs.clearField('scheduled_at'); }} />
                      </Field>
                    </div>
                  )}
                  {campaign.status === 'draft' && cfg.mode !== 'immediate' && <Alert tone="info">{t('campaign.delivery.draftScheduleHint')}</Alert>}

                  {cfg.mode === 'waves' && (
                    <div className="space-y-3 rounded-xl border border-border bg-surface-muted/30 p-4">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div>
                          <div className="text-xs font-semibold text-ink">{t('campaign.schedule.wavesTitle')}</div>
                          <div className="text-[11px] text-ink-muted">{t('campaign.schedule.wavesDesc')}</div>
                        </div>
                        <Button
                          size="xs" variant="secondary"
                          onClick={() => updateWaves(prev => {
                            const lastMs = prev.length ? Date.parse(toRFC3339(prev[prev.length - 1]!.time)) : NaN;
                            return [...prev, { _key: nextWaveKey(), time: toDatetimeLocalValue(Number.isFinite(lastMs) ? lastMs + 60 * 60_000 : Date.now() + 30 * 60_000), targetIds: [], batchSize: Math.max(1, Number(cfg.batchSize) || 20) }];
                          })}
                        >
                          <Plus className="h-3 w-3" />{t('campaign.schedule.addWave')}
                        </Button>
                      </div>
                      {fieldErrs.errors.batch_schedule && <div className="text-xs text-danger-ink">{fieldErrs.errors.batch_schedule}</div>}
                      {cfg.waves.length === 0 ? (
                        <div className="rounded-lg border border-dashed border-border py-5 text-center text-xs text-ink-muted">{t('campaign.schedule.wavesEmpty')}</div>
                      ) : (
                        <div className="space-y-2">
                          {cfg.waves.map((w, idx) => (
                            <div key={w._key} className="grid items-end gap-2.5 rounded-lg border border-border bg-surface p-3 sm:grid-cols-[auto_1fr_auto_auto_auto]">
                              <Badge size="sm" tone="neutral" className="mb-1.5">{t('campaign.schedule.waveIndex', { n: idx + 1 })}</Badge>
                              <Field label={t('campaign.schedule.waveTime')}>
                                <DateTimePicker value={w.time} locale={locale} onChange={v => updateWaves(prev => prev.map((r, i) => (i === idx ? { ...r, time: v } : r)))} />
                              </Field>
                              <Field label={t('campaign.delivery.waveTargets')}>
                                <Button size="sm" variant={w.targetIds.length > 0 ? 'soft' : 'secondary'} onClick={() => { setWaveTargetSearch(''); setEditingWaveIdx(idx); }}>
                                  <Users className="h-3.5 w-3.5" />{w.targetIds.length > 0 ? t('campaign.delivery.waveTargetsSelected', { count: w.targetIds.length }) : t('campaign.delivery.waveTargetsAll')}
                                </Button>
                              </Field>
                              <Field label={t('campaign.schedule.waveSize')} className="w-24">
                                <NumberInput min={1} fallback={1} disabled={w.targetIds.length > 0} value={w.targetIds.length > 0 ? w.targetIds.length : w.batchSize} onValueChange={batchSize => updateWaves(prev => prev.map((r, i) => (i === idx ? { ...r, batchSize } : r)))} />
                              </Field>
                              <Button size="iconSm" variant="ghost" className="mb-0.5" title={t('common.delete')} aria-label={t('common.delete')} onClick={() => updateWaves(prev => prev.filter((_, i) => i !== idx))}>
                                <Trash2 className="h-3.5 w-3.5 text-danger" />
                              </Button>
                            </div>
                          ))}
                        </div>
                      )}
                    </div>
                  )}

                  <CampaignSenderRoutesEditor
                    rows={cfg.routes}
                    onChange={routes => { patch('routes', routes); fieldErrs.clearField('sender_routes'); }}
                    orgOptions={orgOptions}
                    smtpOptions={smtpOptions}
                    error={fieldErrs.errors.sender_routes}
                  />

                  <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-4">
                    <Switch checked={cfg.trackPixel} onCheckedChange={v => patch('trackPixel', v)} label={t('campaign.schedule.trackPixel')} />
                    <Collapsible.Root open={advancedOpen} onOpenChange={setAdvancedOpen} className="w-full">
                      <Collapsible.Trigger asChild>
                        <button type="button" className="inline-flex items-center gap-1.5 text-xs font-medium text-ink-secondary transition-colors hover:text-ink">
                          <ChevronDown className={`h-3.5 w-3.5 transition-transform ${advancedOpen ? 'rotate-180' : ''}`} />
                          <span>{t('campaign.schedule.advanced')}</span>
                        </button>
                      </Collapsible.Trigger>
                      <Collapsible.Content className="mt-3 grid gap-3 rounded-lg border border-border bg-surface-muted/35 p-3.5 sm:grid-cols-2">
                        {advancedFields.map(f => (
                          <Field key={f.key} label={f.label} error={fieldErrs.errors[f.key]}>
                            <Input type="number" min={f.min} value={cfg[f.field]} hasError={Boolean(fieldErrs.errors[f.key])} onChange={e => { patch(f.field, e.target.value); fieldErrs.clearField(f.key); }} />
                          </Field>
                        ))}
                        <p className="text-[11px] leading-relaxed text-ink-muted sm:col-span-2">
                          {boundChannel && boundChannel.floorSec > 0
                            ? t('campaign.delivery.floorHint', { sec: boundChannel.floorSec })
                            : t('campaign.delivery.jitterHint')}
                        </p>
                      </Collapsible.Content>
                    </Collapsible.Root>
                  </div>
                </div>
              )}

              {isTerminal && !campaign.archived_at && cfg.routes.length > 0 && (
                <CampaignSenderRoutesEditor
                  rows={cfg.routes}
                  onChange={() => {}}
                  orgOptions={orgOptions}
                  smtpOptions={smtpOptions}
                  disabled
                />
              )}

              {campaign.archived_at && <Alert tone="info">{t('campaign.delivery.archivedNotice', { time: formatDateTime(campaign.archived_at) })}</Alert>}
            </CardContent>
            {!isTerminal && (
              <CardFooter className="justify-between">
                <div>{isConfigDirty && <Badge size="sm" tone="warning">{t('common.unsavedChanges')}</Badge>}</div>
                <div className="flex items-center gap-2">
                  {isConfigDirty && (
                    <Button size="sm" variant="ghost" disabled={saveMutation.isPending} onClick={discardConfig}>
                      {t('common.discard')}
                    </Button>
                  )}
                  <Button size="sm" variant={isConfigDirty ? 'primary' : 'secondary'} loading={saveMutation.isPending} onClick={() => saveMutation.mutate()}>
                    <Save className="h-3.5 w-3.5" />{t('campaign.schedule.saveConfig')}
                  </Button>
                </div>
              </CardFooter>
            )}
          </Card>
        </div>

        {!campaign.archived_at && (
          <div className="@5xl/page:col-span-5">
            {precheckQuery.isLoading ? <Skeleton className="h-44 w-full rounded-xl" /> : precheckQuery.isError ? (
              <LoadErrorAlert error={precheckQuery.error} onRetry={() => void precheckQuery.refetch()} />
            ) : precheck ? (
              <Card className={precheck.ready ? 'border-success-border/70' : 'border-danger-border/80'}>
                <CardHeader className={precheck.ready ? 'bg-success-soft/30' : 'bg-danger-soft/30'}>
                  <div className="min-w-0 space-y-1">
                    <CardTitle>{t('campaign.precheck.title')}</CardTitle>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Badge tone={precheck.ready ? 'success' : 'danger'} size="sm">{precheck.ready ? t('campaign.precheck.ready') : t('campaign.precheck.blocked', { count: precheck.blockers })}</Badge>
                      {precheck.warnings > 0 && <Badge tone="warning" size="sm">{t('campaign.precheck.warnings', { count: precheck.warnings })}</Badge>}
                    </div>
                  </div>
                  <Button size="xs" variant="secondary" onClick={() => void precheckQuery.refetch()} loading={precheckQuery.isFetching}>{t('common.refresh')}</Button>
                </CardHeader>
                <CardContent className="space-y-3">
                  {attentionItems.length > 0 && (
                    <div className="space-y-2">
                      {attentionItems.map(item => {
                        const fixUrl = precheckFixLink(item, campaign);
                        const isBlocker = item.status !== 'warning';
                        return (
                          <div key={item.key} className={`flex items-start justify-between gap-2.5 rounded-lg border border-border border-l-2 p-3 ${isBlocker ? 'border-l-danger bg-danger-soft/20' : 'border-l-warning bg-warning-soft/20'}`}>
                            <div className="flex min-w-0 items-start gap-2">
                              {isBlocker ? <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-danger" /> : <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" />}
                              <div className="min-w-0">
                                <div className="text-xs font-semibold text-ink">{item.label}</div>
                                <div className="mt-0.5 text-[11px] leading-relaxed text-ink-secondary">{item.message}</div>
                              </div>
                            </div>
                            {fixUrl && (
                              <Button size="xs" variant="secondary" className="shrink-0" onClick={() => (fixUrl === '#schedule' ? scheduleCardRef.current?.scrollIntoView({ behavior: 'smooth', block: 'center' }) : void navigate(fixUrl))}>
                                {t('campaign.precheck.fix')}<ArrowRight className="h-3 w-3" />
                              </Button>
                            )}
                          </div>
                        );
                      })}
                    </div>
                  )}
                  {passedItems.length > 0 && (
                    <Collapsible.Root open={showPassedChecks} onOpenChange={setShowPassedChecks} className="rounded-lg border border-border bg-surface-muted/25">
                      <Collapsible.Trigger asChild>
                        <button type="button" className="flex w-full items-center justify-between gap-2 px-3 py-2 text-xs font-medium text-ink-secondary transition-colors hover:text-ink">
                          <span className="flex items-center gap-1.5"><CheckCircle2 className="h-3.5 w-3.5 text-success" /><span>{t('campaign.precheck.passedSummary', { count: passedItems.length })}</span></span>
                          <span className="inline-flex items-center gap-1 text-[11px] text-ink-muted">
                            <span>{t(showPassedChecks ? 'campaign.precheck.hidePassed' : 'campaign.precheck.showPassed')}</span>
                            <ChevronDown className={`h-3.5 w-3.5 transition-transform ${showPassedChecks ? 'rotate-180' : ''}`} />
                          </span>
                        </button>
                      </Collapsible.Trigger>
                      <Collapsible.Content className="divide-y divide-border border-t border-border">
                        {passedItems.map(item => (
                          <div key={item.key} className="flex items-start gap-2 px-3 py-2 text-xs">
                            <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0 text-success" />
                            <div className="min-w-0">
                              <span className="font-medium text-ink">{item.label}</span>
                              {item.message && <span className="ml-1.5 text-[11px] text-ink-muted">{item.message}</span>}
                            </div>
                          </div>
                        ))}
                      </Collapsible.Content>
                    </Collapsible.Root>
                  )}
                </CardContent>
              </Card>
            ) : null}
          </div>
        )}
      </div>

      <Modal
        open={editingWaveIdx !== null}
        onOpenChange={open => { if (!open) setEditingWaveIdx(null); }}
        title={editingWaveIdx !== null ? `${t('campaign.schedule.waveIndex', { n: editingWaveIdx + 1 })} · ${t('campaign.delivery.waveTargets')}` : ''}
        size="md"
        footer={
          <div className="flex w-full items-center justify-between">
            <Button variant="ghost" size="sm" disabled={editingWaveIdx === null || !(cfg.waves[editingWaveIdx]?.targetIds.length)} onClick={() => { if (editingWaveIdx !== null) updateWaves(prev => prev.map((w, i) => (i === editingWaveIdx ? { ...w, targetIds: [] } : w))); }}>
              {t('campaign.delivery.waveTargetsAll')}
            </Button>
            <Button variant="primary" size="sm" onClick={() => setEditingWaveIdx(null)}>{t('picker.done')}</Button>
          </div>
        }
      >
        {editingWaveIdx !== null && cfg.waves[editingWaveIdx] && (
          <div className="space-y-3">
            <SearchInput value={waveTargetSearch} onChange={setWaveTargetSearch} placeholder={t('campaign.detail.targets.searchPlaceholder')} />
            <div className="max-h-72 divide-y divide-border overflow-y-auto overscroll-contain rounded-lg border border-border">
              {waveTargetsQuery.isLoading ? <div className="animate-delayed-reveal space-y-2 p-3"><Skeleton className="h-8 w-full" /><Skeleton className="h-8 w-full" /></div> : (waveTargetsQuery.data?.data ?? []).length === 0 ? (
                <EmptyState
                  title={waveTargetSearch.trim() ? t('common.noResults') : t('campaign.detail.targets.empty')}
                  action={waveTargetSearch.trim() ? <Button size="xs" variant="secondary" onClick={() => setWaveTargetSearch('')}>{t('common.resetFilters')}</Button> : undefined}
                  className="py-8"
                />
              ) : (
                (waveTargetsQuery.data?.data ?? []).map(tgt => {
                  const checked = activeWaveTargetIds.has(tgt.id);
                  return (
                    <label key={tgt.id} className="flex cursor-pointer items-center gap-2.5 px-3 py-2 text-xs hover:bg-surface-hover/50">
                      <Checkbox checked={checked} onCheckedChange={() => updateWaves(prev => prev.map((w, i) => (i === editingWaveIdx ? { ...w, targetIds: checked ? w.targetIds.filter(id => id !== tgt.id) : [...w.targetIds, tgt.id] } : w)))} />
                      <div className="min-w-0 flex-1">
                        <div className="truncate font-mono text-xs text-ink">{tgt.email}</div>
                        {tgt.display_name && <div className="truncate text-[11px] text-ink-muted">{tgt.display_name}</div>}
                      </div>
                    </label>
                  );
                })
              )}
            </div>
          </div>
        )}
      </Modal>
      <CampaignTestSendModal campaign={campaign} open={testSendOpen} onOpenChange={setTestSendOpen} />
    </div>
  );
}
