import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { AlertCircle, ChevronRight, Download, Layers, ScrollText, Server, Users } from 'lucide-react';
import { campaignDownloads, getCampaignJobTargets, listCampaignJobs, listCampaignSendLogs } from '@/api/campaigns';
import type { CampaignJobTargetItem, CampaignSendJob, CampaignSendLog } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, CopyButton, DataSurface, DataTable, EmptyState, LoadErrorAlert, Pagination, SearchInput, Segmented, Sheet, Skeleton, type BadgeTone } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatDateTime, formatNumber } from '@/lib/format';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { usePageSize } from '@/lib/usePageSize';
import { useTableState } from '@/lib/useTableState';
import { useVirtualWindow } from '@/lib/useVirtualWindow';
import { useExportAction } from './campaignHelpers';
import { MonoTimeCell } from './campaignUi';

const EMPTY_LOGS: CampaignSendLog[] = [];
const EMPTY_JOBS: CampaignSendJob[] = [];
const EMPTY_JOB_TARGETS: CampaignJobTargetItem[] = [];
const idRowKey = <T extends { id: string }>(r: T) => r.id;

const JOB_STATUS_KEY: Record<string, TranslationKey> = {
  pending: 'campaign.jobStatus.pending', running: 'campaign.jobStatus.running', succeeded: 'campaign.jobStatus.succeeded',
  failed: 'campaign.jobStatus.failed', cancelled: 'campaign.jobStatus.cancelled',
};
const JOB_KIND_KEY: Record<string, TranslationKey> = {
  immediate: 'campaign.jobKind.immediate', scheduled: 'campaign.jobKind.scheduled', interval: 'campaign.jobKind.interval',
  batch_schedule: 'campaign.jobKind.batchSchedule', resend: 'campaign.jobKind.resend',
};
const LOG_STATUS_KEY: Record<string, TranslationKey> = { sent: 'campaign.logStatus.sent', failed: 'campaign.logStatus.failed', pending: 'campaign.logStatus.pending' };
const ALLOCATION_MODE: Record<string, { label: TranslationKey; desc: TranslationKey; tone: BadgeTone }> = {
  curated: { label: 'campaign.delivery.jobsDrawer.mode.curated', desc: 'campaign.delivery.jobsDrawer.desc.curated', tone: 'brand' },
  pool_preview: { label: 'campaign.delivery.jobsDrawer.mode.pool_preview', desc: 'campaign.delivery.jobsDrawer.desc.pool_preview', tone: 'info' },
  executed_logs: { label: 'campaign.delivery.jobsDrawer.mode.executed_logs', desc: 'campaign.delivery.jobsDrawer.desc.executed_logs', tone: 'success' },
  unassigned: { label: 'campaign.delivery.jobsDrawer.mode.unassigned', desc: 'campaign.delivery.jobsDrawer.desc.unassigned', tone: 'neutral' },
};
const JOB_TONES: Record<string, BadgeTone> = { succeeded: 'success', failed: 'danger', running: 'info' };

const recipientStatusMeta = (item: CampaignJobTargetItem): { tone: BadgeTone; labelKey: TranslationKey } => {
  const s = item.log_status || item.send_status;
  if (s === 'sent') return { tone: 'success', labelKey: 'campaign.logStatus.sent' };
  if (s === 'failed') return { tone: 'danger', labelKey: 'campaign.sendStatus.failed' };
  if (s === 'claimed') return { tone: 'info', labelKey: 'campaign.sendStatus.claimed' };
  return { tone: 'neutral', labelKey: 'campaign.sendStatus.pending' };
};

export function CampaignLogsTab({ campaignId }: { campaignId: string }) {
  const { t } = useT();
  const exp = useExportAction();
  const [activeSubTab, setActiveSubTab] = useState<'logs' | 'jobs'>('logs');
  const [jobsPage, setJobsPage] = useState(1);
  const [jobsPageSize, setJobsPageSize] = usePageSize('campaign-jobs', 10);
  const [logsStatus, setLogsStatus] = useState('');
  const logsTbl = useTableState('campaign-logs', 20, { resetKey: logsStatus });
  const [inspectJob, setInspectJob] = useState<CampaignSendJob | null>(null);
  const [drawerSearch, setDrawerSearch] = useState('');
  const debouncedDrawerSearch = useDebouncedValue(drawerSearch, 180);

  const jobsQuery = useQuery({ queryKey: queryKeys.campaigns.jobs(campaignId, jobsPage, jobsPageSize), queryFn: () => listCampaignJobs(campaignId, jobsPage, jobsPageSize), enabled: Boolean(campaignId), placeholderData: prev => prev });
  const jobTargetsQuery = useQuery({ queryKey: queryKeys.campaigns.jobTargets(campaignId, inspectJob?.id ?? ''), queryFn: () => getCampaignJobTargets(campaignId, inspectJob!.id), enabled: Boolean(campaignId && inspectJob?.id), gcTime: 45_000 });
  const logsQuery = useQuery({
    queryKey: queryKeys.campaigns.logs(campaignId, logsTbl.page, logsTbl.pageSize, logsTbl.debouncedSearch, logsStatus),
    queryFn: () => listCampaignSendLogs(campaignId, logsTbl.page, logsTbl.pageSize, logsTbl.debouncedSearch, logsStatus),
    enabled: Boolean(campaignId), placeholderData: prev => prev,
  });

  const formatJobLabel = (job: CampaignSendJob) => `${JOB_KIND_KEY[job.kind] ? t(JOB_KIND_KEY[job.kind]!) : job.kind}${job.batch_no > 0 ? ` #${job.batch_no}` : ''}`;
  const openJobDrawer = (job: CampaignSendJob) => { setInspectJob(job); setDrawerSearch(''); };

  const jobsColumns = useMemo<ColumnDef<CampaignSendJob, unknown>[]>(
    () => [
      { accessorKey: 'kind', header: t('campaign.delivery.jobsCol.kind'), cell: ({ row: { original: r } }) => <span className="text-xs font-medium text-ink">{JOB_KIND_KEY[r.kind] ? t(JOB_KIND_KEY[r.kind]!) : r.kind}{r.batch_no > 0 ? ` #${r.batch_no}` : ''}</span> },
      { accessorKey: 'status', header: t('campaign.delivery.jobsCol.status'), cell: ({ row: { original: r } }) => <Badge size="sm" tone={JOB_TONES[r.status] ?? 'neutral'} dot pulse={r.status === 'running'}>{JOB_STATUS_KEY[r.status] ? t(JOB_STATUS_KEY[r.status]!) : r.status}</Badge> },
      { accessorKey: 'batch_size', header: t('campaign.delivery.jobsCol.batchSize'), meta: { align: 'right' }, cell: ({ row: { original: r } }) => <span className="font-mono text-xs whitespace-nowrap text-ink-secondary tnum">{r.batch_size > 0 ? t('campaign.delivery.jobsBatchSizePeople', { count: r.batch_size }) : '—'}</span> },
      {
        accessorKey: 'sent_count', header: t('campaign.delivery.jobsCol.result'), meta: { align: 'right' },
        cell: ({ row: { original: r } }) => <span className="font-mono text-xs tnum"><span className="text-ink">{r.sent_count}</span><span className="text-ink-muted"> / </span><span className={r.failed_count > 0 ? 'font-medium text-danger-ink' : 'text-ink-muted'}>{r.failed_count}</span></span>,
      },
      { accessorKey: 'run_at', header: t('campaign.delivery.jobsCol.time'), cell: ({ row }) => <MonoTimeCell value={row.original.run_at} /> },
      {
        id: 'inspect', header: '', meta: { align: 'right' },
        cell: ({ row }) => (
          <button type="button" onClick={e => { e.stopPropagation(); openJobDrawer(row.original); }} className="inline-flex items-center gap-1 text-xs font-medium whitespace-nowrap text-brand-ink hover:underline">
            <Users className="h-3.5 w-3.5" />{t('campaign.delivery.jobsCol.inspect')}<ChevronRight className="h-3.5 w-3.5" />
          </button>
        ),
      },
    ],
    [t],
  );

  const logsColumns = useMemo<ColumnDef<CampaignSendLog, unknown>[]>(
    () => [
      {
        accessorKey: 'email', header: t('campaign.delivery.logsCol.recipient'),
        cell: ({ row: { original: r } }) => (
          <div className="group/logemail min-w-0">
            <div className="flex items-center gap-1.5">
              <span className="truncate font-mono text-xs font-medium text-ink" title={r.email}>{r.email}</span>
              {r.action === 'resend' && <Badge size="sm" tone="info" className="shrink-0">{t('campaign.delivery.logsActionResend')}</Badge>}
              <CopyButton
                text={r.email}
                tooltip={t('common.copyAddress')}
                stopPropagation
                className="h-5 w-5 shrink-0 opacity-0 transition-opacity group-hover/logemail:opacity-100 focus-visible:opacity-100"
              />
            </div>
            {r.message && r.status !== 'sent' && (
              <div className="mt-0.5 flex items-center gap-1 text-[11px] break-all text-danger-ink" title={r.message}>
                <AlertCircle className="h-3 w-3 shrink-0" aria-hidden />
                <span className="truncate">{r.message}</span>
              </div>
            )}
          </div>
        ),
      },
      {
        accessorKey: 'status', header: t('campaign.delivery.logsCol.result'),
        cell: ({ row: { original: r } }) => (
          <div className="min-w-0 space-y-0.5">
            <Badge size="sm" tone={r.status === 'sent' ? 'success' : r.status === 'pending' ? 'neutral' : 'danger'} dot>
              {LOG_STATUS_KEY[r.status] ? t(LOG_STATUS_KEY[r.status]!) : r.status}
            </Badge>
            {r.status === 'sent' && r.message && (
              <div className="max-w-[200px] truncate font-mono text-[10.5px] text-ink-muted" title={r.message}>{r.message}</div>
            )}
          </div>
        ),
      },
      {
        accessorKey: 'smtp_account_name', header: t('campaign.delivery.logsCol.smtp'),
        cell: ({ row: { original: r } }) =>
          r.smtp_account_name ? (
            <span className="inline-flex max-w-[220px] items-center gap-1.5 rounded-md border border-border/80 bg-surface-muted/45 px-2 py-0.5 text-xs text-ink-secondary" title={r.smtp_account_name}>
              <Server className="h-3 w-3 shrink-0 text-ink-muted" aria-hidden />
              <span className="truncate">{r.smtp_account_name}</span>
            </span>
          ) : (
            <span className="text-xs text-ink-muted">—</span>
          ),
      },
      { accessorKey: 'created_at', header: t('campaign.delivery.logsCol.time'), cell: ({ row }) => <MonoTimeCell value={row.original.created_at} withSeconds /> },
    ],
    [t],
  );

  const drawerTargets = jobTargetsQuery.data?.targets ?? EMPTY_JOB_TARGETS;
  const filteredDrawerTargets = useMemo(() => {
    const q = debouncedDrawerSearch.trim().toLowerCase();
    return q ? drawerTargets.filter(i => i.email.toLowerCase().includes(q) || i.display_name.toLowerCase().includes(q) || (i.org_path ?? '').toLowerCase().includes(q)) : drawerTargets;
  }, [drawerTargets, debouncedDrawerSearch]);

  const { containerRef, virtualized, startIndex, endIndex, topSpacerHeight, bottomSpacerHeight, onScroll } = useVirtualWindow<HTMLDivElement>({
    itemCount: filteredDrawerTargets.length, estimateRowHeight: 58, overscan: 8, threshold: 80,
  });

  const allocationMeta = jobTargetsQuery.data ? (ALLOCATION_MODE[jobTargetsQuery.data.allocation_mode] ?? ALLOCATION_MODE.unassigned!) : null;
  const drawerEmptyTitle = drawerSearch.trim()
    ? t('common.noResults')
    : jobTargetsQuery.data?.allocation_mode === 'pool_preview' ? t('campaign.delivery.jobsDrawer.emptyPool')
    : jobTargetsQuery.data?.allocation_mode === 'executed_logs' ? t('campaign.delivery.jobsDrawer.emptyExecuted')
    : t('campaign.delivery.jobsDrawer.emptyGeneric');

  const logRows = logsQuery.data?.data ?? EMPTY_LOGS;
  const jobRows = jobsQuery.data?.data ?? EMPTY_JOBS;
  const logsTotal = logsQuery.data?.total ?? 0;
  const jobsTotal = jobsQuery.data?.total ?? 0;
  const hasRunningJob = jobRows.some(j => j.status === 'running');
  const hasFailedJob = jobRows.some(j => j.status === 'failed');

  const hasLogFilter = Boolean(logsTbl.search.trim() || logsStatus);
  const logsFilteredEmpty = hasLogFilter && !logsQuery.isLoading && logRows.length === 0;
  const resetLogFilters = () => { logsTbl.setSearch(''); setLogsStatus(''); logsTbl.setPage(1); };

  const subTabs = [
    { key: 'logs' as const, label: t('campaign.delivery.logsTitle'), count: logsTotal, Icon: ScrollText, dotCls: '' },
    {
      key: 'jobs' as const,
      label: t('campaign.delivery.jobsTitle'),
      count: jobsTotal,
      Icon: Layers,
      dotCls: hasRunningJob ? 'bg-info animate-pulse' : hasFailedJob ? 'bg-danger' : '',
    },
  ];

  return (
    <div>
      <DataSurface
        className="border-border-strong/75"
        footer={
          activeSubTab === 'logs' ? (
            <Pagination page={logsTbl.page} pageSize={logsTbl.pageSize} total={logsTotal} onPageChange={logsTbl.setPage} onPageSizeChange={logsTbl.setPageSize} />
          ) : (
            <Pagination page={jobsPage} pageSize={jobsPageSize} total={jobsTotal} onPageChange={setJobsPage} onPageSizeChange={setJobsPageSize} />
          )
        }
      >
        {/* Single unified top bar: flush underline Logs / Jobs tabs + contextual right controls */}
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-border/80 bg-surface px-4">
          <div className="-mb-px flex flex-wrap items-center gap-5" role="tablist" aria-label={t('campaign.delivery.logsTitle')}>
            {subTabs.map(tab => {
              const Icon = tab.Icon;
              const active = activeSubTab === tab.key;
              return (
                <button
                  key={tab.key}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => setActiveSubTab(tab.key)}
                  className={cn(
                    'relative inline-flex items-center gap-1.5 border-b-2 py-3 text-[13px] whitespace-nowrap transition-colors focus-visible:outline-none',
                    active ? 'border-brand font-semibold text-ink' : 'border-transparent font-medium text-ink-secondary hover:text-ink',
                  )}
                >
                  <Icon className={cn('h-3.5 w-3.5', active ? 'text-brand-ink' : 'text-ink-muted')} aria-hidden />
                  <span>{tab.label}</span>
                  <span aria-hidden className={cn('font-mono text-xs font-medium tnum', active ? 'text-brand-ink' : 'text-ink-muted')}>
                    {formatNumber(tab.count)}
                  </span>
                  {tab.dotCls && <span className={cn('h-1.5 w-1.5 rounded-full', tab.dotCls)} aria-hidden />}
                </button>
              );
            })}
          </div>

          {activeSubTab === 'logs' ? (
            <div className="flex w-full flex-wrap items-center gap-2 py-2 sm:w-auto">
              <SearchInput value={logsTbl.search} onChange={logsTbl.setSearchReset} placeholder={t('campaign.delivery.logsSearchPlaceholder')} className="w-full sm:w-52" />
              <Segmented<string>
                size="sm"
                value={logsStatus}
                onChange={v => { setLogsStatus(v); logsTbl.setPage(1); }}
                options={[
                  { value: '', label: t('common.all') },
                  { value: 'sent', label: t('campaign.logStatus.sent') },
                  { value: 'failed', label: t('campaign.logStatus.failed') },
                ]}
              />
              {hasLogFilter && !logsFilteredEmpty && <Button size="sm" variant="ghost" onClick={resetLogFilters}>{t('common.resetFilters')}</Button>}
              <Button
                size="sm"
                variant="secondary"
                disabled={logsTotal === 0}
                loading={exp.isExporting('logs')}
                onClick={() => void exp.runExport('logs', () => campaignDownloads.logsCsv(campaignId))}
              >
                {!exp.isExporting('logs') && <Download className="h-3.5 w-3.5" />}
                {t('campaign.delivery.logsExport')}
              </Button>
            </div>
          ) : (
            <div className="py-2 text-[11px] text-ink-muted">
              {t('campaign.delivery.jobsHint')}
            </div>
          )}
        </div>

        {activeSubTab === 'logs' ? (
          <DataTable
            data={logRows}
            rowKey={idRowKey}
            loading={logsQuery.isLoading}
            fetching={logsQuery.isFetching}
            error={logsQuery.error}
            onRetry={() => void logsQuery.refetch()}
            emptyState={
              <EmptyState
                icon={<ScrollText className="h-5 w-5" />}
                title={hasLogFilter ? t('common.noResults') : t('campaign.delivery.logsEmpty')}
                description={hasLogFilter ? undefined : t('campaign.delivery.logsEmptyDesc')}
                action={hasLogFilter ? <Button size="xs" variant="secondary" onClick={resetLogFilters}>{t('common.resetFilters')}</Button> : undefined}
                className="py-12"
              />
            }
            columns={logsColumns}
          />
        ) : (
          <DataTable
            data={jobRows}
            rowKey={idRowKey}
            loading={jobsQuery.isLoading}
            fetching={jobsQuery.isFetching}
            error={jobsQuery.error}
            onRetry={() => void jobsQuery.refetch()}
            onRowClick={openJobDrawer}
            emptyState={
              <EmptyState
                icon={<Layers className="h-5 w-5" />}
                title={t('campaign.delivery.jobsEmpty')}
                description={t('campaign.delivery.jobsEmptyDesc')}
                className="py-12"
              />
            }
            columns={jobsColumns}
          />
        )}
      </DataSurface>

      <Sheet
        open={Boolean(inspectJob)}
        onOpenChange={open => { if (!open) { setInspectJob(null); setDrawerSearch(''); } }}
        width="lg"
        title={inspectJob ? (
          <span className="inline-flex flex-wrap items-center gap-2">
            <span>{formatJobLabel(inspectJob)}</span>
            <Badge size="sm" tone={JOB_TONES[inspectJob.status] ?? 'neutral'}>{JOB_STATUS_KEY[inspectJob.status] ? t(JOB_STATUS_KEY[inspectJob.status]!) : inspectJob.status}</Badge>
          </span>
        ) : ''}
        description={inspectJob ? (
          <span className="block space-y-0.5 font-mono text-[11px] tnum">
            <span className="block">{t('campaign.delivery.jobsDrawer.runAt', { time: formatDateTime(inspectJob.run_at) })}</span>
            {(inspectJob.started_at || inspectJob.finished_at) && (
              <span className="block">{t('campaign.delivery.jobsDrawer.executedWindow', { start: inspectJob.started_at ? formatDateTime(inspectJob.started_at, true) : '—', end: inspectJob.finished_at ? formatDateTime(inspectJob.finished_at, true) : '—' })}</span>
            )}
          </span>
        ) : undefined}
      >
        {inspectJob && (
          <div className="space-y-4">
            {inspectJob.last_error && <Alert tone="danger">{inspectJob.last_error}</Alert>}
            {jobTargetsQuery.isLoading ? (
              <div className="space-y-2.5"><Skeleton className="h-20 w-full rounded-lg" />{[0, 1, 2].map(i => <Skeleton key={i} className="h-12 w-full rounded-lg" />)}</div>
            ) : jobTargetsQuery.error ? (
              <LoadErrorAlert error={jobTargetsQuery.error} onRetry={() => void jobTargetsQuery.refetch()} />
            ) : jobTargetsQuery.data ? (
              <>
                <div className="space-y-3 rounded-lg border border-border bg-surface-muted/40 p-3.5">
                  {allocationMeta && (
                    <div className="space-y-1.5">
                      <Badge size="sm" tone={allocationMeta.tone}>{t(allocationMeta.label)}</Badge>
                      <p className="text-xs leading-relaxed text-ink-secondary">{t(allocationMeta.desc)}</p>
                    </div>
                  )}
                  <div className="grid grid-cols-3 gap-2 border-t border-border pt-2.5">
                    <div><div className="text-[11px] text-ink-muted">{t('campaign.delivery.jobsDrawer.metricBatchSize')}</div><div className="mt-0.5 font-mono text-sm font-semibold text-ink tnum">{jobTargetsQuery.data.batch_size}</div></div>
                    <div><div className="text-[11px] text-ink-muted">{t('campaign.delivery.jobsDrawer.metricRecipients')}</div><div className="mt-0.5 font-mono text-sm font-semibold text-ink tnum">{jobTargetsQuery.data.total}</div></div>
                    <div>
                      <div className="text-[11px] text-ink-muted">{t('campaign.delivery.jobsDrawer.metricOutcome')}</div>
                      <div className="mt-0.5 font-mono text-sm font-semibold tnum"><span className="text-ink">{inspectJob.sent_count}</span><span className="text-ink-muted"> / </span><span className={inspectJob.failed_count > 0 ? 'text-danger-ink' : 'text-ink-muted'}>{inspectJob.failed_count}</span></div>
                    </div>
                  </div>
                </div>
                {jobTargetsQuery.data.truncated && <Alert tone="warning">{t('campaign.delivery.jobsDrawer.truncated', { shown: jobTargetsQuery.data.targets.length, total: jobTargetsQuery.data.total })}</Alert>}
                {drawerTargets.length > 5 && <SearchInput value={drawerSearch} onChange={setDrawerSearch} placeholder={t('campaign.delivery.jobsDrawer.searchPlaceholder')} />}
                {filteredDrawerTargets.length === 0 ? (
                  <EmptyState title={drawerEmptyTitle} action={drawerSearch.trim() ? <Button size="xs" variant="secondary" onClick={() => setDrawerSearch('')}>{t('common.resetFilters')}</Button> : undefined} className="py-10" />
                ) : (
                  <div ref={containerRef} onScroll={virtualized ? onScroll : undefined} className={virtualized ? 'max-h-[60vh] overflow-y-auto overscroll-contain rounded-lg border border-border bg-surface' : 'rounded-lg border border-border bg-surface'}>
                    {topSpacerHeight > 0 && <div style={{ height: topSpacerHeight }} aria-hidden="true" />}
                    <div className="divide-y divide-border">
                      {(virtualized ? filteredDrawerTargets.slice(startIndex, endIndex) : filteredDrawerTargets).map((item, relIdx) => {
                        const idx = startIndex + relIdx;
                        const sm = recipientStatusMeta(item);
                        const metaLine = [item.smtp_account_name, item.sent_at ? formatDateTime(item.sent_at, true) : ''].filter(Boolean).join(' · ');
                        return (
                          <div key={`${item.target_id || item.email}-${idx}`} className="flex items-start justify-between gap-3 px-3.5 py-2.5">
                            <div className="min-w-0 flex-1">
                              <div className="flex items-center gap-2">
                                <span className="font-mono text-[11px] text-ink-muted tnum">#{idx + 1}</span>
                                <span className="truncate font-mono text-xs font-medium text-ink" title={item.email}>{item.email}</span>
                              </div>
                              {(item.display_name || item.org_path) && <div className="mt-0.5 truncate pl-6 text-[11px] text-ink-muted">{[item.display_name, item.org_path].filter(Boolean).join(' · ')}</div>}
                              {(item.log_status || item.send_status) === 'failed' && item.log_message && <div className="mt-1 pl-6 text-[11px] break-all text-danger-ink">{item.log_message}</div>}
                            </div>
                            <div className="flex shrink-0 flex-col items-end gap-1">
                              <Badge size="sm" tone={sm.tone}>{t(sm.labelKey)}</Badge>
                              {metaLine && <div className="font-mono text-[10px] text-ink-muted tnum">{metaLine}</div>}
                            </div>
                          </div>
                        );
                      })}
                    </div>
                    {bottomSpacerHeight > 0 && <div style={{ height: bottomSpacerHeight }} aria-hidden="true" />}
                  </div>
                )}
              </>
            ) : null}
          </div>
        )}
      </Sheet>
    </div>
  );
}
