import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef, SortingState } from '@tanstack/react-table';
import { Activity, Cloud, Download, ExternalLink, Globe, Pencil, Play, Plus, Server, ShieldCheck, Square, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import type { PaginatedResponse, SiteService } from '@/api/generated';
import { batchSiteAction, getSiteStats, listSites, startSite, stopSite } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { prefetchRoute } from '@/app/routeLoaders';
import {
  ActionMenu, Badge, Button, Combobox, DataSurface, DataTable, EmptyState,
  PageContainer, PageHeader, Pagination, SearchInput, Segmented, SelectionBar, Skeleton, StatCard, useConfirm,
} from '@/design-system';
import { useT } from '@/i18n';
import { downloadCsv } from '@/lib/csv';
import { formatDateTime, formatNumber, formatPercent } from '@/lib/format';
import { useLiveInvalidation } from '@/lib/sse';
import { useBatchAction } from '@/lib/useBatchAction';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { usePageSize } from '@/lib/usePageSize';
import { useUrlPageParam, useUrlSearchParam } from '@/lib/useUrlSearchState';
import { confirmAndDeleteSite, confirmStartSite, formatSiteAddr, toastErr, useScenarioOptions } from './siteShared';
import { SiteStatusBadge } from './siteUi';

const SiteFormModal = lazy(() => import('./SiteFormModal').then(m => ({ default: m.SiteFormModal })));

export function SitesPage() {
  const { t } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const [searchParams, setSearchParams] = useSearchParams();

  const [page, setPage] = useUrlPageParam('page');
  const [pageSize, setPageSize] = usePageSize('sites', 20);
  const [urlQ, setUrlQ] = useUrlSearchParam('q');
  const [status, setStatus] = useUrlSearchParam('status');
  const [scenarioId, setScenarioId] = useUrlSearchParam('scenario_id');

  const [searchInput, setSearchInput] = useState(urlQ);
  const debouncedSearch = useDebouncedValue(searchInput, 280);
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

  const [sorting, setSorting] = useState<SortingState>([]);
  const sortBy = sorting[0]?.id ?? '';
  const sortDir: 'asc' | 'desc' | '' = sorting[0] ? (sorting[0].desc ? 'desc' : 'asc') : '';
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  useEffect(() => { setSelectedIds([]); }, [page, pageSize, debouncedSearch, status, scenarioId, sortBy, sortDir]);

  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<SiteService | null>(null);
  const openModal = useCallback((site?: SiteService) => { setEditing(site ?? null); setModalOpen(true); }, []);

  useEffect(() => {
    if (searchParams.get('new') === '1' || searchParams.get('create') === '1') {
      openModal();
      const next = new URLSearchParams(searchParams);
      next.delete('new'); next.delete('create');
      setSearchParams(next, { replace: true });
    }
  }, [openModal, searchParams, setSearchParams]);

  const statsQuery = useQuery({ queryKey: queryKeys.sites.stats, queryFn: getSiteStats });
  const scenarioOptions = useScenarioOptions(true, false);
  const sitesQuery = useQuery({
    queryKey: queryKeys.sites.list(page, pageSize, debouncedSearch, status, scenarioId, sortBy, sortDir),
    queryFn: () => listSites(page, pageSize, debouncedSearch, status, { scenarioId, sortBy, sortDir }),
    placeholderData: prev => prev,
  });

  useLiveInvalidation({
    topics: ['dashboard'], debounceMs: 800,
    refresh: events => {
      if (!events?.length || events.some(e => e.type.startsWith('site.'))) {
        void qc.invalidateQueries({ queryKey: queryKeys.sites.listAll });
        void qc.invalidateQueries({ queryKey: queryKeys.sites.stats });
      }
    },
  });

  const toggleMutation = useMutation({
    mutationFn: (site: SiteService) => (site.status === 'running' ? stopSite(site.id) : startSite(site.id)),
    onMutate: async site => {
      await qc.cancelQueries({ queryKey: queryKeys.sites.listAll });
      const prevLists = qc.getQueriesData<PaginatedResponse<SiteService>>({ queryKey: queryKeys.sites.listAll });
      const nextStatus = site.status === 'running' ? 'stopped' : 'running';
      qc.setQueriesData<PaginatedResponse<SiteService>>({ queryKey: queryKeys.sites.listAll }, old =>
        old && Array.isArray(old.data) ? { ...old, data: old.data.map(i => (i.id === site.id ? { ...i, status: nextStatus } : i)) } : old,
      );
      return { prevLists };
    },
    onSuccess: (_res, site) => toast.success(t(site.status === 'running' ? 'sites.stoppedToast' : 'sites.startedToast')),
    onError: (err, _site, ctx) => {
      for (const [key, data] of ctx?.prevLists ?? []) qc.setQueryData(key, data);
      toastErr(err);
    },
    onSettled: () => { void qc.invalidateQueries({ queryKey: queryKeys.sites.all }); void qc.invalidateQueries({ queryKey: queryKeys.dashboard.all }); },
  });

  const { mutate: toggleSiteMutate } = toggleMutation;
  const pendingToggleSiteId = toggleMutation.isPending ? toggleMutation.variables?.id : undefined;

  const onBatchDone = useCallback(() => {
    setSelectedIds([]);
    void qc.invalidateQueries({ queryKey: queryKeys.sites.all });
    void qc.invalidateQueries({ queryKey: queryKeys.dashboard.all });
  }, [qc]);

  const batchStart = useBatchAction({ execute: ids => batchSiteAction('start', ids), onDone: onBatchDone });
  const batchStop = useBatchAction({ execute: ids => batchSiteAction('stop', ids), onDone: onBatchDone });
  const batchDelete = useBatchAction({ execute: ids => batchSiteAction('delete', ids), onDone: onBatchDone });
  const batchPending = batchStart.pending || batchStop.pending || batchDelete.pending;

  const handleToggleSite = useCallback(async (site: SiteService) => {
    if (site.status !== 'running' && !(await confirmStartSite(site, confirm, t))) return;
    toggleSiteMutate(site);
  }, [confirm, t, toggleSiteMutate]);

  const handleDelete = useCallback((site: SiteService) => confirmAndDeleteSite(site, confirm, qc, t), [confirm, qc, t]);

  const columns = useMemo<ColumnDef<SiteService, unknown>[]>(() => [
    {
      accessorKey: 'name', header: t('sites.col.name'),
      cell: ({ row: { original: s } }) => {
        const addr = formatSiteAddr(s, true);
        return (
          <div className="max-w-md min-w-0">
            <div className="truncate font-medium text-ink">{s.name}</div>
            <div className="truncate font-mono text-xs text-ink-muted" title={addr}>{addr}</div>
          </div>
        );
      },
    },
    {
      accessorKey: 'status', header: t('sites.col.status'),
      cell: ({ row: { original: s } }) => (
        <div className="flex flex-wrap items-center gap-1.5">
          <SiteStatusBadge status={s.status} size="sm" />
          {s.tunnel_state === 'running' && <Badge size="sm" tone="info" title={s.tunnel_url || undefined}><Cloud className="h-3 w-3" />{t('sites.tunnel.listActiveBadge')}</Badge>}
          {s.tunnel_state === 'starting' && <Badge size="sm" tone="info" dot pulse>{t('sites.tunnel.listStartingBadge')}</Badge>}
        </div>
      ),
    },
    {
      accessorKey: 'serving_mode', header: t('sites.col.mode'), enableSorting: false,
      cell: ({ row: { original: s } }) => {
        const cfMode = s.config?.ingress?.tunnel_mode;
        return (
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge size="sm" tone="neutral">{s.serving_mode === 'domain' ? t('sites.col.domainMode') : t('sites.col.portMode', { port: s.port })}</Badge>
            {(cfMode === 'quick_tunnel' || cfMode === 'named_tunnel') && (
              <Badge size="sm" tone="brand"><Cloud className="h-3 w-3" />{t(cfMode === 'named_tunnel' ? 'sites.tunnel.listNamedTag' : 'sites.tunnel.listQuickTag')}</Badge>
            )}
          </div>
        );
      },
    },
    {
      accessorKey: 'requests', header: t('sites.col.traffic'), enableSorting: false,
      cell: ({ row: { original: s } }) => <span className="text-xs text-ink-secondary tnum">{t('sites.col.trafficVal', { requests: s.requests, submissions: s.submissions })}</span>,
    },
    {
      accessorKey: 'updated_at', header: t('common.updatedAt'),
      cell: ({ row }) => <span className="font-mono text-xs text-ink-muted tnum">{formatDateTime(row.original.updated_at)}</span>,
    },
    {
      id: 'actions', header: t('common.actions'), enableSorting: false,
      cell: ({ row: { original: s } }) => (
        <div className="flex items-center justify-end gap-1" onClick={e => e.stopPropagation()}>
          <Button size="xs" variant={s.status === 'running' ? 'secondary' : 'soft'} loading={pendingToggleSiteId === s.id} onClick={() => void handleToggleSite(s)}>
            {s.status === 'running' ? <><Square className="h-3 w-3" />{t('sites.stop')}</> : <><Play className="h-3 w-3" />{t('sites.start')}</>}
          </Button>
          <ActionMenu items={[
            { label: t('sites.action.detailLogs'), icon: <ExternalLink className="h-3.5 w-3.5" />, onSelect: () => void navigate(`/sites/${s.id}`) },
            { label: t('common.edit'), icon: <Pencil className="h-3.5 w-3.5" />, onSelect: () => openModal(s) },
            { label: t('common.delete'), icon: <Trash2 className="h-3.5 w-3.5" />, tone: 'danger', separatorBefore: true, onSelect: () => void handleDelete(s) },
          ]} />
        </div>
      ),
    },
  ], [handleDelete, handleToggleSite, navigate, openModal, pendingToggleSiteId, t]);

  const stats = statsQuery.data;
  const hasFilter = Boolean(searchInput.trim() || status || scenarioId);
  const isPristineEmpty = !sitesQuery.isLoading && !sitesQuery.error && (sitesQuery.data?.total ?? 0) === 0 && !hasFilter;
  const resetFilters = () => { setSearchInput(''); setUrlQ(''); setStatus(''); setScenarioId(''); };

  const runBatchConfirmed = (opts: Parameters<typeof confirm>[0], action: typeof batchStart) => {
    void confirm(opts).then(ok => { if (ok) void action.run(selectedIds); });
  };

  const exportSelectedCsv = () => {
    const idSet = new Set(selectedIds);
    const picked = (sitesQuery.data?.data ?? []).filter(s => idSet.has(s.id));
    if (!picked.length) return;
    downloadCsv(
      'sites_selected.csv',
      [t('common.name'), t('common.status'), t('sites.csv.publicUrl'), t('sites.csv.bindAddr'), t('sites.csv.port'), t('common.updatedAt')],
      picked.map(s => [s.name, s.status === 'running' ? t('sites.running') : t('sites.stopped'), s.public_url || '', s.bind_addr || '', s.port || '', formatDateTime(s.updated_at)]),
    );
  };

  return (
    <PageContainer>
      <PageHeader title={t('sites.title')} description={t('sites.subtitle')} actions={<Button variant="primary" size="sm" onClick={() => openModal()}><Plus className="h-3.5 w-3.5" />{t('sites.new')}</Button>} />

      {statsQuery.isLoading ? (
        <div className="animate-delayed-reveal mb-6 grid gap-4 @xl/page:grid-cols-2 @4xl/page:grid-cols-4">{Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-[98px] rounded-xl" />)}</div>
      ) : stats ? (
        <div className="mb-6 grid gap-4 @xl/page:grid-cols-2 @4xl/page:grid-cols-4">
          <StatCard label={t('sites.stat.running')} value={formatNumber(stats.running)} sub={t('sites.stat.totalSub', { count: stats.total })} icon={<Server className="h-4 w-4" />} tone="success" className={status === 'running' ? 'border-success/50 ring-1 ring-success/40' : undefined} onClick={() => setStatus(status === 'running' ? '' : 'running')} />
          <StatCard label={t('sites.stat.requests')} value={formatNumber(stats.requests)} sub={t('sites.stat.weekSub', { count: stats.requests_week })} icon={<Activity className="h-4 w-4" />} tone="brand" />
          <StatCard label={t('sites.stat.submissions')} value={formatNumber(stats.submissions)} sub={t('sites.stat.weekSub', { count: stats.submissions_week })} icon={<ShieldCheck className="h-4 w-4" />} tone="warning" />
          <StatCard label={t('sites.stat.captureRate')} value={formatPercent(stats.submissions, stats.requests)} sub={t('sites.stat.stoppedSub', { count: Math.max(0, stats.total - stats.running) })} icon={<Globe className="h-4 w-4" />} tone="info" />
        </div>
      ) : null}

      <DataSurface
        toolbar={isPristineEmpty ? undefined : (
          <div className="flex w-full min-w-0 flex-wrap items-center gap-2 sm:w-auto">
            <SearchInput value={searchInput} onChange={setSearchInput} placeholder={t('sites.searchPlaceholder')} className="w-full sm:w-56" />
            <Combobox size="sm" value={scenarioId} onValueChange={setScenarioId} allowEmpty emptyLabel={t('sites.filterScenario')} searchPlaceholder={t('sites.modal.searchScenario')} className="w-48" options={scenarioOptions} />
            <Segmented<string> size="sm" value={status} onChange={setStatus} options={[{ value: '', label: t('common.all') }, { value: 'running', label: t('sites.running') }, { value: 'stopped', label: t('sites.stopped') }]} />
            {hasFilter && (sitesQuery.data?.total ?? 0) > 0 && <Button size="sm" variant="ghost" onClick={resetFilters}>{t('common.resetFilters')}</Button>}
          </div>
        )}
        footer={<Pagination page={page} pageSize={pageSize} total={sitesQuery.data?.total ?? 0} onPageChange={setPage} onPageSizeChange={setPageSize} />}
      >
        <SelectionBar count={selectedIds.length} onClear={() => setSelectedIds([])}>
          <Button size="xs" variant="secondary" loading={batchPending} onClick={() => runBatchConfirmed({ title: t('sites.batchStartConfirmTitle', { count: selectedIds.length }), description: t('sites.batchStartConfirmDesc'), confirmLabel: t('common.batchStart') }, batchStart)}>
            <Play className="h-3 w-3" />{t('common.batchStart')}
          </Button>
          <Button size="xs" variant="secondary" loading={batchPending} onClick={() => void batchStop.run(selectedIds)}><Square className="h-3 w-3" />{t('common.batchStop')}</Button>
          <Button size="xs" variant="secondary" onClick={exportSelectedCsv}><Download className="h-3 w-3" />{t('common.exportSelectedCsv')}</Button>
          <Button size="xs" variant="dangerOutline" loading={batchPending} onClick={() => runBatchConfirmed({ title: t('common.batchDeleteConfirmTitle', { count: selectedIds.length }), description: t('common.batchDeleteConfirmDesc'), confirmLabel: t('common.delete'), danger: true }, batchDelete)}>
            <Trash2 className="h-3 w-3" />{t('common.batchDelete')}
          </Button>
        </SelectionBar>
        <DataTable
          selectable selectedIds={selectedIds} onSelectionChange={setSelectedIds}
          data={sitesQuery.data?.data ?? []} rowKey={s => s.id}
          manualSorting sorting={sorting} onSortingChange={next => { setSorting(next); setPage(1); }}
          loading={sitesQuery.isLoading} fetching={sitesQuery.isFetching} error={sitesQuery.error}
          onRetry={() => void sitesQuery.refetch()}
          onRowClick={s => void navigate(`/sites/${s.id}`)}
          onRowMouseEnter={s => prefetchRoute(`/sites/${s.id}`)}
          emptyState={hasFilter
            ? <EmptyState icon={<Globe className="h-5 w-5" />} title={t('common.noResults')} action={<Button variant="secondary" size="sm" onClick={resetFilters}>{t('common.resetFilters')}</Button>} />
            : <EmptyState icon={<Globe className="h-5 w-5" />} title={t('sites.emptyTitle')} description={t('sites.emptyDesc')} action={<Button variant="primary" size="sm" onClick={() => openModal()}><Plus className="h-3.5 w-3.5" />{t('sites.new')}</Button>} />}
          columns={columns}
        />
      </DataSurface>

      <Suspense fallback={null}>
        {modalOpen && <SiteFormModal open={modalOpen} onOpenChange={setModalOpen} editing={editing} />}
      </Suspense>
    </PageContainer>
  );
}
