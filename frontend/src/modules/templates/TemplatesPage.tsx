import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef, SortingState } from '@/design-system';
import {
  BookOpen, Columns2, Copy, Download, Eye, EyeOff, FileJson, FileText, LayoutGrid,
  Link2, Mail, Maximize2, Monitor, Moon, MoreHorizontal, PackagePlus, PanelRightClose,
  PanelRightOpen, Paperclip, Pencil, Plus, QrCode, Smartphone, Sun, Tag, Trash2, Upload,
} from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import {
  batchDeleteEmailTemplates, cloneEmailTemplate, deleteEmailTemplate,
  exportEmailTemplate, importEmailTemplates, listEmailTemplates, updateEmailTemplate,
} from '@/api/content';
import type { EmailTemplate, PaginatedResponse } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import {
  ActionMenu, Badge, Button, DataSurface, DataTable, EmptyState, LoadNotice, Modal, PageContainer, PageHeader,
  Pagination, PrivacyToggle, SearchInput, Segmented, SelectionBar, Skeleton, Spinner, Switch, useConfirm,
} from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { exportSelectedCsv } from '@/lib/csv';
import { formatDateTime } from '@/lib/format';
import { downloadJsonFile, readJsonFile } from '@/lib/jsonFile';
import { useBatchAction } from '@/lib/useBatchAction';
import { useSplitGalleryView, type SplitGalleryViewMode } from '@/lib/useLocalStorageState';
import { usePageSize } from '@/lib/usePageSize';
import { useDebouncedUrlSearch, useUrlPageParam, useUrlSearchParam } from '@/lib/useUrlSearchState';
import type { EmailBlueprint } from './TemplateBlueprintsModal';
import { TemplateGalleryGrid } from './TemplateGalleryGrid';
import { TemplatePreviewFrame } from './TemplatePreviewFrame';
import { extractTemplateFeatures, renderTemplatePreviewHtml, substituteTemplatePreviewText, useSampleQrDataUrl } from './templatePreviewUtils';

const TemplateBlueprintsModal = lazy(() => import('./TemplateBlueprintsModal').then(m => ({ default: m.TemplateBlueprintsModal })));
const TemplateEditorSheet = lazy(() => import('./TemplateEditorSheet').then(m => ({ default: m.TemplateEditorSheet })));
const TemplateGuideModal = lazy(() => import('./TemplateGuideModal').then(m => ({ default: m.TemplateGuideModal })));
const KitEditorModal = lazy(() => import('@/modules/kits/KitEditorModal').then(m => ({ default: m.KitEditorModal })));

const VIEW_STORAGE_KEY = 'pg:templates:view';
const PREVIEW_OPEN_STORAGE_KEY = 'pg:templates:preview-open';

export function TemplatesPage() {
  const { t } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const importInputRef = useRef<HTMLInputElement | null>(null);

  const [searchParams, setSearchParams] = useSearchParams();
  const [page, setPage] = useUrlPageParam();
  const [pageSize, setPageSize] = usePageSize('templates', 20);
  const [search, setSearch, debouncedSearch, commitSearch] = useDebouncedUrlSearch('q', 250);
  const [hideSubjects, setHideSubjects] = useState(false);
  const { viewMode, setViewMode, previewOpen, setPreviewOpen } = useSplitGalleryView(VIEW_STORAGE_KEY, PREVIEW_OPEN_STORAGE_KEY);
  const [statusFilter, setStatusFilter] = useUrlSearchParam('status', '');
  const [sorting, setSorting] = useState<SortingState>([]);
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [activePreviewId, setActivePreviewId] = useState<string | null>(null);

  const [sheetOpen, setSheetOpen] = useState(false);
  const [editing, setEditing] = useState<EmailTemplate | null>(null);
  const [seedBlueprint, setSeedBlueprint] = useState<{ blueprint: EmailBlueprint; title: string } | null>(null);
  const [blueprintsOpen, setBlueprintsOpen] = useState(false);
  const [guideOpen, setGuideOpen] = useState(false);
  const [saveKitTarget, setSaveKitTarget] = useState<EmailTemplate | null>(null);
  const [previewTarget, setPreviewTarget] = useState<EmailTemplate | null>(null);
  const [previewViewport, setPreviewViewport] = useState<'desktop' | 'mobile'>('desktop');
  const [darkPreview, setDarkPreview] = useState(false);

  const openEditor = useCallback((tpl: EmailTemplate | null, seed: { blueprint: EmailBlueprint; title: string } | null = null) => {
    setEditing(tpl); setSeedBlueprint(seed); setSheetOpen(true);
  }, []);
  const invalidateTemplates = useCallback(() => { void qc.invalidateQueries({ queryKey: queryKeys.templates.all }); }, [qc]);

  const batchDelete = useBatchAction({
    execute: batchDeleteEmailTemplates,
    onDone: () => { setSelectedIds([]); invalidateTemplates(); },
  });

  useEffect(() => { setSelectedIds(prev => (prev.length === 0 ? prev : [])); }, [page, pageSize, debouncedSearch, statusFilter, sorting]);
  useEffect(() => {
    if (searchParams.get('new') === '1') {
      openEditor(null);
      const next = new URLSearchParams(searchParams);
      next.delete('new');
      setSearchParams(next, { replace: true });
    }
  }, [searchParams, setSearchParams, openEditor]);

  const activeSort = sorting[0];
  const listQuery = useQuery({
    queryKey: queryKeys.templates.list(page, pageSize, debouncedSearch, statusFilter, activeSort?.id, activeSort?.desc),
    queryFn: () => listEmailTemplates(page, pageSize, {
      q: debouncedSearch, status: statusFilter, sortBy: activeSort?.id,
      sortDir: activeSort ? (activeSort.desc ? 'desc' : 'asc') : '',
    }),
    placeholderData: prev => prev,
  });

  const rows = useMemo(() => listQuery.data?.data ?? [], [listQuery.data?.data]);
  const activePreview = useMemo(() => {
    if (rows.length === 0) return null;
    if (activePreviewId) {
      const found = rows.find(r => r.id === activePreviewId);
      if (found) return found;
    }
    return rows[0] ?? null;
  }, [rows, activePreviewId]);

  const showSidePreview = viewMode === 'split' && previewOpen && rows.length > 0 && activePreview !== null;
  const qrSource = previewTarget ?? (showSidePreview ? activePreview : null);
  const sampleQrDataUrl = useSampleQrDataUrl(Boolean(qrSource?.html_body?.includes('{{.QRCode')));

  const toggleStatusMutation = useMutation({
    mutationFn: (tpl: EmailTemplate) => updateEmailTemplate(tpl.id, { status: tpl.status === 'active' ? 'draft' : 'active' }),
    onMutate: async tpl => {
      await qc.cancelQueries({ queryKey: queryKeys.templates.all });
      const prevLists = qc.getQueriesData<PaginatedResponse<EmailTemplate>>({ queryKey: queryKeys.templates.all });
      const nextStatus = tpl.status === 'active' ? 'draft' : 'active';
      qc.setQueriesData<PaginatedResponse<EmailTemplate>>({ queryKey: queryKeys.templates.all }, old =>
        old && Array.isArray(old.data)
          ? { ...old, data: old.data.map(item => (item.id === tpl.id ? { ...item, status: nextStatus } : item)) }
          : old,
      );
      return { prevLists };
    },
    onError: (err, _tpl, ctx) => {
      for (const [key, data] of ctx?.prevLists ?? []) qc.setQueryData(key, data);
      toast.error(getErrorMessage(err));
    },
    onSettled: invalidateTemplates,
  });

  const cloneMutation = useMutation({
    mutationFn: (id: string) => cloneEmailTemplate(id),
    onSuccess: cloned => { toast.success(t('templates.cloned', { name: cloned.name })); invalidateTemplates(); },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const importMutation = useMutation({
    mutationFn: async (file: File) => importEmailTemplates(await readJsonFile(file)),
    onSuccess: res => { toast.success(t('templates.imported', { count: res.count })); invalidateTemplates(); },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const handleExportJson = useCallback(async (tpl: EmailTemplate) => {
    try {
      const data = await exportEmailTemplate(tpl.id);
      downloadJsonFile(data, `${tpl.name.replace(/[^\p{L}\p{N}_-]+/gu, '_') || 'template'}.json`);
    } catch (err) { toast.error(getErrorMessage(err)); }
  }, []);

  const statusLabel = useCallback((raw?: string) =>
    raw === 'active' ? t('templates.status.active') : raw === 'archived' ? t('templates.status.archived') : t('templates.status.draft'),
  [t]);

  const handleDelete = useCallback(async (tpl: EmailTemplate) => {
    if (!(await confirm({ title: t('common.confirmDeleteTitle'), description: t('templates.deleteConfirm', { name: tpl.name }), danger: true }))) return;
    try {
      await deleteEmailTemplate(tpl.id);
      toast.success(t('common.deleted'));
      invalidateTemplates();
    } catch (err) { toast.error(getErrorMessage(err)); }
  }, [confirm, t, invalidateTemplates]);

  const { mutate: toggleStatusMutate } = toggleStatusMutation;
  const { mutate: cloneTemplateMutate } = cloneMutation;
  const handleToggleStatus = useCallback((tpl: EmailTemplate) => toggleStatusMutate(tpl), [toggleStatusMutate]);
  const handleEditTemplate = useCallback((tpl: EmailTemplate) => openEditor(tpl), [openEditor]);
  const handleCloneTemplate = useCallback((id: string) => cloneTemplateMutate(id), [cloneTemplateMutate]);
  const handleExportTemplate = useCallback((tpl: EmailTemplate) => { void handleExportJson(tpl); }, [handleExportJson]);
  const handleDeleteTemplate = useCallback((tpl: EmailTemplate) => { void handleDelete(tpl); }, [handleDelete]);

  const columns = useMemo<ColumnDef<EmailTemplate, unknown>[]>(
    () => [
      {
        accessorKey: 'name',
        header: t(hideSubjects ? 'templates.name' : 'templates.col.nameSubject'),
        cell: ({ row: { original: r } }) => {
          const isActive = showSidePreview && activePreview?.id === r.id;
          return (
            <div className={cn('min-w-0 max-w-[clamp(9rem,100cqw-10rem,22rem)] space-y-1 transition-colors', isActive && 'border-l-2 border-brand pl-2.5')}>
              <div className="truncate font-medium text-ink" title={r.name}>
                <span className={cn(isActive && 'text-brand-ink')}>{r.name}</span>
              </div>
              {hideSubjects ? (
                <div className="flex items-center gap-1.5 text-xs text-ink-muted">
                  <EyeOff className="size-3.5 shrink-0" aria-hidden />{t('templates.subjectHidden')}
                </div>
              ) : (
                <div className="truncate text-xs text-ink-secondary" title={r.subject}>{r.subject || '—'}</div>
              )}
            </div>
          );
        },
      },
      {
        id: 'features',
        header: t('templates.col.features'),
        enableSorting: false,
        cell: ({ row: { original: r } }) => {
          const f = extractTemplateFeatures(r);
          const hasAny = f.hasQr || f.hasLink || f.labelCount > 0 || f.attachCount > 0 || f.hasPlainText;
          if (!hasAny) return <span className="text-xs text-ink-muted">{t('templates.feat.none')}</span>;
          return (
            <div className="flex flex-wrap items-center gap-1">
              {f.hasQr && <Badge size="sm" tone="brand" className="gap-0.5"><QrCode className="size-2.5" aria-hidden />{t('templates.feat.qr')}</Badge>}
              {f.hasLink && <Badge size="sm" tone="info" className="gap-0.5"><Link2 className="size-2.5" aria-hidden />{t('templates.feat.link')}</Badge>}
              {f.labelCount > 0 && <Badge size="sm" tone="neutral" className="gap-0.5"><Tag className="size-2.5" aria-hidden />{t('templates.feat.multiLink', { count: f.labelCount })}</Badge>}
              {f.attachCount > 0 && <Badge size="sm" tone="warning" className="gap-0.5"><Paperclip className="size-2.5" aria-hidden />{t('templates.feat.attachments', { count: f.attachCount })}</Badge>}
              {!showSidePreview && f.hasPlainText && <Badge size="sm" tone="neutral">{t('templates.feat.plainText')}</Badge>}
            </div>
          );
        },
      },
      ...(!showSidePreview
        ? [{
            accessorKey: 'usage_count',
            header: t('templates.col.usage'),
            enableSorting: false,
            cell: ({ row: { original: r } }: { row: { original: EmailTemplate } }) => {
              const count = r.usage_count ?? 0;
              return count > 0 ? (
                <Badge size="sm" tone="brand" className="tnum">{t('templates.usageCount', { count })}</Badge>
              ) : (
                <span className="text-xs text-ink-muted">{t('templates.usageNone')}</span>
              );
            },
          } satisfies ColumnDef<EmailTemplate, unknown>]
        : []),
      {
        accessorKey: 'status',
        header: t('templates.col.status'),
        cell: ({ row: { original: r } }) => (
          <div className="flex items-center gap-2" onClick={e => e.stopPropagation()}>
            <Switch
              checked={r.status === 'active'}
              disabled={toggleStatusMutation.isPending && toggleStatusMutation.variables?.id === r.id}
              aria-label={`${r.name} · ${t('templates.col.status')}`}
              onCheckedChange={() => toggleStatusMutation.mutate(r)}
            />
            <Badge size="sm" tone={r.status === 'active' ? 'success' : r.status === 'archived' ? 'neutral' : 'warning'}>{statusLabel(r.status)}</Badge>
          </div>
        ),
      },
      ...(!showSidePreview
        ? [{
            accessorKey: 'updated_at',
            header: t('common.updatedAt'),
            cell: ({ row }: { row: { original: EmailTemplate } }) => (
              <span className="font-mono text-xs whitespace-nowrap text-ink-muted tnum">{formatDateTime(row.original.updated_at)}</span>
            ),
          } satisfies ColumnDef<EmailTemplate, unknown>]
        : []),
      {
        id: 'actions',
        header: t('common.actions'),
        enableSorting: false,
        cell: ({ row: { original: r } }) => (
          <div role="group" aria-label={r.name} className="flex items-center justify-end gap-1" onClick={e => e.stopPropagation()}>
            <Button size="iconSm" variant="ghost" onClick={() => setPreviewTarget(r)} title={t('common.preview')} aria-label={t('common.preview')}>
              <Eye className="h-3.5 w-3.5" />
            </Button>
            <Button size="iconSm" variant="ghost" onClick={() => openEditor(r)} title={t('common.edit')} aria-label={t('common.edit')}>
              <Pencil className="h-3.5 w-3.5" />
            </Button>
            <ActionMenu
              items={[
                { label: t('templates.clone'), icon: <Copy className="size-3.5" />, onSelect: () => cloneMutation.mutate(r.id) },
                { label: t('kits.saveToHub'), icon: <PackagePlus className="size-3.5" />, onSelect: () => setSaveKitTarget(r) },
                { label: t('templates.exportJson'), icon: <FileJson className="size-3.5" />, onSelect: () => void handleExportJson(r) },
                { label: t('common.delete'), icon: <Trash2 className="size-3.5" />, tone: 'danger', separatorBefore: true, onSelect: () => void handleDelete(r) },
              ]}
            />
          </div>
        ),
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [t, hideSubjects, showSidePreview, activePreview?.id, toggleStatusMutation.isPending, toggleStatusMutation.variables?.id],
  );

  const sidePreviewHtml = useMemo(
    () => (activePreview
      ? renderTemplatePreviewHtml(
          activePreview.html_body ?? '',
          true,
          activePreview.text_body ?? '',
          t('templates.previewEmpty'),
          { sampleQrDataUrl, fallbackCampaign: activePreview.name, darkMode: darkPreview },
        )
      : ''),
    [activePreview, sampleQrDataUrl, darkPreview, t],
  );

  const statusTabs = [
    { value: '', label: t('common.all') },
    { value: 'active', label: t('templates.status.active') },
    { value: 'draft', label: t('templates.status.draft') },
    { value: 'archived', label: t('templates.status.archived') },
  ];

  const isPristineEmpty = !listQuery.isLoading && !listQuery.error && (listQuery.data?.total ?? 0) === 0 && !search.trim() && !statusFilter;

  return (
    <PageContainer>
      <PageHeader
        layout="responsive"
        title={t('templates.title')}
        description={<span aria-live="polite">{t(hideSubjects ? 'templates.subtitle' : 'templates.subjectsVisible')}</span>}
        badge={<PrivacyToggle label={t('templates.hideSubject')} pressed={hideSubjects} onChange={setHideSubjects} />}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <input ref={importInputRef} type="file" accept="application/json,.json" className="hidden" onChange={e => { const f = e.target.files?.[0]; if (f) importMutation.mutate(f); e.target.value = ''; }} />
            <Button variant="secondary" size="sm" onClick={() => setBlueprintsOpen(true)}>
              <FileText className="h-3.5 w-3.5" />{t('templates.libraryButton')}
            </Button>
            <Button variant="primary" size="sm" onClick={() => openEditor(null)}>
              <Plus className="h-3.5 w-3.5" />{t('templates.new')}
            </Button>
            <ActionMenu
              trigger={
                <Button variant="secondary" size="icon" title={t('common.more')} aria-label={t('common.more')} loading={importMutation.isPending}>
                  {!importMutation.isPending && <MoreHorizontal className="h-4 w-4" />}
                </Button>
              }
              items={[
                { label: t('templates.importJson'), icon: <Upload className="size-3.5" />, onSelect: () => importInputRef.current?.click() },
                { label: t('templates.guide.btn'), icon: <BookOpen className="size-3.5" />, onSelect: () => setGuideOpen(true) },
              ]}
            />
          </div>
        }
      />

      <div className={cn('grid gap-5', showSidePreview && '@5xl/page:grid-cols-[minmax(0,1.15fr)_minmax(380px,0.85fr)] @5xl/page:items-start')}>
        <DataSurface
          className="border-border-strong/75"
          footer={listQuery.data && listQuery.data.total > 0 && <Pagination page={page} pageSize={pageSize} total={listQuery.data.total} onPageChange={setPage} onPageSizeChange={setPageSize} />}
        >
          {!isPristineEmpty && (
            <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-border/80 bg-surface px-4">
              <div className="-mb-px flex flex-wrap items-center gap-5" role="radiogroup" aria-label={t('templates.col.status')}>
                {statusTabs.map((tab, idx) => {
                  const active = statusFilter === tab.value;
                  return (
                    <button
                      key={tab.value || 'all'}
                      type="button"
                      role="radio"
                      aria-checked={active}
                      tabIndex={active ? 0 : -1}
                      onClick={() => { setStatusFilter(tab.value); setPage(1); }}
                      onKeyDown={e => {
                        const nextIdx =
                          e.key === 'ArrowRight' || e.key === 'ArrowDown' ? (idx + 1) % statusTabs.length
                          : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? (idx - 1 + statusTabs.length) % statusTabs.length
                          : e.key === 'Home' ? 0
                          : e.key === 'End' ? statusTabs.length - 1 : null;
                        if (nextIdx === null) return;
                        e.preventDefault();
                        setStatusFilter(statusTabs[nextIdx]!.value);
                        setPage(1);
                        e.currentTarget.parentElement?.querySelectorAll<HTMLButtonElement>('[role="radio"]')?.[nextIdx]?.focus();
                      }}
                      className={cn(
                        'relative inline-flex items-center gap-1.5 border-b-2 py-3 text-[13px] whitespace-nowrap transition-colors focus-visible:outline-none',
                        active ? 'border-brand font-semibold text-ink' : 'border-transparent font-medium text-ink-secondary hover:text-ink',
                      )}
                    >
                      <span>{tab.label}</span>
                    </button>
                  );
                })}
              </div>

              <div className="flex w-full flex-wrap items-center gap-2 py-2 sm:w-auto">
                <SearchInput value={search} onChange={setSearch} placeholder={t('templates.searchPlaceholder')} className="w-full sm:w-52" />
                <Segmented<SplitGalleryViewMode>
                  ariaLabel={t('templates.viewMode')}
                  size="sm"
                  value={viewMode}
                  onChange={setViewMode}
                  options={[
                    { value: 'split', label: <span className="inline-flex items-center gap-1"><Columns2 className="size-3.5" />{t('templates.view.split')}</span> },
                    { value: 'gallery', label: <span className="inline-flex items-center gap-1"><LayoutGrid className="size-3.5" />{t('templates.view.gallery')}</span> },
                  ]}
                />
                {viewMode === 'split' && !previewOpen && rows.length > 0 && (
                  <Button size="sm" variant="secondary" onClick={() => setPreviewOpen(true)}>
                    <PanelRightOpen className="size-3.5" />{t('templates.showPreview')}
                  </Button>
                )}
              </div>
            </div>
          )}

          <SelectionBar count={selectedIds.length} onClear={() => setSelectedIds([])}>
            <Button
              size="xs"
              variant="secondary"
              onClick={() => exportSelectedCsv(
                selectedIds, rows, r => r.id, 'templates_selected.csv',
                [t('common.name'), t('templates.subject'), t('common.status'), t('common.updatedAt')],
                r => [r.name, r.subject, statusLabel(r.status), formatDateTime(r.updated_at)],
              )}
            >
              <Download className="h-3 w-3" />{t('common.exportSelectedCsv')}
            </Button>
            <Button
              size="xs"
              variant="dangerOutline"
              loading={batchDelete.pending}
              onClick={() =>
                void confirm({
                  title: t('common.batchDeleteConfirmTitle', { count: selectedIds.length }),
                  description: t('common.batchDeleteConfirmDesc'),
                  confirmLabel: t('common.delete'),
                  danger: true,
                }).then(ok => (ok ? batchDelete.run(selectedIds) : undefined))
              }
            >
              <Trash2 className="h-3 w-3" />{t('common.batchDelete')}
            </Button>
          </SelectionBar>

          {viewMode === 'gallery' ? (
            listQuery.isLoading ? (
              <div className="grid gap-4 p-4 @xl/page:grid-cols-2 @5xl/page:grid-cols-3">
                {Array.from({ length: 6 }, (_, i) => <Skeleton key={i} className="h-64 w-full rounded-xl" />)}
              </div>
            ) : listQuery.error && rows.length === 0 ? (
              <div className="p-4">
                <LoadNotice label={t('templates.title')} stale={false} onRetry={() => void listQuery.refetch()} />
              </div>
            ) : rows.length === 0 ? (
              <div className="py-10">
                {search.trim() || statusFilter ? (
                  <EmptyState icon={<Mail className="h-5 w-5" />} title={t('common.noResults')} action={<Button variant="secondary" size="sm" onClick={() => { commitSearch(''); setStatusFilter(''); }}>{t('common.resetFilters')}</Button>} />
                ) : (
                  <EmptyState icon={<Mail className="h-5 w-5" />} title={t('templates.empty')} description={t('templates.emptyDesc')} />
                )}
              </div>
            ) : (
              <>
                {listQuery.error && (
                  <div className="px-4 pt-4">
                    <LoadNotice label={t('templates.title')} stale onRetry={() => void listQuery.refetch()} />
                  </div>
                )}
                <TemplateGalleryGrid
                  items={rows}
                  selectedIds={selectedIds}
                  hideSubjects={hideSubjects}
                  togglingId={toggleStatusMutation.isPending ? toggleStatusMutation.variables?.id : undefined}
                  statusLabel={statusLabel}
                  onSelectionChange={setSelectedIds}
                  onToggleStatus={handleToggleStatus}
                  onPreview={setPreviewTarget}
                  onEdit={handleEditTemplate}
                  onClone={handleCloneTemplate}
                  onSaveKit={setSaveKitTarget}
                  onExportJson={handleExportTemplate}
                  onDelete={handleDeleteTemplate}
                />
              </>
            )
          ) : (
            <DataTable
              ariaLabel={t('templates.title')}
              className="@max-md/page:[&_:is(th,td)]:px-2"
              selectable
              selectedIds={selectedIds}
              onSelectionChange={setSelectedIds}
              data={rows}
              rowKey={r => r.id}
              loading={listQuery.isLoading}
              fetching={listQuery.isFetching}
              error={listQuery.error}
              errorFallback={<LoadNotice label={t('templates.title')} stale={Boolean(listQuery.data)} onRetry={() => void listQuery.refetch()} />}
              manualSorting
              sorting={sorting}
              onSortingChange={next => { setSorting(next); setPage(1); }}
              onRowClick={r => { if (previewOpen) setActivePreviewId(r.id); else openEditor(r); }}
              emptyState={
                search.trim() || statusFilter ? (
                  <EmptyState icon={<Mail className="h-5 w-5" />} title={t('common.noResults')} action={<Button variant="secondary" size="sm" onClick={() => { commitSearch(''); setStatusFilter(''); }}>{t('common.resetFilters')}</Button>} />
                ) : (
                  <EmptyState
                    icon={<Mail className="h-5 w-5" />}
                    title={t('templates.empty')}
                    description={t('templates.emptyDesc')}
                  />
                )
              }
              columns={columns}
            />
          )}
        </DataSurface>

        {/* Right sticky 1:1 live content preview pane in split mode */}
        {showSidePreview && activePreview && (
          <aside
            aria-label={t('templates.livePreviewTitle')}
            className="flex flex-col overflow-hidden rounded-xl border border-border-strong/75 bg-surface shadow-card @5xl/page:sticky @5xl/page:top-4"
          >
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-surface-muted/30 px-4 py-3">
              <div className="min-w-0 flex-1">
                <div className="truncate text-sm font-semibold text-ink">
                  {t('templates.livePreviewActive', { name: activePreview.name })}
                </div>
                <div className="mt-0.5 flex items-center gap-2 text-xs text-ink-muted">
                  {hideSubjects ? (
                    <>
                      <EyeOff className="size-3 shrink-0" aria-hidden />
                      <span className="truncate">{t('templates.previewSubjectMasked')}</span>
                      <button
                        type="button"
                        onClick={() => setHideSubjects(false)}
                        className="shrink-0 font-medium text-brand-ink hover:underline"
                      >
                        {t('templates.revealSubjectBtn')}
                      </button>
                    </>
                  ) : (
                    <span className="truncate text-ink-secondary">
                      {substituteTemplatePreviewText(activePreview.subject || '', true, activePreview.name) || '—'}
                    </span>
                  )}
                </div>
              </div>
              <div className="flex shrink-0 items-center gap-1">
                <Button
                  size="iconSm"
                  variant="ghost"
                  aria-pressed={darkPreview}
                  onClick={() => setDarkPreview(prev => !prev)}
                  title={darkPreview ? t('templates.lightPreview') : t('templates.darkPreview')}
                  aria-label={darkPreview ? t('templates.lightPreview') : t('templates.darkPreview')}
                >
                  {darkPreview ? <Sun className="size-3.5" /> : <Moon className="size-3.5" />}
                </Button>
                <Button
                  size="iconSm"
                  variant="ghost"
                  onClick={() => setPreviewViewport(v => (v === 'desktop' ? 'mobile' : 'desktop'))}
                  title={previewViewport === 'desktop' ? t('scenarios.editor.previewMobile') : t('scenarios.editor.previewDesktop')}
                  aria-label={t('templates.previewSize')}
                >
                  {previewViewport === 'desktop' ? <Smartphone className="size-3.5" /> : <Monitor className="size-3.5" />}
                </Button>
                <Button
                  size="iconSm"
                  variant="ghost"
                  onClick={() => setPreviewTarget(activePreview)}
                  title={t('templates.expandPreview')}
                  aria-label={t('templates.expandPreview')}
                >
                  <Maximize2 className="size-3.5" />
                </Button>
                <Button size="xs" variant="secondary" onClick={() => openEditor(activePreview)} aria-label={t('templates.edit')}>
                  <Pencil className="size-3" />{t('common.edit')}
                </Button>
                <Button
                  size="iconSm"
                  variant="ghost"
                  onClick={() => setPreviewOpen(false)}
                  title={t('templates.collapsePreview')}
                  aria-label={t('templates.collapsePreview')}
                >
                  <PanelRightClose className="size-3.5" />
                </Button>
              </div>
            </div>

            <div className="flex justify-center bg-surface-muted/40 p-3">
              <TemplatePreviewFrame
                srcDoc={sidePreviewHtml}
                className={cn(
                  'h-[min(64vh,560px)] min-h-[380px] w-full rounded-lg border border-border-strong bg-white shadow-xs transition-[max-width] duration-200',
                  previewViewport === 'mobile' && 'max-w-[390px]',
                )}
              />
            </div>
          </aside>
        )}
      </div>

      <Suspense fallback={
        <div role="status" className="fixed bottom-6 left-1/2 z-50 flex -translate-x-1/2 items-center gap-2 rounded-lg border border-border bg-surface px-4 py-2 text-sm text-ink shadow-dialog">
          <Spinner size={16} />{t('common.loading')}
        </div>
      }>
        {sheetOpen && <TemplateEditorSheet open={sheetOpen} onOpenChange={setSheetOpen} editing={editing} seedBlueprint={seedBlueprint} />}
        {blueprintsOpen && <TemplateBlueprintsModal open={blueprintsOpen} onOpenChange={setBlueprintsOpen} onApply={(blueprint, title) => openEditor(null, { blueprint, title })} />}
        {guideOpen && <TemplateGuideModal open={guideOpen} onOpenChange={setGuideOpen} />}
        {saveKitTarget && (
          <KitEditorModal open onOpenChange={open => { if (!open) setSaveKitTarget(null); }} initialSource={{ kind: 'email', name: saveKitTarget.name, fromEmailTemplateId: saveKitTarget.id }} />
        )}
      </Suspense>

      <Modal
        open={previewTarget !== null}
        onOpenChange={open => { if (!open) setPreviewTarget(null); }}
        title={previewTarget?.name ?? ''}
        description={previewTarget ? substituteTemplatePreviewText(previewTarget.subject, true, previewTarget.name) : undefined}
        size="xl"
        expandable
        footer={
          <>
            <Button variant="secondary" size="sm" onClick={() => setPreviewTarget(null)}>{t('common.close')}</Button>
            {previewTarget && (
              <Button variant="primary" size="sm" onClick={() => { const target = previewTarget; setPreviewTarget(null); openEditor(target); }}>
                <Pencil className="h-3.5 w-3.5" />{t('common.edit')}
              </Button>
            )}
          </>
        }
      >
        <div className="space-y-3">
          <div className="flex flex-wrap items-center justify-end gap-2">
            <Button size="xs" variant="ghost" aria-pressed={darkPreview} onClick={() => setDarkPreview(prev => !prev)}>
              {darkPreview ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
              {darkPreview ? t('templates.lightPreview') : t('templates.darkPreview')}
            </Button>
            <Segmented<'desktop' | 'mobile'>
              ariaLabel={t('templates.previewSize')}
              size="sm"
              value={previewViewport}
              onChange={setPreviewViewport}
              options={[
                { value: 'desktop', label: <span className="inline-flex items-center gap-1"><Monitor className="h-3.5 w-3.5" />{t('scenarios.editor.previewDesktop')}</span> },
                { value: 'mobile', label: <span className="inline-flex items-center gap-1"><Smartphone className="h-3.5 w-3.5" />{t('scenarios.editor.previewMobile')}</span> },
              ]}
            />
          </div>
          <div className="flex justify-center rounded-xl border border-border bg-surface-muted/45 p-3">
            <TemplatePreviewFrame
              srcDoc={renderTemplatePreviewHtml(
                previewTarget?.html_body ?? '', true, previewTarget?.text_body ?? '', t('templates.previewEmpty'),
                { sampleQrDataUrl, fallbackCampaign: previewTarget?.name, darkMode: darkPreview },
              )}
              className={`h-[54vh] min-h-[360px] w-full rounded-lg border border-border-strong bg-white shadow-xs transition-[max-width] duration-200 group-data-[expanded=true]/modal:h-[calc(94vh-230px)] ${previewViewport === 'mobile' ? 'max-w-[390px]' : ''}`}
            />
          </div>
        </div>
      </Modal>
    </PageContainer>
  );
}
