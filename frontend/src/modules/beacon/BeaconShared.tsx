import { useMemo, type ReactNode } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import { Trash2 } from 'lucide-react';
import type { VictimActivity } from '@/api/beacon';
import type { VictimResponse } from '@/api/generated';
import { ActionMenu, Alert, Badge, Button, Checkbox, DataTable, Skeleton } from '@/design-system';
import { useT } from '@/i18n';
import { formatDateTime, formatRelativeTime } from '@/lib/format';
import {
  ACTIVITY_LABEL_KEYS, ACTIVITY_TONE, detectVM, formatVmReasons, parseIp, victimActivity,
  type NicSegment, type VmVerdict,
} from './beaconUtils';

export function ActivityBadge({ activity, pulse }: { activity: VictimActivity; pulse?: boolean }) {
  const { t } = useT();
  return <Badge size="sm" tone={ACTIVITY_TONE[activity]} dot pulse={pulse && activity === 'active'}>{t(ACTIVITY_LABEL_KEYS[activity])}</Badge>;
}

export function VmBadge({ vm, rounded = 'rounded' }: { vm: VmVerdict; rounded?: string }) {
  const { t } = useT();
  if (!vm.likely) return null;
  return <span className={`cursor-help ${rounded} bg-warning-soft px-1.5 py-0.5 text-[10px] font-medium text-warning-ink`} title={formatVmReasons(vm.reasons, t)}>VM</span>;
}

export function NicList({ nics, labeled }: { nics: NicSegment[]; labeled?: boolean }) {
  const { t } = useT();
  return (
    <div className={labeled ? 'space-y-1 rounded-md bg-surface-muted p-2 text-[11px]' : 'mt-1.5 space-y-1 rounded-lg border border-border/60 bg-surface-muted/50 p-2 text-[11px]'}>
      {nics.map((nic, i) => (
        <div key={`${nic.mac}-${i}`} className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
          {labeled && <span className="text-ink-muted">{t('beacon.drawer.netInternal')}</span>}
          {!labeled && nic.mac && <code className="text-ink-muted">{nic.mac}</code>}
          {nic.ips.map(ip => <code key={ip} className="text-ink-secondary">{ip}</code>)}
          {labeled && nic.mac && <code className="text-ink-muted">{nic.mac}</code>}
        </div>
      ))}
    </div>
  );
}

export function LoadError({ onRetry, className }: { onRetry?: () => void; className?: string }) {
  const { t } = useT();
  const alert = (
    <Alert tone="danger" action={onRetry ? <Button variant="secondary" size="xs" onClick={onRetry}>{t('common.retry')}</Button> : undefined}>
      {t('beacon.loadFailed')}
    </Alert>
  );
  return className ? <div className={className}>{alert}</div> : alert;
}

export function SkeletonList({ count, className, itemClassName }: { count: number; className: string; itemClassName: string }) {
  return <div className={className}>{Array.from({ length: count }, (_, i) => <Skeleton key={i} className={itemClassName} />)}</div>;
}

export function MetricCell({
  label, value, mono, title, valueClassName = 'text-ink-secondary', compact,
}: {
  label: string; value: ReactNode; mono?: boolean; title?: string; valueClassName?: string; compact?: boolean;
}) {
  return (
    <div className="truncate" title={title}>
      <span className={compact ? 'text-[11px] text-ink-muted' : 'block text-ink-muted'}>{label}</span>
      <div className={`truncate ${mono ? 'font-mono' : ''} ${valueClassName}`}>{value || '—'}</div>
    </div>
  );
}

export function VictimTable({
  victims, listenerNameById, compact, selectedIds, allVisibleSelected,
  onToggleSelect, onSelectVisible, onOpenDetail, onOpenScreenshot, onDelete, deletePending,
}: {
  victims: VictimResponse[];
  listenerNameById: Record<string, string>;
  compact?: boolean;
  selectedIds?: ReadonlySet<string>;
  allVisibleSelected?: boolean;
  onToggleSelect?: (id: string) => void;
  onSelectVisible?: (ids: string[], selected: boolean) => void;
  onOpenDetail: (victim: VictimResponse) => void;
  onOpenScreenshot: (victim: VictimResponse) => void;
  onDelete: (victim: VictimResponse) => void;
  deletePending: (id: string) => boolean;
}) {
  const { t, locale } = useT();
  const columns = useMemo<ColumnDef<VictimResponse, unknown>[]>(() => {
    const cols: ColumnDef<VictimResponse, unknown>[] = [];
    if (!compact && selectedIds && onToggleSelect && onSelectVisible) {
      cols.push({
        id: 'select', enableSorting: false,
        header: () => <Checkbox aria-label={t(allVisibleSelected ? 'beacon.deselectAll' : 'beacon.selectAll')} checked={Boolean(allVisibleSelected)} onCheckedChange={c => onSelectVisible(victims.map(v => v.id), Boolean(c))} />,
        cell: ({ row: { original: v } }) => <Checkbox aria-label={t('beacon.selectRow', { name: v.hostname || v.id })} checked={selectedIds.has(v.id)} onCheckedChange={() => onToggleSelect(v.id)} />,
      });
    }
    cols.push({
      accessorKey: 'hostname', header: t('beacon.hostsHostname'),
      cell: ({ row: { original: v } }) => (
        <div className="min-w-0">
          {compact ? <div className="truncate font-medium text-ink">{v.hostname || '—'}</div> : (
            <div className="flex items-center gap-1.5">
              <button type="button" onClick={() => onOpenDetail(v)} className="truncate text-left font-medium text-ink transition-colors hover:text-brand-ink">{v.hostname || '—'}</button>
              <VmBadge vm={detectVM(v.hostname, v.username, v.internal_ips, v.mac_address)} />
            </div>
          )}
          <div className="truncate text-xs text-ink-muted">{v.username || '—'}</div>
        </div>
      ),
    });
    if (!compact) cols.push({ id: 'activity', header: t('beacon.hostsStatus'), enableSorting: false, cell: ({ row }) => <ActivityBadge activity={victimActivity(row.original)} /> });
    cols.push({
      accessorKey: 'listener_id', header: t('beacon.hostsListener'),
      cell: ({ row }) => <span className="truncate text-xs text-ink-secondary">{listenerNameById[row.original.listener_id] ?? t('beacon.hostsUnknownListener')}</span>,
    });
    if (!compact) {
      cols.push({
        accessorKey: 'os_version', header: t('beacon.hostsSystem'),
        cell: ({ row }) => <span className="block max-w-[220px] truncate text-xs text-ink-secondary" title={row.original.os_version}>{row.original.os_version || '—'}</span>,
      });
    }
    cols.push({ accessorKey: 'public_ip', header: t('beacon.hostsPublicIp'), cell: ({ row }) => <code className="font-mono text-xs text-ink-secondary">{parseIp(row.original.public_ip)}</code> });
    if (!compact) {
      cols.push(
        { accessorKey: 'socket_source_ip', header: t('beacon.hostsSourceIp'), cell: ({ row }) => <code className="font-mono text-xs text-ink-muted">{parseIp(row.original.socket_source_ip)}</code> },
        { accessorKey: 'uptime', header: t('beacon.hostsUptime'), cell: ({ row }) => <span className="text-right text-xs text-ink-secondary">{row.original.uptime || '—'}</span> },
      );
    }
    cols.push(
      {
        accessorKey: 'last_seen_at', header: t('beacon.hostsLastSeen'),
        cell: ({ row }) => <span className="text-xs text-ink-secondary tnum" title={formatDateTime(row.original.last_seen_at)}>{formatRelativeTime(row.original.last_seen_at, locale)}</span>,
      },
      {
        id: 'actions', header: t('common.actions'), enableSorting: false,
        cell: ({ row: { original: v } }) => (
          <div className="flex items-center justify-end gap-1">
            {v.screenshot_file && <Button variant="ghost" size="xs" onClick={() => onOpenScreenshot(v)}>{t('beacon.hostsScreenshot')}</Button>}
            <Button variant="secondary" size="xs" onClick={() => onOpenDetail(v)}>{t('beacon.hostsDetail')}</Button>
            {compact ? (
              <Button variant="ghost" size="iconSm" loading={deletePending(v.id)} title={t('common.delete')} aria-label={t('common.delete')} onClick={() => onDelete(v)}>
                <Trash2 className="h-3.5 w-3.5 text-danger" />
              </Button>
            ) : (
              <ActionMenu items={[{ label: t('common.delete'), icon: <Trash2 className="h-3.5 w-3.5" />, tone: 'danger', disabled: deletePending(v.id), onSelect: () => onDelete(v) }]} />
            )}
          </div>
        ),
      },
    );
    return cols;
  }, [allVisibleSelected, compact, deletePending, listenerNameById, locale, onDelete, onOpenDetail, onOpenScreenshot, onSelectVisible, onToggleSelect, selectedIds, t, victims]);
  return <DataTable data={victims} rowKey={v => v.id} columns={columns} />;
}
