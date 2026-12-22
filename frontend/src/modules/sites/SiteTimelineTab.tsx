import { useEffect, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { Activity, Download } from 'lucide-react';
import type { SiteTimelineItem, SiteVisitLog } from '@/api/generated';
import { downloadSiteTimelineCsv, downloadSiteVisitLogsCsv, getSiteTimeline, getSiteTimelineTargets, listSiteVisitLogs } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, Combobox, DataSurface, DataTable, EmptyState, Pagination, SearchInput, Segmented, Select, SelectionBar, Switch } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { downloadCsv } from '@/lib/csv';
import { formatBytes, formatDateTime } from '@/lib/format';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { usePageSize } from '@/lib/usePageSize';
import { formatClientIp, httpStatusTone, toastErr } from './siteShared';

const TIMELINE_EVENT_KEY: Record<string, TranslationKey> = {
  visit: 'sites.detail.ev.visit', email_queued: 'sites.detail.ev.emailQueued', email_sent: 'sites.detail.ev.emailSent',
  email_failed: 'sites.detail.ev.emailFailed', email_opened: 'sites.detail.ev.emailOpened',
  link_scanned: 'sites.detail.ev.linkScanned', link_clicked: 'sites.detail.ev.linkClick',
  qr_scanned: 'sites.detail.ev.qrScanned', page_visited: 'sites.detail.ev.pageVisited',
  page_link_clicked: 'sites.detail.ev.pageLinkClicked', file_downloaded: 'sites.detail.ev.fileDownloaded',
  input_focused: 'sites.detail.ev.inputFocused', input_blurred: 'sites.detail.ev.inputBlurred',
  input_typed: 'sites.detail.ev.inputTyped', button_clicked: 'sites.detail.ev.buttonClicked',
  page_heartbeat: 'sites.detail.ev.pageHeartbeat', page_left: 'sites.detail.ev.pageLeft',
  form_submitted: 'sites.detail.ev.formSubmit', education_opened: 'sites.detail.ev.educationOpened',
  flow_completed: 'sites.detail.ev.flowCompleted', payload_executed: 'sites.detail.ev.payloadExecuted',
  callback_captured: 'sites.detail.ev.callbackCaptured', reported_by_user: 'sites.detail.ev.reportedByUser',
};

function summarizeTimelineMetadata(raw?: string): string {
  if (!raw || raw === '{}' || raw === 'null') return '';
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return raw.slice(0, 80);
    const joined = Object.entries(parsed as Record<string, unknown>)
      .filter(([, v]) => v !== null && v !== undefined && v !== '' && typeof v !== 'object')
      .map(([k, v]) => `${k}=${String(v)}`).join(' · ');
    return joined.length > 96 ? `${joined.slice(0, 95)}…` : joined;
  } catch { return raw.slice(0, 80); }
}

const timelineRowKey = (r: { created_at?: string | number | null; source?: string; event_type?: string; method?: string; status?: number; path?: string; ip?: string; email?: string; detail?: string; metadata_json?: string }) =>
  `${String(r.created_at ?? '')}|${r.source ?? ''}|${r.event_type ?? ''}|${r.method ?? ''}|${String(r.status ?? '')}|${r.path ?? ''}|${r.ip ?? ''}|${r.email ?? ''}|${r.detail ?? ''}|${r.metadata_json ?? ''}`;

export function SiteTimelineTab({ siteId, onTotalChange }: { siteId: string; onTotalChange?: (total: number) => void }) {
  const { t } = useT();
  const [logMode, setLogMode] = useState<'timeline' | 'raw'>('timeline');
  const [tlPage, setTlPage] = useState(1);
  const [tlPageSize, setTlPageSize] = usePageSize('site-timeline', 20);
  const [rawPage, setRawPage] = useState(1);
  const [rawPageSize, setRawPageSize] = usePageSize('site-visit-logs', 20);
  const [tlTarget, setTlTarget] = useState('');
  const [tlEvent, setTlEvent] = useState('');
  const [showBehaviors, setShowBehaviors] = useState(true);
  const [rawSearch, setRawSearch] = useState('');
  const debouncedRawSearch = useDebouncedValue(rawSearch, 280);
  const [rawStatus, setRawStatus] = useState('');
  const [rawMethod, setRawMethod] = useState('');
  const [selectedTimelineKeys, setSelectedTimelineKeys] = useState<string[]>([]);
  const [selectedRawLogIds, setSelectedRawLogIds] = useState<string[]>([]);
  const excludeBehaviors = !showBehaviors;

  useEffect(() => {
    setTlPage(1); setRawPage(1); setTlTarget(''); setTlEvent(''); setRawSearch('');
    setRawStatus(''); setRawMethod(''); setSelectedTimelineKeys([]); setSelectedRawLogIds([]);
  }, [siteId]);
  useEffect(() => { setSelectedTimelineKeys([]); }, [logMode, tlPage, tlPageSize, tlTarget, tlEvent, excludeBehaviors]);
  useEffect(() => { setSelectedRawLogIds([]); }, [logMode, rawPage, rawPageSize, debouncedRawSearch, rawStatus, rawMethod]);

  const timelineQuery = useQuery({
    queryKey: queryKeys.sites.timeline(siteId, tlPage, tlPageSize, tlTarget, tlEvent, excludeBehaviors),
    queryFn: () => getSiteTimeline(siteId, { page: tlPage, pageSize: tlPageSize, target: tlTarget, event: tlEvent, excludeBehaviors }),
    enabled: Boolean(siteId) && logMode === 'timeline', placeholderData: prev => prev,
  });
  useEffect(() => {
    if (!tlTarget && !tlEvent && timelineQuery.data !== undefined) {
      onTotalChange?.(timelineQuery.data.total);
    }
  }, [tlTarget, tlEvent, timelineQuery.data, onTotalChange]);
  const rawLogsQuery = useQuery({
    queryKey: queryKeys.sites.visitLogs(siteId, rawPage, rawPageSize, debouncedRawSearch, rawStatus, rawMethod),
    queryFn: () => listSiteVisitLogs(siteId, rawPage, rawPageSize, { q: debouncedRawSearch, status: rawStatus, method: rawMethod }),
    enabled: Boolean(siteId) && logMode === 'raw', placeholderData: prev => prev,
  });
  const tlTargetsQuery = useQuery({
    queryKey: queryKeys.sites.timelineTargets(siteId, tlEvent, excludeBehaviors),
    queryFn: () => getSiteTimelineTargets(siteId, tlEvent, excludeBehaviors),
    enabled: Boolean(siteId) && logMode === 'timeline',
  });

  const exportSelected = () => {
    if (logMode === 'timeline') {
      const idSet = new Set(selectedTimelineKeys);
      const picked = (timelineQuery.data?.data ?? []).filter(r => idSet.has(timelineRowKey(r)));
      if (!picked.length) return;
      downloadCsv(
        `site_${siteId}_timeline_selected.csv`,
        [t('sites.detail.col.time'), t('sites.detail.col.type'), t('sites.detail.col.visitorIp'), 'IP', t('sites.detail.col.path'), t('sites.detail.csv.status')],
        picked.map(r => [formatDateTime(r.created_at, true), (r.event_type && TIMELINE_EVENT_KEY[r.event_type] ? t(TIMELINE_EVENT_KEY[r.event_type]!) : r.event_type) || r.method || r.source, r.email || '', r.ip || '', r.path || '/', r.status ?? '']),
      );
      return;
    }
    const idSet = new Set(selectedRawLogIds);
    const picked = (rawLogsQuery.data?.data ?? []).filter(r => idSet.has(r.id));
    if (!picked.length) return;
    downloadCsv(
      `site_${siteId}_visit_logs_selected.csv`,
      [t('sites.detail.col.time'), t('sites.detail.col.method'), t('sites.detail.csv.status'), t('sites.detail.col.path'), t('sites.detail.csv.durationMs'), t('sites.detail.csv.bytes'), 'IP', t('sites.detail.col.ua')],
      picked.map(r => [formatDateTime(r.created_at, true), r.method || 'GET', r.status || 200, r.path || '/', r.duration_ms, r.bytes, r.xff?.split(',')[0]?.trim() || r.ip || '', r.user_agent || '']),
    );
  };

  const rawColumns = useMemo<ColumnDef<SiteVisitLog, unknown>[]>(() => [
    { accessorKey: 'created_at', header: t('sites.detail.col.time'), cell: ({ row }) => <span className="font-mono text-xs whitespace-nowrap text-ink-muted tnum">{formatDateTime(row.original.created_at, true)}</span> },
    {
      accessorKey: 'status', header: t('sites.detail.col.methodStatus'),
      cell: ({ row: { original: r } }) => <div className="flex items-center gap-1.5 font-mono text-xs"><Badge size="sm" tone="neutral">{r.method || 'GET'}</Badge><Badge size="sm" tone={httpStatusTone(r.status)}>{r.status || 200}</Badge></div>,
    },
    { accessorKey: 'path', header: t('sites.detail.col.path'), cell: ({ row }) => <code className="inline-block max-w-xs truncate font-mono text-xs text-ink" title={row.original.path || '/'}>{row.original.path || '/'}</code> },
    { accessorKey: 'duration_ms', header: t('sites.detail.col.latencyBytes'), cell: ({ row }) => <span className="font-mono text-xs text-ink-secondary tnum">{row.original.duration_ms}ms · {formatBytes(row.original.bytes)}</span> },
    { accessorKey: 'ip', header: 'IP', cell: ({ row: { original: r } }) => { const ip = formatClientIp(r.ip, r.xff); return <span className="font-mono text-xs text-ink-secondary" title={ip.title}>{ip.display}</span>; } },
    { accessorKey: 'user_agent', header: t('sites.detail.col.ua'), cell: ({ row }) => <span className="inline-block max-w-[220px] truncate text-xs text-ink-muted" title={row.original.user_agent}>{row.original.user_agent || '—'}</span> },
  ], [t]);

  const timelineColumns = useMemo<ColumnDef<SiteTimelineItem, unknown>[]>(() => [
    { accessorKey: 'created_at', header: t('sites.detail.col.time'), cell: ({ row }) => <span className="font-mono text-xs whitespace-nowrap text-ink-muted tnum">{formatDateTime(row.original.created_at, true)}</span> },
    {
      accessorKey: 'event_type', header: t('sites.detail.col.type'),
      cell: ({ row: { original: r } }) => {
        const ev = r.event_type;
        const evKey = ev ? TIMELINE_EVENT_KEY[ev] : undefined;
        const tone = ev === 'form_submitted' || ev === 'file_downloaded' ? 'risk' : ev === 'page_link_clicked' || ev === 'link_clicked' ? 'warning' : r.tracked ? 'brand' : 'neutral';
        return <Badge size="sm" tone={tone}>{evKey ? t(evKey) : ev || r.method || r.source}</Badge>;
      },
    },
    {
      accessorKey: 'email', header: t('sites.detail.col.visitorIp'),
      cell: ({ row: { original: r } }) => {
        const ip = formatClientIp(r.ip, r.xff);
        return (
          <div>
            <div className="flex items-center gap-1.5">
              <span className="font-mono text-xs text-ink">{r.email || t('sites.detail.anonymousVisitor')}</span>
              <Badge size="sm" tone={r.tracked ? 'brand' : 'neutral'}>{t(r.tracked ? 'sites.detail.badgeVictim' : 'sites.detail.badgeAnonymous')}</Badge>
            </div>
            <div className="font-mono text-[11px] text-ink-muted" title={ip.title}>{ip.display}</div>
          </div>
        );
      },
    },
    {
      accessorKey: 'path', header: t('sites.detail.col.pathStatus'),
      cell: ({ row: { original: r } }) => (
        <div className="flex items-center gap-2">
          <code className="max-w-[200px] truncate font-mono text-xs text-ink-secondary" title={r.path || '/'}>{r.path || '/'}</code>
          {r.status ? <Badge size="sm" tone={httpStatusTone(r.status)}>{r.status}</Badge> : null}
        </div>
      ),
    },
    {
      accessorKey: 'metadata_json', header: t('sites.detail.col.detail'), enableSorting: false,
      cell: ({ row }) => {
        const s = summarizeTimelineMetadata(row.original.metadata_json);
        return s ? <span className="inline-block max-w-[220px] truncate font-mono text-[11px] text-ink-secondary" title={row.original.metadata_json}>{s}</span> : <span className="text-xs text-ink-muted">—</span>;
      },
    },
    { accessorKey: 'user_agent', header: t('sites.detail.col.ua'), enableSorting: false, cell: ({ row }) => <span className="inline-block max-w-[180px] truncate text-xs text-ink-muted" title={row.original.user_agent}>{row.original.user_agent || '—'}</span> },
  ], [t]);

  const eventOptions = useMemo(() => Object.entries(TIMELINE_EVENT_KEY).map(([value, key]) => ({ value, label: t(key) })), [t]);
  const isTl = logMode === 'timeline';
  const hasTlFilter = Boolean(tlTarget || tlEvent || !showBehaviors);
  const hasRawFilter = Boolean(rawSearch.trim() || rawStatus || rawMethod);
  const resetTlFilters = () => { setTlTarget(''); setTlEvent(''); setShowBehaviors(true); setTlPage(1); };
  const resetRawFilters = () => { setRawSearch(''); setRawStatus(''); setRawMethod(''); setRawPage(1); };

  return (
    <DataSurface
      toolbar={
        <>
          <div className="flex flex-wrap items-center gap-2">
            <Segmented<'timeline' | 'raw'> size="sm" value={logMode} onChange={setLogMode} options={[{ value: 'timeline', label: t('sites.detail.view.timeline') }, { value: 'raw', label: t('sites.detail.view.rawLogs') }]} />
            {isTl ? (
              <>
                <Combobox size="sm" value={tlTarget} onValueChange={v => { setTlTarget(v); setTlPage(1); }} allowEmpty emptyLabel={t('sites.detail.allVisitors')} searchPlaceholder={t('sites.detail.searchVisitor')} className="w-52" options={(tlTargetsQuery.data?.targets ?? []).map(em => ({ value: em, label: em }))} />
                <Select size="sm" ariaLabel={t('sites.detail.allEvents')} value={tlEvent} onValueChange={v => { setTlEvent(v); setTlPage(1); }} allowEmpty emptyLabel={t('sites.detail.allEvents')} className="w-40" options={eventOptions} />
                <Switch checked={showBehaviors} onCheckedChange={v => { setShowBehaviors(v); setTlPage(1); }} label={<span className="text-xs">{t('sites.detail.includeBehaviors')}</span>} />
              </>
            ) : (
              <>
                <SearchInput value={rawSearch} onChange={v => { setRawSearch(v); setRawPage(1); }} placeholder={t('sites.searchPlaceholder')} className="w-48" />
                <Select size="sm" ariaLabel={t('sites.visitLogs.statusAll')} value={rawStatus} onValueChange={v => { setRawStatus(v); setRawPage(1); }} allowEmpty emptyLabel={t('sites.visitLogs.statusAll')} className="w-32" options={['2xx', '3xx', '4xx', '5xx'].map(v => ({ value: v, label: v }))} />
                <Select size="sm" ariaLabel={t('sites.visitLogs.methodAll')} value={rawMethod} onValueChange={v => { setRawMethod(v); setRawPage(1); }} allowEmpty emptyLabel={t('sites.visitLogs.methodAll')} className="w-28" options={['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS'].map(v => ({ value: v, label: v }))} />
              </>
            )}
          </div>
          <Button size="sm" variant="secondary" onClick={() => void (isTl ? downloadSiteTimelineCsv(siteId, tlTarget, tlEvent, excludeBehaviors) : downloadSiteVisitLogsCsv(siteId, { q: debouncedRawSearch, status: rawStatus, method: rawMethod })).catch(toastErr)}>
            <Download className="h-3.5 w-3.5" />{t(isTl ? 'sites.detail.exportTimelineCsv' : 'sites.visitLogs.exportCsv')}
          </Button>
        </>
      }
      footer={<Pagination page={isTl ? tlPage : rawPage} pageSize={isTl ? tlPageSize : rawPageSize} total={(isTl ? timelineQuery.data?.total : rawLogsQuery.data?.total) ?? 0} onPageChange={isTl ? setTlPage : setRawPage} onPageSizeChange={isTl ? setTlPageSize : setRawPageSize} />}
    >
      <SelectionBar count={isTl ? selectedTimelineKeys.length : selectedRawLogIds.length} onClear={() => (isTl ? setSelectedTimelineKeys([]) : setSelectedRawLogIds([]))}>
        <Button size="xs" variant="secondary" onClick={exportSelected}><Download className="h-3 w-3" />{t('common.exportSelectedCsv')}</Button>
      </SelectionBar>
      {isTl ? (
        <DataTable
          selectable selectedIds={selectedTimelineKeys} onSelectionChange={setSelectedTimelineKeys}
          data={timelineQuery.data?.data ?? []} rowKey={timelineRowKey}
          loading={timelineQuery.isLoading} fetching={timelineQuery.isFetching} error={timelineQuery.error}
          onRetry={() => void timelineQuery.refetch()}
          emptyState={
            hasTlFilter
              ? <EmptyState icon={<Activity className="h-5 w-5" />} title={t('common.noResults')} action={<Button size="xs" variant="secondary" onClick={resetTlFilters}>{t('common.resetFilters')}</Button>} className="py-10" />
              : <EmptyState icon={<Activity className="h-5 w-5" />} title={t('sites.detail.emptyTimeline')} className="py-10" />
          }
          columns={timelineColumns}
        />
      ) : (
        <DataTable
          selectable selectedIds={selectedRawLogIds} onSelectionChange={setSelectedRawLogIds}
          data={rawLogsQuery.data?.data ?? []} rowKey={r => r.id}
          loading={rawLogsQuery.isLoading} fetching={rawLogsQuery.isFetching} error={rawLogsQuery.error}
          onRetry={() => void rawLogsQuery.refetch()}
          emptyState={
            hasRawFilter
              ? <EmptyState icon={<Activity className="h-5 w-5" />} title={t('common.noResults')} action={<Button size="xs" variant="secondary" onClick={resetRawFilters}>{t('common.resetFilters')}</Button>} className="py-10" />
              : <EmptyState icon={<Activity className="h-5 w-5" />} title={t('sites.detail.emptyRawLogs')} className="py-10" />
          }
          columns={rawColumns}
        />
      )}
    </DataSurface>
  );
}
