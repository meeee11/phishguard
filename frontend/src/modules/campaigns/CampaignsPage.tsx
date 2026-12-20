import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef, SortingState } from '@tanstack/react-table';
import {
  Activity, Archive, ArchiveRestore, ArrowUpRight, BarChart3, Building2, Clock, Copy,
  Download, LayoutGrid, List, Package, Pause, Play, Plus, Radio, Send, Trash2, Users,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  archiveCampaign, batchDeleteCampaigns, cloneCampaign, deleteCampaign, downloadCampaignArchiveZip,
  downloadCampaignBundle, getCampaignDeletionImpact, listCampaigns, restoreCampaign, setCampaignLifecycle,
} from '@/api/campaigns';
import { getErrorMessage } from '@/api/client';
import { getDashboardSummary } from '@/api/dashboard';
import type { Campaign, PaginatedResponse } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { prefetchRoute } from '@/app/routeLoaders';
import {
  ActionMenu, Badge, Button, Checkbox, DataSurface, DataTable, EmptyState, PageContainer, PageHeader,
  Pagination, SearchInput, Segmented, SelectionBar, Skeleton, StatCard, Tooltip, useConfirm,
} from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { downloadCsv } from '@/lib/csv';
import { formatBytes, formatDateTime, formatNumber, formatPercent } from '@/lib/format';
import { useLiveInvalidation } from '@/lib/sse';
import { useBatchAction } from '@/lib/useBatchAction';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { usePageSize } from '@/lib/usePageSize';
import { useUrlPageParam, useUrlSearchParam } from '@/lib/useUrlSearchState';
import { confirmArchiveAction, confirmDeleteWithImpact, confirmStartCampaign, pctInt, runBlobDownload, useCampaignAction } from './campaignHelpers';
import { CampaignStatusBadge, LoadErrorAlert, MonoTimeCell, StackedBar } from './campaignUi';
import { campaignStatusKey } from './statusMeta';

const CampaignBundleImportModal = lazy(() => import('./CampaignBundleImportModal').then(m => ({ default: m.CampaignBundleImportModal })));
const CampaignCompareModal = lazy(() => import('./CampaignCompareModal').then(m => ({ default: m.CampaignCompareModal })));
const CampaignWizardModal = lazy(() => import('./CampaignWizardModal').then(m => ({ default: m.CampaignWizardModal })));

type StatusFilter = '' | 'draft' | 'scheduled' | 'running' | 'paused' | 'completed' | 'cancelled' | 'archived';
type ViewMode = 'table' | 'cards';

const VIEW_STORAGE_KEY = 'fishtool:v3:campaigns-view';
const VALID_STATUSES = new Set(['draft', 'scheduled', 'running', 'paused', 'completed', 'cancelled', 'archived']);
const NEXT_STATUS_MAP = { start: 'running', pause: 'paused', complete: 'completed', cancel: 'cancelled' } as const;
const ACCENT_MAP: Record<string, string> = { running: 'bg-success', scheduled: 'bg-warning', paused: 'bg-warning', completed: 'bg-brand', cancelled: 'bg-danger/70' };
const readInitialView = (): ViewMode => { try { const s = window.localStorage.getItem(VIEW_STORAGE_KEY); return s === 'cards' || s === 'table' ? s : 'table'; } catch { return 'table'; } };

export function CampaignsPage() {
  const { t } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const [searchParams, setSearchParams] = useSearchParams();

  const [page, setPage] = useUrlPageParam('page');
  const [pageSize, setPageSize] = usePageSize('campaigns', 20);
  const [urlQ, setUrlQ] = useUrlSearchParam('q');
  const [rawStatus, setRawStatus] = useUrlSearchParam('status');
  const status = (VALID_STATUSES.has(rawStatus) ? rawStatus : '') as StatusFilter;
  const [viewMode, setViewMode] = useState<ViewMode>(readInitialView);
  const [searchInput, setSearchInput] = useState(urlQ);
  const debouncedSearch = useDebouncedValue(searchInput, 280);
  const [sorting, setSorting] = useState<SortingState>([]);
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [compareOpen, setCompareOpen] = useState(false);
  const [wizardOpen, setWizardOpen] = useState(searchParams.get('new') === '1');
  const [bundleImportOpen, setBundleImportOpen] = useState(searchParams.get('importBundle') === '1');

  const lastCommittedQRef = useRef(urlQ);
  const prevDebouncedQRef = useRef(debouncedSearch);
  useEffect(() => {
    if (urlQ !== lastCommittedQRef.current) {
      lastCommittedQRef.current = urlQ;
      setSearchInput(urlQ);
    }
  }, [urlQ]);
  useEffect(() => {
    if (debouncedSearch === prevDebouncedQRef.current) return;
    prevDebouncedQRef.current = debouncedSearch;
    if (debouncedSearch !== lastCommittedQRef.current) {
      lastCommittedQRef.current = debouncedSearch;
      setUrlQ(debouncedSearch);
    }
  }, [debouncedSearch, setUrlQ]);
  useEffect(() => {
    const wantsNew = searchParams.get('new') === '1';
    const wantsImport = searchParams.get('importBundle') === '1';
    if (wantsNew || wantsImport) {
      if (wantsNew) setWizardOpen(true);
      if (wantsImport) setBundleImportOpen(true);
      const next = new URLSearchParams(searchParams);
      next.delete('new');
      next.delete('importBundle');
      setSearchParams(next, { replace: true });
    }
  }, [searchParams, setSearchParams]);

  const sortBy = sorting[0]?.id ?? '';
  const sortDir: 'asc' | 'desc' | '' = sorting[0] ? (sorting[0].desc ? 'desc' : 'asc') : '';
  useEffect(() => { setSelectedIds(prev => (prev.length === 0 ? prev : [])); }, [page, pageSize, debouncedSearch, status, sortBy, sortDir]);

  const handleViewChange = (next: ViewMode) => { setViewMode(next); try { window.localStorage.setItem(VIEW_STORAGE_KEY, next); } catch { /* ignore */ } };

  const summaryQuery = useQuery({ queryKey: queryKeys.dashboard.summary, queryFn: getDashboardSummary });
  const listQuery = useQuery({
    queryKey: queryKeys.campaigns.list(page, pageSize, debouncedSearch, status, sortBy, sortDir),
    queryFn: () => listCampaigns(page, pageSize, debouncedSearch, status, sortBy, sortDir),
    placeholderData: prev => prev,
  });

  useLiveInvalidation({
    topics: ['dashboard'], debounceMs: 800,
    refresh: events => {
      if (!events?.length || events.some(e => e.type.startsWith('campaign.'))) {
        void qc.invalidateQueries({ queryKey: queryKeys.campaigns.listAll });
        void qc.invalidateQueries({ queryKey: queryKeys.dashboard.summary });
      }
    },
  });

  const lifecycleMutation = useMutation({
    mutationFn: ({ id, action }: { id: string; action: keyof typeof NEXT_STATUS_MAP }) => setCampaignLifecycle(id, action),
    onMutate: async ({ id, action }) => {
      await qc.cancelQueries({ queryKey: queryKeys.campaigns.listAll });
      const prevLists = qc.getQueriesData<PaginatedResponse<Campaign>>({ queryKey: queryKeys.campaigns.listAll });
      const nextStatus = NEXT_STATUS_MAP[action];
      qc.setQueriesData<PaginatedResponse<Campaign>>({ queryKey: queryKeys.campaigns.listAll }, old =>
        old && Array.isArray(old.data) ? { ...old, data: old.data.map(item => (item.id === id ? { ...item, status: nextStatus } : item)) } : old,
      );
      return { prevLists };
    },
    onSuccess: () => toast.success(t('common.opSuccess')),
    onError: (err, _v, ctx) => { for (const [k, d] of ctx?.prevLists ?? []) qc.setQueryData(k, d); toast.error(getErrorMessage(err, t('common.opFailed'))); },
    onSettled: () => { void qc.invalidateQueries({ queryKey: queryKeys.campaigns.all }); void qc.invalidateQueries({ queryKey: queryKeys.dashboard.all }); },
  });

  const invBoth = [queryKeys.campaigns.all, queryKeys.dashboard.all] as const;
  const cloneMutation = useCampaignAction((id: string) => cloneCampaign(id), { toastMsg: t('common.created'), invalidate: [queryKeys.campaigns.all], onSuccess: c => void navigate(`/campaigns/${c.id}`) });
  const deleteMutation = useCampaignAction((id: string) => deleteCampaign(id), { toastMsg: t('common.deleted'), invalidate: invBoth });
  const archiveMutation = useCampaignAction((id: string) => archiveCampaign(id), { toastMsg: t('campaign.detail.archivedToast'), invalidate: invBoth });
  const restoreMutation = useCampaignAction((id: string) => restoreCampaign(id), { toastMsg: t('campaign.detail.restoredToast'), invalidate: invBoth });
  const batchDelete = useBatchAction({
    execute: batchDeleteCampaigns,
    onDone: () => { setSelectedIds([]); void qc.invalidateQueries({ queryKey: queryKeys.campaigns.all }); void qc.invalidateQueries({ queryKey: queryKeys.dashboard.all }); },
  });

  const { mutate: lifecycleMutate } = lifecycleMutation;
  const { mutate: cloneMutate } = cloneMutation;
  const { mutate: deleteMutate } = deleteMutation;
  const { mutate: archiveMutate } = archiveMutation;
  const { mutate: restoreMutate } = restoreMutation;

  const handleStartConfirm = useCallback(async (c: Campaign) => { if (await confirmStartCampaign(c.name, c.status, confirm, t)) lifecycleMutate({ id: c.id, action: 'start' }); }, [confirm, lifecycleMutate, t]);
  const handleArchive = useCallback(async (c: Campaign) => { if (await confirmArchiveAction('archive', c.name, confirm, t)) archiveMutate(c.id); }, [archiveMutate, confirm, t]);
  const handleRestore = useCallback(async (c: Campaign) => { if (await confirmArchiveAction('restore', c.name, confirm, t)) restoreMutate(c.id); }, [confirm, restoreMutate, t]);
  const handleDelete = useCallback(async (c: Campaign) => { if (await confirmDeleteWithImpact(c.name, () => getCampaignDeletionImpact(c.id), confirm, t)) deleteMutate(c.id); }, [confirm, deleteMutate, t]);

  const buildRowMenuItems = useCallback(
    (c: Campaign) => [
      { label: t('common.viewDetails'), onSelect: () => { void navigate(`/campaigns/${c.id}`); } },
      ...(!c.archived_at && c.status !== 'draft' ? [{ label: t('warRoom.openBtn'), icon: <Radio className="h-3.5 w-3.5 text-brand" />, onSelect: () => { void navigate(`/campaigns/${c.id}/war-room`); } }] : []),
      { label: t('campaign.action.clone'), icon: <Copy className="h-3.5 w-3.5" />, onSelect: () => cloneMutate(c.id) },
      ...(!c.archived_at && (c.email_template_id || c.site_service_id) ? [{
        label: t('campaign.bundle.exportAction'),
        icon: <Package className="h-3.5 w-3.5" />,
        onSelect: () => {
          void runBlobDownload(() => downloadCampaignBundle(c.id), {
            loadingMsg: t('campaign.bundle.exporting'),
            successMsg: t('campaign.bundle.exportedToast'),
            errorMsg: t('campaign.bundle.exportFailed'),
          });
        },
      }] : []),
      ...((c.status === 'completed' || c.status === 'cancelled') && !c.archived_at ? [{ label: t('campaign.action.archive'), icon: <Archive className="h-3.5 w-3.5" />, separatorBefore: true, onSelect: () => { void handleArchive(c); } }] : []),
      ...(c.archived_at ? [
        { label: t('campaign.action.downloadArchive'), icon: <Download className="h-3.5 w-3.5" />, separatorBefore: true, onSelect: () => { void runBlobDownload(() => downloadCampaignArchiveZip(c.id)); } },
        { label: t('campaign.action.restore'), icon: <ArchiveRestore className="h-3.5 w-3.5" />, onSelect: () => { void handleRestore(c); } },
      ] : []),
      { label: t('common.delete'), icon: <Trash2 className="h-3.5 w-3.5" />, tone: 'danger' as const, disabled: c.status === 'running', separatorBefore: true, onSelect: () => { void handleDelete(c); } },
    ],
    [cloneMutate, handleArchive, handleDelete, handleRestore, navigate, t],
  );

  const columns = useMemo<ColumnDef<Campaign, unknown>[]>(
    () => [
      {
        accessorKey: 'name', header: t('campaign.col.name'),
        cell: ({ row: { original: c } }) => (
          <div className="max-w-[220px] min-w-0 2xl:max-w-[300px]">
            <div className="flex items-center gap-1.5">
              <span className="truncate font-medium text-ink" title={c.name}>{c.name}</span>
              {c.archived_at ? <Badge size="sm" tone="neutral" className="shrink-0"><Archive className="h-3 w-3" />{c.archive_size ? `${t('campaign.status.archived')} · ${formatBytes(c.archive_size)}` : t('campaign.status.archived')}</Badge> : null}
            </div>
            {c.org_name && <div className="mt-0.5 inline-flex max-w-full items-center gap-1 text-xs text-ink-muted"><Building2 className="h-3 w-3 shrink-0 opacity-70" /><span className="truncate">{c.org_name}</span></div>}
          </div>
        ),
      },
      { accessorKey: 'status', header: t('campaign.col.status'), cell: ({ row }) => <div className="whitespace-nowrap"><CampaignStatusBadge status={row.original.status} size="sm" /></div> },
      { accessorKey: 'target_count', header: t('campaign.col.targets'), meta: { align: 'right' }, cell: ({ row }) => <span className="font-mono text-xs whitespace-nowrap text-ink-secondary tnum">{formatNumber(row.original.target_count ?? 0)}</span> },
      {
        id: 'funnel', header: t('campaign.col.funnel'), enableSorting: false,
        cell: ({ row: { original: c } }) => {
          const [tot, sent, opened, clicked, submitted] = [c.target_count ?? 0, c.sent_count ?? 0, c.opened_count ?? 0, c.clicked_count ?? 0, c.submitted_count ?? 0];
          if (tot === 0 && sent === 0) return <span className="text-xs text-ink-muted">—</span>;
          const base = Math.max(tot, sent, 1);
          return (
            <Tooltip content={t('campaign.list.funnelLegend')} side="top">
              <div className="w-[116px] space-y-1.5">
                <div className="flex items-center gap-0.5 font-mono text-[11px] whitespace-nowrap text-ink-secondary tnum">
                  <span>{sent}</span><span className="text-ink-muted">/</span><span className={opened > 0 ? 'text-info-ink' : ''}>{opened}</span><span className="text-ink-muted">/</span>
                  <span className={clicked > 0 ? 'font-medium text-warning-ink' : ''}>{clicked}</span><span className="text-ink-muted">/</span><span className={submitted > 0 ? 'font-semibold text-risk-ink' : ''}>{submitted}</span>
                </div>
                <StackedBar layers={[{ pct: pctInt(sent, base), cls: 'bg-brand/30' }, { pct: pctInt(opened, base), cls: 'bg-info/60' }, { pct: pctInt(clicked, base), cls: 'bg-warning' }, { pct: pctInt(submitted, base), cls: 'bg-risk' }]} />
              </div>
            </Tooltip>
          );
        },
      },
      {
        id: 'click_rate', header: t('campaign.col.clickRate'), enableSorting: false, meta: { align: 'right' },
        cell: ({ row: { original: c } }) => {
          const [sent, clicked, submitted] = [c.sent_count ?? 0, c.clicked_count ?? 0, c.submitted_count ?? 0];
          if (sent === 0) return <span className="font-mono text-xs text-ink-muted">—</span>;
          return (
            <div className="inline-flex flex-col items-end gap-0.5 whitespace-nowrap">
              <span className={cn('font-mono text-xs tnum', clicked > 0 ? 'font-medium text-warning-ink' : 'text-ink-muted')}>{formatPercent(clicked, sent)}</span>
              {submitted > 0 && <span className="font-mono text-[10px] font-semibold text-risk-ink tnum">{t('campaign.list.submitRate')} {formatPercent(submitted, sent)}</span>}
            </div>
          );
        },
      },
      { accessorKey: 'scheduled_at', header: t('campaign.col.schedule'), cell: ({ row }) => <MonoTimeCell value={row.original.scheduled_at} className="text-[11px] whitespace-nowrap text-ink-secondary" /> },
      { accessorKey: 'created_at', header: t('common.createdAt'), cell: ({ row }) => <MonoTimeCell value={row.original.created_at} className="text-[11px] whitespace-nowrap" /> },
      {
        id: 'actions', header: t('common.actions'), enableSorting: false, meta: { align: 'right' },
        cell: ({ row: { original: c } }) => {
          const startLabel = t(c.status === 'paused' ? 'campaign.action.resume' : 'campaign.action.start');
          return (
            <div className="flex items-center justify-end gap-0.5 whitespace-nowrap" onClick={e => e.stopPropagation()}>
              {c.status === 'running' && !c.archived_at && <Button size="iconSm" variant="ghost" onMouseEnter={() => prefetchRoute('/war-room')} onClick={() => void navigate(`/campaigns/${c.id}/war-room`)} title={t('warRoom.openBtn')} aria-label={t('warRoom.openBtn')}><Radio className="h-3.5 w-3.5 text-brand" /></Button>}
              {(c.status === 'draft' || c.status === 'scheduled' || c.status === 'paused') && !c.archived_at && <Button size="iconSm" variant="ghost" onClick={() => void handleStartConfirm(c)} title={startLabel} aria-label={startLabel}><Play className="h-3.5 w-3.5 text-success" /></Button>}
              {c.status === 'running' && <Button size="iconSm" variant="ghost" onClick={() => lifecycleMutate({ id: c.id, action: 'pause' })} title={t('campaign.action.pause')} aria-label={t('campaign.action.pause')}><Pause className="h-3.5 w-3.5 text-warning" /></Button>}
              <ActionMenu items={buildRowMenuItems(c)} />
            </div>
          );
        },
      },
    ],
    [buildRowMenuItems, handleStartConfirm, lifecycleMutate, navigate, t],
  );

  const rows = useMemo(() => listQuery.data?.data ?? [], [listQuery.data?.data]);
  const runningSpotlight = useMemo(() => (!debouncedSearch && (status === '' || status === 'running') ? rows.filter(r => r.status === 'running' && !r.archived_at).slice(0, 3) : []), [rows, debouncedSearch, status]);
  const toggleSelectId = (id: string, checked: boolean) => setSelectedIds(prev => (checked ? Array.from(new Set([...prev, id])) : prev.filter(x => x !== id)));

  const handleBatchDelete = async () => {
    if (!selectedIds.length) return;
    if (await confirm({ title: t('common.batchDeleteConfirmTitle', { count: selectedIds.length }), description: t('common.batchDeleteConfirmDesc'), confirmLabel: t('common.delete'), danger: true })) await batchDelete.run(selectedIds);
  };

  const handleExportSelected = () => {
    const idSet = new Set(selectedIds);
    const picked = rows.filter(r => idSet.has(r.id));
    if (!picked.length) return;
    downloadCsv(
      'campaigns_selected.csv',
      [t('campaign.col.name'), t('campaign.col.status'), t('campaign.col.targets'), t('campaign.detail.funnel.sent'), t('campaign.detail.funnel.opened'), t('campaign.detail.funnel.clicked'), t('campaign.detail.funnel.submitted'), t('common.createdAt')],
      picked.map(r => [r.name, t(campaignStatusKey(r.archived_at ? 'archived' : r.status)), r.target_count ?? 0, r.sent_count ?? 0, r.opened_count ?? 0, r.clicked_count ?? 0, r.submitted_count ?? 0, formatDateTime(r.created_at)]),
    );
  };

  const summary = summaryQuery.data;
  const hasFilter = Boolean(searchInput.trim() || status);
  const filteredEmpty = hasFilter && !listQuery.isLoading && rows.length === 0;
  const resetFilters = () => { setSearchInput(''); setUrlQ(''); setRawStatus(''); };

  const statusPills = useMemo(() => {
    const sc = summary?.status_counts;
    const all: Array<{ value: StatusFilter; label: string; count?: number; liveDot?: boolean; hideIfZero?: boolean }> = [
      { value: '', label: t('common.all'), count: summary?.campaign_total },
      { value: 'running', label: t('campaign.status.running'), count: sc?.running, liveDot: (sc?.running ?? 0) > 0 },
      { value: 'scheduled', label: t('campaign.status.scheduled'), count: sc?.scheduled },
      { value: 'draft', label: t('campaign.status.draft'), count: sc?.draft },
      { value: 'paused', label: t('campaign.status.paused'), count: sc?.paused, hideIfZero: true },
      { value: 'completed', label: t('campaign.status.completed'), count: sc?.completed },
      { value: 'cancelled', label: t('campaign.status.cancelled'), count: sc?.cancelled, hideIfZero: true },
      { value: 'archived', label: t('campaign.status.archived'), count: summary?.archived_total },
    ];
    return all.filter(p => !p.hideIfZero || (p.count ?? 0) > 0 || status === p.value);
  }, [summary, status, t]);

  const handleStatusPillKeyDown = (e: React.KeyboardEvent<HTMLButtonElement>, idx: number) => {
    const count = statusPills.length;
    if (!count) return;
    const nextIdx =
      e.key === 'ArrowRight' || e.key === 'ArrowDown' ? (idx + 1) % count
      : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? (idx - 1 + count) % count
      : e.key === 'Home' ? 0
      : e.key === 'End' ? count - 1 : null;
    if (nextIdx === null) return;
    e.preventDefault();
    setRawStatus(statusPills[nextIdx]!.value);
    e.currentTarget.parentElement?.querySelectorAll<HTMLButtonElement>('[role="radio"]')?.[nextIdx]?.focus();
  };

  const renderEmptyState = (className?: string) =>
    hasFilter ? <EmptyState icon={<Send className="h-5 w-5" />} title={t('common.noResults')} className={className} action={<Button variant="secondary" size="sm" onClick={resetFilters}>{t('common.resetFilters')}</Button>} />
      : <EmptyState icon={<Send className="h-5 w-5" />} title={t('common.empty')} description={t('campaign.emptyDesc')} className={className} action={<Button variant="primary" size="sm" onClick={() => setWizardOpen(true)}><Plus className="h-3.5 w-3.5" />{t('campaign.new')}</Button>} />;

  return (
    <PageContainer>
      <PageHeader
        title={t('campaign.title')}
        description={t('campaign.subtitle')}
        actions={
          <>
            <Button variant="secondary" size="sm" onClick={() => setBundleImportOpen(true)}>
              <Package className="h-3.5 w-3.5" />{t('campaign.bundle.importBtn')}
            </Button>
            <Button variant="primary" size="sm" onClick={() => setWizardOpen(true)}>
              <Plus className="h-3.5 w-3.5" />{t('campaign.new')}
            </Button>
          </>
        }
      />

      {summaryQuery.isLoading ? (
        <div className="animate-delayed-reveal mb-5 grid gap-4 @xl/page:grid-cols-2 @4xl/page:grid-cols-4">{[0, 1, 2, 3].map(i => <Skeleton key={i} className="h-[98px] rounded-xl" />)}</div>
      ) : summary ? (
        <div className="mb-5 grid gap-4 @xl/page:grid-cols-2 @4xl/page:grid-cols-4">
          <StatCard label={t('dashboard.kpi.campaigns')} value={formatNumber(summary.campaign_total)} sub={t('dashboard.kpi.runningSub', { running: summary.status_counts?.running ?? 0, scheduled: summary.status_counts?.scheduled ?? 0, draft: summary.status_counts?.draft ?? 0 })} icon={<Send className="h-4 w-4" />} tone="brand" onClick={() => setRawStatus('')} />
          <StatCard label={t('dashboard.kpi.running')} value={formatNumber(summary.status_counts?.running ?? 0)} sub={t('dashboard.kpi.runningActiveSub')} icon={<Activity className="h-4 w-4" />} tone={(summary.status_counts?.running ?? 0) > 0 ? 'success' : 'neutral'} onClick={() => setRawStatus('running')} />
          <StatCard label={t('campaign.status.scheduled')} value={formatNumber(summary.status_counts?.scheduled ?? 0)} sub={t('dashboard.kpi.archivedSub', { count: summary.archived_total })} icon={<Clock className="h-4 w-4" />} tone="warning" onClick={() => setRawStatus('scheduled')} />
          <StatCard label={t('dashboard.kpi.targets')} value={formatNumber(summary.target_total)} sub={t('dashboard.kpi.targetsSub')} icon={<Users className="h-4 w-4" />} tone="info" />
        </div>
      ) : null}

      {runningSpotlight.length > 0 && (
        <div className="mb-5 rounded-xl border border-success-border/80 bg-success-soft/35 p-4">
          <div className="mb-3 flex flex-wrap items-center gap-2">
            <span className="inline-flex h-2 w-2 rounded-full bg-success ring-3 ring-success/20" aria-hidden />
            <span className="text-xs font-semibold text-ink">{t('campaign.list.liveSpotlight')}</span>
            <span className="text-xs text-ink-muted">· {t('campaign.list.liveSpotlightSub', { count: runningSpotlight.length })}</span>
          </div>
          <div className="grid gap-3 @2xl/page:grid-cols-2 @5xl/page:grid-cols-3">
            {runningSpotlight.map(c => {
              const [targetTotal, sent] = [c.target_count ?? 0, c.sent_count ?? 0];
              const pct = pctInt(sent, targetTotal);
              return (
                <div key={c.id} className="flex flex-col justify-between gap-3 rounded-lg border border-border bg-surface p-3.5 shadow-xs transition-[border-color,box-shadow] duration-150 hover:border-brand/40 hover:shadow-card">
                  <div className="space-y-2">
                    <div className="flex items-start justify-between gap-2">
                      <button type="button" onClick={() => void navigate(`/campaigns/${c.id}`)} className="min-w-0 flex-1 text-left">
                        <div className="truncate text-sm font-semibold text-ink hover:text-brand-ink">{c.name}</div>
                        {c.org_name && <div className="mt-0.5 truncate text-[11px] text-ink-muted">{c.org_name}</div>}
                      </button>
                      <Badge size="sm" tone="success" dot pulse>{t('campaign.status.running')}</Badge>
                    </div>
                    <div className="space-y-1">
                      <div className="flex items-center justify-between text-[11px] text-ink-muted tnum"><span>{t('campaign.detail.funnel.sent')} {sent}/{targetTotal}</span><span className="font-mono font-medium text-ink">{pct}%</span></div>
                      <StackedBar layers={[{ pct, cls: 'bg-brand transition-[width] duration-300' }]} />
                    </div>
                  </div>
                  <div className="flex items-center justify-between gap-2 border-t border-border pt-2.5">
                    <div className="flex items-center gap-2 font-mono text-[11px] tnum">
                      <span className="text-warning-ink">{t('campaign.detail.funnel.clicked')} {formatPercent(c.clicked_count ?? 0, Math.max(sent, 1))}</span>
                      <span className="text-ink-muted">·</span>
                      <span className="font-semibold text-risk-ink">{t('campaign.detail.funnel.submitted')} {formatPercent(c.submitted_count ?? 0, Math.max(sent, 1))}</span>
                    </div>
                    <div className="flex items-center gap-1.5">
                      <Button size="xs" variant="soft" onMouseEnter={() => prefetchRoute('/war-room')} onClick={() => void navigate(`/campaigns/${c.id}/war-room`)}><Radio className="h-3 w-3" />{t('warRoom.openBtn')}</Button>
                      <Button size="iconSm" variant="ghost" title={t('common.viewDetails')} aria-label={t('common.viewDetails')} onClick={() => void navigate(`/campaigns/${c.id}`)}><ArrowUpRight className="h-3.5 w-3.5" /></Button>
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      )}

      <DataSurface
        toolbar={
          <div className="flex w-full min-w-0 flex-col gap-3">
            <div className="flex min-w-0 flex-wrap items-center justify-between gap-2.5">
              <div className="flex w-full min-w-0 flex-wrap items-center gap-2 sm:w-auto">
                <SearchInput value={searchInput} onChange={setSearchInput} placeholder={t('campaign.searchPlaceholder')} className="w-full sm:w-64" />
                {hasFilter && !filteredEmpty && <Button size="sm" variant="ghost" onClick={resetFilters}>{t('common.resetFilters')}</Button>}
              </div>
              <Segmented<ViewMode>
                size="sm" value={viewMode} onChange={handleViewChange}
                options={[
                  { value: 'table', label: <span className="inline-flex items-center gap-1.5"><List className="h-3.5 w-3.5" />{t('campaign.list.viewTable')}</span> },
                  { value: 'cards', label: <span className="inline-flex items-center gap-1.5"><LayoutGrid className="h-3.5 w-3.5" />{t('campaign.list.viewCards')}</span> },
                ]}
              />
            </div>
            <div className="flex flex-wrap items-center gap-1.5" role="radiogroup" aria-label={t('campaign.col.status')}>
              {statusPills.map((pill, idx) => {
                const active = status === pill.value;
                return (
                  <button
                    key={pill.value || 'all'} type="button" role="radio" aria-checked={active}
                    tabIndex={active ? 0 : -1}
                    onClick={() => setRawStatus(pill.value)}
                    onKeyDown={e => handleStatusPillKeyDown(e, idx)}
                    className={cn('inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium transition-colors', active ? 'border-brand bg-brand-soft text-brand-ink shadow-xs' : 'border-border bg-surface text-ink-secondary hover:border-border-strong hover:bg-surface-hover hover:text-ink')}
                  >
                    {pill.liveDot && <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-success" />}
                    <span>{pill.label}</span>
                    {pill.count !== undefined && <span className={cn('rounded-full px-1.5 py-0.5 font-mono text-[10px] leading-none tnum', active ? 'bg-brand/15 text-brand-ink' : 'bg-surface-muted text-ink-muted')}>{pill.count}</span>}
                  </button>
                );
              })}
            </div>
          </div>
        }
        footer={<Pagination page={page} pageSize={pageSize} total={listQuery.data?.total ?? 0} onPageChange={setPage} onPageSizeChange={setPageSize} />}
      >
        <SelectionBar count={selectedIds.length} onClear={() => setSelectedIds([])}>
          <Button size="xs" variant="soft" disabled={selectedIds.length < 2 || selectedIds.length > 10} title={selectedIds.length < 2 ? t('campaign.compare.needTwo') : undefined} onClick={() => setCompareOpen(true)}><BarChart3 className="h-3 w-3" />{t('campaign.compare.action')}</Button>
          <Button size="xs" variant="secondary" onClick={handleExportSelected}><Download className="h-3 w-3" />{t('common.exportSelectedCsv')}</Button>
          <Button size="xs" variant="dangerOutline" loading={batchDelete.pending} onClick={() => void handleBatchDelete()}><Trash2 className="h-3 w-3" />{t('common.batchDelete')}</Button>
        </SelectionBar>

        {viewMode === 'table' ? (
          <DataTable
            selectable selectedIds={selectedIds} onSelectionChange={setSelectedIds} columns={columns} data={rows} rowKey={r => r.id}
            manualSorting sorting={sorting} onSortingChange={next => { setSorting(next); setPage(1); }}
            loading={listQuery.isLoading} fetching={listQuery.isFetching} error={listQuery.error} onRetry={() => void listQuery.refetch()}
            onRowClick={c => void navigate(`/campaigns/${c.id}`)} onRowMouseEnter={c => prefetchRoute(`/campaigns/${c.id}`)}
            emptyState={renderEmptyState()}
          />
        ) : listQuery.isLoading ? (
          <div className="animate-delayed-reveal grid gap-4 p-4 @2xl/page:grid-cols-2 @5xl/page:grid-cols-3">{[0, 1, 2, 3, 4, 5].map(i => <Skeleton key={i} className="h-52 rounded-xl" />)}</div>
        ) : listQuery.isError && rows.length === 0 ? (
          <div className="p-4"><LoadErrorAlert error={listQuery.error} onRetry={() => void listQuery.refetch()} /></div>
        ) : rows.length === 0 ? (
          renderEmptyState('py-12')
        ) : (
          <div className="grid gap-4 p-4 @2xl/page:grid-cols-2 @5xl/page:grid-cols-3">
            {rows.map(c => {
              const checked = selectedIds.includes(c.id);
              const [totalTargets, sent, opened, clicked, submitted] = [c.target_count ?? 0, c.sent_count ?? 0, c.opened_count ?? 0, c.clicked_count ?? 0, c.submitted_count ?? 0];
              const base = Math.max(totalTargets, sent, 1);
              return (
                <div
                  key={c.id}
                  tabIndex={0}
                  onMouseEnter={() => prefetchRoute(`/campaigns/${c.id}`)}
                  onClick={() => void navigate(`/campaigns/${c.id}`)}
                  onKeyDown={e => { if (e.target === e.currentTarget && (e.key === 'Enter' || e.key === ' ')) { e.preventDefault(); void navigate(`/campaigns/${c.id}`); } }}
                  className={cn('group relative flex cursor-pointer flex-col overflow-hidden rounded-xl border bg-surface transition-[border-color,box-shadow] duration-150 hover:border-brand/45 hover:shadow-card-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand/50', checked ? 'border-brand ring-1 ring-brand/30' : 'border-border shadow-card')}
                >
                  <div className={cn('h-1 w-full', c.archived_at ? 'bg-border-strong' : (ACCENT_MAP[c.status] ?? 'bg-border-strong'))} />
                  <div className="flex flex-1 flex-col justify-between gap-4 p-4">
                    <div className="space-y-3">
                      <div className="flex items-start justify-between gap-2">
                        <div className="flex min-w-0 items-start gap-2.5">
                          <div className="pt-0.5" onClick={e => e.stopPropagation()}><Checkbox checked={checked} onCheckedChange={val => toggleSelectId(c.id, val)} aria-label={c.name} /></div>
                          <div className="min-w-0">
                            <div className="truncate text-sm font-semibold text-ink group-hover:text-brand-ink">{c.name}</div>
                            <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[11px] text-ink-muted">
                              {c.org_name && <span className="inline-flex items-center gap-1 truncate"><Building2 className="h-3 w-3 shrink-0" />{c.org_name}</span>}
                              <span>·</span><span className="font-mono tnum">{formatDateTime(c.created_at)}</span>
                            </div>
                          </div>
                        </div>
                        <CampaignStatusBadge status={c.status} size="sm" className="shrink-0" />
                      </div>
                      <div className="grid grid-cols-4 gap-2 rounded-lg border border-border bg-surface-muted/35 p-2.5 text-center">
                        {[
                          { l: t('campaign.col.targets'), v: formatNumber(totalTargets), cls: 'text-ink' },
                          { l: t('campaign.detail.funnel.opened'), v: sent > 0 ? formatPercent(opened, sent) : '—', cls: 'text-info-ink' },
                          { l: t('campaign.detail.funnel.clicked'), v: sent > 0 ? formatPercent(clicked, sent) : '—', cls: 'text-warning-ink' },
                          { l: t('campaign.detail.funnel.submitted'), v: sent > 0 ? formatPercent(submitted, sent) : '—', cls: 'text-risk-ink' },
                        ].map(m => <div key={m.l}><div className="text-[10px] text-ink-muted">{m.l}</div><div className={`mt-0.5 font-mono text-sm font-semibold tnum ${m.cls}`}>{m.v}</div></div>)}
                      </div>
                      <div className="space-y-1">
                        <div className="flex items-center justify-between text-[11px] text-ink-muted tnum"><span>{t('campaign.list.funnelLegend')}</span><span className="font-mono text-ink-secondary">{sent}/{opened}/{clicked}/{submitted}</span></div>
                        <StackedBar layers={[{ pct: pctInt(sent, base), cls: 'bg-brand/35' }, { pct: pctInt(clicked, base), cls: 'bg-warning' }, { pct: pctInt(submitted, base), cls: 'bg-risk' }]} />
                      </div>
                    </div>
                    <div className="flex items-center justify-between gap-2 border-t border-border pt-3" onClick={e => e.stopPropagation()}>
                      <div className="flex items-center gap-1.5">
                        {(c.status === 'draft' || c.status === 'scheduled' || c.status === 'paused') && !c.archived_at && <Button size="xs" variant="secondary" onClick={() => void handleStartConfirm(c)}><Play className="h-3 w-3 text-success" />{t(c.status === 'paused' ? 'campaign.action.resume' : 'campaign.action.start')}</Button>}
                        {c.status === 'running' && <Button size="xs" variant="secondary" onClick={() => lifecycleMutate({ id: c.id, action: 'pause' })}><Pause className="h-3 w-3 text-warning" />{t('campaign.action.pause')}</Button>}
                        {!c.archived_at && c.status !== 'draft' && <Button size="xs" variant="ghost" onMouseEnter={() => prefetchRoute('/war-room')} onClick={() => void navigate(`/campaigns/${c.id}/war-room`)}><Radio className="h-3 w-3 text-brand" />{t('warRoom.openBtn')}</Button>}
                      </div>
                      <div className="flex items-center gap-1">
                        <Button size="xs" variant="soft" onClick={() => void navigate(`/campaigns/${c.id}`)}>{t('campaign.list.openWorkspace')}<ArrowUpRight className="h-3 w-3" /></Button>
                        <ActionMenu items={buildRowMenuItems(c)} />
                      </div>
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </DataSurface>

      <Suspense fallback={null}>
        {wizardOpen && <CampaignWizardModal open={wizardOpen} onOpenChange={setWizardOpen} />}
        {bundleImportOpen && <CampaignBundleImportModal open={bundleImportOpen} onOpenChange={setBundleImportOpen} />}
        {compareOpen && <CampaignCompareModal open={compareOpen} onOpenChange={setCompareOpen} campaignIds={selectedIds} />}
      </Suspense>
    </PageContainer>
  );
}
