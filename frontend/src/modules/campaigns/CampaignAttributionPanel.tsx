import { useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import type { ColumnDef } from '@/design-system';
import {
  ArrowRight, Building2, Compass, Download, ExternalLink, GitBranch,
  Link2, Mail, Phone, Star,
} from 'lucide-react';
import type {
  BranchRow, CampaignLinkStatsSummary, OrgUnitStat, PageFunnelRow, PageLinkStat,
} from '@/api/generated';
import { Badge, DataSurface, DataTable, EmptyState, type BadgeTone } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatDateTime, formatNumber, formatPercent } from '@/lib/format';
import { pctInt } from './campaignHelpers';

const LINK_KIND_META: Record<string, { label: TranslationKey; tone: BadgeTone; bar: string; Icon: typeof Link2 }> = {
  download: { label: 'campaign.linkStats.kind.download', tone: 'risk', bar: 'bg-risk', Icon: Download },
  external: { label: 'campaign.linkStats.kind.external', tone: 'warning', bar: 'bg-warning', Icon: ExternalLink },
  internal: { label: 'campaign.linkStats.kind.internal', tone: 'brand', bar: 'bg-brand', Icon: Compass },
  mailto: { label: 'campaign.linkStats.kind.mailto', tone: 'info', bar: 'bg-info', Icon: Mail },
  tel: { label: 'campaign.linkStats.kind.tel', tone: 'info', bar: 'bg-info', Icon: Phone },
  other: { label: 'campaign.linkStats.kind.other', tone: 'neutral', bar: 'bg-ink-muted', Icon: Link2 },
};

type AnalysisTab = 'dept' | 'links' | 'flow';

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

interface CampaignAttributionPanelProps {
  departments: OrgUnitStat[];
  orgStatsLoading: boolean;
  orgStatsError: unknown;
  onRetryOrgStats: () => void;
  totalSent: number;
  linkStatsItems: PageLinkStat[];
  linkStatsSummary?: CampaignLinkStatsSummary;
  flowFunnel: PageFunnelRow[];
  flowBranches: BranchRow[];
  onSelectStage: (stage: string) => void;
}

export function CampaignAttributionPanel({
  departments, orgStatsLoading, orgStatsError, onRetryOrgStats,
  totalSent, linkStatsItems, linkStatsSummary, flowFunnel, flowBranches, onSelectStage,
}: CampaignAttributionPanelProps) {
  const { t } = useT();
  const navigate = useNavigate();
  const [selectedTab, setSelectedTab] = useState<AnalysisTab | null>(null);

  const maxLinkClicks = useMemo(() => linkStatsItems.reduce((acc, i) => Math.max(acc, i.click_count), 1), [linkStatsItems]);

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

  return (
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
          loading={orgStatsLoading}
          error={orgStatsError}
          onRetry={onRetryOrgStats}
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
  );
}
