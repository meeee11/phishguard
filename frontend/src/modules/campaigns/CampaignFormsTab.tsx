import { useEffect, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { Activity, ChevronRight, Download, Eye, EyeOff, FileText, Layers, ShieldCheck } from 'lucide-react';
import { campaignDownloads, getFormSubmissions, type FormSubmissionMode } from '@/api/campaigns';
import type { FormSubmissionPageSummary, FormSubmissionRow, FormSubmissionStep, TargetStats } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, CopyButton, DataSurface, DataTable, EmptyState, Pagination, SearchInput, Segmented, SelectionBar, Sheet, useConfirm } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { exportSelectedCsv } from '@/lib/csv';
import { formatDateTime } from '@/lib/format';
import { useTableState } from '@/lib/useTableState';
import { useExportAction } from './campaignHelpers';
import { CopyIconButton, MonoTimeCell, TargetCell } from './campaignUi';
import { isSensitiveFormField, parseRedactedPasswordLen } from './sensitiveFields';
import { SubmissionClientMeta } from './SubmissionClientMeta';

const MAX_INLINE_FIELDS = 4;
const COLLAPSED_INLINE_FIELDS = 3;
const EMPTY_SUBMISSIONS: FormSubmissionRow[] = [];
const submissionRowKey = (r: FormSubmissionRow) => r.event_id || `${r.target_id}-${String(r.submitted_at ?? '')}`;

export function CampaignFormsTab({ campaignId, onInspectTarget }: { campaignId: string; onInspectTarget?: (target: TargetStats) => void }) {
  const { t } = useT();
  const { confirm } = useConfirm();
  const exp = useExportAction();
  const [mode, setMode] = useState<FormSubmissionMode>('target');
  const [selectedPagePath, setSelectedPagePath] = useState('');
  const tbl = useTableState('campaign-forms', 20, { resetKey: `${mode}:${selectedPagePath}` });
  const [maskSensitive, setMaskSensitive] = useState(true);
  const [inspectForm, setInspectForm] = useState<FormSubmissionRow | null>(null);
  const [revealedKeys, setRevealedKeys] = useState<Set<string>>(() => new Set());

  useEffect(() => { setRevealedKeys(new Set()); }, [inspectForm]);

  const submissionsQuery = useQuery({
    queryKey: queryKeys.campaigns.submissions(campaignId, tbl.page, tbl.pageSize, tbl.debouncedSearch, mode, selectedPagePath),
    queryFn: () => getFormSubmissions(campaignId, tbl.page, tbl.pageSize, tbl.debouncedSearch, mode, selectedPagePath),
    enabled: Boolean(campaignId),
    placeholderData: prev => prev,
  });

  const pages = useMemo<FormSubmissionPageSummary[]>(() => submissionsQuery.data?.pages ?? [], [submissionsQuery.data?.pages]);
  const pageTitleByPath = useMemo(() => new Map(pages.filter(p => p.page_path && p.page_title).map(p => [p.page_path, p.page_title])), [pages]);
  const formFieldKeys = useMemo(() => submissionsQuery.data?.field_keys ?? [], [submissionsQuery.data?.field_keys]);
  const hasOverflow = formFieldKeys.length > MAX_INLINE_FIELDS;
  const visibleFieldKeys = useMemo(() => (hasOverflow ? formFieldKeys.slice(0, COLLAPSED_INLINE_FIELDS) : formFieldKeys), [formFieldKeys, hasOverflow]);
  const hiddenFieldKeys = useMemo(() => (hasOverflow ? formFieldKeys.slice(COLLAPSED_INLINE_FIELDS) : []), [formFieldKeys, hasOverflow]);
  const showPageColumn = mode === 'entry' || pages.length > 1;

  const confirmSensitiveExport = () =>
    confirm({ title: t('campaign.stats.sensitiveExportWarnTitle'), description: t('campaign.stats.sensitiveExportWarnDesc'), confirmLabel: t('campaign.detail.forms.exportCsv'), danger: true });

  const handleExportAll = async () => {
    if (exp.isExporting('forms')) return;
    if (await confirmSensitiveExport()) {
      void exp.runExport('forms', () => campaignDownloads.formSubmissionsCsv(campaignId, tbl.debouncedSearch, mode, selectedPagePath));
    }
  };

  const handleExportSelected = async () => {
    const rows = submissionsQuery.data?.submissions ?? [];
    if (!tbl.selectedIds.some(id => rows.some(s => submissionRowKey(s) === id)) || !(await confirmSensitiveExport())) return;
    exportSelectedCsv(
      tbl.selectedIds, rows, submissionRowKey, `campaign_${campaignId}_submissions_selected.csv`,
      [t('campaign.detail.stats.col.target'), t('audience.people.nameLabel'), ...(showPageColumn ? [t('campaign.detail.forms.colPage')] : []), t('campaign.detail.forms.ipLabel'), t('campaign.detail.forms.locationLabel'), t('campaign.detail.forms.uaLabel'), ...formFieldKeys, t('campaign.detail.stats.col.submittedAt')],
      s => [s.email, s.display_name || '', ...(showPageColumn ? [s.page_title && s.page_path ? `${s.page_title} (${s.page_path})` : s.page_path || (s.pages ?? []).join(', ')] : []), s.ip || '', s.location || '', s.user_agent || '', ...formFieldKeys.map(k => s.fields?.[k] ?? ''), formatDateTime(s.submitted_at, true)],
    );
  };

  const formatPageLabel = (path?: string, title?: string) => title || (path ? pageTitleByPath.get(path) : '') || path || t('campaign.detail.forms.defaultPage');

  const formColumns = useMemo<ColumnDef<FormSubmissionRow, unknown>[]>(() => {
    const cols: ColumnDef<FormSubmissionRow, unknown>[] = [
      { accessorKey: 'email', header: t('campaign.detail.stats.col.target'), cell: ({ row: { original: r } }) => <TargetCell email={r.email} sub={r.display_name || undefined} truncateEmail /> },
    ];
    if (showPageColumn) {
      cols.push({
        id: 'source_page', header: t('campaign.detail.forms.colPage'), enableSorting: false,
        cell: ({ row: { original: item } }) => {
          if (mode === 'entry') {
            const label = formatPageLabel(item.page_path, item.page_title);
            return (
              <div className="min-w-0">
                <Badge size="sm" tone="info" className="max-w-[180px] truncate">{label}</Badge>
                {item.page_path && item.page_path !== label && <div className="mt-0.5 truncate font-mono text-[10px] text-ink-muted">{item.page_path}</div>}
              </div>
            );
          }
          const rowPages = item.pages?.length ? item.pages : item.page_path ? [item.page_path] : [];
          const count = item.submission_count ?? item.steps?.length ?? 1;
          return (
            <div className="flex flex-wrap items-center gap-1">
              {rowPages.length > 0 ? rowPages.map(p => <Badge key={p} size="sm" tone="neutral" title={p}>{formatPageLabel(p)}</Badge>) : <span className="text-xs text-ink-muted">—</span>}
              {count > Math.max(1, rowPages.length) && <Badge size="sm" tone="warning" title={t('campaign.detail.forms.multiSubmitTip')}>×{count}</Badge>}
            </div>
          );
        },
      });
    }
    for (const fieldKey of visibleFieldKeys) {
      cols.push({
        id: `field_${fieldKey}`, header: fieldKey,
        cell: ({ row }) => {
          const val = row.original.fields?.[fieldKey] ?? '';
          const redactedLen = parseRedactedPasswordLen(val);
          if (redactedLen !== null) {
            return (
              <Badge size="sm" tone="success" title={t('campaign.privacy.redactedTooltip')}>
                <ShieldCheck className="h-3 w-3" />
                {t('campaign.privacy.redactedValue', { len: redactedLen })}
              </Badge>
            );
          }
          const masked = maskSensitive && isSensitiveFormField(fieldKey);
          return val ? <span className="inline-block max-w-[200px] truncate font-mono text-xs text-ink" title={masked ? undefined : val}>{masked ? '••••••••' : val}</span> : <span className="text-xs text-ink-muted">—</span>;
        },
      });
    }
    if (hiddenFieldKeys.length > 0) {
      cols.push({
        id: 'more_fields', header: t('campaign.detail.forms.colMoreFields'), enableSorting: false,
        cell: ({ row }) => {
          const n = hiddenFieldKeys.filter(k => Boolean(row.original.fields?.[k])).length;
          return n > 0 ? <Badge size="sm" tone="info">{t('campaign.detail.forms.moreFieldsCount', { count: n })}</Badge> : <span className="text-xs text-ink-muted">—</span>;
        },
      });
    }
    cols.push({
      accessorKey: 'submitted_at', header: t('campaign.detail.stats.col.submittedAt'),
      cell: ({ row }) => <div className="flex items-center justify-end gap-1.5"><MonoTimeCell value={row.original.submitted_at} withSeconds /><ChevronRight className="h-3.5 w-3.5 shrink-0 text-ink-muted/70" /></div>,
    });
    return cols;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [showPageColumn, mode, visibleFieldKeys, hiddenFieldKeys, maskSensitive, pageTitleByPath, t]);

  const inspectSteps = useMemo<FormSubmissionStep[]>(() => {
    if (!inspectForm) return [];
    if (inspectForm.steps?.length) return inspectForm.steps;
    return [{ event_id: inspectForm.event_id || 'single', page_path: inspectForm.page_path, page_title: inspectForm.page_title, submitted_at: inspectForm.submitted_at, ip: inspectForm.ip, country: inspectForm.country, province: inspectForm.province, city: inspectForm.city, district: inspectForm.district, isp: inspectForm.isp, location: inspectForm.location, user_agent: inspectForm.user_agent, fields: inspectForm.fields ?? {} }];
  }, [inspectForm]);

  const toggleFieldReveal = (key: string) => setRevealedKeys(prev => { const next = new Set(prev); if (next.has(key)) next.delete(key); else next.add(key); return next; });
  const totalAcrossPages = useMemo(() => pages.reduce((sum, p) => sum + p.submissions, 0), [pages]);
  const rows = submissionsQuery.data?.submissions ?? EMPTY_SUBMISSIONS;
  const hasFilter = Boolean(tbl.search.trim() || selectedPagePath);
  const filteredEmpty = hasFilter && !submissionsQuery.isLoading && rows.length === 0;
  const resetFilters = () => { tbl.setSearch(''); setSelectedPagePath(''); tbl.setPage(1); };
  const pillCls = (active: boolean) => cn('inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-medium transition-colors', active ? 'border-brand-border bg-brand-soft text-brand-ink' : 'border-border bg-surface text-ink-secondary hover:border-border-strong hover:text-ink');

  return (
    <>
      <DataSurface
        toolbar={
          <>
            <div className="flex w-full min-w-0 max-w-full flex-wrap items-center gap-2.5 sm:w-auto">
              <Segmented size="sm" value={mode} onChange={v => { setMode(v); tbl.setPage(1); }} options={[{ value: 'target', label: t('campaign.detail.forms.modeTarget') }, { value: 'entry', label: t('campaign.detail.forms.modeEntry') }]} />
              <Badge size="sm" tone="neutral">{t('campaign.detail.forms.countBadge', { count: submissionsQuery.data?.total ?? 0 })}</Badge>
              <SearchInput value={tbl.search} onChange={tbl.setSearchReset} placeholder={t('campaign.detail.forms.searchPlaceholder')} className="w-full sm:w-56" />
              {hasFilter && !filteredEmpty && <Button size="sm" variant="ghost" onClick={resetFilters}>{t('common.resetFilters')}</Button>}
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Button size="sm" variant={maskSensitive ? 'secondary' : 'soft'} aria-pressed={!maskSensitive} onClick={() => setMaskSensitive(m => !m)}>
                {maskSensitive ? <Eye className="h-3.5 w-3.5" /> : <EyeOff className="h-3.5 w-3.5" />}
                {t(maskSensitive ? 'campaign.detail.forms.revealSensitive' : 'campaign.detail.forms.maskSensitive')}
              </Button>
              <Button size="sm" variant="secondary" loading={exp.isExporting('forms')} onClick={() => void handleExportAll()}>
                {!exp.isExporting('forms') && <Download className="h-3.5 w-3.5" />}
                {t('campaign.detail.forms.exportCsv')}
              </Button>
            </div>
          </>
        }
        footer={<Pagination page={tbl.page} pageSize={tbl.pageSize} total={submissionsQuery.data?.total ?? 0} onPageChange={tbl.setPage} onPageSizeChange={tbl.setPageSize} />}
      >
        {pages.length > 1 && (
          <div className="flex flex-wrap items-center gap-1.5 border-b border-border bg-surface-muted/20 px-4 py-2.5">
            <span className="mr-1 inline-flex items-center gap-1 text-[11px] font-medium text-ink-muted"><Layers className="h-3.5 w-3.5" />{t('campaign.detail.forms.pageFilterLabel')}</span>
            <button type="button" aria-pressed={selectedPagePath === ''} onClick={() => { setSelectedPagePath(''); tbl.setPage(1); }} className={pillCls(selectedPagePath === '')}>
              <span>{t('campaign.detail.forms.allPages')}</span>
              {mode === 'entry' && <span className="font-mono text-[11px] opacity-80 tnum">{totalAcrossPages}</span>}
            </button>
            {pages.map(p => (
              <button key={p.page_path} type="button" aria-pressed={selectedPagePath === p.page_path} onClick={() => { setSelectedPagePath(p.page_path); tbl.setPage(1); }} className={pillCls(selectedPagePath === p.page_path)}>
                <span className="max-w-[180px] truncate">{p.page_title || p.page_path}</span>
                {p.page_title && <span className="hidden font-mono text-[10px] opacity-70 sm:inline">{p.page_path}</span>}
                <span className="rounded-full bg-surface-muted/80 px-1.5 py-0.5 font-mono text-[10px] leading-none tnum">{mode === 'entry' ? p.submissions : p.targets}</span>
              </button>
            ))}
          </div>
        )}
        <SelectionBar count={tbl.selectedIds.length} onClear={() => tbl.setSelectedIds([])}>
          <Button size="xs" variant="secondary" onClick={() => void handleExportSelected()}><Download className="h-3 w-3" />{t('common.exportSelectedCsv')}</Button>
        </SelectionBar>
        <DataTable
          selectable selectedIds={tbl.selectedIds} onSelectionChange={tbl.setSelectedIds}
          data={rows} rowKey={submissionRowKey}
          loading={submissionsQuery.isLoading} fetching={submissionsQuery.isFetching} error={submissionsQuery.error} onRetry={() => void submissionsQuery.refetch()}
          onRowClick={setInspectForm}
          emptyState={
            <EmptyState
              title={t(tbl.debouncedSearch || selectedPagePath ? 'campaign.detail.forms.emptyMatch' : 'campaign.detail.forms.empty')}
              action={hasFilter ? <Button size="sm" variant="secondary" onClick={resetFilters}>{t('common.resetFilters')}</Button> : undefined}
              className="py-10"
            />
          }
          columns={formColumns}
        />
      </DataSurface>

      <Sheet
        open={inspectForm !== null}
        onOpenChange={open => { if (!open) setInspectForm(null); }}
        title={t('campaign.detail.forms.detailTitle')}
        description={inspectForm ? `${inspectForm.email}${inspectForm.display_name ? ` · ${inspectForm.display_name}` : ''}` : undefined}
      >
        {inspectForm && (
          <div className="space-y-4 text-xs">
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface-muted/35 px-3.5 py-2.5">
              <div className="flex flex-wrap items-center gap-2">
                <Badge size="sm" tone="info">{t('campaign.detail.forms.submitCount', { count: inspectSteps.length })}</Badge>
                <span className="font-mono text-[11px] text-ink-muted tnum">{formatDateTime(inspectForm.submitted_at, true)}</span>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                {onInspectTarget && (
                  <Button
                    size="xs"
                    variant="secondary"
                    onClick={() => {
                      const row = inspectForm;
                      setInspectForm(null);
                      onInspectTarget({
                        target_id: row.target_id,
                        email: row.email,
                        display_name: row.display_name,
                        company: '',
                        department: '',
                        email_sent: 1,
                        email_opened: 0,
                        link_clicked: 0,
                        qr_scanned: 0,
                        fields_touched: 0,
                        dwell_ms: 0,
                        page_link_clicked: 0,
                        file_downloaded: 0,
                        form_submitted: row.submission_count ?? inspectSteps.length,
                        opened_at: null,
                        clicked_at: null,
                        downloaded_at: null,
                        submitted_at: null,
                      });
                    }}
                  >
                    <Activity className="h-3 w-3" />
                    {t('campaign.detail.timeline.inspectBtn')}
                  </Button>
                )}
                <Button size="xs" variant="ghost" onClick={() => setMaskSensitive(m => !m)}>
                  {maskSensitive ? <Eye className="h-3 w-3" /> : <EyeOff className="h-3 w-3" />}
                  {t(maskSensitive ? 'campaign.detail.forms.revealSensitive' : 'campaign.detail.forms.maskSensitive')}
                </Button>
              </div>
            </div>
            <div className="space-y-3">
              {inspectSteps.map((step, idx) => {
                const stepId = step.event_id || `step-${idx}`;
                const entries = Object.entries(step.fields ?? {});
                const pageTitle = formatPageLabel(step.page_path, step.page_title);
                const copyPayload = Object.fromEntries(
                  entries.map(([k, v]) => {
                    const cellKey = `${stepId}:${k}`;
                    const redactedLen = parseRedactedPasswordLen(v);
                    const sensitive = isSensitiveFormField(k);
                    const revealed = redactedLen !== null || !maskSensitive || !sensitive || revealedKeys.has(cellKey);
                    return [k, v ? (revealed ? v : '••••••••') : ''];
                  }),
                );
                const stepJsonText = entries.length > 0 ? JSON.stringify(copyPayload, null, 2) : '';
                return (
                  <div key={stepId} className="overflow-hidden rounded-xl border border-border bg-surface">
                    <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-surface-muted/35 px-3.5 py-2">
                      <div className="flex min-w-0 items-center gap-2">
                        <span className="inline-flex h-5 min-w-5 items-center justify-center rounded-full bg-brand-soft px-1.5 font-mono text-[10px] font-semibold text-brand-ink tnum">#{idx + 1}</span>
                        <FileText className="h-3.5 w-3.5 shrink-0 text-ink-muted" />
                        <span className="truncate font-medium text-ink">{pageTitle}</span>
                        {step.page_path && step.page_path !== pageTitle && <span className="truncate font-mono text-[10px] text-ink-muted">{step.page_path}</span>}
                      </div>
                      <div className="flex shrink-0 items-center gap-1.5">
                        {stepJsonText && <CopyButton text={stepJsonText} label={t('common.copyJson')} size="xs" variant="ghost" />}
                        <span className="font-mono text-[11px] whitespace-nowrap text-ink-muted tnum">{formatDateTime(step.submitted_at, true)}</span>
                      </div>
                    </div>
                    <SubmissionClientMeta meta={step} onNavigateSettings={() => setInspectForm(null)} />
                    <div className="divide-y divide-border">
                      {entries.length === 0 ? <EmptyState title={t('common.empty')} className="py-6" /> : entries.map(([k, v]) => {
                        const cellKey = `${stepId}:${k}`;
                        const redactedLen = parseRedactedPasswordLen(v);
                        const sensitive = isSensitiveFormField(k);
                        const revealed = redactedLen !== null || !maskSensitive || !sensitive || revealedKeys.has(cellKey);
                        const toggleLabel = t(revealed ? 'campaign.detail.forms.maskOne' : 'campaign.detail.forms.revealOne');
                        return (
                          <div key={k} className="flex items-start justify-between gap-3 px-3.5 py-2.5">
                            <div className="min-w-0 flex-1">
                              <div className="font-mono text-[11px] font-medium text-ink-muted">{k}</div>
                              {redactedLen !== null ? (
                                <div className="mt-1">
                                  <Badge size="sm" tone="success" title={t('campaign.privacy.redactedTooltip')}>
                                    <ShieldCheck className="h-3 w-3" />
                                    {t('campaign.privacy.redactedValue', { len: redactedLen })}
                                  </Badge>
                                </div>
                              ) : (
                                <div className="mt-0.5 font-mono text-xs break-all text-ink">{v ? (revealed ? v : '••••••••') : '—'}</div>
                              )}
                            </div>
                            <div className="flex shrink-0 items-center gap-0.5">
                              {redactedLen === null && v && sensitive && maskSensitive && (
                                <Button size="iconSm" variant="ghost" title={toggleLabel} aria-label={toggleLabel} onClick={() => toggleFieldReveal(cellKey)}>
                                  {revealed ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                                </Button>
                              )}
                              {redactedLen === null && v && revealed && <CopyIconButton value={v} />}
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  </div>
                );
              })}
            </div>
          </div>
        )}
      </Sheet>
    </>
  );
}
