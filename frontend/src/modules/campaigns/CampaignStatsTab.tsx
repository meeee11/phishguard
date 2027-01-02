import { useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import type { ColumnDef } from '@/design-system';
import {
  AlertTriangle, ArrowRight, Building2, CheckCircle2, ChevronRight, Compass, Download, ExternalLink,
  GitBranch, Link2, Mail, MailOpen, MousePointerClick, Pencil, Phone, Radio, Send, ShieldAlert,
  ShieldCheck, Star, TrendingDown, Users,
} from 'lucide-react';
import { getCampaignLinkStats, getCampaignOrgUnitStats, getFlowBranches, getFlowFunnel } from '@/api/campaigns';
import type { Campaign, CampaignFunnel, OrgUnitStat, PageLinkStat, PrecheckResult } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import {
  Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle,
  DataSurface, DataTable, EmptyState, type BadgeTone,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatDateTime, formatNumber, formatPercent } from '@/lib/format';
import { pctInt } from './campaignHelpers';

const GAUGE_R = 40;
const GAUGE_C = 2 * Math.PI * GAUGE_R;
const LINK_KIND_META: Record<string, { label: TranslationKey; tone: BadgeTone; bar: string; Icon: typeof Link2 }> = {
  download: { label: 'campaign.linkStats.kind.download', tone: 'risk', bar: 'bg-risk', Icon: Download },
  external: { label: 'campaign.linkStats.kind.external', tone: 'warning', bar: 'bg-warning', Icon: ExternalLink },
  internal: { label: 'campaign.linkStats.kind.internal', tone: 'brand', bar: 'bg-brand', Icon: Compass },
  mailto: { label: 'campaign.linkStats.kind.mailto', tone: 'info', bar: 'bg-info', Icon: Mail },
  tel: { label: 'campaign.linkStats.kind.tel', tone: 'info', bar: 'bg-info', Icon: Phone },
  other: { label: 'campaign.linkStats.kind.other', tone: 'neutral', bar: 'bg-ink-muted', Icon: Link2 },
};

type AnalysisTab = 'dept' | 'links' | 'flow';

function shortDeptName(d: OrgUnitStat, fallback: string): { short: string; full: string } {
  const full = d.path || d.department || d.company || fallback;
  const parts = full.split('/').map(s => s.trim()).filter(Boolean);
  return { short: parts[parts.length - 1] || full, full };
}

function DeptRateCell({ count, sent, tone, barClass }: { count: number; sent: number; tone: BadgeTone; barClass: string }) {
  return (
    <div className="inline-flex flex-col items-end gap-1">
      <div className="flex items-center gap-1.5">
        <Badge size="sm" tone={count > 0 ? tone : 'neutral'}>{formatNumber(count)}</Badge>
        <span className="font-mono text-[11px] text-ink-muted tnum">{formatPercent(count, sent)}</span>
      </div>
      <div className="h-1 w-14 overflow-hidden rounded-full bg-surface-muted"><div className={`h-full rounded-full ${barClass}`} style={{ width: `${pctInt(count, sent)}%` }} /></div>
    </div>
  );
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
  const [selectedTab, setSelectedTab] = useState<AnalysisTab | null>(null);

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
  const maxLinkClicks = useMemo(() => linkStatsItems.reduce((acc, i) => Math.max(acc, i.click_count), 1), [linkStatsItems]);
  const departments = useMemo(() => orgStatsQuery.data?.departments ?? [], [orgStatsQuery.data?.departments]);
  const flowFunnel = useMemo(() => flowFunnelQuery.data ?? [], [flowFunnelQuery.data]);
  const flowBranches = useMemo(() => flowBranchesQuery.data ?? [], [flowBranchesQuery.data]);

  const hasAnyActivity = totalSent > 0 || totalFailed > 0 || linkStatsItems.length > 0 || flowFunnel.length > 0 || flowBranches.length > 0;

  const deptSummary = useMemo(() => {
    if (!departments.length) return null;
    let topRisk: { name: string; rate: number } | null = null;
    for (const d of departments) {
      if (d.sent <= 0 || d.submitted <= 0) continue;
      const rate = d.submitted / d.sent;
      if (!topRisk || rate > topRisk.rate) topRisk = { name: d.path || d.department || d.company || t('campaign.detail.dept.ungrouped'), rate };
    }
    return {
      total: departments.length,
      zeroSubmitCount: totalSent > 0 ? departments.filter(d => d.sent > 0 && d.submitted === 0).length : 0,
      topRisk,
    };
  }, [departments, totalSent, t]);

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

  const deptColumns = useMemo<ColumnDef<OrgUnitStat, unknown>[]>(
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
      { accessorKey: 'targets', header: t('campaign.detail.dept.col.targets'), meta: { align: 'right' }, cell: ({ row }) => <span className="font-mono text-xs text-ink-secondary tnum">{formatNumber(row.original.targets)}</span> },
      { accessorKey: 'sent', header: t('campaign.detail.funnel.sent'), meta: { align: 'right' }, cell: ({ row }) => <span className="font-mono text-xs text-ink tnum">{formatNumber(row.original.sent)}</span> },
      { accessorKey: 'opened', header: t('campaign.detail.stats.col.opened'), meta: { align: 'right' }, cell: ({ row }) => <Badge size="sm" tone={row.original.opened > 0 ? 'info' : 'neutral'}>{formatNumber(row.original.opened)}</Badge> },
      { accessorKey: 'clicked', header: t('campaign.detail.stats.col.clicked'), meta: { align: 'right' }, cell: ({ row }) => <DeptRateCell count={row.original.clicked} sent={row.original.sent} tone="warning" barClass="bg-warning" /> },
      { accessorKey: 'submitted', header: t('campaign.detail.stats.col.submitted'), meta: { align: 'right' }, cell: ({ row }) => <DeptRateCell count={row.original.submitted} sent={row.original.sent} tone="risk" barClass="bg-risk" /> },
    ],
    [t],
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

  const hasFlowData = flowFunnel.length > 0 || flowBranches.length > 0;
  const hasLinkData = linkStatsItems.length > 0;

  const analysisTabs: Array<{ key: AnalysisTab; label: string; count: number; Icon: typeof Building2 }> = [
    { key: 'dept', label: t('campaign.detail.dept.title'), count: departments.length, Icon: Building2 },
    ...(hasLinkData ? [{ key: 'links' as const, label: t('campaign.linkStats.title'), count: linkStatsItems.length, Icon: Link2 }] : []),
    ...(hasFlowData ? [{ key: 'flow' as const, label: t('campaign.detail.flow.title'), count: flowFunnel.length || flowBranches.length, Icon: GitBranch }] : []),
  ];
  const defaultTab: AnalysisTab = departments.length > 0 ? 'dept' : hasLinkData ? 'links' : hasFlowData ? 'flow' : 'dept';
  const effectiveAnalysisTab: AnalysisTab =
    selectedTab && analysisTabs.some(tab => tab.key === selectedTab) ? selectedTab : defaultTab;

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
          label: t('campaign.overview.pendingLabel'),
          value: formatNumber(funnel.pending),
          valueCls: funnel.pending > 0 ? 'text-ink group-hover:text-brand-ink' : 'text-ink-secondary',
          onClick: () => onSelectTargetStatus('pending'),
        },
        ...(funnel.failed > 0
          ? [{
              key: 'failed',
              label: t('campaign.overview.failedLabel'),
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
              {/* Top: compact ring gauge + defense breach diagnostics */}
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

              {/* Middle: Top 3 high-risk departments mini leaderboard */}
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

              {/* Bottom: Compact drilldown mini-tiles */}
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

      {/* Single unified attribution analysis panel with flush underline tabs */}
      <DataSurface className="border-border-strong/75">
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-border/80 bg-surface px-4">
          <div className="-mb-px flex flex-wrap items-center gap-5" role="tablist" aria-label={t('campaign.detail.dept.title')}>
            {analysisTabs.map(tab => {
              const Icon = tab.Icon;
              const active = effectiveAnalysisTab === tab.key;
              return (
                <button
                  key={tab.key}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => setSelectedTab(tab.key)}
                  className={cn(
                    'relative inline-flex items-center gap-1.5 border-b-2 py-3 text-[13px] whitespace-nowrap transition-colors focus-visible:outline-none',
                    active ? 'border-brand font-semibold text-ink' : 'border-transparent font-medium text-ink-secondary hover:text-ink',
                  )}
                >
                  <Icon className={cn('h-3.5 w-3.5', active ? 'text-brand-ink' : 'text-ink-muted')} aria-hidden />
                  <span>{tab.label}</span>
                  <span aria-hidden className={cn('font-mono text-xs font-medium tnum', active ? 'text-brand-ink' : 'text-ink-muted')}>
                    {tab.count}
                  </span>
                </button>
              );
            })}
          </div>

          <div className="flex flex-wrap items-center gap-1.5 py-2">
            {effectiveAnalysisTab === 'dept' && deptSummary && (
              <>
                <Badge size="sm" tone="neutral">{t('campaign.overview.deptSummaryCount', { count: deptSummary.total })}</Badge>
                {deptSummary.zeroSubmitCount > 0 && <Badge size="sm" tone="success">{t('campaign.overview.deptZeroRisk', { count: deptSummary.zeroSubmitCount })}</Badge>}
                {deptSummary.topRisk && <Badge size="sm" tone="risk">{t('campaign.overview.deptTopRisk', { name: deptSummary.topRisk.name, rate: `${Math.round(deptSummary.topRisk.rate * 100)}%` })}</Badge>}
              </>
            )}
            {effectiveAnalysisTab === 'links' && linkStatsSummary && linkStatsSummary.total_clicks > 0 && (
              <>
                <Badge size="sm" tone="neutral" className="tnum">{t('campaign.linkStats.summaryTotal', { count: formatNumber(linkStatsSummary.total_clicks) })}</Badge>
                <button type="button" onClick={() => onSelectStage('downloaded')} className="rounded-full focus-visible:outline-2 focus-visible:outline-brand">
                  <Badge size="sm" tone={linkStatsSummary.download_clicks > 0 ? 'risk' : 'neutral'} className="tnum">{t('campaign.linkStats.summaryDownloads', { count: formatNumber(linkStatsSummary.download_clicks) })}</Badge>
                </button>
                {linkStatsSummary.goal_clicks > 0 && <Badge size="sm" tone="warning" className="tnum">{t('campaign.linkStats.summaryGoals', { count: formatNumber(linkStatsSummary.goal_clicks) })}</Badge>}
              </>
            )}
          </div>
        </div>

        {effectiveAnalysisTab === 'dept' && (
          <DataTable
            data={departments}
            rowKey={d => d.org_unit_id || d.path || `${d.company}-${d.department}`}
            loading={orgStatsQuery.isLoading}
            error={orgStatsQuery.error}
            onRetry={() => void orgStatsQuery.refetch()}
            onRowClick={d => { if (d.org_unit_id) void navigate(`/org/${d.org_unit_id}`); }}
            emptyState={<EmptyState title={t('campaign.detail.dept.empty')} className="py-10" />}
            columns={deptColumns}
          />
        )}

        {effectiveAnalysisTab === 'links' && (
          <div className="space-y-2 p-4">
            {linkStatsItems.map((item: PageLinkStat, idx) => {
              const isDl = item.event_type === 'file_downloaded' || item.link_kind === 'download';
              const km = LINK_KIND_META[isDl ? 'download' : item.link_kind] ?? LINK_KIND_META.other!;
              const KindIcon = km.Icon;
              const displayTitle = item.label || item.href || t(isDl ? 'campaign.linkStats.fallbackDownloadLabel' : 'campaign.linkStats.fallbackLinkLabel');
              const displayHref = item.href || item.page_path || t('campaign.linkStats.fallbackPagePath');
              return (
                <button
                  key={`${item.event_type}-${item.link_kind}-${item.href}-${item.label}-${item.page_path ?? ''}-${idx}`}
                  type="button"
                  onClick={() => onSelectStage(isDl ? 'downloaded' : 'page_linked')}
                  className="group flex w-full flex-col gap-2 rounded-xl border border-border bg-surface-muted/20 px-3.5 py-2.5 text-left transition-[border-color,background-color] duration-150 hover:border-brand/45 hover:bg-surface-hover/50 focus-visible:outline-2 focus-visible:outline-brand"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex min-w-0 flex-1 items-center gap-2">
                      <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-md border border-border bg-surface font-mono text-[10px] font-semibold text-ink-muted tnum">{String(idx + 1).padStart(2, '0')}</span>
                      <Badge size="sm" tone={km.tone} className="shrink-0 gap-1"><KindIcon className="h-3 w-3" />{t(km.label)}</Badge>
                      {item.goal && <Badge size="sm" tone="warning" className="shrink-0 gap-1"><Star className="h-3 w-3 fill-current" />{t('campaign.linkStats.goalBadge')}</Badge>}
                      <span className="truncate text-xs font-semibold text-ink group-hover:text-brand-ink">{displayTitle}</span>
                      {item.page_path && <span className="hidden shrink-0 rounded bg-surface-muted px-1.5 py-0.5 font-mono text-[10px] text-ink-muted sm:inline-block">{item.page_path}</span>}
                    </div>
                    <div className="flex shrink-0 items-center gap-3 text-xs tnum">
                      <span className="text-ink-secondary">{t('campaign.linkStats.uniqueTargets', { count: formatNumber(item.unique_targets) })}</span>
                      <Badge size="sm" tone={isDl ? 'risk' : 'brand'}>{t('campaign.linkStats.totalClicks', { count: formatNumber(item.click_count) })}</Badge>
                    </div>
                  </div>
                  <div className="flex items-center gap-3 pl-8">
                    <div className="h-1.5 w-28 shrink-0 overflow-hidden rounded-full bg-surface-muted sm:w-40">
                      <div className={cn('h-full rounded-full transition-[width] duration-300', km.bar)} style={{ width: `${Math.max(6, pctInt(item.click_count, maxLinkClicks))}%` }} />
                    </div>
                    <code className="min-w-0 flex-1 truncate font-mono text-[11px] text-ink-muted" title={displayHref}>{displayHref}</code>
                    {item.last_clicked_at && <span className="hidden shrink-0 font-mono text-[10px] text-ink-muted tnum md:inline-block">{formatDateTime(item.last_clicked_at)}</span>}
                  </div>
                </button>
              );
            })}
          </div>
        )}

        {effectiveAnalysisTab === 'flow' && (
          <div className="grid gap-5 p-4 @4xl/page:grid-cols-12">
            {flowFunnel.length > 0 && (
              <div className={flowBranches.length > 0 ? '@4xl/page:col-span-7' : '@4xl/page:col-span-12'}>
                <div className="mb-2 text-xs font-semibold text-ink-secondary">{t('campaign.detail.flow.pageFunnel')}</div>
                <div className="space-y-2">
                  {flowFunnel.map((row, idx) => {
                    const rate = pctInt(row.submissions, row.visits);
                    return (
                      <div key={row.page_path} className="rounded-lg border border-border bg-surface-muted/30 p-3">
                        <div className="flex items-center justify-between gap-2 text-xs">
                          <div className="flex min-w-0 items-center gap-2">
                            <span className="flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-brand-soft font-mono text-[10px] font-semibold text-brand-ink">{idx + 1}</span>
                            <div className="flex min-w-0 items-baseline gap-1.5">
                              <span className="truncate font-medium text-ink">{row.page_title || row.page_path}</span>
                              <span className="shrink-0 font-mono text-[11px] text-ink-muted">{row.page_path}</span>
                            </div>
                          </div>
                          <div className="flex shrink-0 items-center gap-1.5 tnum">
                            <Badge size="sm" tone="info">{t('campaign.detail.flow.colVisits')}: {row.visits}</Badge>
                            <Badge size="sm" tone="risk">{t('campaign.detail.flow.colSubmits')}: {row.submissions}</Badge>
                          </div>
                        </div>
                        <div className="mt-2 flex items-center gap-2 pl-7">
                          <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-surface-muted"><div className="h-full rounded-full bg-brand transition-[width] duration-300" style={{ width: `${rate}%` }} /></div>
                          <span className="w-9 text-right font-mono text-[11px] text-ink-muted tnum">{rate}%</span>
                        </div>
                      </div>
                    );
                  })}
                </div>
              </div>
            )}
            {flowBranches.length > 0 && (
              <div className={flowFunnel.length > 0 ? '@4xl/page:col-span-5' : '@4xl/page:col-span-12'}>
                <div className="mb-2 text-xs font-semibold text-ink-secondary">{t('campaign.detail.flow.branches')}</div>
                <div className="divide-y divide-border rounded-lg border border-border">
                  {flowBranches.map((b, idx) => (
                    <div key={`${b.from_page}-${b.to_page}-${idx}`} className="flex items-center justify-between gap-2 px-3 py-2 text-xs">
                      <div className="flex min-w-0 items-center gap-1.5 font-mono text-[11px]">
                        <span className="truncate rounded bg-surface-muted px-1.5 py-0.5 text-ink">{b.from_page}</span>
                        <ArrowRight className="h-3 w-3 shrink-0 text-ink-muted" />
                        <span className="truncate rounded bg-brand-soft/60 px-1.5 py-0.5 text-brand-ink">{b.to_page}</span>
                      </div>
                      <Badge size="sm" tone="brand" className="shrink-0 tnum">{b.count}</Badge>
                    </div>
                  ))}
                </div>
              </div>
            )}
          </div>
        )}
      </DataSurface>
    </div>
  );
}
