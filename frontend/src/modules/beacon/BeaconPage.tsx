import { lazy, Suspense, useEffect, useMemo, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Activity, ArrowRight, Clock3, Download, Hammer, Pause, Play, Plus, Radio, RefreshCw, Server, ShieldAlert } from 'lucide-react';
import { deleteVictim, downloadTagGroupsCsv, downloadVictimsZip, getVictimActivitySummary, listListeners, listVictims, type VictimShot } from '@/api/beacon';
import type { ListenerResponse, VictimResponse, VictimTagGroup } from '@/api/generated';
import { getAccessGuard } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, PageContainer, PageHeader, StatCard, useConfirm } from '@/design-system';
import { useT } from '@/i18n';
import { formatDateTime, formatRelativeTime } from '@/lib/format';
import { useLiveInvalidation } from '@/lib/sse';
import { useAppMutation } from '@/lib/useAppMutation';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { usePageSize } from '@/lib/usePageSize';
import { runDownload, type VictimActivityFilter, type VictimSort, type VictimView } from './beaconUtils';
import { SkeletonList } from './BeaconShared';
import { ListenersSection } from './ListenersSection';
import { VictimsSection } from './VictimsSection';

const loadOverlays = () => import('./BeaconOverlays');
const ListenerFormModal = lazy(() => loadOverlays().then(m => ({ default: m.ListenerFormModal })));
const ScreenshotLightbox = lazy(() => loadOverlays().then(m => ({ default: m.ScreenshotLightbox })));
const TagGroupModal = lazy(() => loadOverlays().then(m => ({ default: m.TagGroupModal })));
const VictimDetailSheet = lazy(() => loadOverlays().then(m => ({ default: m.VictimDetailSheet })));

const ONBOARDING_STEPS = [
  ['beacon.onboardingStep1Title', 'beacon.onboardingStep1Desc'],
  ['beacon.onboardingStep2Title', 'beacon.onboardingStep2Desc'],
  ['beacon.onboardingStep3Title', 'beacon.onboardingStep3Desc'],
] as const;

export function BeaconPage() {
  const { t, locale } = useT();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const { confirm } = useConfirm();
  const [searchParams, setSearchParams] = useSearchParams();

  const urlQ = searchParams.get('q') ?? '';
  const actParam = searchParams.get('activity');
  const activityFilter: VictimActivityFilter = actParam === 'active' || actParam === 'offline' || actParam === 'history' ? actParam : 'all';
  const listenerFilter = searchParams.get('listener') ?? '';
  const viewParam = searchParams.get('view');
  const view: VictimView = viewParam === 'table' || viewParam === 'groups' ? viewParam : 'cards';
  const sort: VictimSort = searchParams.get('sort') === 'name' ? 'name' : 'last';

  const updateParams = (mutate: (sp: URLSearchParams) => void) => {
    const sp = new URLSearchParams(searchParams);
    mutate(sp);
    setSearchParams(sp, { replace: true });
  };
  const setParam = (key: string, value: string) => updateParams(sp => (value ? sp.set(key, value) : sp.delete(key)));

  const [searchInput, setSearchInput] = useState(urlQ);
  useEffect(() => setSearchInput(urlQ), [urlQ]);
  const debouncedSearch = useDebouncedValue(searchInput, 300);
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => { if (debouncedSearch !== urlQ) setParam('q', debouncedSearch); }, [debouncedSearch]);

  const [victimPage, setVictimPage] = useState(1);
  const [victimPageSize, setVictimPageSize] = usePageSize('beacon.victims', 20);
  const [pollPaused, setPollPaused] = useState(false);
  const [lastRefreshAt, setLastRefreshAt] = useState<Date | null>(null);
  const [formOpen, setFormOpen] = useState(false);
  const [editingListener, setEditingListener] = useState<ListenerResponse | null>(null);
  const [detail, setDetail] = useState<VictimResponse | null>(null);
  const [tagDetail, setTagDetail] = useState<VictimTagGroup | null>(null);
  const [lightbox, setLightbox] = useState<{ payloadId: string; shots: VictimShot[]; index: number } | null>(null);
  const [revokedPayloads, setRevokedPayloads] = useState<ReadonlySet<string>>(new Set());
  const [exporting, setExporting] = useState(false);

  useEffect(() => setVictimPage(1), [debouncedSearch, activityFilter, listenerFilter, sort]);

  const listenerOptionsQuery = useQuery({
    queryKey: queryKeys.beacon.listenerOptions(),
    queryFn: async () => {
      const first = await listListeners(1, 100, '');
      const items = [...first.data];
      const seen = new Set(items.map(l => l.id));
      for (let p = 2; items.length < Math.min(first.total, 500); p++) {
        const next = await listListeners(p, 100, '');
        if (next.data.length === 0) break;
        for (const item of next.data) if (!seen.has(item.id)) { seen.add(item.id); items.push(item); }
      }
      return { items, total: Math.max(first.total, items.length) };
    },
    staleTime: 60_000,
  });

  const victimSortBy = sort === 'name' ? 'hostname' : 'last_seen_at';
  const victimSortDir: 'asc' | 'desc' = sort === 'name' ? 'asc' : 'desc';
  const victimsQuery = useQuery({
    queryKey: queryKeys.beacon.victims(victimPage, victimPageSize, listenerFilter, debouncedSearch, activityFilter, victimSortBy, victimSortDir),
    queryFn: () => listVictims(victimPage, victimPageSize, listenerFilter, debouncedSearch, activityFilter === 'all' ? '' : activityFilter, victimSortBy, victimSortDir),
    placeholderData: prev => prev,
  });
  const summaryQuery = useQuery({
    queryKey: queryKeys.beacon.activitySummary(listenerFilter, debouncedSearch),
    queryFn: () => getVictimActivitySummary(listenerFilter, debouncedSearch),
  });
  const guardQuery = useQuery({ queryKey: queryKeys.settings.accessGuard, queryFn: getAccessGuard, staleTime: 60_000 });

  const refreshLive = (events?: readonly { type: string }[]) => {
    if (!events || events.length === 0) {
      void qc.invalidateQueries({ queryKey: queryKeys.beacon.all });
    } else {
      const hasListener = events.some(e => e.type === 'beacon.listener');
      const hasVictim = events.some(e => e.type === 'beacon.checkin' || e.type === 'beacon.payload');
      if (hasListener) for (const k of ['listeners', 'listener-options']) void qc.invalidateQueries({ queryKey: queryKeys.beacon.sub(k) });
      if (hasVictim || !hasListener) for (const k of ['victims', 'activity-summary', 'listener-host-counts', 'tag-groups']) void qc.invalidateQueries({ queryKey: queryKeys.beacon.sub(k) });
    }
    setLastRefreshAt(new Date());
  };

  const listenerOptions = useMemo(() => listenerOptionsQuery.data?.items ?? [], [listenerOptionsQuery.data]);
  const listenerTotal = listenerOptionsQuery.data?.total ?? 0;
  const runningCount = listenerOptions.filter(l => l.status === 'running').length;
  const anyRunning = runningCount > 0;
  const connected = useLiveInvalidation({ topics: ['beacon'], refresh: refreshLive, enabled: !pollPaused, pollIntervalMs: 5_000, pollEnabled: anyRunning && !pollPaused });
  const listenerNameById = useMemo(() => Object.fromEntries(listenerOptions.map(l => [l.id, l.name])), [listenerOptions]);

  const deleteVictimMutation = useAppMutation({
    mutationFn: (id: string) => deleteVictim(id),
    successToast: t('beacon.hostsDeleteSuccess'),
    errorFallback: t('beacon.hostsDeleteFailed'),
    invalidate: [queryKeys.beacon.all],
  });
  const handleDeleteVictim = async (v: VictimResponse) => {
    if (!(await confirm({ title: t('beacon.hostsDeleteTitle'), description: t('beacon.hostsDeleteConfirm', { hostname: v.hostname || '—' }), danger: true, confirmLabel: t('common.delete') }))) return;
    try { await deleteVictimMutation.mutateAsync(v.id); if (detail?.id === v.id) setDetail(null); } catch { /* handled by mutation */ }
  };

  const openNewForm = () => { setEditingListener(null); setFormOpen(true); };
  const openSingleScreenshot = (v: VictimResponse) => {
    if (v.screenshot_file) setLightbox({ payloadId: v.payload_id, shots: [{ filename: v.screenshot_file, captured_at: v.last_seen_at ? String(v.last_seen_at) : '', size_bytes: 0 }], index: 0 });
  };

  const counts = summaryQuery.data ?? { active: 0, offline: 0, history: 0, last_seen_at: null };
  const allVictimsTotal = counts.active + counts.offline + counts.history;
  const victims = victimsQuery.data?.data ?? [];
  const victimTotal = victimsQuery.data?.total ?? 0;
  const lastReportAt = counts.last_seen_at || victims[0]?.last_seen_at || null;
  const hasActiveFilters = Boolean(debouncedSearch) || activityFilter !== 'all' || Boolean(listenerFilter);
  const firstRun = !hasActiveFilters && !listenerOptionsQuery.isLoading && !listenerOptionsQuery.isError && !summaryQuery.isLoading && !summaryQuery.isError && listenerTotal === 0 && allVictimsTotal === 0;
  const guardBlocked = guardQuery.data?.stats?.['c2_callback'] ?? 0;
  const liveTone = pollPaused ? 'neutral' : connected ? 'success' : anyRunning ? 'info' : 'neutral';
  const liveLabel = t(pollPaused ? 'beacon.live.paused' : connected ? 'beacon.live.live' : anyRunning ? 'beacon.live.polling' : 'beacon.live.idle');
  const togglePollLabel = t(pollPaused ? 'beacon.live.resume' : 'beacon.live.pause');
  const kpis = [
    { label: t('beacon.kpi.listeners'), value: String(listenerTotal), tone: 'brand' as const, sub: t('beacon.kpi.listenersFoot', { running: runningCount, stopped: Math.max(0, listenerTotal - runningCount) }), icon: <Radio className="h-4 w-4" /> },
    { label: t('beacon.kpi.active'), value: String(counts.active), tone: 'success' as const, sub: t('beacon.kpi.activeFoot', { time: formatRelativeTime(lastReportAt, locale) }), icon: <Activity className="h-4 w-4" /> },
    { label: t('beacon.kpi.total'), value: String(allVictimsTotal), tone: 'info' as const, sub: t('beacon.kpi.totalFoot'), icon: <Server className="h-4 w-4" /> },
    { label: t('beacon.kpi.lastSeen'), value: formatRelativeTime(lastReportAt, locale), tone: 'warning' as const, sub: lastReportAt ? formatDateTime(lastReportAt) : '—', icon: <Clock3 className="h-4 w-4" /> },
  ];

  return (
    <PageContainer>
      <PageHeader
        title={t('beacon.title')} description={t('beacon.subtitle')}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            {guardBlocked > 0 && (
              <Button variant="ghost" size="sm" className="border border-warning/40 bg-warning-soft/50 text-warning-ink" title={t('beacon.guardBlockedHint')} onClick={() => void navigate('/settings?tab=security')}>
                <ShieldAlert className="h-3.5 w-3.5" />{t('beacon.guardBlocked', { count: guardBlocked })}
              </Button>
            )}
            <div className="inline-flex items-center gap-1 rounded-lg border border-border bg-surface px-1.5 py-1 shadow-xs">
              <Badge size="sm" tone={liveTone} dot pulse={!pollPaused && connected}>{liveLabel}</Badge>
              {lastRefreshAt && <span className="hidden px-1 text-[11px] text-ink-muted sm:inline tnum" title={formatDateTime(lastRefreshAt.getTime())}>{formatRelativeTime(lastRefreshAt.getTime(), locale)}</span>}
              <span className="mx-0.5 h-3.5 w-px bg-border" aria-hidden />
              <Button variant="ghost" size="xs" className="hit-target" aria-pressed={pollPaused} aria-label={togglePollLabel} title={togglePollLabel} onClick={() => setPollPaused(p => !p)}>
                {pollPaused ? <Play className="h-3 w-3" /> : <Pause className="h-3 w-3" />}<span className="hidden md:inline">{togglePollLabel}</span>
              </Button>
              <Button variant="ghost" size="xs" className="hit-target" onClick={() => refreshLive()} aria-label={t('beacon.live.refresh')} title={t('beacon.live.refresh')}><RefreshCw className="h-3 w-3" /></Button>
            </div>
            {!firstRun && (
              <>
                <Button
                  variant="secondary" size="sm" loading={exporting} title={t(view === 'groups' ? 'beacon.exportGroupsHint' : 'beacon.exportHint')}
                  onClick={() => void runDownload(() => { const act = activityFilter === 'all' ? '' : activityFilter; return view === 'groups' ? downloadTagGroupsCsv(debouncedSearch, act) : downloadVictimsZip(debouncedSearch, listenerFilter, act); }, t('beacon.exportFailed'), setExporting)}
                >
                  <Download className="h-3.5 w-3.5" />{t('beacon.exportEvidence')}
                </Button>
                <Button variant="primary" size="sm" onClick={openNewForm}><Plus className="h-3.5 w-3.5" />{t('beacon.newListener')}</Button>
              </>
            )}
          </div>
        }
      />

      {firstRun ? (
        <div className="overflow-hidden rounded-xl border border-border bg-surface shadow-xs">
          <div className="relative flex flex-col items-center justify-center bg-[radial-gradient(var(--color-border-strong)_1px,transparent_1px)] [background-size:20px_20px] px-6 py-12 text-center">
            <div className="mb-4 flex h-12 w-12 items-center justify-center rounded-xl border border-brand/25 bg-brand-soft text-brand-ink shadow-xs"><Radio className="h-5 w-5" /></div>
            <h2 className="text-base font-semibold text-ink">{t('beacon.onboardingTitle')}</h2>
            <p className="mt-1.5 max-w-xl text-xs leading-relaxed text-ink-muted">{t('beacon.onboardingDesc')}</p>
            <div className="mt-5 flex flex-wrap items-center justify-center gap-2.5">
              <Button variant="primary" size="sm" onClick={openNewForm}><Plus className="h-3.5 w-3.5" />{t('beacon.newListener')}</Button>
              <Button variant="secondary" size="sm" onClick={() => void navigate('/exetools')}><Hammer className="h-3.5 w-3.5" />{t('beacon.goBuilder')}<ArrowRight className="h-3.5 w-3.5" /></Button>
            </div>
          </div>
          <div className="grid divide-y divide-border border-t border-border bg-surface-muted/35 @2xl/page:grid-cols-3 @2xl/page:divide-x @2xl/page:divide-y-0">
            {ONBOARDING_STEPS.map(([titleKey, descKey]) => (
              <div key={titleKey} className="p-5"><div className="text-xs font-semibold text-ink">{t(titleKey)}</div><p className="mt-1 text-xs leading-relaxed text-ink-muted">{t(descKey)}</p></div>
            ))}
          </div>
        </div>
      ) : (
        <>
          {summaryQuery.isLoading || listenerOptionsQuery.isLoading ? (
            <SkeletonList count={4} className="animate-delayed-reveal mb-4 grid gap-3 @xl/page:grid-cols-2 @4xl/page:grid-cols-4" itemClassName="h-[88px] rounded-xl" />
          ) : (
            <div className="mb-4 grid gap-3 @xl/page:grid-cols-2 @4xl/page:grid-cols-4">{kpis.map(k => <StatCard key={k.label} {...k} />)}</div>
          )}
          <div className="grid items-stretch gap-4 @4xl/page:grid-cols-[300px_minmax(0,1fr)] @6xl/page:grid-cols-[320px_minmax(0,1fr)]">
            <ListenersSection
              activeListenerId={listenerFilter} allVictimsTotal={allVictimsTotal} listenerTotal={listenerTotal}
              onEdit={l => { setEditingListener(l); setFormOpen(true); }} onSelectListener={id => setParam('listener', id)}
            />
            <VictimsSection
              victims={victims} total={victimTotal} victimsLoading={victimsQuery.isLoading} victimsError={victimsQuery.isError}
              onRetryVictims={() => void victimsQuery.refetch()} search={searchInput} debouncedSearch={debouncedSearch} onSearchChange={setSearchInput}
              activityFilter={activityFilter} onActivityChange={v => setParam('activity', v === 'all' ? '' : v)} activityCounts={counts}
              allVictimsTotal={allVictimsTotal} listenerFilter={listenerFilter} onClearListener={() => setParam('listener', '')}
              sort={sort} onSortChange={s => setParam('sort', s === 'last' ? '' : s)} view={view} onViewChange={v => setParam('view', v === 'cards' ? '' : v)}
              page={victimPage} pageSize={victimPageSize} onPageChange={setVictimPage} onPageSizeChange={setVictimPageSize} listenerNameById={listenerNameById}
              onClearFilters={() => { setSearchInput(''); updateParams(sp => { sp.delete('q'); sp.delete('activity'); sp.delete('listener'); }); }}
              onOpenGroupDetail={setTagDetail} onOpenDetail={setDetail} onOpenScreenshot={openSingleScreenshot}
              onDelete={v => void handleDeleteVictim(v)} deletePending={id => deleteVictimMutation.isPending && deleteVictimMutation.variables === id}
              anyFilterActive={debouncedSearch !== '' || activityFilter !== 'all' || listenerFilter !== ''}
            />
          </div>
        </>
      )}

      <Suspense fallback={null}>
        {formOpen && <ListenerFormModal open={formOpen} editing={editingListener} onClose={() => setFormOpen(false)} onSaved={() => { setFormOpen(false); void qc.invalidateQueries({ queryKey: queryKeys.beacon.all }); }} />}
        {detail !== null && (
          <VictimDetailSheet
            victim={detail} listenerNameById={listenerNameById} revokedPayloads={revokedPayloads}
            onPayloadRevoked={id => setRevokedPayloads(prev => new Set(prev).add(id))} onClose={() => setDetail(null)}
            onOpenScreenshot={(v, shots, index) => shots.length > 0 && setLightbox({ payloadId: v.payload_id, shots, index })}
            onRemove={v => void handleDeleteVictim(v)} removePending={deleteVictimMutation.isPending && deleteVictimMutation.variables === detail.id}
          />
        )}
        {tagDetail !== null && (
          <TagGroupModal
            group={tagDetail} listenerNameById={listenerNameById} onClose={() => setTagDetail(null)}
            onOpenDetail={setDetail} onOpenScreenshot={openSingleScreenshot} onDelete={v => void handleDeleteVictim(v)}
            deletePending={id => deleteVictimMutation.isPending && deleteVictimMutation.variables === id}
            onFilterInList={tag => { setTagDetail(null); updateParams(sp => { sp.delete('view'); sp.set('q', tag); }); setSearchInput(tag); }}
          />
        )}
        {lightbox && <ScreenshotLightbox open onClose={() => setLightbox(null)} payloadId={lightbox.payloadId} shots={lightbox.shots} index={lightbox.index} onIndexChange={index => setLightbox(prev => (prev ? { ...prev, index } : prev))} />}
      </Suspense>
    </PageContainer>
  );
}
