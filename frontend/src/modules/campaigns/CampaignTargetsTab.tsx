import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { Activity, Download, Plus, RotateCcw, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { batchRemoveCampaignTargets, batchResendCampaignTargets, listCampaignTargets, removeCampaignTarget, resendTargetEmail } from '@/api/campaigns';
import { getErrorMessage } from '@/api/client';
import type { CampaignFunnel, CampaignTarget, TargetStats } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, DataSurface, DataTable, EmptyState, Pagination, SearchInput, Segmented, SelectionBar, useConfirm } from '@/design-system';
import { useT } from '@/i18n';
import { exportSelectedCsv } from '@/lib/csv';
import { formatPercent } from '@/lib/format';
import { useAppMutation } from '@/lib/useAppMutation';
import { useTableState } from '@/lib/useTableState';
import { useUrlSearchParam } from '@/lib/useUrlSearchState';
import { CampaignAddTargetsModal } from './CampaignAddTargetsModal';
import { TargetCell } from './campaignUi';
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
      { accessorKey: 'email', header: t('campaign.detail.targets.col.email'), cell: ({ row: { original: r } }) => <TargetCell email={r.email} sub={`${r.display_name || '—'}${r.org_path_snapshot ? ` · ${r.org_path_snapshot}` : ''}`} /> },
      { accessorKey: 'send_status', header: t('campaign.detail.targets.col.sendStatus'), cell: ({ row: { original: r } }) => <Badge size="sm" tone={sendStatusTone(r.send_status)}>{t(sendStatusKey(r.send_status))}</Badge> },
      { accessorKey: 'send_error', header: t('campaign.detail.targets.col.error'), cell: ({ row: { original: r } }) => r.send_error ? <span className="inline-block max-w-xs truncate text-xs text-danger-ink" title={r.send_error}>{r.send_error}</span> : <span className="text-xs text-ink-muted">—</span> },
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

  const selectStatusFilter = (next: string) => { setStatus(status === next && next !== '' ? '' : next); tbl.setPage(1); };
  const targetRows = targetsQuery.data?.data ?? EMPTY_TARGETS;
  const hasFilter = Boolean(tbl.search.trim() || status);
  const filteredEmpty = hasFilter && !targetsQuery.isLoading && targetRows.length === 0;
  const resetFilters = () => { tbl.setSearch(''); setStatus(''); tbl.setPage(1); };
  const openTimeline = canInspectTarget && onInspectTarget ? (r: CampaignTarget) => onInspectTarget(toTargetStats(r)) : undefined;
  const idleDefault = 'border-border bg-surface hover:border-border-strong hover:bg-surface-hover/40';
  const kpiCards = funnel
    ? [
        { k: '', label: t('campaign.detail.funnel.total'), val: funnel.target_total, activeCls: 'border-brand/60 bg-brand-soft/30 ring-1 ring-brand/20', idleCls: idleDefault, dotCls: 'bg-ink-muted/40' },
        { k: 'pending', label: t('campaign.detail.targets.pending'), val: funnel.pending, activeCls: 'border-info-border bg-info-soft/45 ring-1 ring-info/25', idleCls: idleDefault, dotCls: 'bg-info' },
        { k: 'sent', label: t('campaign.detail.funnel.sent'), val: funnel.sent, extra: formatPercent(funnel.sent, funnel.target_total), activeCls: 'border-success-border bg-success-soft/45 ring-1 ring-success/25', idleCls: idleDefault, dotCls: 'bg-success' },
        { k: 'failed', label: t('campaign.detail.targets.failed'), val: funnel.failed, activeCls: 'border-danger-border bg-danger-soft/45 ring-1 ring-danger/25', idleCls: funnel.failed > 0 ? 'border-danger-border/60 bg-danger-soft/15 hover:border-danger-border' : idleDefault, valCls: funnel.failed > 0 ? 'text-danger-ink' : 'text-ink', dotCls: funnel.failed > 0 ? 'bg-danger' : 'bg-ink-muted/30' },
      ]
    : null;

  return (
    <div className="space-y-4">
      {kpiCards && (
        <div className="grid grid-cols-2 gap-2.5 @2xl/page:grid-cols-4">
          {kpiCards.map(c => (
            <button key={c.k || 'all'} type="button" aria-pressed={status === c.k} onClick={() => selectStatusFilter(c.k)} className={`group flex items-center justify-between rounded-xl border px-3.5 py-2.5 text-left transition-[border-color,background-color,box-shadow] duration-150 ${status === c.k ? c.activeCls : c.idleCls}`}>
              <div>
                <div className="text-[11px] font-medium text-ink-muted">{c.label}</div>
                <div className="mt-0.5 flex items-baseline gap-1.5">
                  <span className={`text-lg font-semibold tnum ${c.valCls ?? 'text-ink'}`}>{c.val.toLocaleString()}</span>
                  {c.extra && <span className="text-[11px] text-ink-muted tnum">{c.extra}</span>}
                </div>
              </div>
              <span className={`h-2 w-2 rounded-full ${c.dotCls}`} aria-hidden />
            </button>
          ))}
        </div>
      )}
      <DataSurface
        toolbar={
          <>
            <div className="flex w-full min-w-0 max-w-full flex-wrap items-center gap-2 sm:w-auto">
              <SearchInput value={tbl.search} onChange={tbl.setSearchReset} placeholder={t('campaign.detail.targets.searchPlaceholder')} className="w-full sm:w-56" />
              <Segmented<string>
                size="sm" value={status} onChange={v => { setStatus(v); tbl.setPage(1); }}
                options={[
                  { value: '', label: t('common.all') }, { value: 'pending', label: t('campaign.detail.targets.pending') },
                  { value: 'claimed', label: t('campaign.sendStatus.claimed') }, { value: 'sent', label: t('campaign.detail.funnel.sent') },
                  { value: 'failed', label: t('campaign.detail.targets.failed') },
                ]}
              />
              {hasFilter && !filteredEmpty && <Button size="sm" variant="ghost" onClick={resetFilters}>{t('common.resetFilters')}</Button>}
            </div>
            {!isLocked && <Button size="sm" variant="soft" onClick={() => setAddTargetsOpen(true)}><Plus className="h-3.5 w-3.5" />{t('campaign.detail.targets.add')}</Button>}
          </>
        }
        footer={<Pagination page={tbl.page} pageSize={tbl.pageSize} total={targetsQuery.data?.total ?? 0} onPageChange={tbl.setPage} onPageSizeChange={tbl.setPageSize} />}
      >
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
