import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@/design-system';
import { toast } from 'sonner';
import {
  Activity, Clock, Copy, Download, Eye, Filter, Hammer,
  Mail, Monitor, PanelLeftOpen, Plus, Radio, RefreshCw, Trash2, User, X,
} from 'lucide-react';
import {
  ActionMenu, Alert, Badge, Button, CopyButton, DataSurface,
  DataTable, EmptyState, PageContainer, PageHeader,
  Pagination, SearchInput, Segmented, StatCard, useConfirm,
} from '@/design-system';
import { getErrorMessage } from '@/api/client';
import { queryKeys } from '@/api/queryKeys';
import {
  deleteHost, deleteListener, listHosts, listListeners, listRuns,
  startListener, stopListener,
  type BeaconHost, type BeaconListener, type HostActivity, type PayloadRun,
} from '@/api/beacon';
import { useT } from '@/i18n';
import { copyWithToast } from '@/lib/clipboard';
import { cn } from '@/lib/cn';
import { downloadCsv } from '@/lib/csv';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { formatDateTime, formatNumber, formatRelativeTime } from '@/lib/format';
import { useLiveInvalidation } from '@/lib/sse';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { usePageSize } from '@/lib/usePageSize';
import type { ListenerPreset } from './ListenerFormModal';
import { isHostActive, useMinuteNow } from './beaconActivity';
import { BeaconDetailSheet } from './BeaconDetailSheet';
import { BeaconListenersRail } from './BeaconListenersRail';
import { BeaconOnboardingCard } from './BeaconOnboardingCard';

const ListenerFormModal = lazy(() => import('./ListenerFormModal').then(m => ({ default: m.ListenerFormModal })));

type ViewMode = 'hosts' | 'runs';

const VALID_ACTIVITY: ReadonlySet<string> = new Set(['active', 'offline', 'history']);

function HostIdentityCell({ host, floorMs }: { host: BeaconHost; floorMs: number }) {
  const { t } = useT();
  const nowMs = useMinuteNow(floorMs);
  const online = isHostActive(host.last_seen_at, nowMs);
  const identityText = [host.domain, host.username].filter(Boolean).join('\\');
  return (
    <div className="flex max-w-xs min-w-0 items-center gap-3">
      <span className={cn(
        'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border',
        online ? 'border-success-border bg-success-soft text-success-ink' : 'border-border bg-surface-muted text-ink-secondary',
      )} aria-hidden>
        <Monitor className="h-4 w-4" />
      </span>
      <div className="min-w-0">
        <div className="flex items-center gap-1.5">
          <span className="truncate font-medium text-ink">{host.hostname || 'Unknown'}</span>
          <Badge size="sm" tone={online ? 'success' : 'neutral'} dot pulse={online}>
            {online ? t('beacon.statusOnline') : t('beacon.statusOffline')}
          </Badge>
        </div>
        <div className="mt-0.5 flex items-center gap-1 truncate text-xs text-ink-muted">
          <User className="h-3 w-3 shrink-0" aria-hidden />
          <span className="truncate">{identityText || '—'}</span>
        </div>
      </div>
    </div>
  );
}

function parseViewMode(raw: string | null): ViewMode {
  return raw === 'runs' ? 'runs' : 'hosts';
}

function parseActivity(raw: string | null): HostActivity | '' {
  return raw && VALID_ACTIVITY.has(raw) ? (raw as HostActivity) : '';
}

function parsePageParam(raw: string | null): number {
  const n = Number(raw);
  return Number.isFinite(n) && n >= 1 ? Math.trunc(n) : 1;
}

export function BeaconPage() {
  const { t, locale } = useT();
  const { confirm } = useConfirm();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();

  const [viewMode, setViewMode] = useState<ViewMode>(() => parseViewMode(searchParams.get('view')));
  const [q, setQ] = useState(() => searchParams.get('q') ?? '');
  const debouncedQ = useDebouncedValue(q, 250);
  const [activity, setActivity] = useState<HostActivity | ''>(() => parseActivity(searchParams.get('activity')));
  const [listenerFilter, setListenerFilter] = useState(() => searchParams.get('listener') ?? '');
  const [listenersCollapsed, setListenersCollapsed] = useState(false);
  const [page, setPage] = useState(() => parsePageParam(searchParams.get('page')));
  const [pageSize, setPageSize] = usePageSize('beacon', 20);
  const [selectedHostId, setSelectedHostId] = useState(() => searchParams.get('host') ?? '');
  const [selectedRunId, setSelectedRunId] = useState(() => searchParams.get('run') ?? '');

  const [editingListener, setEditingListener] = useState<BeaconListener | null>(null);
  const [listenerPreset, setListenerPreset] = useState<ListenerPreset | null>(null);
  const [listenerModalOpen, setListenerModalOpen] = useState(false);
  const [busy, setBusy] = useState('');
  const [error, setError] = useState('');

  const errText = (e: unknown): string => getErrorMessage(e, t('beacon.listenerOpFailed'));

  useEffect(() => {
    const paramView = parseViewMode(searchParams.get('view'));
    const paramQ = searchParams.get('q') ?? '';
    const paramAct = parseActivity(searchParams.get('activity'));
    const paramListener = searchParams.get('listener') ?? '';
    const paramHost = searchParams.get('host') ?? '';
    const paramRun = searchParams.get('run') ?? '';
    const paramPage = parsePageParam(searchParams.get('page'));
    setViewMode(prev => (prev === paramView ? prev : paramView));
    setQ(prev => (prev === paramQ ? prev : paramQ));
    setActivity(prev => (prev === paramAct ? prev : paramAct));
    setListenerFilter(prev => (prev === paramListener ? prev : paramListener));
    setSelectedHostId(prev => (prev === paramHost ? prev : paramHost));
    setSelectedRunId(prev => (prev === paramRun ? prev : paramRun));
    setPage(prev => (prev === paramPage ? prev : paramPage));
  }, [searchParams]);

  const syncUrl = useCallback((next: { view?: ViewMode; q?: string; activity?: HostActivity | ''; listener?: string; host?: string; run?: string; page?: number }) => {
    setSearchParams(prev => {
      const sp = new URLSearchParams(prev);
      if (next.view !== undefined) {
        if (next.view !== 'hosts') sp.set('view', next.view); else sp.delete('view');
      }
      if (next.q !== undefined) {
        if (next.q) sp.set('q', next.q); else sp.delete('q');
      }
      if (next.activity !== undefined) {
        if (next.activity) sp.set('activity', next.activity); else sp.delete('activity');
      }
      if (next.listener !== undefined) {
        if (next.listener) sp.set('listener', next.listener); else sp.delete('listener');
      }
      if (next.host !== undefined) {
        if (next.host) sp.set('host', next.host); else sp.delete('host');
      }
      if (next.run !== undefined) {
        if (next.run) sp.set('run', next.run); else sp.delete('run');
      }
      if (next.page !== undefined) {
        if (next.page > 1) sp.set('page', String(next.page)); else sp.delete('page');
      }
      return sp;
    }, { replace: true });
  }, [setSearchParams]);

  const listenersQuery = useQuery({
    queryKey: queryKeys.beacon.listeners(''),
    queryFn: async () => {
      const data = await fetchAllPages((p, ps) => listListeners(p, ps, ''), { pageSize: 100 });
      return { data, total: data.length, page: 1, page_size: data.length };
    },
  });
  const hostsQuery = useQuery({
    queryKey: queryKeys.beacon.hosts(page, pageSize, listenerFilter, debouncedQ, activity),
    queryFn: () => listHosts(page, pageSize, listenerFilter, debouncedQ, activity),
    enabled: viewMode === 'hosts',
    placeholderData: prev => prev,
  });
  const runsQuery = useQuery({
    queryKey: queryKeys.beacon.runs(page, pageSize, listenerFilter, debouncedQ),
    queryFn: () => listRuns(page, pageSize, listenerFilter, debouncedQ),
    enabled: viewMode === 'runs',
    placeholderData: prev => prev,
  });
  const totalCountQuery = useQuery({
    queryKey: queryKeys.beacon.hostsTotalCount,
    queryFn: () => listHosts(1, 1, '', '', ''),
    staleTime: 15_000,
  });
  const activeCountQuery = useQuery({
    queryKey: queryKeys.beacon.hostsActiveCount,
    queryFn: () => listHosts(1, 1, '', '', 'active'),
    staleTime: 15_000,
  });

  useLiveInvalidation({
    topics: ['beacon'],
    refresh: events => {
      if (!events || events.length === 0) {
        void qc.invalidateQueries({ queryKey: queryKeys.beacon.all });
        return;
      }
      const hasListener = events.some(e => e.type === 'beacon.listener');
      const hasCheckin = events.some(e => e.type === 'beacon.checkin');
      const hasPayload = events.some(e => e.type === 'beacon.payload');
      if (hasListener) {
        void qc.invalidateQueries({ queryKey: queryKeys.beacon.listenersAll });
      }
      if (hasCheckin || hasPayload) {
        void qc.invalidateQueries({ queryKey: queryKeys.beacon.hostsAll });
        void qc.invalidateQueries({ queryKey: queryKeys.beacon.runsAll });
        void qc.invalidateQueries({ queryKey: queryKeys.beacon.hostsTotalCount });
        void qc.invalidateQueries({ queryKey: queryKeys.beacon.hostsActiveCount });
        void qc.invalidateQueries({ queryKey: queryKeys.beacon.hostDetailAll });
        void qc.invalidateQueries({ queryKey: queryKeys.beacon.runDetailAll });
      }
      if (hasPayload) {
        void qc.invalidateQueries({ queryKey: queryKeys.beacon.evidenceQuota });
      }
    },
  });

  const listeners = useMemo(() => listenersQuery.data?.data ?? [], [listenersQuery.data]);
  const hosts = useMemo(() => hostsQuery.data?.data ?? [], [hostsQuery.data]);
  const totalHosts = hostsQuery.data?.total ?? 0;
  const runs = useMemo(() => runsQuery.data?.data ?? [], [runsQuery.data]);
  const totalRuns = runsQuery.data?.total ?? 0;
  const globalTotalHosts = totalCountQuery.data?.total ?? totalHosts;
  const activeHostsTotal = activeCountQuery.data?.total ?? 0;

  const runningCount = useMemo(() => listeners.filter(l => l.status === 'running').length, [listeners]);
  const stoppedCount = listeners.length - runningCount;
  const latestSeen = useMemo(() => hosts[0]?.last_seen_at ?? runs[0]?.received_at ?? null, [hosts, runs]);
  const activeListenerObj = useMemo(() => listeners.find(l => l.id === listenerFilter) ?? null, [listeners, listenerFilter]);
  const listenerNameById = useMemo(() => new Map(listeners.map(l => [l.id, l.name])), [listeners]);

  const refresh = () => {
    void qc.invalidateQueries({ queryKey: queryKeys.beacon.all });
    setError('');
  };

  const openCreate = (preset?: ListenerPreset) => {
    setEditingListener(null);
    setListenerPreset(preset ?? null);
    setListenerModalOpen(true);
  };

  const openEdit = (l: BeaconListener) => {
    setEditingListener(l);
    setListenerPreset(null);
    setListenerModalOpen(true);
  };

  const toggleListener = async (l: BeaconListener, start: boolean) => {
    setBusy(start ? `start:${l.id}` : `stop:${l.id}`);
    setError('');
    try {
      if (start) await startListener(l.id);
      else await stopListener(l.id);
      toast.success(start ? t('beacon.listenerStartSuccess') : t('beacon.listenerStopSuccess'));
      refresh();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const removeListener = async (l: BeaconListener) => {
    const ok = await confirm({
      title: t('beacon.listenerDeleteTitle'),
      description: t('beacon.listenerDeleteConfirm', { name: l.name }),
      confirmLabel: t('common.delete'),
      danger: true,
    });
    if (!ok) return;
    setBusy(`del:${l.id}`);
    setError('');
    try {
      await deleteListener(l.id);
      if (listenerFilter === l.id) {
        setListenerFilter('');
        syncUrl({ listener: '', page: 1 });
      }
      toast.success(t('beacon.listenerDeleteSuccess'));
      refresh();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const removeHost = async (h: BeaconHost) => {
    const ok = await confirm({
      title: t('beacon.hostsDeleteTitle'),
      description: t('beacon.hostsDeleteConfirm', { hostname: h.hostname || h.id }),
      confirmLabel: t('common.delete'),
      danger: true,
    });
    if (!ok) return;
    setBusy(`host:${h.id}`);
    setError('');
    try {
      await deleteHost(h.id);
      if (selectedHostId === h.id) {
        setSelectedHostId('');
        syncUrl({ host: '' });
      }
      toast.success(t('beacon.hostsDeleteSuccess'));
      refresh();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const exportHostsCsv = async () => {
    setBusy('export-csv');
    try {
      const all = await fetchAllPages((p, ps) => listHosts(p, ps, listenerFilter, debouncedQ, activity), { pageSize: 100 });
      downloadCsv(
        `beacon-hosts-${new Date().toISOString().slice(0, 10)}.csv`,
        [
          t('beacon.hostsHostname'), t('beacon.hostsUsername'), t('beacon.obs.domain'),
          t('beacon.colTargets'), t('beacon.hostsOsVersion'), t('beacon.hostsPublicIp'), t('beacon.drawer.netInternal'),
          t('beacon.hostsMac'), t('beacon.fingerprint'), t('beacon.hostsFirstSeen'), t('beacon.colLastSeen'),
        ],
        all.map(h => [
          h.hostname, h.username, h.domain, (h.target_labels ?? []).join('; '), h.os_version, h.public_ip, h.internal_ips,
          h.mac_addresses, h.fingerprint, formatDateTime(h.first_seen_at, true), formatDateTime(h.last_seen_at, true),
        ]),
      );
      toast.success(t('beacon.exportSuccess', { count: all.length }));
    } catch (e) {
      toast.error(errText(e));
    } finally {
      setBusy('');
    }
  };

  const selectHost = (id: string) => {
    setSelectedHostId(id);
    setSelectedRunId('');
    syncUrl({ host: id, run: '' });
  };
  const selectRun = (r: PayloadRun) => {
    setSelectedRunId(r.id);
    setSelectedHostId(r.host_id || '');
    syncUrl({ host: r.host_id || '', run: r.id });
  };
  const switchRunScope = (runId: string) => {
    setSelectedRunId(runId);
    syncUrl({ run: runId });
  };
  const switchViewMode = (mode: ViewMode) => {
    setViewMode(mode);
    setPage(1);
    syncUrl({ view: mode, page: 1 });
  };
  const selectHostRef = useRef(selectHost);
  const selectRunRef = useRef(selectRun);
  const removeHostRef = useRef(removeHost);
  useEffect(() => {
    selectHostRef.current = selectHost;
    selectRunRef.current = selectRun;
    removeHostRef.current = removeHost;
  });

  const selectListenerFilter = (id: string) => {
    setListenerFilter(id);
    setPage(1);
    syncUrl({ listener: id, page: 1 });
  };

  const hasFilter = Boolean(q.trim() || (viewMode === 'hosts' && activity) || listenerFilter);
  const resetFilters = () => {
    setQ('');
    setActivity('');
    setListenerFilter('');
    setPage(1);
    syncUrl({ q: '', activity: '', listener: '', page: 1 });
  };

  const hostsUpdatedAt = hostsQuery.dataUpdatedAt || 0;

  const hostColumns = useMemo<ColumnDef<BeaconHost, unknown>[]>(() => [
    {
      accessorKey: 'hostname',
      header: t('beacon.colHost'),
      cell: ({ row: { original: h } }) => <HostIdentityCell host={h} floorMs={hostsUpdatedAt} />,
    },
    {
      accessorKey: 'target_labels',
      header: t('beacon.colTargets'),
      enableSorting: false,
      cell: ({ row: { original: h } }) => {
        const labels = h.target_labels ?? [];
        if (labels.length === 0) return <span className="text-xs text-ink-muted">—</span>;
        const primary = labels[0]!;
        const rest = labels.length - 1;
        return (
          <div className="group/tgt flex max-w-[220px] min-w-0 items-center gap-1.5" title={labels.join('\n')}>
            <Mail className="h-3.5 w-3.5 shrink-0 text-ink-muted" aria-hidden />
            <span className="truncate text-xs text-ink">{primary}</span>
            <CopyButton
              text={primary}
              stopPropagation
              className="h-4 w-4 shrink-0 opacity-0 transition-opacity group-hover/tgt:opacity-100 focus-visible:opacity-100"
            />
            {rest > 0 && (
              <Badge size="sm" tone="neutral" className="shrink-0 font-mono text-[10px]">
                +{rest}
              </Badge>
            )}
          </div>
        );
      },
    },
    {
      accessorKey: 'os_version',
      header: t('beacon.colOs'),
      cell: ({ row: { original: h } }) => (
        <span className="block max-w-[180px] truncate text-xs text-ink-secondary" title={h.os_version || undefined}>
          {h.os_version || '—'}
        </span>
      ),
    },
    {
      accessorKey: 'public_ip',
      header: t('beacon.colNetwork'),
      cell: ({ row: { original: h } }) => {
        const firstInternal = h.internal_ips?.split(/[,;\n]+/)[0]?.trim() ?? '';
        return (
          <div className="group/net min-w-0">
            <div className="flex items-center gap-1 font-mono text-xs text-ink">
              <span>{h.public_ip || '—'}</span>
              {h.public_ip && (
                <CopyButton
                  text={h.public_ip}
                  stopPropagation
                  className="h-5 w-5 opacity-0 transition-opacity group-hover/net:opacity-100 focus-visible:opacity-100"
                />
              )}
            </div>
            {firstInternal && (
              <div className="mt-0.5 truncate font-mono text-[11px] text-ink-muted">{firstInternal}</div>
            )}
          </div>
        );
      },
    },
    {
      accessorKey: 'checkin_count',
      header: t('beacon.colCheckins'),
      meta: { align: 'right' },
      cell: ({ row: { original: h } }) => (
        <Badge size="sm" tone="neutral">{t('beacon.checkins', { count: h.checkin_count })}</Badge>
      ),
    },
    {
      accessorKey: 'last_seen_at',
      header: t('beacon.colLastSeen'),
      cell: ({ row: { original: h } }) => (
        <div className="whitespace-nowrap">
          <div className="text-xs font-medium text-ink">{formatRelativeTime(h.last_seen_at, locale)}</div>
          <div className="font-mono text-[11px] text-ink-muted tnum">{formatDateTime(h.last_seen_at)}</div>
        </div>
      ),
    },
    {
      id: 'actions',
      header: t('common.actions'),
      enableSorting: false,
      cell: ({ row: { original: h } }) => (
        <div className="flex items-center justify-end gap-1" onClick={e => e.stopPropagation()}>
          <Button size="xs" variant="secondary" onClick={() => selectHostRef.current(h.id)}>
            <Eye className="h-3.5 w-3.5" />
            {t('beacon.hostsDetail')}
          </Button>
          <ActionMenu
            items={[
              {
                label: t('beacon.copyFingerprint'),
                icon: <Copy className="h-3.5 w-3.5" />,
                onSelect: () => void copyWithToast(h.fingerprint, t('common.copied'), t('common.copyFailed')),
              },
              {
                label: t('common.delete'),
                icon: <Trash2 className="h-3.5 w-3.5" />,
                tone: 'danger',
                separatorBefore: true,
                onSelect: () => void removeHostRef.current(h),
              },
            ]}
          />
        </div>
      ),
    },
  ], [locale, hostsUpdatedAt, t]);

  const runColumns = useMemo<ColumnDef<PayloadRun, unknown>[]>(() => [
    {
      accessorKey: 'received_at',
      header: t('beacon.runs.colTime'),
      cell: ({ row: { original: r } }) => (
        <div className="whitespace-nowrap">
          <div className="text-xs font-medium text-ink">{formatRelativeTime(r.received_at, locale)}</div>
          <div className="font-mono text-[11px] text-ink-muted tnum">{formatDateTime(r.received_at, true)}</div>
        </div>
      ),
    },
    {
      accessorKey: 'hostname',
      header: t('beacon.runs.colHost'),
      cell: ({ row: { original: r } }) => {
        const identityText = [r.domain, r.username].filter(Boolean).join('\\');
        return (
          <div className="min-w-0 max-w-[220px]">
            <div className="flex items-center gap-1.5">
              <span className="truncate text-xs font-medium text-ink">{r.hostname || t('beacon.runs.hostUnbound')}</span>
              {!r.host_id && <Badge size="sm" tone="neutral">{t('beacon.runs.hostUnbound')}</Badge>}
            </div>
            <div className="mt-0.5 flex items-center gap-1.5 truncate text-[11px] text-ink-muted">
              {identityText && <span className="truncate">{identityText}</span>}
              {r.source_ip && <span className="font-mono">{r.source_ip}</span>}
            </div>
          </div>
        );
      },
    },
    {
      accessorKey: 'target_label',
      header: t('beacon.runs.colTarget'),
      cell: ({ row: { original: r } }) => (
        <div className="min-w-0 max-w-[230px]">
          <div className="truncate text-xs font-medium text-ink" title={r.target_label || r.artifact_filename || undefined}>
            {r.target_label || r.artifact_filename || t('beacon.payloads.manual')}
          </div>
          <div className="mt-0.5 flex items-center gap-1 font-mono text-[11px] text-ink-muted">
            <span className="truncate" title={r.payload_id}>{r.payload_id.slice(0, 12)}…</span>
            <CopyButton text={r.payload_id} stopPropagation className="h-4 w-4 shrink-0" />
            <span className="text-border-strong">·</span>
            <span className="truncate" title={r.session_id}>{r.session_id.slice(0, 8)}</span>
          </div>
        </div>
      ),
    },
    {
      accessorKey: 'listener_id',
      header: t('beacon.runs.colListener'),
      cell: ({ row: { original: r } }) => {
        const listenerLabel = r.listener_id ? (listenerNameById.get(r.listener_id) ?? r.listener_id) : '—';
        return (
          <div className="flex flex-wrap items-center gap-1">
            <Badge size="sm" tone="info">{listenerLabel}</Badge>
            {r.client_version && <Badge size="sm" tone="neutral">{r.client_version}</Badge>}
          </div>
        );
      },
    },
    {
      id: 'summary',
      header: t('beacon.runs.colSummary'),
      enableSorting: false,
      cell: ({ row: { original: r } }) => (
        <div className="flex flex-wrap items-center gap-1">
          <Badge size="sm" tone="neutral">{t('beacon.runs.obsCount', { count: r.observation_count ?? 0 })}</Badge>
          {(r.evidence_count ?? 0) > 0 && (
            <Badge size="sm" tone="brand">{t('beacon.runs.evCount', { count: r.evidence_count ?? 0 })}</Badge>
          )}
        </div>
      ),
    },
    {
      id: 'actions',
      header: t('common.actions'),
      enableSorting: false,
      cell: ({ row: { original: r } }) => (
        <div className="flex items-center justify-end gap-1" onClick={e => e.stopPropagation()}>
          <Button size="xs" variant="secondary" onClick={() => selectRunRef.current(r)}>
            <Eye className="h-3.5 w-3.5" />
            {t('beacon.runs.inspect')}
          </Button>
          <ActionMenu
            items={[
              ...(r.host_id ? [{
                label: t('beacon.runs.openHost'),
                icon: <Monitor className="h-3.5 w-3.5" />,
                onSelect: () => selectHostRef.current(r.host_id),
              }] : []),
              {
                label: t('beacon.runs.copyPayload'),
                icon: <Copy className="h-3.5 w-3.5" />,
                onSelect: () => void copyWithToast(r.payload_id, t('common.copied'), t('common.copyFailed')),
              },
              {
                label: t('beacon.runs.copySession'),
                icon: <Copy className="h-3.5 w-3.5" />,
                onSelect: () => void copyWithToast(r.session_id, t('common.copied'), t('common.copyFailed')),
              },
            ]}
          />
        </div>
      ),
    },
  ], [listenerNameById, locale, t]);

  return (
    <PageContainer>
      <PageHeader
        layout="responsive"
        title={t('nav.beacon')}
        description={t('beacon.subtitle')}
        badge={runningCount > 0 ? (
          <Badge tone="success" dot pulse size="sm">
            {runningCount} {t('beacon.listenerRunning')}
          </Badge>
        ) : undefined}
        actions={(
          <>
            <Button variant="secondary" size="sm" loading={busy === 'export-csv'} disabled={totalHosts === 0} onClick={() => void exportHostsCsv()}>
              <Download className="h-3.5 w-3.5" />{t('beacon.exportCsv')}
            </Button>
            <Button variant="secondary" size="sm" loading={hostsQuery.isFetching || runsQuery.isFetching || listenersQuery.isFetching} onClick={refresh}>
              {!(hostsQuery.isFetching || runsQuery.isFetching || listenersQuery.isFetching) && <RefreshCw className="h-3.5 w-3.5" />}
              {t('beacon.live.refresh')}
            </Button>
            <Button variant="primary" size="sm" onClick={() => openCreate()}>
              <Plus className="h-3.5 w-3.5" />{t('beacon.newListener')}
            </Button>
          </>
        )}
      />

      {error && (
        <div className="mb-4">
          <Alert tone="danger" title={error} />
        </div>
      )}

      {/* Grouped KPI Strip */}
      <section className="mb-5 grid grid-cols-2 gap-px overflow-hidden rounded-xl border border-border bg-border shadow-card @4xl/page:grid-cols-4">
        <StatCard
          grouped
          label={t('beacon.listeners')}
          value={<span>{formatNumber(runningCount)}<span className="text-base font-normal text-ink-muted"> / {formatNumber(listeners.length)}</span></span>}
          tone={runningCount > 0 ? 'success' : 'neutral'}
          icon={<Radio className="size-4" />}
          sub={t('beacon.kpi.listenersFoot', { running: runningCount, stopped: stoppedCount })}
        />
        <StatCard
          grouped
          label={t('beacon.kpi.active')}
          value={formatNumber(activeHostsTotal)}
          tone={activeHostsTotal > 0 ? 'brand' : 'neutral'}
          icon={<Activity className="size-4" />}
          sub={t('beacon.kpi.activeFoot', { time: latestSeen ? formatRelativeTime(latestSeen, locale) : '—' })}
          className={activity === 'active' ? 'bg-brand-soft/35' : undefined}
          onClick={() => {
            const next = activity === 'active' ? '' : 'active';
            setActivity(next);
            setPage(1);
            syncUrl({ activity: next, page: 1 });
          }}
        />
        <StatCard
          grouped
          label={t('beacon.kpi.total')}
          value={formatNumber(globalTotalHosts)}
          tone="info"
          icon={<Monitor className="size-4" />}
          sub={t('beacon.kpi.totalFoot')}
          onClick={() => {
            if (activity || listenerFilter) {
              setActivity('');
              setListenerFilter('');
              setPage(1);
              syncUrl({ activity: '', listener: '', page: 1 });
            }
          }}
        />
        <StatCard
          grouped
          label={t('beacon.kpi.lastSeen')}
          value={latestSeen ? formatRelativeTime(latestSeen, locale) : '—'}
          icon={<Clock className="size-4" />}
          sub={latestSeen ? formatDateTime(latestSeen) : t('beacon.hostsNone')}
        />
      </section>

      {/* Onboarding / Workspace */}
      {(() => {
        const activeTotal = viewMode === 'runs' ? totalRuns : totalHosts;
        const hostsWorkspace = (
          <DataSurface
            toolbar={(
              <div className="flex w-full flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  {listeners.length > 0 && listenersCollapsed && (
                    <Button size="xs" variant="secondary" onClick={() => setListenersCollapsed(false)}>
                      <PanelLeftOpen className="h-3.5 w-3.5" />
                      {t('beacon.sidebar.expand')} ({listeners.length})
                    </Button>
                  )}
                  <Segmented<ViewMode>
                    size="sm"
                    value={viewMode}
                    onChange={switchViewMode}
                    options={[
                      { value: 'hosts', label: t('beacon.view.hosts') },
                      { value: 'runs', label: t('beacon.view.runs') },
                    ]}
                  />
                  <SearchInput
                    className="w-full sm:w-56"
                    placeholder={viewMode === 'runs' ? t('beacon.runs.searchPh') : t('beacon.hostsSearch')}
                    value={q}
                    onChange={val => { setQ(val); setPage(1); syncUrl({ q: val, page: 1 }); }}
                  />
                  {viewMode === 'hosts' && (
                    <Segmented<HostActivity | ''>
                      size="sm"
                      value={activity}
                      onChange={v => { setActivity(v); setPage(1); syncUrl({ activity: v, page: 1 }); }}
                      options={[
                        { value: '', label: t('common.all') },
                        { value: 'active', label: t('beacon.activity.active') },
                        { value: 'offline', label: t('beacon.activity.offline') },
                        { value: 'history', label: t('beacon.activity.history') },
                      ]}
                    />
                  )}
                  {activeListenerObj && (
                    <Badge size="sm" tone="brand">
                      <Filter className="h-3 w-3" />
                      {activeListenerObj.name}
                      <button
                        type="button"
                        aria-label={t('beacon.clearListenerFilter')}
                        className="ml-0.5 rounded hover:bg-brand/15"
                        onClick={() => selectListenerFilter('')}
                      >
                        <X className="h-3 w-3" />
                      </button>
                    </Badge>
                  )}
                  {hasFilter && (
                    <Button size="xs" variant="ghost" onClick={resetFilters}>
                      {t('beacon.clearFilters')}
                    </Button>
                  )}
                </div>
                <Badge size="sm" tone="neutral">
                  {viewMode === 'runs' ? t('beacon.runs.section') : t('beacon.hostsSection')} · {activeTotal}
                </Badge>
              </div>
            )}
            footer={(
              <Pagination
                page={page}
                pageSize={pageSize}
                total={activeTotal}
                onPageChange={p => { setPage(p); syncUrl({ page: p }); }}
                onPageSizeChange={ps => { setPageSize(ps); setPage(1); syncUrl({ page: 1 }); }}
              />
            )}
          >
            {viewMode === 'runs' ? (
              <DataTable
                data={runs}
                columns={runColumns}
                rowKey={r => r.id}
                loading={runsQuery.isLoading}
                fetching={runsQuery.isFetching}
                error={runsQuery.error}
                onRetry={() => void runsQuery.refetch()}
                onRowClick={r => selectRun(r)}
                emptyState={(
                  <EmptyState
                    icon={<Activity className="h-5 w-5" />}
                    title={hasFilter ? t('beacon.runs.noMatch') : t('beacon.runs.none')}
                    description={hasFilter ? t('beacon.hostsNoMatchDesc') : t('beacon.runs.noneDesc')}
                    action={hasFilter ? (
                      <Button size="sm" variant="secondary" onClick={resetFilters}>
                        {t('beacon.clearFilters')}
                      </Button>
                    ) : (
                      <Button size="sm" variant="secondary" onClick={() => void navigate('/builder')}>
                        <Hammer className="h-3.5 w-3.5" />{t('beacon.goBuilder')}
                      </Button>
                    )}
                  />
                )}
              />
            ) : (
              <DataTable
                data={hosts}
                columns={hostColumns}
                rowKey={h => h.id}
                loading={hostsQuery.isLoading}
                fetching={hostsQuery.isFetching}
                error={hostsQuery.error}
                onRetry={() => void hostsQuery.refetch()}
                onRowClick={h => selectHost(h.id)}
                emptyState={(
                  <EmptyState
                    icon={<Monitor className="h-5 w-5" />}
                    title={hasFilter ? t('beacon.hostsNoMatch') : t('beacon.hostsNone')}
                    description={hasFilter ? t('beacon.hostsNoMatchDesc') : t('beacon.hostsNoneDesc')}
                    action={hasFilter ? (
                      <Button size="sm" variant="secondary" onClick={resetFilters}>
                        {t('beacon.clearFilters')}
                      </Button>
                    ) : (
                      <Button size="sm" variant="secondary" onClick={() => void navigate('/builder')}>
                        <Hammer className="h-3.5 w-3.5" />{t('beacon.goBuilder')}
                      </Button>
                    )}
                  />
                )}
              />
            )}
          </DataSurface>
        );

        if (!listenersQuery.isLoading && listeners.length === 0) {
          const noHostsAtAll = viewMode === 'hosts' && globalTotalHosts === 0 && hosts.length === 0;
          if (noHostsAtAll) {
            return (
              <div className="space-y-5">
                <BeaconOnboardingCard showSteps onOpenCreate={openCreate} />
                <DataSurface>
                  <EmptyState
                    icon={<Monitor className="h-5 w-5" />}
                    title={t('beacon.hostsNone')}
                    description={t('beacon.hostsNoneDesc')}
                  />
                </DataSurface>
              </div>
            );
          }

          return (
            <div className="space-y-4">
              <BeaconOnboardingCard onOpenCreate={openCreate} />
              {hostsWorkspace}
            </div>
          );
        }

        return (
          <div className={cn('grid items-start gap-5', listenersCollapsed ? 'grid-cols-1' : 'xl:grid-cols-[316px_minmax(0,1fr)]')}>
            {!listenersCollapsed && (
              <BeaconListenersRail
                listeners={listeners}
                runningCount={runningCount}
                stoppedCount={stoppedCount}
                globalTotalHosts={globalTotalHosts}
                listenerFilter={listenerFilter}
                busy={busy}
                onSelectListener={selectListenerFilter}
                onCreate={() => openCreate()}
                onCollapse={() => setListenersCollapsed(true)}
                onToggle={(l, start) => void toggleListener(l, start)}
                onEdit={openEdit}
                onRemove={l => void removeListener(l)}
              />
            )}
            {hostsWorkspace}
          </div>
        );
      })()}

      <Suspense fallback={null}>
        {listenerModalOpen && (
          <ListenerFormModal
            open={listenerModalOpen}
            onOpenChange={setListenerModalOpen}
            editing={editingListener}
            preset={listenerPreset}
            onSaved={refresh}
          />
        )}
      </Suspense>

      <BeaconDetailSheet
        selectedHostId={selectedHostId}
        selectedRunId={selectedRunId}
        hosts={hosts}
        hostsUpdatedAt={hostsUpdatedAt}
        listenerNameById={listenerNameById}
        onClose={() => { setSelectedHostId(''); setSelectedRunId(''); syncUrl({ host: '', run: '' }); }}
        onSelectRun={switchRunScope}
        onRefresh={refresh}
        onError={setError}
      />
    </PageContainer>
  );
}
