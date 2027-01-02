import { useMemo } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import type { ColumnDef } from '@/design-system';
import {
  AlertTriangle, CheckCircle2, ChevronRight, Download, ExternalLink,
  MailOpen, MousePointerClick, Pencil, Radio, Send, ShieldAlert,
  ShieldCheck, TrendingDown, Users,
} from 'lucide-react';
import { getCampaignLinkStats, getCampaignOrgUnitStats, getFlowBranches, getFlowFunnel } from '@/api/campaigns';
import type { Campaign, CampaignFunnel, OrgUnitStat, PrecheckResult } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import {
  Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle,
  DataSurface, DataTable, EmptyState, type BadgeTone,
} from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatNumber, formatPercent } from '@/lib/format';
import { CampaignAttributionPanel } from './CampaignAttributionPanel';
import { pctInt } from './campaignHelpers';

const GAUGE_R = 40;
const GAUGE_C = 2 * Math.PI * GAUGE_R;

function shortDeptName(d: OrgUnitStat, fallback: string): { short: string; full: string } {
  const full = d.path || d.department || d.company || fallback;
  const parts = full.split('/').map(s => s.trim()).filter(Boolean);
  return { short: parts[parts.length - 1] || full, full };
}

export function CampaignStatsTab({
  campaign, funnel, precheck, onSelectStage, onSelectTargetStatus, onOpenDelivery, onOpenTargets, onEditResources,
}: {
  campaign: Campaign;
  funnel?: CampaignFunnel;
  precheck?: PrecheckResult;
  onSelectStage: (stage: string) => void;
  onSelectTargetStatus: (status: string) => void;
  onOpenDelivery: () => void;
  onOpenTargets: () => void;
  onEditResources: () => void;
}) {
  const { t } = useT();
  const navigate = useNavigate();
  const campaignId = campaign.id;
  const enabled = Boolean(campaignId);

  const totalTargets = funnel?.target_total ?? campaign.target_count ?? 0;
  const totalSent = funnel?.sent ?? 0;
  const totalFailed = funnel?.failed ?? 0;
  const beaconCount = campaign.beacon_count ?? 0;
  const hasTelemetryActivity = enabled && (campaign.status !== 'draft' || totalSent > 0 || totalFailed > 0);

  const orgStatsQuery = useQuery({ queryKey: queryKeys.campaigns.orgStats(campaignId), queryFn: () => getCampaignOrgUnitStats(campaignId), enabled });
  const flowFunnelQuery = useQuery({ queryKey: queryKeys.campaigns.flowFunnel(campaignId), queryFn: () => getFlowFunnel(campaignId), enabled: hasTelemetryActivity });
  const flowBranchesQuery = useQuery({ queryKey: queryKeys.campaigns.flowBranches(campaignId), queryFn: () => getFlowBranches(campaignId), enabled: hasTelemetryActivity });
  const linkStatsQuery = useQuery({ queryKey: queryKeys.campaigns.linkStats(campaignId), queryFn: () => getCampaignLinkStats(campaignId), enabled: hasTelemetryActivity });

  const linkStatsItems = useMemo(() => linkStatsQuery.data?.items ?? [], [linkStatsQuery.data?.items]);
  const linkStatsSummary = linkStatsQuery.data?.summary;
  const departments = useMemo(() => orgStatsQuery.data?.departments ?? [], [orgStatsQuery.data?.departments]);
  const flowFunnel = useMemo(() => flowFunnelQuery.data ?? [], [flowFunnelQuery.data]);
  const flowBranches = useMemo(() => flowBranchesQuery.data ?? [], [flowBranchesQuery.data]);

  const hasAnyActivity = totalSent > 0 || totalFailed > 0 || linkStatsItems.length > 0 || flowFunnel.length > 0 || flowBranches.length > 0;

  const topRiskDepts = useMemo(() => {
    return [...departments]
      .filter(d => d.sent > 0)
      .sort((a, b) => {
        const subDiff = (b.submitted / b.sent) - (a.submitted / a.sent);
        if (Math.abs(subDiff) > 0.0001) return subDiff;
        const clickDiff = (b.clicked / b.sent) - (a.clicked / a.sent);
        if (Math.abs(clickDiff) > 0.0001) return clickDiff;
        return b.sent - a.sent;
      })
      .slice(0, 3);
  }, [departments]);

  const prelaunchDeptColumns = useMemo<ColumnDef<OrgUnitStat, unknown>[]>(
    () => [
      {
        accessorKey: 'path', header: t('campaign.detail.dept.col.unit'),
        cell: ({ row: { original: d } }) => {
          const label = d.path || d.department || d.company || t('campaign.detail.dept.ungrouped');
          return d.org_unit_id ? (
            <span className="inline-flex items-center gap-1 text-xs font-medium text-brand-ink" title={t('campaign.stats.viewOrgUnit')}><span className="truncate">{label}</span><ExternalLink className="h-3 w-3 shrink-0 opacity-70" /></span>
          ) : <span className="text-xs font-medium text-ink">{label}</span>;
        },
      },
      {
        accessorKey: 'targets', header: t('campaign.detail.dept.col.targets'), meta: { align: 'right' },
        cell: ({ row }) => <span className="font-mono text-xs font-medium text-ink tnum">{formatNumber(row.original.targets)}</span>,
      },
      {
        id: 'share', header: t('campaign.overview.prelaunchAudienceShare'), meta: { align: 'right' }, enableSorting: false,
        cell: ({ row: { original: d } }) => {
          const pct = pctInt(d.targets, Math.max(totalTargets, 1));
          return (
            <div className="inline-flex items-center justify-end gap-2">
              <div className="h-1.5 w-20 overflow-hidden rounded-full bg-surface-muted">
                <div className="h-full rounded-full bg-brand/75" style={{ width: `${pct}%` }} />
              </div>
              <span className="w-9 text-right font-mono text-[11px] text-ink-secondary tnum">{pct}%</span>
            </div>
          );
        },
      },
    ],
    [t, totalTargets],
  );

  const funnelStages = useMemo(() => {
    if (!funnel) return [];
    const base = Math.max(funnel.target_total, funnel.sent, 1);
    const sentBase = Math.max(funnel.sent, 1);
    const clickTo = (n: number) => (funnel.clicked > 0 ? `${t('campaign.detail.funnel.clicked')} → ${formatPercent(n, funnel.clicked)}` : `${formatNumber(n)} / ${formatNumber(funnel.sent)}`);
    return [
      { key: '', label: t('campaign.detail.funnel.total'), count: funnel.target_total, rate: funnel.target_total > 0 ? '100%' : '0%', barPct: funnel.target_total > 0 ? 100 : 0, stepConv: null as string | null, sub: t('campaign.detail.funnel.allAudience'), icon: <Users className="h-4 w-4" />, iconClass: 'bg-surface-muted text-ink-secondary border-border', barClass: 'bg-ink-muted/55' },
      { key: 'sent', label: t('campaign.detail.funnel.sent'), count: funnel.sent, rate: formatPercent(funnel.sent, funnel.target_total), barPct: pctInt(funnel.sent, base), stepConv: funnel.target_total > 0 ? formatPercent(funnel.sent, funnel.target_total) : null, sub: `${formatNumber(funnel.sent)} / ${formatNumber(funnel.target_total)}`, icon: <Send className="h-4 w-4" />, iconClass: 'bg-brand-soft text-brand-ink border-brand-border/60', barClass: 'bg-brand' },
      { key: 'opened', label: t('campaign.detail.funnel.opened'), count: funnel.opened, rate: formatPercent(funnel.opened, funnel.sent), barPct: pctInt(funnel.opened, sentBase), stepConv: funnel.sent > 0 ? formatPercent(funnel.opened, funnel.sent) : null, sub: `${formatNumber(funnel.opened)} / ${formatNumber(funnel.sent)}`, icon: <MailOpen className="h-4 w-4" />, iconClass: 'bg-info-soft text-info-ink border-info-border/60', barClass: 'bg-info' },
      { key: 'clicked', label: t('campaign.detail.funnel.clicked'), count: funnel.clicked, rate: formatPercent(funnel.clicked, funnel.sent), barPct: pctInt(funnel.clicked, sentBase), stepConv: funnel.opened > 0 ? formatPercent(funnel.clicked, funnel.opened) : null, sub: funnel.qr_scanned > 0 ? t('campaign.detail.funnel.qrScannedSub', { count: funnel.qr_scanned }) : `${formatNumber(funnel.clicked)} / ${formatNumber(funnel.sent)}`, icon: <MousePointerClick className="h-4 w-4" />, iconClass: 'bg-warning-soft text-warning-ink border-warning-border/60', barClass: 'bg-warning' },
      ...(funnel.downloaded > 0 ? [{ key: 'downloaded', label: t('campaign.detail.funnel.downloaded'), count: funnel.downloaded, rate: formatPercent(funnel.downloaded, funnel.sent), barPct: pctInt(funnel.downloaded, sentBase), stepConv: funnel.clicked > 0 ? formatPercent(funnel.downloaded, funnel.clicked) : null, sub: clickTo(funnel.downloaded), icon: <Download className="h-4 w-4" />, iconClass: 'bg-danger-soft text-danger-ink border-danger-border/60', barClass: 'bg-danger' }] : []),
      { key: 'submitted', label: t('campaign.detail.funnel.submitted'), count: funnel.submitted, rate: formatPercent(funnel.submitted, funnel.sent), barPct: pctInt(funnel.submitted, sentBase), stepConv: funnel.clicked > 0 ? formatPercent(funnel.submitted, funnel.clicked) : null, sub: clickTo(funnel.submitted), icon: <ShieldAlert className="h-4 w-4" />, iconClass: 'bg-risk-soft text-risk-ink border-risk-border/60', barClass: 'bg-risk' },
    ];
  }, [funnel, t]);

  const riskPosture = useMemo(() => {
    if (!funnel) return null;
    if (funnel.sent === 0) {
      return {
        tierLabel: t('campaign.overview.riskTierPending'), tone: 'neutral' as BadgeTone, strokeColor: 'var(--border-strong)',
        submitPct: 0, mailBreachPct: 0, landingBreachPct: 0,
      };
    }
    const submitPct = pctInt(funnel.submitted, funnel.sent);
    const clickPct = pctInt(funnel.clicked, funnel.sent);
    const mailBreachPct = funnel.opened > 0 ? pctInt(funnel.clicked, funnel.opened) : clickPct;
    const landingConversions = Math.max(funnel.submitted, funnel.downloaded);
    const landingBreachPct = funnel.clicked > 0 ? pctInt(landingConversions, funnel.clicked) : 0;
    if (submitPct >= 15 || beaconCount > 0) {
      return { tierLabel: t('campaign.overview.riskTierHigh'), tone: 'danger' as BadgeTone, strokeColor: 'var(--risk)', submitPct, mailBreachPct, landingBreachPct };
    }
    if (submitPct >= 5 || clickPct >= 25) {
      return { tierLabel: t('campaign.overview.riskTierMedium'), tone: 'warning' as BadgeTone, strokeColor: 'var(--warning)', submitPct, mailBreachPct, landingBreachPct };
    }
    return { tierLabel: t('campaign.overview.riskTierLow'), tone: 'success' as BadgeTone, strokeColor: 'var(--success)', submitPct, mailBreachPct, landingBreachPct };
  }, [funnel, beaconCount, t]);

  // Pre-launch compact view when zero emails have been sent and no telemetry exists yet
  if (funnel && !hasAnyActivity) {
    const scheduleLabel = campaign.batch_schedule
      ? t('campaign.topology.scheduleWaves')
      : campaign.scheduled_at
        ? t('campaign.topology.scheduleTimed')
        : t('campaign.topology.scheduleImmediate');
    const blockers = precheck?.blockers ?? 0;
    const isReady = Boolean(precheck?.ready);
    const routeCount = campaign.sender_routes?.length ?? 0;

    return (
      <div className="grid items-start gap-5 @4xl/page:grid-cols-12">
        <div className="@4xl/page:col-span-7">
          <DataSurface
            className="border-border-strong/75"
            toolbar={
              <div className="flex w-full flex-wrap items-center justify-between gap-2">
                <div>
                  <span className="text-xs font-semibold text-ink">{t('campaign.overview.prelaunchAudienceTitle')}</span>
                  <span className="ml-2 text-[11px] text-ink-muted">{t('campaign.overview.prelaunchAudienceDesc')}</span>
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                  <Badge size="sm" tone="brand" className="tnum">{t('campaign.detail.funnel.total')} {formatNumber(totalTargets)}</Badge>
                  {departments.length > 0 && <Badge size="sm" tone="neutral">{t('campaign.overview.deptSummaryCount', { count: departments.length })}</Badge>}
                  <Badge size="sm" tone="neutral">{t('campaign.overview.prelaunchPendingBadge')}</Badge>
                </div>
              </div>
            }
          >
            <DataTable
              data={departments}
              rowKey={d => d.org_unit_id || d.path || `${d.company}-${d.department}`}
              loading={orgStatsQuery.isLoading}
              error={orgStatsQuery.error}
              onRetry={() => void orgStatsQuery.refetch()}
              onRowClick={d => { if (d.org_unit_id) void navigate(`/org/${d.org_unit_id}`); }}
              emptyState={
                <EmptyState
                  icon={<Users className="h-5 w-5" />}
                  title={totalTargets > 0 ? t('campaign.detail.dept.empty') : t('campaign.overview.prelaunchNoTargets')}
                  action={totalTargets === 0 ? <Button size="sm" variant="primary" onClick={onOpenTargets}>{t('campaign.overview.prelaunchGoTargets')}</Button> : undefined}
                  className="py-10"
                />
              }
              columns={prelaunchDeptColumns}
            />
          </DataSurface>
        </div>

        <Card className="border-border-strong/75 @4xl/page:col-span-5">
          <CardHeader>
            <div>
              <CardTitle className="flex items-center gap-2">
                {blockers > 0 ? <AlertTriangle className="h-4 w-4 text-danger" /> : isReady ? <CheckCircle2 className="h-4 w-4 text-success" /> : <Send className="h-4 w-4 text-brand-ink" />}
                {t('campaign.overview.prelaunchTitle')}
              </CardTitle>
              <CardDescription>{t('campaign.overview.prelaunchDesc')}</CardDescription>
            </div>
          </CardHeader>
          <CardContent className="space-y-4">
            {precheck && (
              <div className={cn(
                'rounded-lg border px-3.5 py-2.5 text-xs font-medium',
                blockers > 0
                  ? 'border-danger-border/80 bg-danger-soft/35 text-danger-ink'
                  : 'border-success-border/70 bg-success-soft/35 text-success-ink',
              )}>
                {blockers > 0
                  ? t('campaign.overview.prelaunchBlockersNote', { count: blockers })
                  : t('campaign.overview.prelaunchReadyNote')}
              </div>
            )}

            <div className="space-y-2 rounded-lg border border-border bg-surface-muted/25 px-3.5 py-3 text-xs">
              <div className="flex items-center justify-between gap-2">
                <span className="text-ink-muted">{t('campaign.detail.funnel.total')}</span>
                <span className="font-mono font-semibold text-ink tnum">{formatNumber(totalTargets)}</span>
              </div>
              <div className="flex items-center justify-between gap-2">
                <span className="text-ink-muted">{t('campaign.schedule.simple')}</span>
                <span className="font-medium text-ink">{scheduleLabel}</span>
              </div>
              <div className="flex items-center justify-between gap-2">
                <span className="text-ink-muted">{t('campaign.senderRoutes.reviewRow')}</span>
                <span className="font-medium text-ink">
                  {routeCount > 0 ? t('campaign.senderRoutes.countBadge', { count: routeCount }) : t('common.none')}
                </span>
              </div>
              <div className="flex items-center justify-between gap-2">
                <span className="text-ink-muted">{t('campaign.schedule.trackPixel')}</span>
                <span className="font-medium text-ink">{t(campaign.track_pixel !== 0 ? 'campaign.topology.pixelOn' : 'campaign.topology.pixelOff')}</span>
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-2 pt-1">
              <Button size="sm" variant="primary" className="flex-1" onClick={onOpenDelivery}>
                <Send className="h-3.5 w-3.5" />{t('campaign.overview.prelaunchGoDelivery')}
              </Button>
              {blockers > 0 ? (
                <Button size="sm" variant="secondary" onClick={onEditResources}>
                  <Pencil className="h-3.5 w-3.5" />{t('campaign.detail.editResources')}
                </Button>
              ) : (
                <Button size="sm" variant="secondary" onClick={onOpenTargets}>
                  <Users className="h-3.5 w-3.5" />{t('campaign.overview.prelaunchGoTargets')}
                </Button>
              )}
            </div>
          </CardContent>
        </Card>
      </div>
    );
  }

  const diagnosticTiles = funnel
    ? [
        {
          key: 'interacted',
          label: t('campaign.overview.interactedLabel'),
          value: formatNumber(funnel.interacted),
          valueCls: funnel.interacted > 0 ? 'text-ink group-hover:text-brand-ink' : 'text-ink-secondary',
          onClick: () => onSelectStage('interacted'),
        },
        {
          key: 'downloaded',
          label: t('campaign.overview.downloadedLabel'),
          value: funnel.sent > 0 && funnel.downloaded > 0 ? `${formatNumber(funnel.downloaded)} (${formatPercent(funnel.downloaded, funnel.sent)})` : formatNumber(funnel.downloaded),
          valueCls: funnel.downloaded > 0 ? 'text-risk-ink' : 'text-ink-secondary',
          onClick: () => onSelectStage('downloaded'),
        },
        {
          key: 'pending',
          label: t('campaign.logStatus.pending'),
          value: formatNumber(funnel.pending),
          valueCls: funnel.pending > 0 ? 'text-ink group-hover:text-brand-ink' : 'text-ink-secondary',
          onClick: () => onSelectTargetStatus('pending'),
        },
        ...(funnel.failed > 0
          ? [{
              key: 'failed',
              label: t('campaign.logStatus.failed'),
              value: formatNumber(funnel.failed),
              valueCls: 'text-danger-ink',
              onClick: () => onSelectTargetStatus('failed'),
            }]
          : []),
      ]
    : [];

  return (
    <div className="space-y-5">
      {funnel && riskPosture && (
        <div className="grid items-stretch gap-5 @4xl/page:grid-cols-12">
          <Card className="border-border-strong/75 @4xl/page:col-span-8">
            <CardHeader>
              <div>
                <CardTitle className="flex items-center gap-2"><TrendingDown className="h-4 w-4 text-brand-ink" />{t('campaign.overview.funnelTitle')}</CardTitle>
                <CardDescription>{t('campaign.overview.funnelDesc')}</CardDescription>
              </div>
              <span className="text-[11px] text-ink-muted">{t('campaign.overview.drilldownHint')}</span>
            </CardHeader>
            <CardContent className="space-y-2">
              {funnelStages.map(stage => (
                <button key={stage.key || 'all'} type="button" onClick={() => onSelectStage(stage.key)} className="group flex w-full items-center gap-3 rounded-xl border border-border bg-surface-muted/20 px-3.5 py-2 text-left transition-[border-color,background-color] duration-150 hover:border-brand/45 hover:bg-surface-hover/50 focus-visible:outline-2 focus-visible:outline-brand">
                  <span className={cn('flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border', stage.iconClass)} aria-hidden>{stage.icon}</span>
                  <div className="min-w-0 flex-1 space-y-1">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <span className="text-xs font-semibold text-ink group-hover:text-brand-ink">{stage.label}</span>
                        {stage.stepConv && <span className="rounded-full bg-surface-muted px-2 py-0.5 font-mono text-[10px] leading-none text-ink-muted tnum">{t('campaign.overview.stepConversion', { rate: stage.stepConv })}</span>}
                      </div>
                      <div className="flex items-baseline gap-2 tnum">
                        <span className="text-sm font-semibold tracking-[-0.02em] text-ink">{formatNumber(stage.count)}</span>
                        <span className="w-10 text-right font-mono text-xs font-medium text-ink-secondary">{stage.rate}</span>
                      </div>
                    </div>
                    <div className="flex items-center gap-3">
                      <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-surface-muted"><div className={cn('h-full rounded-full transition-[width] duration-300', stage.barClass)} style={{ width: `${stage.barPct}%` }} /></div>
                      <span className="hidden w-28 truncate text-right text-[11px] text-ink-muted tnum sm:inline-block">{stage.sub}</span>
                    </div>
                  </div>
                  <ChevronRight className="h-4 w-4 shrink-0 text-ink-muted opacity-50 transition-transform group-hover:translate-x-0.5 group-hover:text-brand-ink group-hover:opacity-100" aria-hidden />
                </button>
              ))}
            </CardContent>
          </Card>

          <Card className="flex flex-col border-border-strong/75 @4xl/page:col-span-4">
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                {riskPosture.tone === 'success' ? <ShieldCheck className="h-4 w-4 text-success" /> : <ShieldAlert className="h-4 w-4 text-risk-ink" />}
                {t('campaign.overview.riskPosture')}
              </CardTitle>
              <Badge size="sm" tone={riskPosture.tone} dot>{riskPosture.tierLabel}</Badge>
            </CardHeader>
            <CardContent className="flex flex-1 flex-col justify-between gap-4">
              <div className="flex items-center gap-3.5 rounded-xl border border-border/80 bg-surface-muted/20 p-3">
                <div className="relative flex h-[84px] w-[84px] shrink-0 items-center justify-center">
                  <svg className="h-[84px] w-[84px] -rotate-90" viewBox="0 0 100 100" aria-hidden>
                    <circle cx="50" cy="50" r={GAUGE_R} fill="none" stroke="var(--surface-muted)" strokeWidth="9" />
                    <circle cx="50" cy="50" r={GAUGE_R} fill="none" stroke={riskPosture.strokeColor} strokeWidth="9" strokeLinecap="round" strokeDasharray={GAUGE_C} strokeDashoffset={GAUGE_C * (1 - riskPosture.submitPct / 100)} className="transition-[stroke-dashoffset] duration-500" />
                  </svg>
                  <div className="absolute inset-0 flex flex-col items-center justify-center text-center">
                    <span className="font-mono text-xl font-semibold tracking-[-0.02em] text-ink tnum">{riskPosture.submitPct}%</span>
                    <span className="text-[9.5px] leading-tight text-ink-muted">{t('campaign.overview.submitRateLabel')}</span>
                  </div>
                </div>

                <div className="min-w-0 flex-1 space-y-2 text-xs">
                  <div>
                    <div className="flex items-center justify-between gap-1.5">
                      <span className="truncate font-medium text-ink-secondary">{t('campaign.overview.breachMailLabel')}</span>
                      <span className={cn('font-mono font-semibold tnum', riskPosture.mailBreachPct >= 30 ? 'text-warning-ink' : 'text-ink')}>{riskPosture.mailBreachPct}%</span>
                    </div>
                    <div className="text-[10.5px] text-ink-muted">{t('campaign.overview.breachMailSub')}</div>
                  </div>
                  <div className="border-t border-border/60 pt-1.5">
                    <div className="flex items-center justify-between gap-1.5">
                      <span className="truncate font-medium text-ink-secondary">{t('campaign.overview.breachLandingLabel')}</span>
                      <span className={cn('font-mono font-semibold tnum', riskPosture.landingBreachPct >= 25 ? 'text-risk-ink' : 'text-ink')}>{riskPosture.landingBreachPct}%</span>
                    </div>
                    <div className="text-[10.5px] text-ink-muted">{t('campaign.overview.breachLandingSub')}</div>
                  </div>
                  {beaconCount > 0 && (
                    <div className="flex items-center justify-between gap-1.5 border-t border-border/60 pt-1.5">
                      <span className="inline-flex items-center gap-1 font-medium text-danger-ink">
                        <Radio className="h-3 w-3" aria-hidden />{t('campaign.overview.beaconAlertLabel')}
                      </span>
                      <Badge size="sm" tone="danger" className="tnum">{beaconCount}</Badge>
                    </div>
                  )}
                </div>
              </div>

              <div className="space-y-2">
                <div className="flex items-center justify-between text-[11px]">
                  <span className="font-semibold text-ink-secondary">{t('campaign.overview.topRiskDeptsTitle')}</span>
                  {departments.length > 0 && <span className="font-mono text-ink-muted tnum">Top {topRiskDepts.length}</span>}
                </div>
                {topRiskDepts.length === 0 ? (
                  <div className="rounded-lg border border-dashed border-border px-3 py-3 text-center text-[11px] text-ink-muted">
                    {t('campaign.overview.topRiskDeptsEmpty')}
                  </div>
                ) : (
                  <div className="space-y-1.5">
                    {topRiskDepts.map((d, idx) => {
                      const { short, full } = shortDeptName(d, t('campaign.detail.dept.ungrouped'));
                      const subRate = pctInt(d.submitted, d.sent);
                      const clickRate = pctInt(d.clicked, d.sent);
                      const hasSub = d.submitted > 0;
                      const barPct = hasSub ? subRate : clickRate;
                      return (
                        <button
                          key={d.org_unit_id || full}
                          type="button"
                          disabled={!d.org_unit_id}
                          onClick={() => { if (d.org_unit_id) void navigate(`/org/${d.org_unit_id}`); }}
                          title={full}
                          className="group w-full rounded-lg border border-border/70 bg-surface px-2.5 py-2 text-left transition-colors enabled:hover:border-brand/45 enabled:hover:bg-surface-hover/50 disabled:cursor-default"
                        >
                          <div className="flex items-center justify-between gap-2 text-xs">
                            <div className="flex min-w-0 items-center gap-1.5">
                              <span className={cn(
                                'flex h-4 w-4 shrink-0 items-center justify-center rounded text-[10px] font-mono font-semibold tnum',
                                idx === 0 && (hasSub || clickRate > 0) ? 'bg-risk-soft text-risk-ink' : 'bg-surface-muted text-ink-muted',
                              )}>
                                {idx + 1}
                              </span>
                              <span className="truncate font-medium text-ink group-hover:text-brand-ink">{short}</span>
                            </div>
                            <span className={cn(
                              'shrink-0 font-mono text-[11px] font-semibold tnum',
                              hasSub ? 'text-risk-ink' : clickRate > 0 ? 'text-warning-ink' : 'text-ink-muted',
                            )}>
                              {hasSub
                                ? t('campaign.overview.topRiskSubmitSub', { rate: `${subRate}%` })
                                : t('campaign.overview.topRiskClickSub', { rate: `${clickRate}%` })}
                            </span>
                          </div>
                          <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-surface-muted">
                            <div
                              className={cn('h-full rounded-full transition-[width] duration-300', hasSub ? 'bg-risk' : clickRate > 0 ? 'bg-warning' : 'bg-border-strong/50')}
                              style={{ width: `${Math.max(barPct > 0 ? 6 : 0, barPct)}%` }}
                            />
                          </div>
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>

              <div className={cn('grid gap-2 border-t border-border pt-3', diagnosticTiles.length === 4 ? 'grid-cols-2' : 'grid-cols-3')}>
                {diagnosticTiles.map(tile => (
                  <div
                    key={tile.key}
                    className="group relative flex flex-col justify-between gap-1 rounded-lg border border-border bg-surface-muted/25 px-2.5 py-2 transition-[border-color,background-color] hover:border-brand/45 hover:bg-surface-hover/50"
                  >
                    <span className="truncate text-[11px] text-ink-muted">{tile.label}</span>
                    <button
                      type="button"
                      onClick={tile.onClick}
                      className={cn('truncate text-left font-mono text-xs font-semibold tnum after:absolute after:inset-0 focus-visible:outline-none', tile.valueCls)}
                    >
                      {tile.value}
                    </button>
                  </div>
                ))}
              </div>
            </CardContent>
          </Card>
        </div>
      )}

      <CampaignAttributionPanel
        departments={departments}
        orgStatsLoading={orgStatsQuery.isLoading}
        orgStatsError={orgStatsQuery.error}
        onRetryOrgStats={() => void orgStatsQuery.refetch()}
        totalSent={totalSent}
        linkStatsItems={linkStatsItems}
        linkStatsSummary={linkStatsSummary}
        flowFunnel={flowFunnel}
        flowBranches={flowBranches}
        onSelectStage={onSelectStage}
      />
    </div>
  );
}
