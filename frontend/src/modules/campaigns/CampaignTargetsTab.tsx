import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { Activity, AlertCircle, Building2, Download, Plus, RotateCcw, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { batchRemoveCampaignTargets, batchResendCampaignTargets, listCampaignTargets, removeCampaignTarget, resendTargetEmail } from '@/api/campaigns';
import { getErrorMessage } from '@/api/client';
import type { CampaignFunnel, CampaignTarget, TargetStats } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, CopyButton, DataSurface, DataTable, EmptyState, Pagination, SearchInput, SelectionBar, useConfirm } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { exportSelectedCsv } from '@/lib/csv';
import { formatNumber, formatPercent } from '@/lib/format';
import { useAppMutation } from '@/lib/useAppMutation';
import { useTableState } from '@/lib/useTableState';
import { useUrlSearchParam } from '@/lib/useUrlSearchState';
import { CampaignAddTargetsModal } from './CampaignAddTargetsModal';
import { MonoTimeCell } from './campaignUi';
import { sendStatusKey, sendStatusTone } from './statusMeta';

const EMPTY_TARGETS: CampaignTarget[] = [];
const targetRowKey = (r: CampaignTarget) => r.id;
const toTargetStats = (r: CampaignTarget): TargetStats => ({
  target_id: r.id,
  email: r.email,
  display_name: r.display_name,
  company: '',
  department: r.org_path_snapshot,
  email_sent: r.send_status === 'sent' ? 1 : 0,
  email_opened: 0,
  link_clicked: 0,
  qr_scanned: 0,
  fields_touched: 0,
  dwell_ms: (r as CampaignTarget & { dwell_ms?: number }).dwell_ms ?? 0,
  page_link_clicked: 0,
  file_downloaded: 0,
  form_submitted: 0,
  opened_at: null,
  clicked_at: null,
  downloaded_at: null,
  submitted_at: null,
});

export function CampaignTargetsTab({
  campaignId, campaignStatus, isArchived, funnel, onInspectTarget,
}: {
  campaignId: string; campaignStatus: string; isArchived: boolean; funnel?: CampaignFunnel; onInspectTarget?: (target: TargetStats) => void;
}) {
  const { t } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const isLocked = isArchived || campaignStatus === 'completed' || campaignStatus === 'cancelled';
  const canInspectTarget = Boolean(onInspectTarget) && !isArchived;

  const [status, setStatus] = useUrlSearchParam('ts');
  const tbl = useTableState('campaign-targets', 20, { resetKey: status });
  const [batchResending, setBatchResending] = useState(false);
  const [addTargetsOpen, setAddTargetsOpen] = useState(false);

  const targetsQuery = useQuery({
    queryKey: queryKeys.campaigns.targets(campaignId, tbl.page, tbl.pageSize, tbl.debouncedSearch, status),
    queryFn: () => listCampaignTargets(campaignId, tbl.page, tbl.pageSize, tbl.debouncedSearch, status),
    enabled: Boolean(campaignId),
    placeholderData: prev => prev,
  });

  const inv = [queryKeys.campaigns.detail(campaignId)] as const;
  const resendMutation = useAppMutation({ mutationFn: (targetId: string) => resendTargetEmail(campaignId, targetId), successToast: t('campaign.detail.resentToast'), errorFallback: t('common.opFailed'), invalidate: inv });
  const removeTargetMutation = useAppMutation({ mutationFn: (targetId: string) => removeCampaignTarget(campaignId, targetId), successToast: t('common.deleted'), errorFallback: t('common.opFailed'), invalidate: inv });
  const batchRemoveMutation = useAppMutation({
    mutationFn: (ids: string[]) => batchRemoveCampaignTargets(campaignId, ids),
    successToast: res => t('campaign.detail.removedTargetsToast', { count: res.removed }), errorFallback: t('common.opFailed'),
    invalidate: inv, onSuccess: () => tbl.setSelectedIds([]),
  });

  const { mutate: resendMutate } = resendMutation;
  const pendingResendId = resendMutation.isPending ? resendMutation.variables : undefined;
  const { mutate: removeTargetMutate } = removeTargetMutation;
  const pendingRemoveTargetId = removeTargetMutation.isPending ? removeTargetMutation.variables : undefined;

  const handleExportSelected = () => {
    exportSelectedCsv(
      tbl.selectedIds, targetsQuery.data?.data ?? [], r => r.id, `campaign_${campaignId}_targets_selected.csv`,
      [t('campaign.detail.targets.col.email'), t('audience.people.nameLabel'), t('audience.people.col.org'), t('campaign.detail.targets.col.sendStatus'), t('campaign.detail.targets.col.error')],
      r => [r.email, r.display_name || '', r.org_path_snapshot || '', t(sendStatusKey(r.send_status)), r.send_error || ''],
    );
  };

  const handleBatchResend = async () => {
    if (!tbl.selectedIds.length || batchResending) return;
    if (!(await confirm({ title: t('campaign.detail.targets.resendConfirmTitle'), description: t('campaign.targets.batchResend', { count: tbl.selectedIds.length }), confirmLabel: t('campaign.detail.targets.resend') }))) return;
    setBatchResending(true);
    try {
      const res = await batchResendCampaignTargets(campaignId, tbl.selectedIds);
      const okCount = res.succeeded?.length ?? 0;
      const failCount = res.failed?.length ?? 0;
      if (failCount === 0) toast.success(t('campaign.targets.batchResendDone'));
      else toast.info(t('common.batchPartialDetail', { succeeded: okCount, failed: failCount, reason: res.failed[0]?.error || t('common.opFailed') }));
      tbl.setSelectedIds([]);
      void qc.invalidateQueries({ queryKey: queryKeys.campaigns.detail(campaignId) });
    } catch (err) {
      toast.error(getErrorMessage(err, t('common.opFailed')));
    } finally { setBatchResending(false); }
  };

  const handleBatchRemove = async () => {
    if (!tbl.selectedIds.length) return;
    if (await confirm({ title: t('common.batchDeleteConfirmTitle', { count: tbl.selectedIds.length }), description: t('common.batchDeleteConfirmDesc'), confirmLabel: t('common.delete'), danger: true })) {
      batchRemoveMutation.mutate(tbl.selectedIds);
    }
  };

  const columns = useMemo<ColumnDef<CampaignTarget, unknown>[]>(
    () => [
      {
        accessorKey: 'email',
        header: t('campaign.detail.targets.col.target'),
        cell: ({ row: { original: r } }) => (
          <div className="group/email min-w-0">
            <div className="flex items-center gap-1">
              <span className="truncate font-mono text-xs font-medium text-ink" title={r.email}>{r.email}</span>
              <CopyButton
                text={r.email}
                tooltip={t('common.copyAddress')}
                stopPropagation
                className="h-5 w-5 shrink-0 opacity-0 transition-opacity group-hover/email:opacity-100 focus-visible:opacity-100"
              />
            </div>
            {r.display_name && <div className="truncate text-[11px] text-ink-secondary">{r.display_name}</div>}
          </div>
        ),
      },
      {
        accessorKey: 'org_path_snapshot',
        header: t('audience.people.col.org'),
        cell: ({ row: { original: r } }) =>
          r.org_path_snapshot ? (
            <div className="inline-flex max-w-[260px] items-center gap-1.5 text-xs text-ink-secondary" title={r.org_path_snapshot}>
              <Building2 className="h-3.5 w-3.5 shrink-0 text-ink-muted" aria-hidden />
              <span className="truncate">{r.org_path_snapshot}</span>
            </div>
          ) : (
            <span className="text-xs text-ink-muted">—</span>
          ),
      },
      {
        accessorKey: 'send_status',
        header: t('campaign.detail.targets.col.sendStatus'),
        cell: ({ row: { original: r } }) => (
          <div className="min-w-0 space-y-1">
            <Badge size="sm" tone={sendStatusTone(r.send_status)} dot>
              {t(sendStatusKey(r.send_status))}
            </Badge>
            {r.send_error && (
              <div className="flex max-w-xs items-center gap-1 text-[11px] text-danger-ink" title={r.send_error}>
                <AlertCircle className="h-3 w-3 shrink-0" aria-hidden />
                <span className="truncate">{r.send_error}</span>
              </div>
            )}
          </div>
        ),
      },
      {
        accessorKey: 'last_sent_at',
        header: t('campaign.detail.targets.col.sentAt'),
        cell: ({ row: { original: r } }) => {
          const ts = r.last_sent_at || r.first_sent_at;
          return ts ? <MonoTimeCell value={ts} /> : <span className="font-mono text-xs text-ink-muted">—</span>;
        },
      },
      {
        id: 'actions', header: t('common.actions'), enableSorting: false,
        cell: ({ row: { original: r } }) => (
          <div className="flex items-center justify-end gap-1" onClick={e => e.stopPropagation()}>
            {canInspectTarget && onInspectTarget && (
              <Button size="iconSm" variant="ghost" title={t('campaign.detail.timeline.inspectBtn')} aria-label={t('campaign.detail.timeline.inspectBtn')} onClick={() => onInspectTarget(toTargetStats(r))}>
                <Activity className="h-3.5 w-3.5" />
              </Button>
            )}
            {!isLocked && (
              <>
                <Button size="iconSm" variant="ghost" loading={pendingResendId === r.id} title={t('campaign.detail.targets.resend')} aria-label={t('campaign.detail.targets.resend')} onClick={() => void confirm({ title: t('campaign.detail.targets.resendConfirmTitle'), description: t('campaign.detail.targets.resendConfirmDesc', { email: r.email }), confirmLabel: t('campaign.detail.targets.resend') }).then(ok => { if (ok) resendMutate(r.id); })}>
                  <RotateCcw className="h-3.5 w-3.5" />
                </Button>
                <Button size="iconSm" variant="ghost" loading={pendingRemoveTargetId === r.id} title={t('campaign.detail.targets.remove')} aria-label={t('campaign.detail.targets.remove')} onClick={() => void confirm({ title: t('common.confirmDeleteTitle'), description: t('campaign.detail.targets.removeConfirm', { email: r.email }), confirmLabel: t('common.delete'), danger: true }).then(ok => { if (ok) removeTargetMutate(r.id); })}>
                  <Trash2 className="h-3.5 w-3.5 text-danger" />
                </Button>
              </>
            )}
          </div>
        ),
      },
    ],
    [canInspectTarget, confirm, isLocked, onInspectTarget, pendingRemoveTargetId, pendingResendId, removeTargetMutate, resendMutate, t],
  );

  const selectStatusFilter = (next: string) => { setStatus(next); tbl.setPage(1); };
  const targetRows = targetsQuery.data?.data ?? EMPTY_TARGETS;
  const hasFilter = Boolean(tbl.search.trim() || status);
  const filteredEmpty = hasFilter && !targetsQuery.isLoading && targetRows.length === 0;
  const resetFilters = () => { tbl.setSearch(''); setStatus(''); tbl.setPage(1); };
  const openTimeline = canInspectTarget && onInspectTarget ? (r: CampaignTarget) => onInspectTarget(toTargetStats(r)) : undefined;

  const statusTabs = [
    { value: '', label: t('common.all'), count: funnel?.target_total ?? targetsQuery.data?.total },
    { value: 'pending', label: t('campaign.detail.targets.pending'), count: funnel?.pending },
    { value: 'claimed', label: t('campaign.sendStatus.claimed'), count: undefined as number | undefined },
    {
      value: 'sent',
      label: t('campaign.detail.funnel.sent'),
      count: funnel?.sent,
      extra: funnel && funnel.target_total > 0 && funnel.sent > 0 ? formatPercent(funnel.sent, funnel.target_total) : undefined,
    },
    { value: 'failed', label: t('campaign.detail.targets.failed'), count: funnel?.failed, danger: Boolean(funnel && funnel.failed > 0) },
  ];

  return (
    <div>
      <DataSurface
        className="border-border-strong/75"
        footer={<Pagination page={tbl.page} pageSize={tbl.pageSize} total={targetsQuery.data?.total ?? 0} onPageChange={tbl.setPage} onPageSizeChange={tbl.setPageSize} />}
      >
        {/* Single-row integrated toolbar: flush underline status tabs + right search & add action */}
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-border/80 bg-surface px-4">
          <div className="-mb-px flex flex-wrap items-center gap-5" role="radiogroup" aria-label={t('campaign.detail.targets.col.sendStatus')}>
            {statusTabs.map((tab, idx) => {
              const active = status === tab.value;
              return (
                <button
                  key={tab.value || 'all'}
                  type="button"
                  role="radio"
                  aria-checked={active}
                  tabIndex={active ? 0 : -1}
                  onClick={() => selectStatusFilter(tab.value)}
                  onKeyDown={e => {
                    const nextIdx =
                      e.key === 'ArrowRight' || e.key === 'ArrowDown' ? (idx + 1) % statusTabs.length
                      : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? (idx - 1 + statusTabs.length) % statusTabs.length
                      : e.key === 'Home' ? 0
                      : e.key === 'End' ? statusTabs.length - 1 : null;
                    if (nextIdx === null) return;
                    e.preventDefault();
                    selectStatusFilter(statusTabs[nextIdx]!.value);
                    e.currentTarget.parentElement?.querySelectorAll<HTMLButtonElement>('[role="radio"]')?.[nextIdx]?.focus();
                  }}
                  className={cn(
                    'relative inline-flex items-center gap-1.5 border-b-2 py-3 text-[13px] whitespace-nowrap transition-colors focus-visible:outline-none',
                    active ? 'border-brand font-semibold text-ink' : 'border-transparent font-medium text-ink-secondary hover:text-ink',
                  )}
                >
                  <span>{tab.label}</span>
                  {tab.count !== undefined && (
                    <span
                      aria-hidden
                      className={cn(
                        'font-mono text-xs font-medium tnum',
                        tab.danger ? 'font-semibold text-danger-ink' : active ? 'text-brand-ink' : 'text-ink-muted',
                      )}
                    >
                      {formatNumber(tab.count)}
                    </span>
                  )}
                  {tab.extra && (
                    <span aria-hidden className="hidden rounded bg-success-soft/70 px-1.5 py-0.5 font-mono text-[10px] font-medium text-success-ink tnum sm:inline-block">
                      {tab.extra}
                    </span>
                  )}
                </button>
              );
            })}
          </div>

          <div className="flex w-full flex-wrap items-center gap-2 py-2 sm:w-auto">
            <SearchInput value={tbl.search} onChange={tbl.setSearchReset} placeholder={t('campaign.detail.targets.searchPlaceholder')} className="w-full sm:w-56" />
            {hasFilter && !filteredEmpty && <Button size="sm" variant="ghost" onClick={resetFilters}>{t('common.resetFilters')}</Button>}
            {!isLocked && (
              <Button size="sm" variant={funnel && funnel.target_total === 0 ? 'primary' : 'soft'} onClick={() => setAddTargetsOpen(true)}>
                <Plus className="h-3.5 w-3.5" />{t('campaign.detail.targets.add')}
              </Button>
            )}
          </div>
        </div>

        <SelectionBar count={tbl.selectedIds.length} onClear={() => tbl.setSelectedIds([])}>
          <Button size="xs" variant="secondary" onClick={handleExportSelected}><Download className="h-3 w-3" />{t('common.exportSelectedCsv')}</Button>
          {!isLocked && (
            <>
              <Button size="xs" variant="soft" loading={batchResending} onClick={() => void handleBatchResend()}><RotateCcw className="h-3 w-3" />{t('campaign.targets.batchResend', { count: tbl.selectedIds.length })}</Button>
              <Button size="xs" variant="dangerOutline" loading={batchRemoveMutation.isPending} onClick={() => void handleBatchRemove()}><Trash2 className="h-3 w-3" />{t('campaign.detail.targets.removeSelected', { count: tbl.selectedIds.length })}</Button>
            </>
          )}
        </SelectionBar>
        <DataTable
          selectable selectedIds={tbl.selectedIds} onSelectionChange={tbl.setSelectedIds}
          data={targetRows} rowKey={targetRowKey}
          loading={targetsQuery.isLoading} fetching={targetsQuery.isFetching} error={targetsQuery.error} onRetry={() => void targetsQuery.refetch()}
          onRowClick={openTimeline}
          emptyState={
            <EmptyState
              title={hasFilter ? t('common.noResults') : t('campaign.detail.targets.empty')}
              action={hasFilter ? <Button size="sm" variant="secondary" onClick={resetFilters}>{t('common.resetFilters')}</Button> : undefined}
              className="py-10"
            />
          }
          columns={columns}
        />
      </DataSurface>
      <CampaignAddTargetsModal campaignId={campaignId} open={addTargetsOpen} onOpenChange={setAddTargetsOpen} />
    </div>
  );
}
