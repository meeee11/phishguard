import { memo, useCallback, useEffect, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Camera, ChevronRight, Download, LayoutGrid, ListTree, Monitor, MonitorPlay, RotateCcw, Tags, Trash2, X } from 'lucide-react';
import { deleteAllVictims, deleteVictimsBatch, downloadVictimsByTagZip, listVictimTagGroups } from '@/api/beacon';
import type { VictimResponse, VictimTagGroup } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { ActionMenu, Badge, Button, Checkbox, DataSurface, EmptyState, LoadErrorAlert, Pagination, SearchInput, Segmented, Select, SelectionBar, useConfirm } from '@/design-system';
import { useT } from '@/i18n';
import { exportSelectedCsv } from '@/lib/csv';
import { formatDateTime, formatRelativeTime } from '@/lib/format';
import { useAppMutation } from '@/lib/useAppMutation';
import {
  ACTIVITY_DOT, ACTIVITY_KEYS, ACTIVITY_LABEL_KEYS, detectVM, gradeLastSeen, parseInternalIps, parseIp,
  runDownload, victimActivity, type VictimActivityFilter, type VictimSort, type VictimView,
} from './beaconUtils';
import { ActivityBadge, MetricCell, NicList, SkeletonList, VictimTable, VmBadge } from './BeaconShared';

export function VictimsSection({
  victims, total, victimsLoading, victimsError, onRetryVictims,
  search, debouncedSearch, onSearchChange, activityFilter, onActivityChange,
  activityCounts, allVictimsTotal, listenerFilter, onClearListener,
  sort, onSortChange, view, onViewChange, page, pageSize, onPageChange, onPageSizeChange,
  listenerNameById, onClearFilters, onOpenGroupDetail, onOpenDetail, onOpenScreenshot,
  onDelete, deletePending, anyFilterActive,
}: {
  victims: VictimResponse[]; total: number; victimsLoading: boolean; victimsError: boolean; onRetryVictims: () => void;
  search: string; debouncedSearch: string; onSearchChange: (v: string) => void;
  activityFilter: VictimActivityFilter; onActivityChange: (v: VictimActivityFilter) => void;
  activityCounts: { active: number; offline: number; history: number }; allVictimsTotal: number;
  listenerFilter: string; onClearListener: () => void; sort: VictimSort; onSortChange: (s: VictimSort) => void;
  view: VictimView; onViewChange: (v: VictimView) => void; page: number; pageSize: number;
  onPageChange: (p: number) => void; onPageSizeChange: (s: number) => void;
  listenerNameById: Record<string, string>; onClearFilters: () => void;
  onOpenGroupDetail: (g: VictimTagGroup) => void; onOpenDetail: (v: VictimResponse) => void;
  onOpenScreenshot: (v: VictimResponse) => void; onDelete: (v: VictimResponse) => void;
  deletePending: (id: string) => boolean; anyFilterActive: boolean;
}) {
  const { t } = useT();
  const { confirm } = useConfirm();
  const [groupsPage, setGroupsPage] = useState(1);
  const [selectedIds, setSelectedIds] = useState<ReadonlySet<string>>(new Set());

  useEffect(() => setGroupsPage(1), [debouncedSearch, activityFilter, listenerFilter, sort]);
  useEffect(() => setSelectedIds(prev => (prev.size === 0 ? prev : new Set())), [page, pageSize, debouncedSearch, activityFilter, listenerFilter, view]);

  const tagGroupsQuery = useQuery({
    queryKey: queryKeys.beacon.tagGroups(groupsPage, debouncedSearch, activityFilter),
    queryFn: () => listVictimTagGroups(groupsPage, 20, debouncedSearch, activityFilter === 'all' ? '' : activityFilter),
    enabled: view === 'groups',
    placeholderData: prev => prev,
  });

  const bulkDeleteMutation = useAppMutation({
    mutationFn: (ids: string[]) => deleteVictimsBatch(ids),
    successToast: res => t('beacon.bulkDeleteSuccess', { count: res.deleted }),
    errorFallback: t('beacon.bulkDeleteFailed'),
    invalidate: [queryKeys.beacon.all],
    onSuccess: () => setSelectedIds(new Set()),
  });
  const clearAllMutation = useAppMutation({
    mutationFn: deleteAllVictims,
    successToast: t('beacon.clearSuccess'),
    errorFallback: t('beacon.clearFailed'),
    invalidate: [queryKeys.beacon.all],
  });

  const handleToggleSelect = useCallback((id: string) => {
    setSelectedIds(prev => { const next = new Set(prev); if (next.has(id)) next.delete(id); else next.add(id); return next; });
  }, []);
  const handleSelectVisible = useCallback((ids: string[], selected: boolean) => {
    setSelectedIds(prev => { const next = new Set(prev); for (const id of ids) { if (selected) next.add(id); else next.delete(id); } return next; });
  }, []);

  const handleBulkDelete = async () => {
    const ids = [...selectedIds];
    if (ids.length === 0) return;
    if (await confirm({ title: t('beacon.bulkDeleteTitle'), description: t('beacon.bulkDeleteConfirm', { count: ids.length }), confirmLabel: t('beacon.bulkDeleteAction', { count: ids.length }), danger: true })) {
      bulkDeleteMutation.mutate(ids);
    }
  };
  const handleClearAll = async () => {
    if (await confirm({ title: t('beacon.clearTitle'), description: t('beacon.clearConfirm'), danger: true, confirmLabel: t('beacon.clear') })) {
      clearAllMutation.mutate();
    }
  };
  const handleExportSelectedCsv = () => {
    exportSelectedCsv(
      selectedIds, victims, v => v.id, 'beacon_victims_selected.csv',
      [t('beacon.hostsHostname'), t('beacon.hostsUsername'), t('beacon.hostsListener'), t('beacon.hostsSystem'), t('beacon.hostsPublicIp'), t('beacon.hostsSourceIp'), t('beacon.hostsLastSeen')],
      v => [v.hostname || '', v.username || '', listenerNameById[v.listener_id] ?? v.listener_id, v.os_version || '', v.public_ip || '', v.socket_source_ip || '', formatDateTime(v.last_seen_at, true)],
    );
  };

  const allVisibleSelected = victims.length > 0 && victims.every(v => selectedIds.has(v.id));
  const isLoading = view === 'groups' ? tagGroupsQuery.isLoading : victimsLoading;
  const error = view === 'groups' ? tagGroupsQuery.isError : victimsError;
  const groups = tagGroupsQuery.data?.data ?? [];

  return (
    <section aria-label={t('beacon.victims')} className="min-w-0">
      <DataSurface
        className="flex h-full flex-col"
        toolbar={
          <div className="w-full space-y-2.5">
            <div className="flex flex-wrap items-center gap-2">
              <div className="flex min-w-0 items-center gap-2">
                <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-md bg-info-soft text-info-ink"><Monitor className="h-3.5 w-3.5" /></span>
                <h2 className="text-xs font-semibold text-ink">{t('beacon.victims')}</h2>
                <Badge size="sm" tone="neutral">{allVictimsTotal}</Badge>
                {listenerFilter && (
                  <button type="button" onClick={onClearListener} title={t('beacon.clearFilters')} className="inline-flex items-center gap-1 rounded-md border border-brand/30 bg-brand-soft px-2 py-0.5 text-[11px] font-medium text-brand-ink transition-opacity hover:opacity-80">
                    <span className="max-w-[160px] truncate">{t('beacon.filteredByListener', { name: listenerNameById[listenerFilter] ?? listenerFilter })}</span>
                    <X className="h-3 w-3 shrink-0" />
                  </button>
                )}
              </div>
              <div className="ml-auto flex flex-wrap items-center gap-2">
                <div aria-label={t('beacon.hostsView')}>
                  <Segmented<VictimView>
                    size="sm" value={view} onChange={onViewChange}
                    options={[
                      { value: 'cards', label: t('beacon.hostsViewCards'), icon: <LayoutGrid className="h-3 w-3" /> },
                      { value: 'table', label: t('beacon.hostsViewTable'), icon: <ListTree className="h-3 w-3" /> },
                      { value: 'groups', label: t('beacon.hostsViewGroups'), icon: <Tags className="h-3 w-3" /> },
                    ]}
                  />
                </div>
                <ActionMenu items={[{ label: t('beacon.clear'), icon: <Trash2 className="h-3.5 w-3.5" />, tone: 'danger', disabled: allVictimsTotal === 0 || clearAllMutation.isPending, onSelect: () => void handleClearAll() }]} />
              </div>
            </div>
            <div className="flex flex-wrap items-center gap-2 border-t border-border/70 pt-2.5">
              <SearchInput value={search} onChange={onSearchChange} placeholder={t('beacon.hostsSearch')} className="w-56" />
              <Segmented<VictimActivityFilter>
                size="sm" value={activityFilter} onChange={onActivityChange}
                options={ACTIVITY_KEYS.map(k => ({ value: k, label: t(ACTIVITY_LABEL_KEYS[k]), count: k === 'all' ? allVictimsTotal : activityCounts[k] }))}
              />
              {view !== 'groups' && (
                <Select
                  size="sm" value={sort} onValueChange={v => onSortChange(v === 'name' ? 'name' : 'last')}
                  className="ml-auto w-36" ariaLabel={t('beacon.hostsSort')}
                  options={[{ value: 'last', label: t('beacon.hostsSortLast') }, { value: 'name', label: t('beacon.hostsSortName') }]}
                />
              )}
              {anyFilterActive && (view === 'groups' ? groups.length > 0 : victims.length > 0) && <Button variant="ghost" size="sm" onClick={onClearFilters}><RotateCcw className="h-3.5 w-3.5" />{t('beacon.clearFilters')}</Button>}
            </div>
            {view !== 'groups' && selectedIds.size > 0 && victims.length > 0 && (
              <SelectionBar count={selectedIds.size} onClear={() => setSelectedIds(new Set())}>
                <Button size="xs" variant="secondary" onClick={() => handleSelectVisible(victims.map(v => v.id), !allVisibleSelected)}>
                  {t(allVisibleSelected ? 'beacon.deselectAll' : 'beacon.selectAll')}
                </Button>
                <Button size="xs" variant="secondary" onClick={handleExportSelectedCsv}><Download className="h-3 w-3" />{t('beacon.exportCsv')}</Button>
                <Button size="xs" variant="dangerOutline" loading={bulkDeleteMutation.isPending} onClick={() => void handleBulkDelete()}>
                  <Trash2 className="h-3 w-3" />{t('beacon.bulkDeleteAction', { count: selectedIds.size })}
                </Button>
              </SelectionBar>
            )}
          </div>
        }
        footer={
          view === 'groups'
            ? groups.length > 0 && <Pagination page={groupsPage} pageSize={20} total={tagGroupsQuery.data?.total ?? 0} onPageChange={setGroupsPage} />
            : victims.length > 0 && <Pagination page={page} pageSize={pageSize} total={total} onPageChange={onPageChange} onPageSizeChange={onPageSizeChange} />
        }
      >
        {error && !isLoading ? (
          <div className="p-4"><LoadErrorAlert message={t('beacon.loadFailed')} onRetry={() => void (view === 'groups' ? tagGroupsQuery.refetch() : onRetryVictims())} /></div>
        ) : view === 'groups' ? (
          <div className="bg-surface-muted/20 p-4"><GroupsGrid groups={groups} isLoading={isLoading} anyFilterActive={anyFilterActive} onClearFilters={onClearFilters} onOpenDetail={onOpenGroupDetail} /></div>
        ) : isLoading ? (
          view === 'cards'
            ? <SkeletonList count={4} className="animate-delayed-reveal grid gap-3.5 p-4 @xl/page:grid-cols-2 @5xl/page:grid-cols-3" itemClassName="h-[205px] rounded-xl" />
            : <SkeletonList count={6} className="animate-delayed-reveal space-y-2 p-4" itemClassName="h-10 rounded-lg" />
        ) : victims.length === 0 ? (
          <EmptyState
            icon={<Monitor className="h-5 w-5" />}
            title={t(anyFilterActive ? 'beacon.hostsNoMatch' : 'beacon.hostsNone')}
            description={t(anyFilterActive ? 'beacon.hostsNoMatchDesc' : 'beacon.hostsNoneDesc')}
            action={anyFilterActive ? <Button variant="secondary" size="sm" onClick={onClearFilters}><RotateCcw className="h-3.5 w-3.5" />{t('beacon.clearFilters')}</Button> : undefined}
          />
        ) : view === 'cards' ? (
          <div className="bg-surface-muted/20 p-4">
            <div className="grid gap-3.5 @xl/page:grid-cols-2 @5xl/page:grid-cols-3">
              {victims.map(v => (
                <VictimCard
                  key={v.id} victim={v} listenerName={listenerNameById[v.listener_id] ?? v.listener_id}
                  selected={selectedIds.has(v.id)} onToggleSelect={handleToggleSelect}
                  onOpenDetail={onOpenDetail} onOpenScreenshot={onOpenScreenshot} onDelete={onDelete} deletePending={deletePending(v.id)}
                />
              ))}
            </div>
          </div>
        ) : (
          <VictimTable
            victims={victims} listenerNameById={listenerNameById} selectedIds={selectedIds}
            allVisibleSelected={allVisibleSelected} onToggleSelect={handleToggleSelect} onSelectVisible={handleSelectVisible}
            onOpenDetail={onOpenDetail} onOpenScreenshot={onOpenScreenshot} onDelete={onDelete} deletePending={deletePending}
          />
        )}
      </DataSurface>
    </section>
  );
}

const VictimCard = memo(function VictimCard({
  victim, listenerName, selected, onToggleSelect, onOpenDetail, onOpenScreenshot, onDelete, deletePending,
}: {
  victim: VictimResponse; listenerName: string; selected: boolean; onToggleSelect: (id: string) => void;
  onOpenDetail: (v: VictimResponse) => void; onOpenScreenshot: (v: VictimResponse) => void; onDelete: (v: VictimResponse) => void; deletePending: boolean;
}) {
  const { t, locale } = useT();
  const [netOpen, setNetOpen] = useState(false);
  const nics = useMemo(() => parseInternalIps(victim.internal_ips), [victim.internal_ips]);
  const vm = useMemo(() => detectVM(victim.hostname, victim.username, victim.internal_ips, victim.mac_address), [victim.hostname, victim.username, victim.internal_ips, victim.mac_address]);

  return (
    <div className={`relative flex flex-col rounded-xl border bg-surface p-4 shadow-xs transition-[border-color,box-shadow] ${selected ? 'border-brand ring-1 ring-brand/25' : 'border-border hover:border-border-strong hover:shadow-sm'}`}>
      <div className="flex items-start gap-2.5">
        <span title={t('beacon.selectRow', { name: victim.hostname })} className="mt-0.5">
          <Checkbox aria-label={t('beacon.selectRow', { name: victim.hostname || victim.id })} checked={selected} onCheckedChange={() => onToggleSelect(victim.id)} />
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-1.5">
            <button type="button" onClick={() => onOpenDetail(victim)} className="truncate text-left text-sm font-semibold text-ink transition-colors hover:text-brand-ink" title={victim.hostname}>
              {victim.hostname || '—'}
            </button>
            <ActivityBadge activity={victimActivity(victim)} pulse />
            <VmBadge vm={vm} rounded="rounded-md" />
            {victim.campaign_id && (
              <span className="cursor-help rounded-md bg-brand-soft px-1.5 py-0.5 text-[10px] font-medium text-brand-ink" title={t('beacon.hostsCampaignBadge', { id: victim.campaign_id })}>{t('nav.campaigns')}</span>
            )}
          </div>
          <div className="mt-0.5 truncate text-xs text-ink-muted">
            {t('beacon.hostsSub', { host: victim.hostname || '—', user: victim.username || '—' })}
            <span className="mx-1.5 text-border">·</span>
            <span className="truncate" title={listenerName}>{listenerName}</span>
          </div>
        </div>
        <ActionMenu items={[{ label: t('common.delete'), icon: <Trash2 className="h-3.5 w-3.5" />, tone: 'danger', onSelect: () => onDelete(victim) }]} />
      </div>
      <div className="mt-3 grid grid-cols-2 gap-x-3 gap-y-2 rounded-lg border border-border/60 bg-surface-muted/45 p-2.5 text-xs">
        <MetricCell compact label={t('beacon.hostsSystem')} value={victim.os_version} title={victim.os_version} valueClassName="font-medium text-ink-secondary" />
        <MetricCell compact label={t('beacon.hostsPublicIp')} value={parseIp(victim.public_ip)} mono />
        <MetricCell compact label={t('beacon.hostsUptime')} value={victim.uptime} />
        <MetricCell compact label={t('beacon.hostsSourceIp')} value={victim.socket_source_ip} mono />
      </div>
      {nics.length > 0 && (
        <div className="mt-2.5">
          <button type="button" onClick={() => setNetOpen(p => !p)} aria-expanded={netOpen} className="flex items-center gap-1 text-[11px] font-medium text-ink-muted transition-colors hover:text-ink">
            <ChevronRight className={`h-3 w-3 transition-transform ${netOpen ? 'rotate-90' : ''}`} />
            {t('beacon.hostsNetToggle', { count: nics.length })}
          </button>
          {netOpen && <NicList nics={nics} />}
        </div>
      )}
      <div className="mt-auto flex items-center justify-between gap-2 border-t border-border/70 pt-3">
        <span className="truncate text-[11px] text-ink-muted" title={formatDateTime(victim.last_seen_at)}>
          {t('beacon.hostsLastSeenRel', { time: formatRelativeTime(victim.last_seen_at, locale) })}
        </span>
        <div className="flex shrink-0 items-center gap-1.5">
          {victim.screenshot_file ? (
            <Button variant="secondary" size="xs" onClick={() => onOpenScreenshot(victim)}><Camera className="h-3 w-3" />{t('beacon.hostsScreenshot')}</Button>
          ) : victim.screenshot_local && victim.screenshot_local !== 'Screenshot-Failed' ? (
            <span className="text-[11px] italic text-ink-muted">{t('beacon.hostsNotUploaded')}</span>
          ) : null}
          <Button variant="secondary" size="xs" onClick={() => onOpenDetail(victim)}><MonitorPlay className="h-3 w-3" />{t('beacon.hostsDetail')}</Button>
        </div>
      </div>
      {deletePending && <span className="pointer-events-none absolute inset-0 rounded-xl bg-surface/60" />}
    </div>
  );
});

function GroupsGrid({ groups, isLoading, anyFilterActive, onClearFilters, onOpenDetail }: { groups: VictimTagGroup[]; isLoading: boolean; anyFilterActive: boolean; onClearFilters: () => void; onOpenDetail: (g: VictimTagGroup) => void }) {
  const { t, locale } = useT();
  const [exportingTag, setExportingTag] = useState<string | null>(null);

  if (isLoading) return <SkeletonList count={4} className="animate-delayed-reveal grid gap-3.5 @xl/page:grid-cols-2 @5xl/page:grid-cols-3" itemClassName="h-[150px] rounded-xl" />;
  if (groups.length === 0) {
    return (
      <EmptyState
        icon={<Tags className="h-5 w-5" />}
        title={t(anyFilterActive ? 'beacon.hostsNoMatch' : 'beacon.group.noneTitle')}
        description={t(anyFilterActive ? 'beacon.hostsNoMatchDesc' : 'beacon.group.noneDesc')}
        action={anyFilterActive ? <Button variant="secondary" size="sm" onClick={onClearFilters}><RotateCcw className="h-3.5 w-3.5" />{t('beacon.clearFilters')}</Button> : undefined}
      />
    );
  }

  return (
    <div className="grid gap-3.5 @xl/page:grid-cols-2 @5xl/page:grid-cols-3">
      {groups.map(g => {
        const activity = gradeLastSeen(g.last_seen);
        return (
          <div key={g.tag} className="flex flex-col rounded-xl border border-border bg-surface p-4 shadow-xs transition-[border-color,box-shadow] hover:border-border-strong hover:shadow-sm">
            <div className="flex items-start justify-between gap-2">
              <div className="flex min-w-0 items-center gap-2">
                <span className={`h-2 w-2 shrink-0 rounded-full ${ACTIVITY_DOT[activity]}`} />
                <button type="button" title={t('beacon.group.detailHint')} onClick={() => onOpenDetail(g)} className="min-w-0 truncate text-left text-sm font-semibold text-ink transition-colors hover:text-brand-ink">{g.tag}</button>
              </div>
              <ActivityBadge activity={activity} pulse />
            </div>
            <p className="mt-1 text-xs text-ink-muted">{t('beacon.group.subtitle')}</p>
            <div className="mt-3 grid grid-cols-2 gap-x-3 gap-y-2 rounded-lg border border-border/60 bg-surface-muted/45 p-2.5 text-xs">
              <MetricCell compact label={t('beacon.group.runs')} value={t('beacon.group.runsVal', { count: g.runs })} valueClassName="font-medium text-ink-secondary" />
              <MetricCell compact label={t('beacon.group.listeners')} value={t(g.tag.includes('@') ? 'beacon.group.campaignExe' : 'beacon.group.manualExe')} />
              <MetricCell compact label={t('beacon.group.firstSeen')} value={formatRelativeTime(g.first_seen, locale)} />
              <MetricCell compact label={t('beacon.group.lastSeen')} title={formatDateTime(g.last_seen)} value={formatRelativeTime(g.last_seen, locale)} />
            </div>
            <div className="mt-auto flex items-center justify-between gap-2 border-t border-border/70 pt-3">
              <span className="truncate text-[11px] text-ink-muted">{t('beacon.group.window', { time: formatDateTime(g.first_seen) })}</span>
              <Button
                variant="secondary" size="xs" loading={exportingTag === g.tag} title={t('beacon.group.exportTagHint')}
                onClick={() => void runDownload(() => downloadVictimsByTagZip(g.tag), t('beacon.exportFailed'), busy => setExportingTag(busy ? g.tag : prev => (prev === g.tag ? null : prev)))}
              >
                <Download className="h-3 w-3" />{t('common.export')}
              </Button>
            </div>
          </div>
        );
      })}
    </div>
  );
}
