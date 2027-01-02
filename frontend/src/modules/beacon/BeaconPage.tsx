import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@/design-system';
import { toast } from 'sonner';
import {
  Activity, Clock, Copy, Download, ExternalLink, Eye, FileJson, Filter, Hammer,
  Mail, Monitor, PanelLeftClose, PanelLeftOpen, Pencil, Play, Plus, Radio, RefreshCw,
  Server, Square, Trash2, User, X,
} from 'lucide-react';
import {
  ActionMenu, Alert, Badge, Button, Card, CardHeader, CardTitle, Combobox, CopyButton, DataSurface,
  DataTable, EmptyState, Field, IconButton, Modal, ModalFooter, PageContainer, PageHeader,
  Pagination, SearchInput, Segmented, Select, Sheet, Skeleton, StatCard, useConfirm,
} from '@/design-system';
import { queryKeys } from '@/api/queryKeys';
import {
  deleteHost, deleteListener, getEvidenceQuota, getHost, getRun, listHosts, listListeners, listRuns,
  mergeHost, pinEvidence, revokeBeaconPayload, startListener, stopListener,
  type BeaconHost, type BeaconListener, type Evidence, type HostActivity, type PayloadRun,
} from '@/api/beacon';
import { useT } from '@/i18n';
import { copyWithToast } from '@/lib/clipboard';
import { cn } from '@/lib/cn';
import { downloadCsv } from '@/lib/csv';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { formatBytes, formatDateTime, formatNumber, formatRelativeTime } from '@/lib/format';
import { downloadJsonFile } from '@/lib/jsonFile';
import { useLiveInvalidation } from '@/lib/sse';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import type { ListenerPreset } from './ListenerFormModal';

const EvidenceGalleryPanel = lazy(() => import('./EvidenceGalleryPanel').then(m => ({ default: m.EvidenceGalleryPanel })));
const HostObservationsPanel = lazy(() => import('./HostObservationsPanel').then(m => ({ default: m.HostObservationsPanel })));
const ListenerFormModal = lazy(() => import('./ListenerFormModal').then(m => ({ default: m.ListenerFormModal })));

type ViewMode = 'hosts' | 'runs';
type DetailTab = 'observations' | 'evidence' | 'payloads' | 'raw';
type ListenerStatusFilter = 'all' | 'running' | 'stopped';

const VALID_ACTIVITY: ReadonlySet<string> = new Set(['active', 'offline', 'history']);
const ACTIVE_WINDOW_MS = 10 * 60 * 1000;

let minuteTickNow = Date.now();
const minuteListeners = new Set<() => void>();
let minuteTimer = 0;
function subscribeMinuteTick(cb: () => void): () => void {
  minuteListeners.add(cb);
  if (!minuteTimer) {
    minuteTimer = window.setInterval(() => {
      minuteTickNow = Date.now();
      for (const fn of minuteListeners) fn();
    }, 60_000);
  }
  return () => {
    minuteListeners.delete(cb);
    if (minuteListeners.size === 0 && minuteTimer) {
      window.clearInterval(minuteTimer);
      minuteTimer = 0;
    }
  };
}
function useMinuteNow(floorMs: number): number {
  const tick = useSyncExternalStore(subscribeMinuteTick, () => minuteTickNow, () => minuteTickNow);
  return Math.max(floorMs, tick);
}

function HostOnlineBadge({ lastSeenAt, floorMs }: { lastSeenAt: number | null; floorMs: number }) {
  const { t } = useT();
  const nowMs = useMinuteNow(floorMs);
  const online = isHostActive(lastSeenAt, nowMs);
  return (
    <Badge size="sm" tone={online ? 'success' : 'neutral'} dot pulse={online}>
      {online ? t('beacon.statusOnline') : t('beacon.statusOffline')}
    </Badge>
  );
}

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

function isHostActive(lastSeenAt: number | null, nowMs: number): boolean {
  return typeof lastSeenAt === 'number' && nowMs - lastSeenAt <= ACTIVE_WINDOW_MS;
}

function formatListenerEndpoint(l: BeaconListener): { display: string; copyAddr: string } {
  const bind = `${l.bind_addr}:${l.port}`;
  const cbHost = l.callback_host?.trim();
  if (cbHost && cbHost !== l.bind_addr) {
    const target = `${cbHost}:${l.port}`;
    return { display: `${bind} → ${target}`, copyAddr: target };
  }
  return { display: bind, copyAddr: bind };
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
  const [listenerSearch, setListenerSearch] = useState('');
  const [listenerStatusFilter, setListenerStatusFilter] = useState<ListenerStatusFilter>('all');
  const [listenersCollapsed, setListenersCollapsed] = useState(false);
  const [page, setPage] = useState(() => parsePageParam(searchParams.get('page')));
  const [pageSize, setPageSize] = useState(20);
  const [selectedHostId, setSelectedHostId] = useState(() => searchParams.get('host') ?? '');
  const [selectedRunId, setSelectedRunId] = useState(() => searchParams.get('run') ?? '');
  const [detailTab, setDetailTab] = useState<DetailTab>('observations');

  const [editingListener, setEditingListener] = useState<BeaconListener | null>(null);
  const [listenerPreset, setListenerPreset] = useState<ListenerPreset | null>(null);
  const [listenerModalOpen, setListenerModalOpen] = useState(false);
  const [busy, setBusy] = useState('');
  const [error, setError] = useState('');
  const [revoked, setRevoked] = useState<ReadonlySet<string>>(new Set());
  const [mergeOpen, setMergeOpen] = useState(false);
  const [mergeSourceId, setMergeSourceId] = useState('');
  const [mergeCandidates, setMergeCandidates] = useState<BeaconHost[]>([]);

  const errText = (e: unknown): string => (e instanceof Error ? e.message : t('beacon.listenerOpFailed'));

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
  const runDetailQuery = useQuery({
    queryKey: queryKeys.beacon.runDetail(selectedRunId),
    queryFn: () => getRun(selectedRunId),
    enabled: Boolean(selectedRunId),
  });
  const effectiveHostId = selectedHostId || runDetailQuery.data?.run.host_id || '';
  const detailQuery = useQuery({
    queryKey: queryKeys.beacon.hostDetail(effectiveHostId),
    queryFn: () => getHost(effectiveHostId),
    enabled: Boolean(effectiveHostId),
  });
  const quotaQuery = useQuery({
    queryKey: queryKeys.beacon.evidenceQuota,
    queryFn: getEvidenceQuota,
    staleTime: 30_000,
    enabled: Boolean(selectedHostId || selectedRunId),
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
  const selectedHost = detailQuery.data?.host ?? runDetailQuery.data?.host ?? hosts.find(h => h.id === effectiveHostId) ?? null;
  const activeRun = runDetailQuery.data?.run ?? detailQuery.data?.runs?.find(r => r.id === selectedRunId) ?? null;
  const hostRuns = useMemo(() => detailQuery.data?.runs ?? [], [detailQuery.data]);
  const scopedObservations = useMemo(
    () => (selectedRunId ? (runDetailQuery.data?.observations ?? []) : (detailQuery.data?.observations ?? [])),
    [selectedRunId, runDetailQuery.data, detailQuery.data],
  );
  const scopedEvidence = useMemo(
    () => (selectedRunId ? (runDetailQuery.data?.evidence ?? []) : (detailQuery.data?.evidence ?? [])),
    [selectedRunId, runDetailQuery.data, detailQuery.data],
  );
  const displayHost = useMemo<BeaconHost | null>(() => {
    if (selectedHost) return selectedHost;
    if (!activeRun) return null;
    return {
      id: activeRun.host_id || activeRun.id,
      fingerprint: '',
      hostname: activeRun.hostname || 'Unknown',
      username: activeRun.username || '',
      domain: activeRun.domain || '',
      os_version: activeRun.os_version || '',
      mac_addresses: '',
      internal_ips: '',
      public_ip: activeRun.source_ip || '',
      first_seen_at: activeRun.started_at,
      last_seen_at: activeRun.received_at,
      checkin_count: 1,
      created_at: activeRun.created_at,
      updated_at: activeRun.received_at,
    };
  }, [selectedHost, activeRun]);

  const runningCount = useMemo(() => listeners.filter(l => l.status === 'running').length, [listeners]);
  const stoppedCount = listeners.length - runningCount;
  const latestSeen = useMemo(() => hosts[0]?.last_seen_at ?? runs[0]?.received_at ?? null, [hosts, runs]);
  const activeListenerObj = useMemo(() => listeners.find(l => l.id === listenerFilter) ?? null, [listeners, listenerFilter]);
  const listenerNameById = useMemo(() => new Map(listeners.map(l => [l.id, l.name])), [listeners]);

  const visibleListeners = useMemo(() => {
    const needle = listenerSearch.trim().toLowerCase();
    return listeners.filter(l => {
      if (listenerStatusFilter !== 'all' && l.status !== listenerStatusFilter) return false;
      if (!needle) return true;
      return l.name.toLowerCase().includes(needle)
        || l.bind_addr.toLowerCase().includes(needle)
        || l.callback_host.toLowerCase().includes(needle)
        || String(l.port).includes(needle);
    });
  }, [listeners, listenerSearch, listenerStatusFilter]);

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

  const revoke = async (payloadId: string) => {
    const ok = await confirm({
      title: t('beacon.revoke.confirmTitle'),
      description: t('beacon.revoke.confirmDesc', { payloadId }),
      confirmLabel: t('beacon.revoke.confirmBtn'),
      danger: true,
    });
    if (!ok) return;
    setBusy(`rev:${payloadId}`);
    setError('');
    try {
      await revokeBeaconPayload(payloadId);
      setRevoked(prev => new Set(prev).add(payloadId));
      toast.success(t('beacon.revoke.done'));
      void qc.invalidateQueries({ queryKey: queryKeys.beacon.hostDetail(selectedHostId) });
      void qc.invalidateQueries({ queryKey: queryKeys.beacon.all });
      void qc.invalidateQueries({ queryKey: queryKeys.builder.payloadsAll });
    } catch (e) {
      const msg = errText(e);
      setError(msg);
      toast.error(msg);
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
          t('beacon.hostsMac'), t('beacon.fingerprint'), t('beacon.hostsFirstSeen'), t('beacon.hostsLastSeen'),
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

  const exportDetailJson = () => {
    if (selectedRunId && runDetailQuery.data) {
      downloadJsonFile(runDetailQuery.data, `run-${runDetailQuery.data.run.session_id || runDetailQuery.data.run.id}.json`);
      return;
    }
    if (!detailQuery.data) return;
    downloadJsonFile(detailQuery.data, `host-${detailQuery.data.host.hostname || detailQuery.data.host.id}.json`);
  };

  const openMerge = async () => {
    if (!effectiveHostId) return;
    setMergeSourceId('');
    try {
      const all = await fetchAllPages((p, ps) => listHosts(p, ps, '', '', ''), { pageSize: 100 });
      setMergeCandidates(all.filter(h => h.id !== effectiveHostId));
      setMergeOpen(true);
    } catch (e) {
      const msg = errText(e);
      setError(msg);
      toast.error(msg);
    }
  };

  const submitMerge = async () => {
    if (!effectiveHostId || !mergeSourceId) return;
    setBusy('merge-host');
    setError('');
    try {
      await mergeHost(effectiveHostId, mergeSourceId);
      toast.success(t('beacon.mergeHostDone'));
      setMergeOpen(false);
      setMergeSourceId('');
      refresh();
    } catch (e) {
      const msg = errText(e);
      setError(msg);
      toast.error(msg);
    } finally {
      setBusy('');
    }
  };

  const toggleEvidencePin = async (ev: Evidence) => {
    try {
      await pinEvidence(ev.id, !ev.pinned);
      if (effectiveHostId) void detailQuery.refetch();
      if (selectedRunId) void runDetailQuery.refetch();
      void quotaQuery.refetch();
    } catch (e) {
      const msg = errText(e);
      setError(msg);
      toast.error(msg);
    }
  };

  const selectHost = (id: string) => {
    setSelectedHostId(id);
    setSelectedRunId('');
    setDetailTab('observations');
    syncUrl({ host: id, run: '' });
  };
  const selectRun = (r: PayloadRun) => {
    setSelectedRunId(r.id);
    setSelectedHostId(r.host_id || '');
    setDetailTab('observations');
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

  const runScopeOptions = useMemo(() => [
    { value: '', label: t('beacon.runs.scopeAll', { count: hostRuns.length }) },
    ...hostRuns.map((r, idx) => {
      const labelTarget = r.target_label || r.artifact_filename || r.session_id.slice(0, 8);
      const counts = `${t('beacon.runs.obsCount', { count: r.observation_count ?? 0 })} / ${t('beacon.runs.evCount', { count: r.evidence_count ?? 0 })}`;
      return {
        value: r.id,
        label: `#${hostRuns.length - idx} · ${formatDateTime(r.received_at, true)} · ${labelTarget} (${counts})`,
      };
    }),
  ], [hostRuns, t]);

  return (
    <PageContainer>
      <PageHeader
        layout="responsive"
        title={t('beacon.title')}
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
          label={t('beacon.kpi.listeners')}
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
                        { value: '', label: t('beacon.activity.all') },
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
                <Card>
                  <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border px-5 py-4">
                    <div>
                      <h3 className="text-sm font-semibold text-ink">{t('beacon.onboardingTitle')}</h3>
                      <p className="mt-0.5 text-xs text-ink-muted">{t('beacon.onboardingDesc')}</p>
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                      <Button size="sm" variant="secondary" onClick={() => openCreate({ name: 'HTTPS-443', port: 443 })}>
                        <Radio className="h-3.5 w-3.5" />{t('beacon.quickPreset443')}
                      </Button>
                      <Button size="sm" variant="secondary" onClick={() => openCreate({ name: 'Test-8443', port: 8443 })}>
                        <Radio className="h-3.5 w-3.5" />{t('beacon.quickPreset8443')}
                      </Button>
                      <Button size="sm" variant="primary" onClick={() => openCreate()}>
                        <Plus className="h-3.5 w-3.5" />{t('beacon.newListener')}
                      </Button>
                    </div>
                  </div>
                  <div className="grid gap-3 p-4 md:grid-cols-3">
                    {[
                      { num: '01', title: t('beacon.onboardingStep1Title'), desc: t('beacon.onboardingStep1Desc'), icon: Radio },
                      { num: '02', title: t('beacon.onboardingStep2Title'), desc: t('beacon.onboardingStep2Desc'), icon: Hammer },
                      { num: '03', title: t('beacon.onboardingStep3Title'), desc: t('beacon.onboardingStep3Desc'), icon: Server },
                    ].map(step => {
                      const Icon = step.icon;
                      return (
                        <div key={step.num} className="rounded-xl border border-border bg-surface-muted/25 p-3.5">
                          <div className="flex items-center justify-between">
                            <span className="font-mono text-[11px] font-semibold text-brand-ink">{step.num}</span>
                            <Icon className="h-4 w-4 text-ink-muted" aria-hidden />
                          </div>
                          <p className="mt-2 text-xs font-semibold text-ink">{step.title}</p>
                          <p className="mt-1 text-[11px] leading-relaxed text-ink-muted">{step.desc}</p>
                        </div>
                      );
                    })}
                  </div>
                </Card>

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
              <Card>
                <div className="flex flex-wrap items-center justify-between gap-3 px-5 py-3.5">
                  <div className="min-w-0">
                    <h3 className="text-sm font-semibold text-ink">{t('beacon.onboardingTitle')}</h3>
                    <p className="mt-0.5 text-xs text-ink-muted">{t('beacon.onboardingDesc')}</p>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <Button size="sm" variant="secondary" onClick={() => openCreate({ name: 'HTTPS-443', port: 443 })}>
                      <Radio className="h-3.5 w-3.5" />{t('beacon.quickPreset443')}
                    </Button>
                    <Button size="sm" variant="secondary" onClick={() => openCreate({ name: 'Test-8443', port: 8443 })}>
                      <Radio className="h-3.5 w-3.5" />{t('beacon.quickPreset8443')}
                    </Button>
                    <Button size="sm" variant="primary" onClick={() => openCreate()}>
                      <Plus className="h-3.5 w-3.5" />{t('beacon.newListener')}
                    </Button>
                  </div>
                </div>
              </Card>
              {hostsWorkspace}
            </div>
          );
        }

        return (
        /* Master-Detail Workspace: Collapsible Scrollable Listener Rail (Left) + Hosts DataTable (Right) */
        <div className={cn('grid items-start gap-5', listenersCollapsed ? 'grid-cols-1' : 'xl:grid-cols-[316px_minmax(0,1fr)]')}>
          {/* Left Rail: Listeners */}
          {!listenersCollapsed && (
          <Card className="xl:sticky xl:top-6">
            <CardHeader className="px-4 py-3">
              <div className="flex items-center gap-2">
                <CardTitle>{t('beacon.listenersSection')}</CardTitle>
                <Badge size="sm" tone="neutral">{listeners.length}</Badge>
              </div>
              <div className="flex items-center gap-1">
                <IconButton
                  label={t('beacon.newListener')}
                  variant="secondary"
                  onClick={() => openCreate()}
                >
                  <Plus className="h-3.5 w-3.5" />
                </IconButton>
                <IconButton
                  label={t('beacon.sidebar.collapse')}
                  variant="ghost"
                  onClick={() => setListenersCollapsed(true)}
                >
                  <PanelLeftClose className="h-4 w-4" />
                </IconButton>
              </div>
            </CardHeader>

            {/* Listener search & status filter when multiple listeners exist */}
            {listeners.length > 3 && (
              <div className="space-y-2 border-b border-border bg-surface-muted/25 px-3 py-2.5">
                <SearchInput
                  placeholder={t('beacon.listenerSearch')}
                  value={listenerSearch}
                  onChange={setListenerSearch}
                />
                <Segmented<ListenerStatusFilter>
                  size="sm"
                  className="w-full justify-between"
                  value={listenerStatusFilter}
                  onChange={setListenerStatusFilter}
                  options={[
                    { value: 'all', label: t('beacon.activity.all'), count: listeners.length },
                    { value: 'running', label: t('beacon.listenerRunning'), count: runningCount },
                    { value: 'stopped', label: t('beacon.listenerStopped'), count: stoppedCount },
                  ]}
                />
              </div>
            )}

            {/* Pinned "All Listeners" row */}
            <div className="border-b border-border p-1.5">
              <button
                type="button"
                onClick={() => selectListenerFilter('')}
                className={cn(
                  'flex w-full items-center justify-between rounded-lg px-2.5 py-2 text-left text-xs font-medium transition-colors',
                  listenerFilter === ''
                    ? 'bg-brand-soft/60 text-brand-ink'
                    : 'text-ink-secondary hover:bg-surface-hover hover:text-ink',
                )}
              >
                <span className="inline-flex items-center gap-2">
                  <Server className="h-3.5 w-3.5" aria-hidden />
                  {t('beacon.allListenersCard')}
                </span>
                <Badge size="sm" tone={listenerFilter === '' ? 'brand' : 'neutral'}>{globalTotalHosts}</Badge>
              </button>
            </div>

            {/* Scrollable compact listener list */}
            <div className="max-h-[540px] divide-y divide-border/70 overflow-y-auto overscroll-contain">
              {visibleListeners.map(l => {
                const selected = listenerFilter === l.id;
                const running = l.status === 'running';
                const { display, copyAddr } = formatListenerEndpoint(l);
                const toggling = busy === `start:${l.id}` || busy === `stop:${l.id}`;
                return (
                  <div
                    key={l.id}
                    className={cn(
                      'group flex items-center gap-2 px-3 py-2.5 transition-colors',
                      selected
                        ? 'bg-brand-soft/35 shadow-[inset_3px_0_0_0_var(--brand)]'
                        : 'hover:bg-surface-hover/55',
                    )}
                  >
                    <button
                      type="button"
                      aria-label={l.name}
                      className="min-w-0 flex-1 text-left"
                      title={t('beacon.listenerHostsFilter')}
                      onClick={() => selectListenerFilter(selected ? '' : l.id)}
                    >
                      <div className="flex items-center gap-2">
                        <span className="relative flex h-2 w-2 shrink-0" aria-hidden>
                          {running && <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-success opacity-60" />}
                          <span className={cn('relative inline-flex h-2 w-2 rounded-full', running ? 'bg-success' : 'bg-ink-muted/45')} />
                        </span>
                        <span className={cn('truncate text-xs font-semibold', selected ? 'text-brand-ink' : 'text-ink')}>
                          {l.name}
                        </span>
                        {l.codec_mode && l.codec_mode !== 'auto' && (
                          <Badge size="sm" tone="info" className="shrink-0 font-mono text-[10px]">
                            {l.codec_mode}
                          </Badge>
                        )}
                      </div>
                      <div className="mt-0.5 truncate pl-4 font-mono text-[11px] text-ink-muted" title={display}>
                        {display}
                      </div>
                      {running && l.started_at && (
                        <div className="mt-0.5 truncate pl-4 font-mono text-[10px] text-ink-muted/80 tnum" title={formatDateTime(l.started_at, true)}>
                          {t('beacon.listenerStartedAt', { time: formatRelativeTime(l.started_at, locale) })}
                        </div>
                      )}
                    </button>

                    <div className="flex shrink-0 items-center gap-0.5">
                      <IconButton
                        label={running ? t('beacon.listenerStop') : t('beacon.listenerStart')}
                        variant="ghost"
                        loading={toggling}
                        onClick={() => void toggleListener(l, !running)}
                        className={running ? 'text-success-ink hover:text-ink' : 'text-ink-muted hover:text-brand-ink'}
                      >
                        {running ? <Square className="h-3.5 w-3.5" /> : <Play className="h-3.5 w-3.5" />}
                      </IconButton>
                      <ActionMenu
                        items={[
                          {
                            label: t('beacon.buildWithListener'),
                            icon: <Hammer className="h-3.5 w-3.5" />,
                            onSelect: () => void navigate(`/builder?listener=${encodeURIComponent(l.id)}`),
                          },
                          {
                            label: t('beacon.listenerCopyAddrBtn'),
                            icon: <Copy className="h-3.5 w-3.5" />,
                            onSelect: () => void copyWithToast(copyAddr, t('beacon.listenerCopied'), t('common.copyFailed')),
                          },
                          {
                            label: t('common.edit'),
                            icon: <Pencil className="h-3.5 w-3.5" />,
                            onSelect: () => openEdit(l),
                          },
                          {
                            label: t('common.delete'),
                            icon: <Trash2 className="h-3.5 w-3.5" />,
                            tone: 'danger',
                            separatorBefore: true,
                            onSelect: () => void removeListener(l),
                          },
                        ]}
                      />
                    </div>
                  </div>
                );
              })}

              {visibleListeners.length === 0 && (
                <div className="px-4 py-8 text-center text-xs text-ink-muted">
                  {t('common.noResults')}
                </div>
              )}
            </div>
          </Card>
          )}

          {/* Right Main Workspace: Checked-in Hosts DataTable */}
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

      {/* Host / Run Detail Sheet */}
      <Sheet
        open={Boolean(selectedHostId || selectedRunId)}
        onOpenChange={open => { if (!open) { setSelectedHostId(''); setSelectedRunId(''); syncUrl({ host: '', run: '' }); } }}
        width="xl"
        expandable
        title={selectedHost ? (
          <span className="inline-flex flex-wrap items-center gap-2">
            <span>{selectedHost.hostname || selectedHost.id}</span>
            <HostOnlineBadge lastSeenAt={selectedHost.last_seen_at} floorMs={hostsUpdatedAt} />
            <Badge size="sm" tone="neutral">{t('beacon.checkins', { count: selectedHost.checkin_count })}</Badge>
            {activeRun && (
              <Badge size="sm" tone="brand" className="font-mono">
                {t('beacon.runs.session')} {activeRun.session_id.slice(0, 8)}
              </Badge>
            )}
          </span>
        ) : activeRun ? (
          <span className="inline-flex flex-wrap items-center gap-2">
            <span>{activeRun.hostname || t('beacon.runs.detailTitle')}</span>
            <Badge size="sm" tone="brand" className="font-mono">
              {t('beacon.runs.session')} {activeRun.session_id}
            </Badge>
          </span>
        ) : t('beacon.hostsDetail')}
        description={selectedHost ? (
          <span className="flex flex-wrap items-center gap-x-1.5 gap-y-1 text-xs">
            <span className="inline-flex items-center gap-1">
              <span>{t('beacon.fingerprint')}:</span>
              <code className="inline-block rounded bg-surface-muted px-1.5 py-0.5 font-mono leading-tight text-ink">{selectedHost.fingerprint}</code>
              <CopyButton text={selectedHost.fingerprint} className="h-5 w-5" />
            </span>
            <span>· {t('beacon.hostsFirstSeen')}: {formatDateTime(selectedHost.first_seen_at)}</span>
            <span>· {t('beacon.hostsLastSeen')}: {formatDateTime(selectedHost.last_seen_at)}</span>
          </span>
        ) : activeRun ? (
          <span className="flex flex-wrap items-center gap-x-1.5 gap-y-1 text-xs">
            <span className="inline-flex items-center gap-1">
              <span>{t('beacon.hostsPayloadId')}:</span>
              <code className="inline-block rounded bg-surface-muted px-1.5 py-0.5 font-mono leading-tight text-ink">{activeRun.payload_id}</code>
              <CopyButton text={activeRun.payload_id} className="h-5 w-5" />
            </span>
            <span>· {activeRun.source_ip || '—'}</span>
            <span>· {formatDateTime(activeRun.received_at, true)}</span>
          </span>
        ) : undefined}
      >
        <div className="space-y-4">
          {(hostRuns.length > 0 || Boolean(selectedRunId)) && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface-muted/30 px-3 py-2 text-xs">
              <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
                <span className="shrink-0 font-medium text-ink-secondary">{t('beacon.runs.scopeLabel')}</span>
                {hostRuns.length > 0 && (
                  <Select
                    size="sm"
                    ariaLabel={t('beacon.runs.scopeLabel')}
                    className="min-w-[260px] max-w-full flex-1 sm:max-w-[440px]"
                    value={selectedRunId}
                    onValueChange={switchRunScope}
                    options={runScopeOptions}
                    allowEmpty
                  />
                )}
                {selectedRunId && activeRun && (
                  <span className="inline-flex flex-wrap items-center gap-1.5 text-[11px] text-brand-ink">
                    <span>{t('beacon.runs.scopeBanner', { session: activeRun.session_id.slice(0, 12) })}</span>
                    {activeRun.target_label && <Badge size="sm" tone="brand">{activeRun.target_label}</Badge>}
                    {activeRun.source_ip && <span className="font-mono text-ink-muted">{activeRun.source_ip}</span>}
                  </span>
                )}
              </div>
              {selectedRunId && effectiveHostId && (
                <Button size="xs" variant="ghost" onClick={() => switchRunScope('')}>
                  {t('beacon.runs.scopeReset')}
                </Button>
              )}
            </div>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
            <Segmented<DetailTab>
              size="sm"
              value={detailTab}
              onChange={setDetailTab}
              options={[
                { value: 'observations', label: t('beacon.drawer.tabObservations'), count: scopedObservations.length },
                { value: 'evidence', label: t('beacon.drawer.tabShots'), count: scopedEvidence.length },
                ...(effectiveHostId ? [{ value: 'payloads' as const, label: t('beacon.drawer.tabPayloads'), count: detailQuery.data?.links?.length ?? 0 }] : []),
                { value: 'raw', label: t('beacon.drawer.tabRaw') },
              ]}
            />
            <div className="flex items-center gap-1.5">
              {effectiveHostId && (
                <Button size="xs" variant="secondary" onClick={() => void openMerge()}>
                  {t('beacon.mergeHost')}
                </Button>
              )}
              <Button size="xs" variant="secondary" disabled={selectedRunId ? !runDetailQuery.data : !detailQuery.data} onClick={exportDetailJson}>
                <FileJson className="h-3.5 w-3.5" />{selectedRunId ? t('beacon.runs.exportJson') : t('beacon.exportJson')}
              </Button>
              <Button
                size="xs"
                variant="secondary"
                loading={detailQuery.isFetching || runDetailQuery.isFetching}
                onClick={() => {
                  if (effectiveHostId) void detailQuery.refetch();
                  if (selectedRunId) void runDetailQuery.refetch();
                }}
              >
                {!(detailQuery.isFetching || runDetailQuery.isFetching) && <RefreshCw className="h-3.5 w-3.5" />}
                {t('beacon.live.refresh')}
              </Button>
            </div>
          </div>

          {((selectedRunId && runDetailQuery.isLoading) || (!selectedRunId && detailQuery.isLoading)) && (
            <p className="text-xs text-ink-muted">{t('common.loading')}</p>
          )}
          {(selectedRunId ? runDetailQuery.error : detailQuery.error) && (
            <Alert
              tone="danger"
              title={t('beacon.detailLoadFailed')}
              action={(
                <Button
                  size="xs"
                  variant="secondary"
                  onClick={() => {
                    if (selectedRunId) void runDetailQuery.refetch();
                    else void detailQuery.refetch();
                  }}
                >
                  {t('common.retry')}
                </Button>
              )}
            >
              {errText(selectedRunId ? runDetailQuery.error : detailQuery.error)}
            </Alert>
          )}

          {displayHost && detailTab === 'observations' && (
            <Suspense fallback={<Skeleton className="h-48 w-full rounded-xl" />}>
              <HostObservationsPanel
                host={displayHost}
                observations={scopedObservations}
              />
            </Suspense>
          )}

          {detailTab === 'evidence' && (
            <div className="space-y-3">
              {quotaQuery.data && (() => {
                const capBytes = quotaQuery.data.max_bytes || 2 * 1024 * 1024 * 1024;
                const pct = Math.min(100, Math.round((quotaQuery.data.bytes / capBytes) * 100));
                return (
                  <div className="space-y-1.5 rounded-xl border border-border bg-surface-muted/25 px-3.5 py-2.5 text-xs">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="font-medium text-ink">
                        {t('beacon.evidence.quota', {
                          files: quotaQuery.data.files,
                          pinned: quotaQuery.data.pinned_files,
                          bytes: formatBytes(quotaQuery.data.bytes),
                        })}
                      </span>
                      <span className="font-mono text-[11px] text-ink-muted tnum">{pct}% / {formatBytes(capBytes)}</span>
                    </div>
                    <div className="h-1.5 overflow-hidden rounded-full bg-surface-muted">
                      <div
                        className={cn(
                          'h-full rounded-full transition-all',
                          pct >= 85 ? 'bg-danger' : pct >= 60 ? 'bg-warning' : 'bg-brand',
                        )}
                        style={{ width: `${Math.max(quotaQuery.data.bytes > 0 ? 2 : 0, pct)}%` }}
                      />
                    </div>
                    {quotaQuery.data.max_pinned_global_files && (
                      <p className="font-mono text-[11px] text-ink-muted tnum">
                        {t('beacon.evidence.pinnedDetail', {
                          bytes: formatBytes(quotaQuery.data.pinned_bytes ?? 0),
                          maxFiles: quotaQuery.data.max_pinned_global_files,
                          maxBytes: formatBytes(quotaQuery.data.max_pinned_global_bytes ?? 0),
                          campaignFiles: quotaQuery.data.max_pinned_per_campaign_files ?? 50,
                          campaignBytes: formatBytes(quotaQuery.data.max_pinned_per_campaign_bytes ?? 0),
                        })}
                      </p>
                    )}
                  </div>
                );
              })()}
              <Suspense fallback={<Skeleton className="h-48 w-full rounded-xl" />}>
                <EvidenceGalleryPanel
                  evidence={scopedEvidence}
                  onTogglePin={ev => void toggleEvidencePin(ev)}
                />
              </Suspense>
            </div>
          )}

          {detailTab === 'payloads' && (
            <div className="space-y-5">
              <div className="space-y-2.5">
                <h4 className="text-xs font-semibold text-ink">
                  {t('beacon.payloads.title', { count: detailQuery.data?.links?.length ?? 0 })}
                </h4>
                {detailQuery.data?.links?.length ? (
                  <div className="space-y-2">
                    {detailQuery.data.links.map(link => {
                      const isRevoked = revoked.has(link.payload_id) || link.payload_status === 'revoked' || link.payload_status === 'expired';
                      return (
                        <div key={link.payload_id} className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface px-3.5 py-2.5 text-xs shadow-xs">
                          <div className="min-w-0 space-y-1">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="font-mono font-medium text-ink">{link.payload_id}</span>
                              <CopyButton text={link.payload_id} className="h-5 w-5" />
                              <span className="text-ink-muted">{link.target_label || link.target_id || t('beacon.payloads.manual')}</span>
                              {link.campaign_id && (
                                <Button size="xs" variant="ghost" onClick={() => void navigate(`/campaigns/${link.campaign_id}`)}>
                                  <ExternalLink className="h-3 w-3" />{t('beacon.drawer.goCampaign')}
                                </Button>
                              )}
                              {link.payload_status && (
                                <Badge size="sm" tone={link.payload_status === 'active' ? 'success' : 'danger'} dot>{link.payload_status}</Badge>
                              )}
                              <Badge size="sm" tone="neutral">{t('beacon.checkins', { count: link.checkin_count })}</Badge>
                            </div>
                            <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 font-mono text-[11px] text-ink-muted tnum">
                              <span>{t('beacon.hostsFirstSeen')}: {formatDateTime(link.first_seen_at)}</span>
                              <span>{t('beacon.hostsLastSeen')}: {formatDateTime(link.last_seen_at)}</span>
                            </div>
                          </div>
                          <Button size="xs" variant="dangerOutline" disabled={isRevoked} loading={busy === `rev:${link.payload_id}`} onClick={() => void revoke(link.payload_id)}>
                            {isRevoked ? t('beacon.revoke.revoked') : t('beacon.revoke.action')}
                          </Button>
                        </div>
                      );
                    })}
                  </div>
                ) : <EmptyState title={t('beacon.payloads.empty')} />}
              </div>

              <div className="space-y-2.5">
                <h4 className="text-xs font-semibold text-ink">
                  {t('beacon.runs.title', { count: detailQuery.data?.runs?.length ?? 0 })}
                </h4>
                {detailQuery.data?.runs?.length ? (
                  <div className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-surface text-xs">
                    {detailQuery.data.runs.map(r => {
                      const listenerLabel = r.listener_id ? (listenerNameById.get(r.listener_id) ?? r.listener_id) : '';
                      const showStarted = Boolean(r.started_at && r.started_at !== r.received_at);
                      const isSelectedRun = r.id === selectedRunId;
                      return (
                        <div
                          key={r.id}
                          className={cn(
                            'flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-ink-secondary',
                            isSelectedRun && 'bg-brand-soft/30',
                          )}
                        >
                          <div className="min-w-0 space-y-1">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <span className="font-mono font-medium text-ink">{t('beacon.runs.session')} {r.session_id}</span>
                              {r.target_label && <Badge size="sm" tone="brand">{r.target_label}</Badge>}
                              {r.client_version && (
                                <Badge size="sm" tone="neutral">{t('beacon.runs.clientVersion', { version: r.client_version })}</Badge>
                              )}
                              {listenerLabel && (
                                <Badge size="sm" tone="info">{listenerLabel}</Badge>
                              )}
                              {typeof r.observation_count === 'number' && (
                                <Badge size="sm" tone="neutral">{t('beacon.runs.obsCount', { count: r.observation_count })}</Badge>
                              )}
                              {(r.evidence_count ?? 0) > 0 && (
                                <Badge size="sm" tone="brand">{t('beacon.runs.evCount', { count: r.evidence_count ?? 0 })}</Badge>
                              )}
                            </div>
                            {r.payload_id && (
                              <div className="flex items-center gap-1 font-mono text-[11px] text-ink-muted">
                                <span title={r.payload_id}>{t('beacon.hostsPayloadId')}: {r.payload_id.slice(0, 16)}…</span>
                                <CopyButton text={r.payload_id} className="h-4 w-4" />
                              </div>
                            )}
                          </div>
                          <div className="flex items-center gap-2.5">
                            <div className="text-right font-mono text-[11px] text-ink-muted tnum">
                              <div>{r.source_ip || '—'} · {formatDateTime(r.received_at, true)}</div>
                              {showStarted && (
                                <div className="mt-0.5 text-[10px]">
                                  {t('beacon.runs.startedAt', { time: formatDateTime(r.started_at, true) })}
                                </div>
                              )}
                            </div>
                            <Button
                              size="xs"
                              variant={isSelectedRun ? 'primary' : 'secondary'}
                              onClick={() => {
                                setSelectedRunId(r.id);
                                setDetailTab('observations');
                                syncUrl({ run: r.id });
                              }}
                            >
                              <Eye className="h-3 w-3" />
                              {t('beacon.runs.inspect')}
                            </Button>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                ) : <p className="text-xs text-ink-muted">{t('beacon.runs.empty')}</p>}
              </div>
            </div>
          )}

          {detailTab === 'raw' && (selectedRunId ? runDetailQuery.data : detailQuery.data) && (() => {
            const rawJson = JSON.stringify(selectedRunId ? runDetailQuery.data : detailQuery.data, null, 2);
            return (
              <div className="space-y-2">
                <div className="flex justify-end">
                  <CopyButton text={rawJson} label={t('beacon.drawer.copyRaw')} />
                </div>
                <pre className="max-h-[65vh] overflow-auto rounded-xl border border-border bg-surface-muted/40 p-3.5 font-mono text-[11px] text-ink-secondary">
                  {rawJson}
                </pre>
              </div>
            );
          })()}
        </div>
      </Sheet>
      <Modal
        open={mergeOpen}
        onOpenChange={setMergeOpen}
        size="md"
        title={t('beacon.mergeHostTitle')}
        description={t('beacon.mergeHostDesc')}
        footer={(
          <ModalFooter
            onCancel={() => setMergeOpen(false)}
            onConfirm={() => void submitMerge()}
            confirmLabel={t('beacon.mergeHost')}
            confirmDisabled={!mergeSourceId}
            confirmLoading={busy === 'merge-host'}
          />
        )}
      >
        <div className="space-y-3">
          {error && <Alert tone="danger" title={error} />}
          <Field label={t('beacon.mergeHostSource')}>
            <Combobox
              value={mergeSourceId}
              onValueChange={setMergeSourceId}
              options={mergeCandidates.map(h => ({
                value: h.id,
                label: h.hostname || h.id,
                description: `${[h.domain, h.username].filter(Boolean).join('\\') || h.public_ip || ''} · ${h.fingerprint.slice(0, 20)}`,
                badge: `${h.checkin_count}`,
                keywords: [h.hostname, h.username, h.domain, h.public_ip, h.internal_ips, h.fingerprint].filter(Boolean),
              }))}
              placeholder={t('beacon.mergeHostSource')}
              searchPlaceholder={t('beacon.hostsSearch')}
            />
          </Field>
        </div>
      </Modal>
    </PageContainer>
  );
}
