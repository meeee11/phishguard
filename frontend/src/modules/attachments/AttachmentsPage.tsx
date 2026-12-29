import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type DragEvent } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import {
  Download, Eye, FileArchive, FileImage, FileText, HardDrive,
  Paperclip, ShieldCheck, Trash2, Upload, Wrench,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  batchDeleteAttachments, deleteAttachment, downloadAttachmentFile, listAttachments, uploadAttachment,
} from '@/api/content';
import { getErrorMessage } from '@/api/client';
import type { Attachment } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import {
  Badge, Button, CopyButton, DataSurface, DataTable, EmptyState, PageContainer, PageHeader, Pagination,
  SearchInput, Segmented, SelectionBar, StatCard, useConfirm, type BadgeTone,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { formatBytes, formatDateTime, formatNumber } from '@/lib/format';
import { useBatchAction } from '@/lib/useBatchAction';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { usePageSize } from '@/lib/usePageSize';
import { isPreviewableAttachment } from './attachmentUtils';

const AttachmentPreviewModal = lazy(() => import('./AttachmentPreviewModal').then(m => ({ default: m.AttachmentPreviewModal })));

const MAX_BYTES = 25 * 1024 * 1024;
type VisualKind = 'image' | 'archive' | 'doc' | 'other';

const VISUAL_META: Record<VisualKind, { tone: BadgeTone; cls: string; Icon: typeof FileText }> = {
  image: { tone: 'brand', cls: 'border-brand-border/70 bg-brand-soft text-brand-ink', Icon: FileImage },
  archive: { tone: 'warning', cls: 'border-warning-border/70 bg-warning-soft text-warning-ink', Icon: FileArchive },
  doc: { tone: 'info', cls: 'border-info-border/70 bg-info-soft text-info-ink', Icon: FileText },
  other: { tone: 'neutral', cls: 'border-border bg-surface-muted text-ink-secondary', Icon: Paperclip },
};

const CAP_STRIP: ReadonlyArray<[typeof FileText, string, TranslationKey, TranslationKey]> = [
  [Paperclip, 'border-brand-border/70 bg-brand-soft text-brand-ink', 'attachments.cap.mailTitle', 'attachments.cap.mailDesc'],
  [Wrench, 'border-info-border/70 bg-info-soft text-info-ink', 'attachments.cap.payloadTitle', 'attachments.cap.payloadDesc'],
  [ShieldCheck, 'border-success-border/70 bg-success-soft text-success-ink', 'attachments.cap.integrityTitle', 'attachments.cap.integrityDesc'],
];

const fileExt = (name: string) => (name.includes('.') ? (name.split('.').pop()?.trim() ?? '') : '');

function classify(a: Attachment): VisualKind {
  const m = (a.content_type ?? '').toLowerCase();
  const ext = fileExt(a.name).toLowerCase();
  if (m.startsWith('image/') || /^(png|jpe?g|gif|webp|svg|ico)$/.test(ext)) return 'image';
  if (/zip|gzip|tar|rar/.test(m) || /^(zip|t?gz|tar|7z|rar|exe|msi|dll)$/.test(ext)) return 'archive';
  if (/pdf|text|word|document|sheet|presentation/.test(m) || /^(pdf|docx?|xlsx?|pptx?|txt|csv|html)$/.test(ext)) return 'doc';
  return 'other';
}

export function AttachmentsPage() {
  const { t } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const dragDepthRef = useRef(0);

  const [searchParams] = useSearchParams();
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = usePageSize('attachments', 20);
  const [search, setSearch] = useState(() => searchParams.get('q') ?? '');
  const debouncedSearch = useDebouncedValue(search, 250);
  const [category, setCategory] = useState<'all' | VisualKind>('all');
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [uploading, setUploading] = useState(false);
  const [uploadProgress, setUploadProgress] = useState<{ done: number; total: number; currentName: string } | null>(null);
  const [dragActive, setDragActive] = useState(false);
  const [previewItem, setPreviewItem] = useState<Attachment | null>(null);

  const batchDelete = useBatchAction({
    execute: batchDeleteAttachments,
    onDone: () => { setSelectedIds([]); void qc.invalidateQueries({ queryKey: queryKeys.attachments.all }); },
  });

  useEffect(() => { setSelectedIds([]); }, [page, pageSize, search, category]);
  useEffect(() => {
    const q = searchParams.get('q');
    if (q !== null) { setSearch(q); setPage(1); }
  }, [searchParams]);

  const effectiveListPage = category === 'all' ? page : 1;
  const listQuery = useQuery({
    queryKey: queryKeys.attachments.list(effectiveListPage, pageSize, debouncedSearch),
    queryFn: () => listAttachments(effectiveListPage, pageSize, debouncedSearch),
    placeholderData: prev => prev,
  });
  const total = listQuery.data?.total ?? 0;
  const items = useMemo(() => listQuery.data?.data ?? [], [listQuery.data?.data]);
  const needFullCategoryFetch = category !== 'all' && total > items.length;
  const categoryAllQuery = useQuery({
    queryKey: queryKeys.attachments.list('all-for-category', debouncedSearch),
    queryFn: () => fetchAllPages((p, ps) => listAttachments(p, ps, debouncedSearch), { pageSize: 100 }),
    enabled: needFullCategoryFetch,
    placeholderData: prev => prev,
  });

  const handleUploadFiles = async (files: FileList | File[]) => {
    const valid = Array.from(files).filter(f =>
      f.size <= MAX_BYTES || (toast.error(t('attachments.tooLarge', { name: f.name, maxMb: 25 })), false),
    );
    if (!valid.length) return;
    setUploading(true);
    let okCount = 0;
    let failed = 0;
    let firstError: unknown = null;
    try {
      for (let i = 0; i < valid.length; i++) {
        const file = valid[i]!;
        setUploadProgress({ done: i, total: valid.length, currentName: file.name });
        try {
          await uploadAttachment(file);
          okCount += 1;
        } catch (err) {
          failed += 1;
          if (firstError === null) firstError = err;
        }
        setUploadProgress({ done: i + 1, total: valid.length, currentName: file.name });
      }
      if (okCount > 0) void qc.invalidateQueries({ queryKey: queryKeys.attachments.all });
      if (firstError) {
        toast.warning(okCount > 0
          ? t('common.batchPartial', { succeeded: okCount, failed, error: getErrorMessage(firstError) })
          : getErrorMessage(firstError));
      } else {
        toast.success(valid.length === 1 ? t('attachments.uploaded') : t('common.batchDone', { succeeded: okCount }));
      }
    } finally {
      setUploading(false);
      setUploadProgress(null);
    }
  };

  const dragHandlers = {
    onDragEnter: (e: DragEvent<HTMLDivElement>) => { e.preventDefault(); if (!uploading) { dragDepthRef.current += 1; setDragActive(true); } },
    onDragOver: (e: DragEvent<HTMLDivElement>) => { e.preventDefault(); if (!uploading && !dragActive) setDragActive(true); },
    onDragLeave: (e: DragEvent<HTMLDivElement>) => { e.preventDefault(); dragDepthRef.current = Math.max(0, dragDepthRef.current - 1); if (dragDepthRef.current === 0) setDragActive(false); },
    onDrop: (e: DragEvent<HTMLDivElement>) => {
      e.preventDefault();
      dragDepthRef.current = 0;
      setDragActive(false);
      if (!uploading && e.dataTransfer.files?.length) void handleUploadFiles(e.dataTransfer.files);
    },
  };

  const handleDownload = (a: Attachment) =>
    void downloadAttachmentFile(a.id, a.name).catch(err => toast.error(getErrorMessage(err)));

  const handleDeleteOne = async (a: Attachment) => {
    if (!(await confirm({ title: t('common.confirmDeleteTitle'), description: t('attachments.deleteConfirm', { name: a.name }), danger: true }))) return;
    try {
      await deleteAttachment(a.id);
      toast.success(t('common.deleted'));
      void qc.invalidateQueries({ queryKey: queryKeys.attachments.all });
    } catch (err) {
      toast.error(getErrorMessage(err));
    }
  };

  const handleBatchDelete = async () => {
    if (!selectedIds.length) return;
    const ok = await confirm({
      title: t('common.batchDeleteConfirmTitle', { count: selectedIds.length }),
      description: t('common.batchDeleteConfirmDesc'),
      confirmLabel: t('common.delete'),
      danger: true,
    });
    if (ok) await batchDelete.run(selectedIds);
  };

  const resolveTypeBadge = useCallback((a: Attachment): { label: string; tone: BadgeTone } => {
    const ext = fileExt(a.name).toUpperCase();
    const safeExt = ext.length <= 6 && /^[A-Z0-9]+$/.test(ext) ? ext : '';
    const sub = (a.content_type ?? '').split('/')[1]?.split(';')[0]?.toUpperCase() ?? '';
    const fallback = sub.length <= 10 && /^[A-Z0-9.+-]+$/.test(sub) ? sub : 'FILE';
    return { label: safeExt || fallback, tone: VISUAL_META[classify(a)].tone };
  }, []);

  const columns = useMemo<ColumnDef<Attachment, unknown>[]>(
    () => [
      {
        accessorKey: 'name',
        header: t('attachments.col.name'),
        cell: ({ row: { original: a } }) => {
          const { cls, Icon } = VISUAL_META[classify(a)];
          return (
            <div className="flex max-w-md min-w-0 items-center gap-3">
              <span className={cn('flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border', cls)} aria-hidden>
                <Icon className="h-4 w-4" />
              </span>
              <div className="min-w-0">
                <div className="truncate font-medium text-ink" title={a.name}>{a.name}</div>
                {a.sha256 && (
                  <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[11px] text-ink-muted">
                    <CopyButton
                      text={a.sha256}
                      stopPropagation
                      variant="ghost"
                      size="xs"
                      tooltip={a.sha256}
                      label={<span className="font-mono text-[11px]">SHA-256: {a.sha256.slice(0, 12)}…</span>}
                      className="h-auto px-1 py-0 text-ink-muted hover:text-brand-ink"
                    />
                  </div>
                )}
              </div>
            </div>
          );
        },
      },
      {
        accessorKey: 'content_type',
        header: t('attachments.col.type'),
        cell: ({ row: { original: a } }) => {
          const badge = resolveTypeBadge(a);
          return <Badge size="sm" tone={badge.tone} title={a.content_type || 'application/octet-stream'}>{badge.label}</Badge>;
        },
      },
      {
        accessorKey: 'size_bytes',
        header: t('attachments.col.size'),
        meta: { align: 'right' },
        cell: ({ row: { original: a } }) => (
          <span className="font-mono text-xs text-ink-secondary tnum">{formatBytes(a.size_bytes)}</span>
        ),
      },
      {
        accessorKey: 'created_at',
        header: t('common.createdAt'),
        cell: ({ row }) => <span className="font-mono text-xs whitespace-nowrap text-ink-muted tnum">{formatDateTime(row.original.created_at)}</span>,
      },
      {
        id: 'actions',
        header: t('common.actions'),
        enableSorting: false,
        cell: ({ row: { original: a } }) => (
          <div className="flex justify-end gap-1">
            {isPreviewableAttachment(a) && (
              <Button size="iconSm" variant="ghost" title={t('common.preview')} aria-label={t('common.preview')} onClick={() => setPreviewItem(a)}>
                <Eye className="h-3.5 w-3.5" />
              </Button>
            )}
            <Button size="iconSm" variant="ghost" title={t('common.download')} aria-label={t('common.download')} onClick={() => handleDownload(a)}>
              <Download className="h-3.5 w-3.5" />
            </Button>
            <Button size="iconSm" variant="ghost" title={t('common.delete')} aria-label={t('common.delete')} onClick={() => void handleDeleteOne(a)}>
              <Trash2 className="h-3.5 w-3.5 text-danger" />
            </Button>
          </div>
        ),
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [t, resolveTypeBadge],
  );

  const filteredAllItems = useMemo(() => {
    if (category === 'all') return items;
    const pool = needFullCategoryFetch ? (categoryAllQuery.data ?? items) : items;
    return pool.filter(a => classify(a) === category);
  }, [category, needFullCategoryFetch, categoryAllQuery.data, items]);
  const visibleItems = useMemo(() => {
    if (category === 'all') return items;
    const start = (page - 1) * pageSize;
    return filteredAllItems.slice(start, start + pageSize);
  }, [category, items, filteredAllItems, page, pageSize]);
  const previewableItems = useMemo(
    () => visibleItems.filter(isPreviewableAttachment),
    [visibleItems],
  );
  const previewIdx = previewItem ? previewableItems.findIndex(a => a.id === previewItem.id) : -1;
  const paginationTotal = category === 'all' ? total : filteredAllItems.length;
  const settlingList = listQuery.isLoading || (needFullCategoryFetch && categoryAllQuery.isLoading);
  useEffect(() => {
    if (settlingList) return;
    const maxPage = Math.max(1, Math.ceil(paginationTotal / pageSize));
    if (page > maxPage) setPage(maxPage);
  }, [settlingList, paginationTotal, pageSize, page]);
  const isPristineEmpty = !listQuery.isLoading && !listQuery.error && total === 0 && !debouncedSearch.trim();
  const pageBytes = useMemo(() => visibleItems.reduce((acc, item) => acc + (item.size_bytes ?? 0), 0), [visibleItems]);
  const categoryOptions = useMemo(
    () => [
      { value: 'all' as const, label: t('common.all') },
      { value: 'image' as const, label: t('attachments.filter.image') },
      { value: 'doc' as const, label: t('attachments.filter.doc') },
      { value: 'archive' as const, label: t('attachments.filter.archive') },
      { value: 'other' as const, label: t('attachments.filter.other') },
    ],
    [t],
  );

  const renderUploadProgressStrip = () => {
    if (!uploadProgress) return null;
    const pct = Math.max(8, Math.round((uploadProgress.done / Math.max(1, uploadProgress.total)) * 100));
    return (
      <div role="status" aria-live="polite" className="border-b border-brand-border/50 bg-brand-soft/35 px-4 py-2.5">
        <div className="flex items-center justify-between gap-2 text-xs text-brand-ink">
          <span className="truncate font-medium">
            {t('attachments.uploadingProgress', {
              done: uploadProgress.done,
              total: uploadProgress.total,
              name: uploadProgress.currentName,
            })}
          </span>
          <span className="shrink-0 font-mono text-[11px] tnum">{pct}%</span>
        </div>
        <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-surface">
          <div className="h-full rounded-full bg-brand transition-[width] duration-200" style={{ width: `${pct}%` }} />
        </div>
      </div>
    );
  };

  return (
    <PageContainer>
      <input
        ref={fileInputRef}
        type="file"
        multiple
        className="hidden"
        onChange={e => { if (e.target.files?.length) void handleUploadFiles(e.target.files); e.target.value = ''; }}
      />
      <PageHeader
        title={t('attachments.title')}
        description={t('attachments.subtitle')}
        actions={
          !isPristineEmpty ? (
            <Button variant="primary" size="sm" loading={uploading} onClick={() => fileInputRef.current?.click()}>
              <Upload className="h-3.5 w-3.5" />
              {t('attachments.upload')}
            </Button>
          ) : undefined
        }
      />

      {isPristineEmpty ? (
        <div className="overflow-hidden rounded-xl border border-border bg-surface shadow-card">
          {renderUploadProgressStrip()}
          <div className="p-3">
            <div
              {...dragHandlers}
              onClick={() => { if (!uploading) fileInputRef.current?.click(); }}
              className={cn(
                'empty-state-surface flex flex-col items-center justify-center rounded-lg border border-dashed px-6 py-16 text-center transition-colors',
                uploading ? 'cursor-not-allowed opacity-65' : 'cursor-pointer',
                dragActive ? 'border-brand bg-brand-soft/45 ring-2 ring-brand/15' : 'border-border-strong/85 bg-canvas/45 hover:border-brand/55 hover:bg-brand-soft/15',
              )}
            >
              <div className="relative z-10 flex flex-col items-center">
                <div className={cn('mb-4 flex h-12 w-12 items-center justify-center rounded-xl border shadow-card ring-4 transition-colors', dragActive ? 'border-brand bg-brand text-on-brand ring-brand-soft' : 'border-border-strong bg-surface text-brand ring-surface-muted/85')} aria-hidden>
                  <Upload className="h-5 w-5" />
                </div>
                <h2 className="text-base font-semibold tracking-[-0.015em] text-ink">
                  {dragActive ? t('attachments.dropActiveTitle') : t('attachments.emptyTitle')}
                </h2>
                <p className="mt-1.5 max-w-md text-[13px] leading-relaxed text-ink-secondary">
                  {dragActive ? t('attachments.dropActiveDesc') : t('attachments.emptyDesc')}
                </p>
                <div className="mt-5 flex flex-wrap items-center justify-center gap-2.5">
                  <Button variant="primary" size="md" loading={uploading} onClick={e => { e.stopPropagation(); fileInputRef.current?.click(); }}>
                    <Upload className="h-3.5 w-3.5" />
                    {t('attachments.upload')}
                  </Button>
                </div>
                <p className="mt-3 text-xs text-ink-muted">{t('attachments.dropzoneHint')} · <span className="font-mono">≤ 25 MB</span></p>
              </div>
            </div>
          </div>
          <div className="grid gap-px border-t border-border bg-border sm:grid-cols-3">
            {CAP_STRIP.map(([Icon, cls, title, desc]) => (
              <div key={title} className="flex items-start gap-3 bg-surface px-5 py-4">
                <span className={cn('mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-md border', cls)}>
                  <Icon className="h-3.5 w-3.5" aria-hidden />
                </span>
                <div className="min-w-0">
                  <div className="text-xs font-semibold text-ink">{t(title)}</div>
                  <p className="mt-0.5 text-xs leading-relaxed text-ink-muted">{t(desc)}</p>
                </div>
              </div>
            ))}
          </div>
        </div>
      ) : (
        <>
          {total > 0 && (
            <div className="mb-5 grid gap-4 @xl/page:grid-cols-3">
              <StatCard label={t('attachments.stat.total')} value={formatNumber(total)} sub={t('attachments.stat.totalSub')} icon={<Paperclip className="h-4 w-4" />} tone="brand" />
              <StatCard label={t('attachments.stat.pageSize')} value={formatBytes(pageBytes)} sub={t('attachments.stat.pageSizeSub', { count: visibleItems.length })} icon={<HardDrive className="h-4 w-4" />} tone="info" />
              <StatCard label={t('attachments.stat.policy')} value="25 MB" sub={t('attachments.stat.policySub')} icon={<ShieldCheck className="h-4 w-4" />} tone="success" />
            </div>
          )}
          <div className="relative" {...dragHandlers}>
            <DataSurface
              toolbar={
                <>
                  <div className="flex flex-wrap items-center gap-2">
                    <SearchInput value={search} onChange={v => { setSearch(v); setPage(1); }} placeholder={t('attachments.searchPlaceholder')} className="w-full sm:w-64" />
                    <Segmented<'all' | VisualKind> size="sm" value={category} onChange={v => { setCategory(v); setPage(1); }} options={categoryOptions} />
                  </div>
                  <span className="hidden items-center gap-1.5 text-xs text-ink-muted md:inline-flex">
                    <Upload className="h-3.5 w-3.5 opacity-75" aria-hidden />
                    {t('attachments.toolbarDropHint')}
                  </span>
                </>
              }
              footer={<Pagination page={page} pageSize={pageSize} total={paginationTotal} onPageChange={setPage} onPageSizeChange={ps => { setPageSize(ps); setPage(1); }} />}
            >
              {renderUploadProgressStrip()}
              <SelectionBar count={selectedIds.length} onClear={() => setSelectedIds([])}>
                <Button size="xs" variant="dangerOutline" loading={batchDelete.pending} onClick={() => void handleBatchDelete()}>
                  <Trash2 className="h-3 w-3" />
                  {t('common.batchDelete')}
                </Button>
              </SelectionBar>
              <DataTable
                selectable
                selectedIds={selectedIds}
                onSelectionChange={setSelectedIds}
                data={visibleItems}
                rowKey={a => a.id}
                onRowClick={a => { if (isPreviewableAttachment(a)) setPreviewItem(a); }}
                loading={listQuery.isLoading || (needFullCategoryFetch && categoryAllQuery.isLoading)}
                fetching={listQuery.isFetching || (needFullCategoryFetch && categoryAllQuery.isFetching)}
                error={listQuery.error ?? (needFullCategoryFetch ? categoryAllQuery.error : null)}
                onRetry={() => { void listQuery.refetch(); if (needFullCategoryFetch) void categoryAllQuery.refetch(); }}
                emptyState={
                  <EmptyState
                    icon={<Paperclip className="h-5 w-5" />}
                    title={t('attachments.filteredEmptyTitle')}
                    description={t('attachments.filteredEmptyDesc')}
                    action={<Button variant="secondary" size="sm" onClick={() => { setSearch(''); setCategory('all'); setPage(1); }}>{t('common.resetFilters')}</Button>}
                  />
                }
                columns={columns}
              />
            </DataSurface>
            {dragActive && (
              <div className="pointer-events-none absolute inset-0 z-20 flex items-center justify-center rounded-xl border-2 border-dashed border-brand bg-surface/92 backdrop-blur-xs">
                <div className="flex flex-col items-center text-center">
                  <div className="mb-3 flex h-11 w-11 items-center justify-center rounded-xl bg-brand text-on-brand shadow-primary"><Upload className="h-5 w-5" /></div>
                  <div className="text-sm font-semibold text-ink">{t('attachments.dropActiveTitle')}</div>
                  <div className="mt-1 text-xs text-ink-secondary">{t('attachments.dropActiveDesc')}</div>
                </div>
              </div>
            )}
          </div>
        </>
      )}

      <Suspense fallback={null}>
        {previewItem !== null && (
          <AttachmentPreviewModal
            item={previewItem}
            onClose={() => setPreviewItem(null)}
            onDownload={handleDownload}
            onPrev={previewIdx > 0 ? () => setPreviewItem(previewableItems[previewIdx - 1]!) : undefined}
            onNext={previewIdx >= 0 && previewIdx < previewableItems.length - 1 ? () => setPreviewItem(previewableItems[previewIdx + 1]!) : undefined}
            positionLabel={previewIdx >= 0 && previewableItems.length > 1 ? `${previewIdx + 1} / ${previewableItems.length}` : undefined}
          />
        )}
      </Suspense>
    </PageContainer>
  );
}
