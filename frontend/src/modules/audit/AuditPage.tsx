import { lazy, Suspense, useEffect, useMemo, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef, SortingState } from '@tanstack/react-table';
import { ClipboardList, Download, ExternalLink, Eye, EyeOff, Radio, RotateCcw, ShieldBan } from 'lucide-react';
import { toast } from 'sonner';
import { listCampaigns } from '@/api/campaigns';
import { getErrorMessage } from '@/api/client';
import type { AuditLog, DropEvent } from '@/api/generated';
import { downloadAuditLogsCsv, downloadDropEventsCsv, getAuditLogFacets, listAuditLogs, listDropEvents } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import {
  Badge, Button, Combobox, DataSurface, DataTable, DatePicker, EmptyState,
  PageContainer, PageHeader, PageTabs, Pagination, SearchInput, Segmented, Select, SelectionBar, Tooltip,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { exportSelectedCsv } from '@/lib/csv';
import { formatDateInput, formatDateTime } from '@/lib/format';
import { useLiveInvalidation } from '@/lib/sse';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { usePageSize } from '@/lib/usePageSize';
import { formatAuditMetadataSummary, getAuditActionLabel, getAuditActionTone, getAuditResourceLabel } from './auditLabels';

const AuditInspectSheet = lazy(() => import('./AuditInspectSheet').then(m => ({ default: m.AuditInspectSheet })));
const DropInspectSheet = lazy(() => import('./AuditInspectSheet').then(m => ({ default: m.DropInspectSheet })));

type AuditTab = 'audit' | 'drops';
const EMPTY_AUDIT: AuditLog[] = [];
const EMPTY_DROPS: DropEvent[] = [];
const rowId = (r: { id: string }) => r.id;
const STANDARD_DROP_KINDS = [
  'email_block', 'duplicate_submit', 'scanner_suspected', 'invalid_token',
  'wrong_page_type', 'trigger_rejected', 'stale_page',
] as const;
const DROP_KIND_KEY: Record<string, TranslationKey> = {
  email_block: 'audit.drops.kind.emailBlocked',
  duplicate_submit: 'audit.drops.kind.duplicateSubmit',
  scanner_suspected: 'audit.drops.kind.scanner',
  invalid_token: 'audit.drops.kind.invalidToken',
  rate_limited: 'audit.drops.kind.rateLimited',
  wrong_page_type: 'audit.drops.kind.wrongPageType',
  trigger_rejected: 'audit.drops.kind.triggerRejected',
  stale_page: 'audit.drops.kind.stalePage',
};

function maskActorLabel(raw: string): string {
  if (!raw || raw === 'system') return raw || 'system';
  return raw.length <= 2 ? `${raw[0]}*` : `${raw.slice(0, 2)}***`;
}

function maskIpLabel(raw: string): string {
  if (!raw) return '—';
  if (raw.includes('.')) {
    const parts = raw.split('.');
    return parts.length === 4 ? `${parts[0]}.${parts[1]}.*.*` : '***';
  }
  if (raw.includes(':')) {
    const parts = raw.split(':').filter(Boolean);
    return parts.length >= 2 ? `${parts[0]}:${parts[1]}::*` : '::*';
  }
  return '***';
}

export function AuditPage() {
  const { t, locale } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();
  const tab: AuditTab = searchParams.get('tab') === 'drops' ? 'drops' : 'audit';
  const setTab = (next: string) => { const sp = new URLSearchParams(searchParams); sp.set('tab', next); setSearchParams(sp, { replace: true }); };

  const urlQ = searchParams.get('q') ?? '';
  const [auditPage, setAuditPage] = useState(1);
  const [auditPageSize, setAuditPageSize] = usePageSize('audit-logs', 20);
  const [q, setQ] = useState(urlQ);
  const debouncedQ = useDebouncedValue(q, 260);
  const [action, setAction] = useState(() => searchParams.get('action') ?? '');
  const [resourceType, setResourceType] = useState(() => searchParams.get('resource') ?? '');
  const [fromDate, setFromDate] = useState('');
  const [toDate, setToDate] = useState('');
  const [activePreset, setActivePreset] = useState<number | null>(null);
  const [sorting, setSorting] = useState<SortingState>([{ id: 'created_at', desc: true }]);
  const [liveEnabled, setLiveEnabled] = useState(true);
  const [maskSensitive, setMaskSensitive] = useState(false);
  const [inspectLog, setInspectLog] = useState<AuditLog | null>(null);
  const [selectedAuditIds, setSelectedAuditIds] = useState<string[]>([]);

  useEffect(() => { setSelectedAuditIds([]); }, [auditPage, auditPageSize, debouncedQ, action, resourceType, fromDate, toDate, sorting]);
  useEffect(() => {
    if (urlQ && urlQ !== q) { setQ(urlQ); setAuditPage(1); }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [urlQ]);

  const urlCampaign = searchParams.get('campaign') ?? '';
  const urlKind = searchParams.get('kind') ?? '';
  const [dropPage, setDropPage] = useState(1);
  const [dropPageSize, setDropPageSize] = usePageSize('drop-events', 20);
  const [dropCampaignId, setDropCampaignId] = useState(urlCampaign);
  const [dropKind, setDropKind] = useState(urlKind);
  const [selectedDropIds, setSelectedDropIds] = useState<string[]>([]);
  const [inspectDrop, setInspectDrop] = useState<DropEvent | null>(null);

  useEffect(() => {
    if (urlCampaign) { setDropCampaignId(urlCampaign); setDropPage(1); }
    if (urlKind) { setDropKind(urlKind); setDropPage(1); }
  }, [urlCampaign, urlKind]);
  useEffect(() => { setSelectedDropIds(prev => (prev.length === 0 ? prev : [])); }, [dropPage, dropPageSize, dropCampaignId, dropKind]);

  const sseConnected = useLiveInvalidation({
    topics: ['audit'], enabled: liveEnabled, debounceMs: 700,
    refresh: events => {
      if (!events || events.length === 0) {
        void qc.invalidateQueries({ queryKey: queryKeys.auditLogs.all });
        void qc.invalidateQueries({ queryKey: queryKeys.dropEvents.all });
        return;
      }
      if (events.some(e => e.type === 'audit.new')) void qc.invalidateQueries({ queryKey: queryKeys.auditLogs.all });
      if (events.some(e => e.type === 'drop.new')) void qc.invalidateQueries({ queryKey: queryKeys.dropEvents.all });
    },
  });

  const activeSort = sorting[0];
  const facetsFilter = useMemo(() => ({
    q: debouncedQ || undefined, action: action || undefined, resource_type: resourceType || undefined,
    from: fromDate || undefined, to: toDate || undefined,
  }), [debouncedQ, action, resourceType, fromDate, toDate]);
  const filter = useMemo(() => ({
    ...facetsFilter,
    sort_by: activeSort?.id || undefined,
    sort_dir: activeSort ? (activeSort.desc ? ('desc' as const) : ('asc' as const)) : undefined,
  }), [facetsFilter, activeSort]);

  const auditQuery = useQuery({ queryKey: queryKeys.auditLogs.list(auditPage, auditPageSize, filter), queryFn: () => listAuditLogs(auditPage, auditPageSize, filter), enabled: tab === 'audit', placeholderData: p => p });
  const facetsQuery = useQuery({ queryKey: queryKeys.auditLogs.facets(facetsFilter), queryFn: () => getAuditLogFacets(facetsFilter), enabled: tab === 'audit', placeholderData: p => p });
  const dropsQuery = useQuery({ queryKey: queryKeys.dropEvents.list(dropPage, dropPageSize, dropCampaignId, dropKind), queryFn: () => listDropEvents(dropPage, dropPageSize, dropCampaignId, dropKind), enabled: tab === 'drops', placeholderData: p => p });
  const campaignsQuery = useQuery({ queryKey: queryKeys.campaigns.dropFilter, queryFn: () => listCampaigns(1, 200).then(r => r.data ?? []), enabled: tab === 'drops' });

  const dropCounts = useMemo(() => dropsQuery.data?.counts ?? {}, [dropsQuery.data?.counts]);
  const actionOptions = useMemo(() => (facetsQuery.data?.actions ?? []).map(a => ({ value: a, label: getAuditActionLabel(a, undefined, locale) })), [facetsQuery.data?.actions, locale]);
  const resourceOptions = useMemo(() => (facetsQuery.data?.resource_types ?? []).map(rt => ({ value: rt, label: getAuditResourceLabel(rt, locale) })), [facetsQuery.data?.resource_types, locale]);
  const campaignOptions = useMemo(() => (campaignsQuery.data ?? []).map(c => ({ value: c.id, label: c.name })), [campaignsQuery.data]);
  const dropKindOptions = useMemo(() => [
    { value: '', label: t('audit.drops.allKinds') },
    ...Array.from(new Set<string>([...STANDARD_DROP_KINDS, ...Object.keys(dropCounts)])).map(k => ({ value: k, label: DROP_KIND_KEY[k] ? t(DROP_KIND_KEY[k]) : k, count: dropCounts[k] ?? 0 })),
  ], [dropCounts, t]);
  const auditRows = auditQuery.data?.data ?? EMPTY_AUDIT;
  const dropRows = dropsQuery.data?.data ?? EMPTY_DROPS;
  const hasAuditFilters = Boolean(q || action || resourceType || fromDate || toDate);
  const auditFilteredEmpty = hasAuditFilters && !auditQuery.isLoading && auditRows.length === 0;
  const hasDropFilters = Boolean(dropCampaignId || dropKind);
  const dropFilteredEmpty = hasDropFilters && !dropsQuery.isLoading && dropRows.length === 0;

  const resetAuditFilters = () => {
    setQ(''); setAction(''); setResourceType(''); setFromDate(''); setToDate(''); setActivePreset(null); setAuditPage(1);
    const sp = new URLSearchParams(searchParams);
    sp.delete('q'); sp.delete('action'); sp.delete('resource');
    setSearchParams(sp, { replace: true });
  };

  const resetDropFilters = () => {
    setDropCampaignId(''); setDropKind(''); setDropPage(1);
    if (searchParams.has('campaign') || searchParams.has('kind')) {
      const sp = new URLSearchParams(searchParams); sp.delete('campaign'); sp.delete('kind'); setSearchParams(sp, { replace: true });
    }
  };

  const exportSelected = <T extends { id: string }>(file: string, ids: string[], list: T[] | undefined, cols: string[], mapRow: (r: T) => string[]) =>
    exportSelectedCsv(ids, list ?? [], rowId, file, cols, mapRow);

  const timeCol = useMemo(() => ({
    accessorKey: 'created_at',
    header: t('audit.col.time'),
    cell: ({ row }: { row: { original: { created_at: Parameters<typeof formatDateTime>[0] } } }) => (
      <span className="font-mono text-xs whitespace-nowrap text-ink-muted tnum">{formatDateTime(row.original.created_at, true)}</span>
    ),
  }), [t]);

  const auditColumns = useMemo<ColumnDef<AuditLog, unknown>[]>(() => [
    timeCol,
    {
      accessorKey: 'actor_username', header: t('audit.col.actor'), enableSorting: false,
      cell: ({ row }) => {
        const actor = row.original.actor_username || row.original.actor_user_id || 'system';
        const ip = row.original.ip || '';
        return (
          <div>
            <div className="text-xs font-medium text-ink">{maskSensitive ? maskActorLabel(actor) : actor}</div>
            <div className="font-mono text-[11px] text-ink-muted">{maskSensitive ? maskIpLabel(ip) : (ip || '—')}</div>
          </div>
        );
      },
    },
    {
      accessorKey: 'action', header: t('audit.col.action'),
      cell: ({ row }) => <Badge size="sm" tone={getAuditActionTone(row.original.action)} title={row.original.action}>{getAuditActionLabel(row.original.action, row.original.resource_type, locale)}</Badge>,
    },
    {
      accessorKey: 'resource_type', header: t('audit.col.resource'),
      cell: ({ row }) => {
        const resLabel = getAuditResourceLabel(row.original.resource_type, locale);
        const rid = row.original.resource_id;
        return (
          <div className="max-w-[220px] truncate text-xs text-ink-secondary" title={rid ? `${resLabel} / ${rid}` : resLabel}>
            <span className="font-medium text-ink">{resLabel}</span>
            {rid && <span className="ml-1 font-mono text-[11px] text-ink-muted">{rid.slice(0, 12)}</span>}
          </div>
        );
      },
    },
    {
      accessorKey: 'metadata_json', header: t('audit.drawer.metadata'), enableSorting: false,
      meta: { className: 'hidden @4xl/page:table-cell' },
      cell: ({ row }) => {
        const s = formatAuditMetadataSummary(row.original.metadata_json, locale, 100, maskSensitive);
        return s ? <div className="max-w-xs truncate text-xs text-ink-muted" title={s}>{s}</div> : <span className="text-xs text-ink-muted">—</span>;
      },
    },
    {
      id: 'inspect', header: t('common.actions'), enableSorting: false,
      cell: ({ row }) => (
        <div className="flex justify-end">
          <Button size="iconSm" variant="ghost" title={t('common.viewDetails')} aria-label={t('common.viewDetails')} onClick={e => { e.stopPropagation(); setInspectLog(row.original); }}>
            <Eye className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ], [t, locale, timeCol, maskSensitive]);

  const dropColumns = useMemo<ColumnDef<DropEvent, unknown>[]>(() => [
    timeCol,
    {
      accessorKey: 'kind', header: t('audit.drops.col.kind'),
      cell: ({ row }) => (
        <div className="flex items-center gap-1.5">
          <Badge size="sm" tone="warning">{DROP_KIND_KEY[row.original.kind] ? t(DROP_KIND_KEY[row.original.kind]!) : row.original.kind}</Badge>
          <Badge size="sm" tone={row.original.stored ? 'info' : 'neutral'}>{row.original.stored ? t('audit.drops.stored') : t('audit.drops.droppedOnly')}</Badge>
        </div>
      ),
    },
    {
      accessorKey: 'email', header: t('audit.drops.col.target'),
      cell: ({ row }) => (
        <div>
          <div className="font-mono text-xs text-ink">{row.original.email || row.original.target_name || '—'}</div>
          {row.original.campaign_name && (
            <div className="text-[11px] text-ink-muted">
              {row.original.campaign_id ? (
                <button type="button" onClick={e => { e.stopPropagation(); void navigate(`/campaigns/${row.original.campaign_id}`); }} className="inline-flex items-center gap-1 text-brand-ink hover:underline">
                  <span>{row.original.campaign_name}</span><ExternalLink className="h-2.5 w-2.5" />
                </button>
              ) : row.original.campaign_name}
            </div>
          )}
        </div>
      ),
    },
    {
      accessorKey: 'detail', header: t('audit.drops.col.detail'),
      cell: ({ row }) => (
        <div className="max-w-md truncate text-xs text-ink-secondary" title={row.original.detail}>
          {row.original.channel ? `[${row.original.channel}] ` : ''}{row.original.detail || '—'}
        </div>
      ),
    },
  ], [t, navigate, timeCol]);

  return (
    <PageContainer>
      <PageHeader
        title={t('audit.title')}
        description={t('audit.subtitle')}
        actions={
          <>
            {tab === 'audit' && (
              <Tooltip content={t('audit.maskHint')} side="bottom">
                <Button size="sm" variant={maskSensitive ? 'soft' : 'secondary'} aria-pressed={maskSensitive} onClick={() => setMaskSensitive(p => !p)}>
                  {maskSensitive ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                  {maskSensitive ? t('audit.maskActive') : t('audit.maskToggle')}
                </Button>
              </Tooltip>
            )}
            <Button size="sm" variant={liveEnabled ? 'soft' : 'secondary'} aria-pressed={liveEnabled} onClick={() => setLiveEnabled(p => !p)}>
              <Radio className={cn('h-3.5 w-3.5', liveEnabled && sseConnected && 'animate-pulse text-success')} />
              {liveEnabled ? t('common.liveOn') : t('common.liveOff')}
            </Button>
          </>
        }
      />

      <PageTabs
        value={tab}
        onValueChange={setTab}
        className="mb-6"
        items={[
          { value: 'audit', label: t('audit.tab.audit'), count: auditQuery.data?.total },
          { value: 'drops', label: t('audit.tab.drops'), count: dropsQuery.data?.total },
        ]}
      />

      {tab === 'audit' && (
        <DataSurface
          toolbar={
            <div className="flex w-full min-w-0 flex-col gap-2.5">
              <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
                <div className="flex w-full min-w-0 flex-wrap items-center gap-2 @3xl/page:w-auto">
                  <SearchInput value={q} onChange={v => { setQ(v); setAuditPage(1); }} placeholder={t('audit.searchPlaceholder')} className="w-full @lg/page:w-56" />
                  <Combobox value={action} onValueChange={v => { setAction(v); setAuditPage(1); }} allowEmpty emptyLabel={t('audit.allActions')} searchPlaceholder={t('audit.searchActions')} size="sm" className="w-full @sm/page:w-44" options={actionOptions} />
                  <Combobox value={resourceType} onValueChange={v => { setResourceType(v); setAuditPage(1); }} allowEmpty emptyLabel={t('audit.allResources')} searchPlaceholder={t('audit.searchResources')} size="sm" className="w-full @sm/page:w-40" options={resourceOptions} />
                  {hasAuditFilters && !auditFilteredEmpty && <Button size="sm" variant="ghost" onClick={resetAuditFilters}><RotateCcw className="h-3.5 w-3.5" />{t('common.resetFilters')}</Button>}
                </div>
                <Button size="sm" variant="secondary" onClick={() => { void downloadAuditLogsCsv(filter).catch(err => toast.error(getErrorMessage(err))); }}>
                  <Download className="h-3.5 w-3.5" />{t('audit.exportAuditCsv')}
                </Button>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <DatePicker
                  value={fromDate} locale={locale} placeholder={t('audit.fromDate')} size="sm" className="w-full @sm/page:w-40"
                  onChange={v => { setFromDate(v); if (v && toDate && v > toDate) setToDate(v); setActivePreset(null); setAuditPage(1); }}
                />
                <span className="hidden text-xs text-ink-muted @sm/page:inline">—</span>
                <DatePicker
                  value={toDate} locale={locale} placeholder={t('audit.toDate')} size="sm" className="w-full @sm/page:w-40"
                  onChange={v => { setToDate(v); if (v && fromDate && v < fromDate) setFromDate(v); setActivePreset(null); setAuditPage(1); }}
                />
                <div className="flex items-center gap-1">
                  {([[1, 'audit.preset1d'], [7, 'audit.preset7d'], [30, 'audit.preset30d']] as Array<[number, TranslationKey]>).map(([days, key]) => (
                    <button
                      key={days}
                      type="button"
                      onClick={() => { const ts = Date.now(); setFromDate(formatDateInput(ts - (days - 1) * 86_400_000)); setToDate(formatDateInput(ts)); setActivePreset(days); setAuditPage(1); }}
                      className={cn('h-8 rounded-lg border px-2.5 text-xs font-medium transition-colors', activePreset === days ? 'border-brand-border bg-brand-soft text-brand-ink' : 'border-border bg-surface text-ink-secondary hover:border-border-strong hover:bg-surface-hover hover:text-ink')}
                    >
                      {t(key)}
                    </button>
                  ))}
                </div>
              </div>
            </div>
          }
          footer={<Pagination page={auditPage} pageSize={auditPageSize} total={auditQuery.data?.total ?? 0} onPageChange={setAuditPage} onPageSizeChange={setAuditPageSize} />}
        >
          <SelectionBar count={selectedAuditIds.length} onClear={() => setSelectedAuditIds([])}>
            <Button size="xs" variant="secondary" onClick={() => exportSelected('audit_logs_selected.csv', selectedAuditIds, auditQuery.data?.data, [t('audit.col.time'), t('audit.col.actor'), 'IP', t('audit.col.action'), t('audit.col.resource'), t('audit.csv.resourceId'), t('audit.csv.metadata')], r => { const rawActor = r.actor_username || r.actor_user_id || 'system'; return [formatDateTime(r.created_at, true), maskSensitive ? maskActorLabel(rawActor) : rawActor, maskSensitive ? (r.ip ? maskIpLabel(r.ip) : '') : (r.ip || ''), getAuditActionLabel(r.action, r.resource_type, locale), getAuditResourceLabel(r.resource_type, locale), r.resource_id || '', maskSensitive ? formatAuditMetadataSummary(r.metadata_json, locale, 2000, true) : (r.metadata_json || '')]; })}>
              <Download className="h-3 w-3" />{t('common.exportSelectedCsv')}
            </Button>
          </SelectionBar>
          <DataTable
            selectable
            selectedIds={selectedAuditIds}
            onSelectionChange={setSelectedAuditIds}
            data={auditRows}
            rowKey={rowId}
            loading={auditQuery.isLoading}
            fetching={auditQuery.isFetching}
            error={auditQuery.error}
            onRetry={() => void auditQuery.refetch()}
            manualSorting
            sorting={sorting}
            onSortingChange={next => { setSorting(next); setAuditPage(1); }}
            onRowClick={setInspectLog}
            emptyState={
              <EmptyState
                icon={<ClipboardList className="h-5 w-5" />}
                title={hasAuditFilters ? t('audit.noMatchingAudit') : t('audit.emptyAudit')}
                description={hasAuditFilters ? t('audit.noMatchingDesc') : undefined}
                action={hasAuditFilters ? <Button size="sm" variant="secondary" onClick={resetAuditFilters}><RotateCcw className="h-3.5 w-3.5" />{t('common.resetFilters')}</Button> : undefined}
                className="py-10"
              />
            }
            columns={auditColumns}
          />
        </DataSurface>
      )}

      {tab === 'drops' && (
        <DataSurface
          toolbar={
            <>
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <Select size="sm" value={dropCampaignId} onValueChange={v => { setDropCampaignId(v); setDropPage(1); }} allowEmpty emptyLabel={t('audit.drops.allCampaigns')} className="w-48" options={campaignOptions} />
                <div className="max-w-full overflow-x-auto">
                  <Segmented<string>
                    size="sm"
                    value={dropKind}
                    onChange={v => { setDropKind(v); setDropPage(1); }}
                    options={dropKindOptions}
                  />
                </div>
              </div>
              <div className="flex items-center gap-2">
                {hasDropFilters && !dropFilteredEmpty && (
                  <Button size="sm" variant="ghost" onClick={resetDropFilters}>
                    <RotateCcw className="h-3.5 w-3.5" />{t('common.resetFilters')}
                  </Button>
                )}
                <Button size="sm" variant="secondary" onClick={() => { void downloadDropEventsCsv(dropCampaignId, dropKind).catch(err => toast.error(getErrorMessage(err))); }}>
                  <Download className="h-3.5 w-3.5" />{t('audit.drops.exportCsv')}
                </Button>
              </div>
            </>
          }
          footer={<Pagination page={dropPage} pageSize={dropPageSize} total={dropsQuery.data?.total ?? 0} onPageChange={setDropPage} onPageSizeChange={setDropPageSize} />}
        >
          <SelectionBar count={selectedDropIds.length} onClear={() => setSelectedDropIds([])}>
            <Button size="xs" variant="secondary" onClick={() => exportSelected('drop_events_selected.csv', selectedDropIds, dropsQuery.data?.data, [t('audit.col.time'), t('audit.drops.col.kind'), t('audit.drops.csv.stored'), t('audit.drops.col.target'), t('audit.drops.csv.campaign'), t('audit.drops.csv.channel'), t('audit.drops.col.detail')], d => [formatDateTime(d.created_at, true), DROP_KIND_KEY[d.kind] ? t(DROP_KIND_KEY[d.kind]!) : d.kind, d.stored ? t('common.yes') : t('common.no'), d.email || d.target_name || '', d.campaign_name || d.campaign_id || '', d.channel || '', d.detail || ''])}>
              <Download className="h-3 w-3" />{t('common.exportSelectedCsv')}
            </Button>
          </SelectionBar>
          <DataTable
            selectable
            selectedIds={selectedDropIds}
            onSelectionChange={setSelectedDropIds}
            onRowClick={setInspectDrop}
            data={dropRows}
            rowKey={rowId}
            loading={dropsQuery.isLoading}
            fetching={dropsQuery.isFetching}
            error={dropsQuery.error}
            onRetry={() => void dropsQuery.refetch()}
            emptyState={
              <EmptyState
                icon={<ShieldBan className="h-5 w-5" />}
                title={hasDropFilters ? t('audit.drops.noMatching') : t('audit.drops.empty')}
                description={hasDropFilters ? t('audit.noMatchingDesc') : undefined}
                action={hasDropFilters ? <Button size="sm" variant="secondary" onClick={resetDropFilters}><RotateCcw className="h-3.5 w-3.5" />{t('common.resetFilters')}</Button> : undefined}
                className="py-10"
              />
            }
            columns={dropColumns}
          />
        </DataSurface>
      )}

      <Suspense fallback={null}>
        {inspectLog !== null && <AuditInspectSheet log={inspectLog} maskSensitive={maskSensitive} onClose={() => setInspectLog(null)} />}
        {inspectDrop !== null && <DropInspectSheet drop={inspectDrop} dropKindKey={DROP_KIND_KEY} onClose={() => setInspectDrop(null)} />}
      </Suspense>
    </PageContainer>
  );
}
