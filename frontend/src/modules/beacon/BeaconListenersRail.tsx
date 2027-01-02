import { useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  Copy, Hammer, PanelLeftClose, Pencil, Play, Plus, Server, Square, Trash2,
} from 'lucide-react';
import {
  ActionMenu, Badge, Card, CardHeader, CardTitle, IconButton, SearchInput, Segmented,
} from '@/design-system';
import type { BeaconListener } from '@/api/beacon';
import { useT } from '@/i18n';
import { copyWithToast } from '@/lib/clipboard';
import { cn } from '@/lib/cn';
import { formatDateTime, formatRelativeTime } from '@/lib/format';

type ListenerStatusFilter = 'all' | 'running' | 'stopped';

function formatListenerEndpoint(l: BeaconListener): { display: string; copyAddr: string } {
  const bind = `${l.bind_addr}:${l.port}`;
  const cbHost = l.callback_host?.trim();
  if (cbHost && cbHost !== l.bind_addr) {
    const target = `${cbHost}:${l.port}`;
    return { display: `${bind} → ${target}`, copyAddr: target };
  }
  return { display: bind, copyAddr: bind };
}

interface BeaconListenersRailProps {
  listeners: BeaconListener[];
  runningCount: number;
  stoppedCount: number;
  globalTotalHosts: number;
  listenerFilter: string;
  busy: string;
  onSelectListener: (id: string) => void;
  onCreate: () => void;
  onCollapse: () => void;
  onToggle: (l: BeaconListener, start: boolean) => void;
  onEdit: (l: BeaconListener) => void;
  onRemove: (l: BeaconListener) => void;
}

export function BeaconListenersRail({
  listeners, runningCount, stoppedCount, globalTotalHosts,
  listenerFilter, busy,
  onSelectListener, onCreate, onCollapse, onToggle, onEdit, onRemove,
}: BeaconListenersRailProps) {
  const { t, locale } = useT();
  const navigate = useNavigate();
  const [listenerSearch, setListenerSearch] = useState('');
  const [listenerStatusFilter, setListenerStatusFilter] = useState<ListenerStatusFilter>('all');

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

  return (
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
            onClick={onCreate}
          >
            <Plus className="h-3.5 w-3.5" />
          </IconButton>
          <IconButton
            label={t('beacon.sidebar.collapse')}
            variant="ghost"
            onClick={onCollapse}
          >
            <PanelLeftClose className="h-4 w-4" />
          </IconButton>
        </div>
      </CardHeader>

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
              { value: 'all', label: t('common.all'), count: listeners.length },
              { value: 'running', label: t('beacon.listenerRunning'), count: runningCount },
              { value: 'stopped', label: t('beacon.listenerStopped'), count: stoppedCount },
            ]}
          />
        </div>
      )}

      <div className="border-b border-border p-1.5">
        <button
          type="button"
          onClick={() => onSelectListener('')}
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
                onClick={() => onSelectListener(selected ? '' : l.id)}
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
                  onClick={() => onToggle(l, !running)}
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
                      onSelect: () => onEdit(l),
                    },
                    {
                      label: t('common.delete'),
                      icon: <Trash2 className="h-3.5 w-3.5" />,
                      tone: 'danger',
                      separatorBefore: true,
                      onSelect: () => onRemove(l),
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
  );
}
