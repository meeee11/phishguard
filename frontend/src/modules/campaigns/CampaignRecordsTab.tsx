import { useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { ChevronRight, Download } from 'lucide-react';
import { campaignDownloads, getCampaignStats } from '@/api/campaigns';
import type { TargetStats } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, DataSurface, DataTable, EmptyState, Pagination, SearchInput, Segmented, SelectionBar, useConfirm } from '@/design-system';
import { useT } from '@/i18n';
import { exportSelectedCsv } from '@/lib/csv';
import { formatDateTime, formatDwellMs } from '@/lib/format';
import { useTableState } from '@/lib/useTableState';
import { useUrlSearchParam } from '@/lib/useUrlSearchState';
import { runDownload } from './campaignHelpers';
import { MonoTimeCell, TargetCell } from './campaignUi';

const VALID_STAGES = new Set(['sent', 'opened', 'clicked', 'page_linked', 'downloaded', 'interacted', 'submitted']);
const EMPTY_STATS: TargetStats[] = [];
const statsRowKey = (r: TargetStats) => r.target_id;

export function CampaignRecordsTab({ campaignId, onInspectTarget }: { campaignId: string; onInspectTarget: (target: TargetStats) => void }) {
  const { t, locale } = useT();
  const { confirm } = useConfirm();
  const [rawStage, setStage] = useUrlSearchParam('stage');
  const stage = VALID_STAGES.has(rawStage) ? rawStage : '';
  const tbl = useTableState('campaign-stats', 20, { resetKey: stage });

  const statsQuery = useQuery({
    queryKey: queryKeys.campaigns.stats(campaignId, tbl.page, tbl.pageSize, tbl.debouncedSearch, stage),
    queryFn: () => getCampaignStats(campaignId, tbl.page, tbl.pageSize, tbl.debouncedSearch, stage),
    enabled: Boolean(campaignId),
    placeholderData: prev => prev,
  });

  const handleExportSelected = () => {
    exportSelectedCsv(
      tbl.selectedIds, statsQuery.data?.data ?? [], r => r.target_id, `campaign_${campaignId}_stats_selected.csv`,
      [t('campaign.detail.stats.col.target'), t('audience.people.nameLabel'), t('audience.people.col.org'), t('campaign.detail.stats.col.opened'), t('campaign.detail.stats.col.clicked'), t('campaign.records.col.pageLinks'), t('campaign.records.col.downloads'), t('campaign.records.col.dwell'), t('campaign.detail.stats.col.submitted'), t('campaign.detail.stats.col.submittedAt')],
      r => [r.email, r.display_name || '', r.department || '', r.email_opened, r.link_clicked, r.page_link_clicked, r.file_downloaded, r.dwell_ms > 0 ? (r.dwell_ms / 1000).toFixed(1) : '', r.form_submitted, formatDateTime(r.submitted_at, true)],
    );
  };

  const columns = useMemo<ColumnDef<TargetStats, unknown>[]>(
    () => [
      {
        accessorKey: 'email', header: t('campaign.detail.stats.col.target'),
        cell: ({ row: { original: r } }) => <TargetCell email={r.email} sub={`${r.display_name || '—'}${r.department ? ` · ${r.department}` : ''}`} />,
      },
      {
        id: 'journey', header: t('campaign.records.journeyCol'), enableSorting: false,
        cell: ({ row: { original: r } }) => {
          const steps = [
            { k: 's', lbl: t('campaign.records.stepSent'), on: r.email_sent > 0, cls: 'border-border-strong bg-surface-muted text-ink' },
            { k: 'o', lbl: t('campaign.records.stepOpened'), on: r.email_opened > 0, cls: 'border-info-border bg-info-soft text-info-ink' },
            { k: 'c', lbl: t('campaign.records.stepClicked'), on: r.link_clicked > 0 || r.qr_scanned > 0 || r.page_link_clicked > 0, cls: 'border-warning-border bg-warning-soft text-warning-ink' },
            { k: 'd', lbl: t('campaign.records.stepDownloaded'), on: r.file_downloaded > 0, cls: 'border-danger-border bg-danger-soft text-danger-ink' },
            { k: 'f', lbl: t('campaign.records.stepSubmitted'), on: r.form_submitted > 0, cls: 'border-risk-border bg-risk-soft text-risk-ink' },
          ];
          return (
            <div className="inline-flex items-center">
              {steps.map((s, idx) => (
                <div key={s.k} className="inline-flex items-center">
                  {idx > 0 && <span className={`h-px w-2 ${s.on ? 'bg-border-strong' : 'bg-border/60'}`} aria-hidden />}
                  <span className={`inline-flex h-5 min-w-[20px] items-center justify-center rounded border px-1 text-[10px] font-semibold ${s.on ? s.cls : 'border-border/60 bg-surface text-ink-muted/45'}`}>{s.lbl}</span>
                </div>
              ))}
            </div>
          );
        },
      },
      { accessorKey: 'email_opened', header: t('campaign.detail.stats.col.opened'), cell: ({ row: { original: r } }) => <Badge size="sm" tone={r.email_opened > 0 ? 'info' : 'neutral'}>{r.email_opened}</Badge> },
      {
        accessorKey: 'link_clicked', header: t('campaign.detail.stats.col.clicked'),
        cell: ({ row: { original: r } }) => {
          const labelClicks = Object.entries(r.link_label_clicks ?? {});
          return (
            <div className="space-y-1">
              <div className="flex flex-wrap items-center gap-1">
                <Badge size="sm" tone={r.link_clicked > 0 ? 'warning' : 'neutral'}>{r.link_clicked}</Badge>
                {r.qr_scanned > 0 && <Badge size="sm" tone="info">QR {r.qr_scanned}</Badge>}
                {r.page_link_clicked > 0 && <Badge size="sm" tone="brand">{t('campaign.records.pageLinkShort', { count: r.page_link_clicked })}</Badge>}
                {r.file_downloaded > 0 && <Badge size="sm" tone="danger">{t('campaign.records.downloadShort', { count: r.file_downloaded })}</Badge>}
              </div>
              {labelClicks.length > 0 && (
                <div className="flex flex-wrap gap-1">
                  {labelClicks.map(([lbl, cnt]) => <span key={lbl} className="rounded border border-border bg-surface-muted px-1.5 py-0.5 font-mono text-[10px] leading-none text-ink-secondary">{lbl}:{cnt}</span>)}
                </div>
              )}
            </div>
          );
        },
      },
      {
        accessorKey: 'form_submitted', header: t('campaign.detail.stats.col.submitted'),
        cell: ({ row: { original: r } }) => (
          <div className="flex items-center gap-1">
            <Badge size="sm" tone={r.form_submitted > 0 ? 'risk' : 'neutral'}>{r.form_submitted}</Badge>
            {r.fields_touched > 0 && r.form_submitted === 0 && (
              <Badge size="sm" tone="neutral" title={t('campaign.detail.stats.fieldsTouchedHint', { count: r.fields_touched })}>
                {t('campaign.detail.stats.fieldsTouchedShort', { count: r.fields_touched })}
              </Badge>
            )}
          </div>
        ),
      },
      {
        accessorKey: 'dwell_ms', header: t('campaign.records.col.dwell'),
        cell: ({ row: { original: r } }) => (
          <span className={`font-mono text-xs tnum ${r.dwell_ms > 0 ? 'text-ink-secondary' : 'text-ink-muted'}`}>
            {formatDwellMs(r.dwell_ms, locale)}
          </span>
        ),
      },
      { accessorKey: 'submitted_at', header: t('campaign.detail.stats.col.submittedAt'), cell: ({ row }) => <MonoTimeCell value={row.original.submitted_at} /> },
      { id: 'inspect', header: '', enableSorting: false, cell: () => <div className="flex justify-end text-ink-muted"><ChevronRight className="h-4 w-4" aria-hidden /></div> },
    ],
    [t, locale],
  );

  const hasFilter = Boolean(tbl.search.trim() || stage);

  return (
    <DataSurface
      toolbar={
        <>
          <div className="flex w-full min-w-0 max-w-full flex-wrap items-center gap-2.5 sm:w-auto">
            <SearchInput value={tbl.search} onChange={tbl.setSearchReset} placeholder={t('campaign.detail.stats.searchPlaceholder')} className="w-full sm:w-56" />
            <Segmented<string>
              size="sm" value={stage} onChange={v => { setStage(v); tbl.setPage(1); }}
              options={[
                { value: '', label: t('common.all') }, { value: 'sent', label: t('campaign.detail.funnel.sent') },
                { value: 'opened', label: t('campaign.detail.funnel.opened') }, { value: 'clicked', label: t('campaign.detail.funnel.clicked') },
                { value: 'page_linked', label: t('campaign.records.stagePageLinked') }, { value: 'downloaded', label: t('campaign.records.stageDownloaded') },
                { value: 'submitted', label: t('campaign.detail.stats.stageSubmitted') },
              ]}
            />
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" variant="secondary" onClick={() => runDownload(campaignDownloads.statsCsv(campaignId))}><Download className="h-3.5 w-3.5" />{t('campaign.detail.stats.exportStatsCsv')}</Button>
            <Button
              size="sm"
              variant="secondary"
              onClick={() => void confirm({
                title: t('campaign.stats.sensitiveExportWarnTitle'),
                description: t('campaign.stats.sensitiveExportWarnDesc'),
                confirmLabel: t('campaign.detail.stats.exportEventsCsv'),
                danger: true,
              }).then(ok => { if (ok) runDownload(campaignDownloads.eventsCsv(campaignId)); })}
            >
              <Download className="h-3.5 w-3.5" />{t('campaign.detail.stats.exportEventsCsv')}
            </Button>
          </div>
        </>
      }
      footer={<Pagination page={tbl.page} pageSize={tbl.pageSize} total={statsQuery.data?.total ?? 0} onPageChange={tbl.setPage} onPageSizeChange={tbl.setPageSize} />}
    >
      <SelectionBar count={tbl.selectedIds.length} onClear={() => tbl.setSelectedIds([])}>
        <Button size="xs" variant="secondary" onClick={handleExportSelected}><Download className="h-3 w-3" />{t('common.exportSelectedCsv')}</Button>
      </SelectionBar>
      <DataTable
        selectable selectedIds={tbl.selectedIds} onSelectionChange={tbl.setSelectedIds}
        data={statsQuery.data?.data ?? EMPTY_STATS} rowKey={statsRowKey}
        loading={statsQuery.isLoading} fetching={statsQuery.isFetching} error={statsQuery.error} onRetry={() => void statsQuery.refetch()}
        onRowClick={onInspectTarget}
        emptyState={
          <EmptyState
            title={hasFilter ? t('common.noResults') : t('campaign.detail.stats.empty')}
            action={hasFilter ? <Button size="sm" variant="secondary" onClick={() => { tbl.setSearch(''); setStage(''); tbl.setPage(1); }}>{t('common.resetFilters')}</Button> : undefined}
            className="py-10"
          />
        }
        columns={columns}
      />
    </DataSurface>
  );
}
