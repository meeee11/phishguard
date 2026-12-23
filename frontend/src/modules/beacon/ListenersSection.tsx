import { useEffect, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Clock3, Copy, Layers, Pencil, Play, Radio, Square, Trash2 } from 'lucide-react';
import { deleteListener, getListenerHostCounts, listListeners, startListener, stopListener } from '@/api/beacon';
import type { ListenerResponse } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { ActionMenu, Badge, Button, EmptyState, LoadErrorAlert, Pagination, SearchInput, useConfirm } from '@/design-system';
import { useT } from '@/i18n';
import { copyWithToast } from '@/lib/clipboard';
import { useAppMutation } from '@/lib/useAppMutation';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { SkeletonList } from './BeaconShared';

export function ListenersSection({
  activeListenerId, allVictimsTotal, listenerTotal, onEdit, onSelectListener,
}: {
  activeListenerId: string;
  allVictimsTotal: number;
  listenerTotal: number;
  onEdit: (listener: ListenerResponse) => void;
  onSelectListener: (id: string) => void;
}) {
  const { t } = useT();
  const { confirm } = useConfirm();
  const [page, setPage] = useState(1);
  const [search, setSearch] = useState('');
  const debouncedSearch = useDebouncedValue(search, 300);
  const [nowMs, setNowMs] = useState(() => Date.now());

  useEffect(() => setPage(1), [debouncedSearch]);
  useEffect(() => {
    const id = window.setInterval(() => { if (!document.hidden) setNowMs(Date.now()); }, 30_000);
    const onVis = () => { if (!document.hidden) setNowMs(Date.now()); };
    document.addEventListener('visibilitychange', onVis);
    return () => {
      window.clearInterval(id);
      document.removeEventListener('visibilitychange', onVis);
    };
  }, []);

  const listenersQuery = useQuery({
    queryKey: queryKeys.beacon.listeners(page, 20, debouncedSearch),
    queryFn: () => listListeners(page, 20, debouncedSearch),
    placeholderData: prev => prev,
  });
  const hostCountsQuery = useQuery({ queryKey: queryKeys.beacon.listenerHostCounts, queryFn: getListenerHostCounts });

  const toggleMutation = useAppMutation({
    mutationFn: (l: ListenerResponse) => (l.status === 'running' ? stopListener(l.id) : startListener(l.id)),
    successToast: (_res, l) => t(l.status === 'running' ? 'beacon.listenerStopSuccess' : 'beacon.listenerStartSuccess'),
    errorFallback: t('beacon.listenerOpFailed'),
    invalidate: [queryKeys.beacon.all],
  });
  const deleteMutation = useAppMutation({
    mutationFn: (id: string) => deleteListener(id),
    successToast: t('beacon.listenerDeleteSuccess'),
    errorFallback: t('beacon.listenerDeleteFailed'),
    invalidate: [queryKeys.beacon.all],
  });

  const listeners = useMemo(() => listenersQuery.data?.data ?? [], [listenersQuery.data]);
  const hostCounts = useMemo(() => hostCountsQuery.data ?? {}, [hostCountsQuery.data]);
  const matchedTotal = listenersQuery.data?.total ?? 0;
  const searching = debouncedSearch !== '';
  const runningFirst = useMemo(
    () => [...listeners].sort((a, b) => Number(b.status === 'running') - Number(a.status === 'running') || (hostCounts[b.id] ?? 0) - (hostCounts[a.id] ?? 0)),
    [listeners, hostCounts],
  );

  const handleDelete = async (l: ListenerResponse) => {
    if (await confirm({ title: t('beacon.listenerDeleteTitle'), description: t('beacon.listenerDeleteConfirm', { name: l.name }), danger: true, confirmLabel: t('common.delete') })) {
      deleteMutation.mutate(l.id);
    }
  };

  const formatRuntime = (l: ListenerResponse): string | null => {
    if (l.status !== 'running' || !l.updated_at) return null;
    const mins = Math.max(0, Math.floor((nowMs - l.updated_at) / 60_000));
    if (mins < 60) return t('duration.minutes', { count: mins });
    if (mins < 1440) return t('duration.hours', { count: Math.floor(mins / 60), minutes: mins % 60 });
    return t('duration.days', { count: Math.floor(mins / 1440), hours: Math.floor((mins % 1440) / 60) });
  };

  const copyAll = () => {
    if (listeners.length === 0) return;
    void copyWithToast(listeners.map(l => `${l.bind_addr}:${l.port}`).join('\n'), t('beacon.listenerCopiedAll', { count: listeners.length }), t('common.copyFailed'));
  };

  return (
    <aside aria-label={t('beacon.listeners')} className="flex min-h-[420px] flex-col overflow-hidden rounded-xl border border-border bg-surface shadow-xs">
      <div className="flex items-center justify-between gap-2 border-b border-border bg-surface-muted/30 px-3.5 py-2.5">
        <div className="flex min-w-0 items-center gap-2">
          <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-md bg-brand-soft text-brand-ink"><Radio className="h-3.5 w-3.5" /></span>
          <h2 className="truncate text-xs font-semibold text-ink">{t('beacon.listeners')}</h2>
          <Badge size="sm" tone="neutral">{searching ? t('beacon.listCountMatch', { matched: matchedTotal, total: listenerTotal }) : listenerTotal}</Badge>
        </div>
        <Button variant="ghost" size="xs" disabled={listeners.length === 0} title={t('beacon.listenerCopyAll')} aria-label={t('beacon.listenerCopyAll')} onClick={copyAll}>
          <Copy className="h-3.5 w-3.5" />
        </Button>
      </div>

      {(listenerTotal > 4 || searching) && (
        <div className="border-b border-border/70 p-2.5">
          <SearchInput value={search} onChange={setSearch} placeholder={t('beacon.listenerSearch')} className="w-full" />
        </div>
      )}

      {!listenersQuery.isError && !listenersQuery.isLoading && runningFirst.length > 0 && (
        <div className="border-b border-border/60 p-2">
          <button
            type="button" aria-pressed={activeListenerId === ''} onClick={() => onSelectListener('')}
            className={`relative flex w-full items-center justify-between rounded-lg border px-3 py-2 text-left text-xs transition-colors ${activeListenerId === '' ? 'border-brand/35 bg-brand-soft/80 font-semibold text-brand-ink shadow-xs' : 'border-transparent text-ink-secondary hover:border-border hover:bg-surface-hover'}`}
          >
            {activeListenerId === '' && <span className="absolute inset-y-2 left-0 w-[3px] rounded-r bg-brand" aria-hidden />}
            <span className="flex items-center gap-2"><Layers className="h-3.5 w-3.5 shrink-0" /><span>{t('beacon.allListenersCard')}</span></span>
            <span className="rounded-md bg-surface px-1.5 py-0.5 font-mono text-[11px] font-medium text-ink-secondary ring-1 ring-border/70 tnum">{allVictimsTotal}</span>
          </button>
        </div>
      )}

      <div className="flex-1 overflow-y-auto overscroll-contain p-2 @4xl/page:max-h-[680px]">
        {listenersQuery.isError && !listenersQuery.isLoading ? (
          <div className="p-1"><LoadErrorAlert message={t('beacon.loadFailed')} onRetry={() => void listenersQuery.refetch()} /></div>
        ) : listenersQuery.isLoading ? (
          <SkeletonList count={3} className="animate-delayed-reveal space-y-2 p-1" itemClassName="h-[104px] rounded-lg" />
        ) : runningFirst.length === 0 ? (
          searching ? (
            <EmptyState icon={<Radio className="h-5 w-5" />} title={t('common.noResults')} action={<Button size="xs" variant="secondary" onClick={() => setSearch('')}>{t('common.resetFilters')}</Button>} />
          ) : (
            <EmptyState icon={<Radio className="h-5 w-5" />} title={t('beacon.listenerNone')} />
          )
        ) : (
          <div className="space-y-2">
            {runningFirst.map(l => {
              const running = l.status === 'running';
              const active = activeListenerId === l.id;
              const hostCount = hostCounts[l.id] ?? 0;
              const runtime = formatRuntime(l);
              return (
                <div key={l.id} className={`relative rounded-lg border p-3 transition-[border-color,background-color,box-shadow] ${active ? 'border-brand/45 bg-brand-soft/45 shadow-xs ring-1 ring-brand/15' : 'border-border bg-surface hover:border-border-strong'}`}>
                  {active && <span className="absolute inset-y-2.5 left-0 w-[3px] rounded-r bg-brand" aria-hidden />}
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-2">
                      <span className={`h-2 w-2 shrink-0 rounded-full ${running ? 'bg-success ring-2 ring-success/25' : 'bg-ink-placeholder'}`} aria-hidden />
                      <span className="truncate text-sm font-semibold text-ink" title={l.name}>{l.name}</span>
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      <Badge size="sm" tone={running ? 'success' : 'neutral'}>{t(running ? 'beacon.listenerRunning' : 'beacon.listenerStopped')}</Badge>
                      <ActionMenu items={[
                        { label: t('common.edit'), icon: <Pencil className="h-3.5 w-3.5" />, onSelect: () => onEdit(l) },
                        { label: t('common.delete'), icon: <Trash2 className="h-3.5 w-3.5" />, tone: 'danger', separatorBefore: true, disabled: deleteMutation.isPending && deleteMutation.variables === l.id, onSelect: () => void handleDelete(l) },
                      ]} />
                    </div>
                  </div>
                  <div className="mt-2 flex flex-wrap items-center justify-between gap-1.5">
                    <div className="inline-flex max-w-full items-center gap-1 rounded-md border border-border/80 bg-surface-muted/65 py-0.5 pr-1 pl-2">
                      <code className="truncate font-mono text-[11px] text-ink-secondary">{l.bind_addr}:{l.port}</code>
                      <button type="button" aria-label={t('beacon.listenerCopyAddrBtn')} title={t('beacon.listenerCopyAddrBtn')} onClick={() => void copyWithToast(`${l.bind_addr}:${l.port}`, t('beacon.listenerCopied'), t('common.copyFailed'))} className="hit-target rounded p-0.5 text-ink-muted transition-colors hover:bg-surface-hover hover:text-ink">
                        <Copy className="h-3 w-3" />
                      </button>
                    </div>
                    {runtime && <span className="inline-flex items-center gap-1 text-[11px] text-ink-muted tnum"><Clock3 className="h-3 w-3" />{runtime}</span>}
                  </div>
                  <div className="mt-2.5 flex items-center justify-between gap-2 border-t border-border/60 pt-2">
                    <button
                      type="button" aria-pressed={active} title={t('beacon.listenerHostsFilter')} onClick={() => onSelectListener(active ? '' : l.id)}
                      className={`inline-flex items-center rounded-md border px-2 py-0.5 text-xs font-medium transition-colors tnum ${active ? 'border-brand bg-brand text-on-brand shadow-xs' : hostCount > 0 ? 'border-brand/25 bg-brand-soft text-brand-ink hover:border-brand/50' : 'border-border bg-surface-muted/60 text-ink-muted hover:border-border-strong hover:text-ink-secondary'}`}
                    >
                      {t('beacon.listenerHosts', { count: hostCount })}
                    </button>
                    <Button size="xs" variant={running ? 'secondary' : 'soft'} loading={toggleMutation.isPending && toggleMutation.variables?.id === l.id} onClick={() => toggleMutation.mutate(l)}>
                      {running ? <Square className="h-3 w-3" /> : <Play className="h-3 w-3" />}
                      {t(running ? 'beacon.listenerStop' : 'beacon.listenerStart')}
                    </Button>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      {matchedTotal > 20 && (
        <div className="border-t border-border bg-surface-muted/20 px-2.5 py-2">
          <Pagination page={page} pageSize={20} total={matchedTotal} onPageChange={setPage} />
        </div>
      )}
    </aside>
  );
}
