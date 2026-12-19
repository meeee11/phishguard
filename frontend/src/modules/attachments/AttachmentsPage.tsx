import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type DragEvent } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import {
  Calendar, Copy, Download, Eye, FileArchive, FileCode2, FileImage, FileText, HardDrive,
  Link2, Paperclip, Pencil, QrCode, ShieldCheck, Sparkles, Trash2, Upload, Wrench,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  batchDeleteAttachments, deleteAttachment, downloadAttachmentFile, listAttachments,
  parseAttachmentSpec, uploadAttachment,
  type DocxTemplateSpec, type ICSInviteSpec, type PDFDocSpec,
} from '@/api/content';
import { getErrorMessage } from '@/api/client';
import type { Attachment } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import {
  Badge, Button, DataSurface, DataTable, EmptyState, PageContainer, PageHeader, Pagination,
  SearchInput, SelectionBar, StatCard, useConfirm, type BadgeTone,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { copyToClipboard } from '@/lib/clipboard';
import { cn } from '@/lib/cn';
import { formatBytes, formatDateTime, formatNumber } from '@/lib/format';
import { useBatchAction } from '@/lib/useBatchAction';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { usePageSize } from '@/lib/usePageSize';
import { isDynamicAttachmentKind, isPdfAttachment, isVirtualAttachmentKind } from './dynamicAttachmentPresets';

const AttachmentPreviewModal = lazy(() => import('./AttachmentPreviewModal').then(m => ({ default: m.AttachmentPreviewModal })));
const DynamicAttachmentModal = lazy(() => import('./DynamicAttachmentModal').then(m => ({ default: m.DynamicAttachmentModal })));

const MAX_BYTES = 25 * 1024 * 1024;
type VisualKind = 'pdf_doc' | 'ics_invite' | 'docx_template' | 'image' | 'archive' | 'doc' | 'other';

const VISUAL_META: Record<VisualKind, { tone: BadgeTone; cls: string; Icon: typeof FileText }> = {
  pdf_doc: { tone: 'brand', cls: 'border-brand-border/70 bg-brand-soft text-brand-ink', Icon: FileText },
  ics_invite: { tone: 'info', cls: 'border-info-border/70 bg-info-soft text-info-ink', Icon: Calendar },
  docx_template: { tone: 'success', cls: 'border-success-border/70 bg-success-soft text-success-ink', Icon: FileCode2 },
  image: { tone: 'brand', cls: 'border-brand-border/70 bg-brand-soft text-brand-ink', Icon: FileImage },
  archive: { tone: 'warning', cls: 'border-warning-border/70 bg-warning-soft text-warning-ink', Icon: FileArchive },
  doc: { tone: 'info', cls: 'border-info-border/70 bg-info-soft text-info-ink', Icon: FileText },
  other: { tone: 'neutral', cls: 'border-border bg-surface-muted text-ink-secondary', Icon: Paperclip },
};

const CAP_STRIP: ReadonlyArray<[typeof FileText, string, TranslationKey, TranslationKey]> = [
  [Sparkles, 'border-brand-border/70 bg-brand-soft text-brand-ink', 'attachments.cap.mailTitle', 'attachments.cap.mailDesc'],
  [Wrench, 'border-info-border/70 bg-info-soft text-info-ink', 'attachments.cap.payloadTitle', 'attachments.cap.payloadDesc'],
  [ShieldCheck, 'border-success-border/70 bg-success-soft text-success-ink', 'attachments.cap.integrityTitle', 'attachments.cap.integrityDesc'],
];

const isImageMime = (mime?: string) => Boolean(mime?.toLowerCase().startsWith('image/'));
const isEditableItem = (a: Attachment) =>
  isDynamicAttachmentKind(a.kind) || a.name.toLowerCase().endsWith('.docx');
const isPreviewableItem = (a: Attachment) =>
  isImageMime(a.content_type) || isPdfAttachment(a) || a.kind === 'ics_invite' || a.kind === 'docx_template';

const fileExt = (name: string) => (name.includes('.') ? (name.split('.').pop()?.trim() ?? '') : '');

function classify(a: Attachment): VisualKind {
  if (a.kind === 'pdf_doc' || a.kind === 'ics_invite' || a.kind === 'docx_template') return a.kind;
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
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [uploading, setUploading] = useState(false);
  const [dragActive, setDragActive] = useState(false);

  const [dynamicModalOpen, setDynamicModalOpen] = useState(false);
  const [editingItem, setEditingItem] = useState<Attachment | null>(null);
  const [previewItem, setPreviewItem] = useState<Attachment | null>(null);

  const batchDelete = useBatchAction({
    execute: batchDeleteAttachments,
    onDone: () => { setSelectedIds([]); void qc.invalidateQueries({ queryKey: queryKeys.attachments.all }); },
  });

  useEffect(() => { setSelectedIds([]); }, [page, pageSize, search]);
  useEffect(() => {
    const q = searchParams.get('q');
    if (q !== null) { setSearch(q); setPage(1); }
  }, [searchParams]);

  const listQuery = useQuery({
    queryKey: queryKeys.attachments.list(page, pageSize, debouncedSearch),
    queryFn: () => listAttachments(page, pageSize, debouncedSearch),
    placeholderData: prev => prev,
  });

  const handleUploadFiles = async (files: FileList | File[]) => {
    const valid = Array.from(files).filter(f =>
      f.size <= MAX_BYTES || (toast.error(t('attachments.tooLarge', { name: f.name, maxMb: 25 })), false),
    );
    if (!valid.length) return;
    setUploading(true);
    let okCount = 0;
    let firstErr: unknown = null;
    try {
      for (const f of valid) {
        try { await uploadAttachment(f); okCount += 1; }
        catch (err) { firstErr ??= err; }
      }
      if (okCount > 0) void qc.invalidateQueries({ queryKey: queryKeys.attachments.all });
      if (firstErr) {
        toast.warning(okCount > 0
          ? t('common.batchPartial', { succeeded: okCount, failed: valid.length - okCount, error: getErrorMessage(firstErr) })
          : getErrorMessage(firstErr));
      } else {
        toast.success(valid.length === 1 ? t('attachments.uploaded') : t('common.batchDone', { succeeded: okCount }));
      }
    } finally {
      setUploading(false);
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

  const openCreateDynamic = () => {
    setEditingItem(null);
    setDynamicModalOpen(true);
  };

  const openEditDynamic = (a: Attachment) => {
    setEditingItem(a);
    setDynamicModalOpen(true);
  };

  const resolveTypeBadge = useCallback((a: Attachment): { label: string; tone: BadgeTone } => {
    if (a.kind === 'pdf_doc') return { label: t('attachments.kind.pdf'), tone: 'brand' };
    if (a.kind === 'ics_invite') return { label: t('attachments.kind.ics'), tone: 'info' };
    if (a.kind === 'docx_template') return { label: t('attachments.kind.docx'), tone: 'success' };
    const ext = fileExt(a.name).toUpperCase();
    const safeExt = ext.length <= 6 && /^[A-Z0-9]+$/.test(ext) ? ext : '';
    const sub = (a.content_type ?? '').split('/')[1]?.split(';')[0]?.toUpperCase() ?? '';
    const fallback = sub.length <= 10 && /^[A-Z0-9.+-]+$/.test(sub) ? sub : 'FILE';
    return { label: safeExt || fallback, tone: VISUAL_META[classify(a)].tone };
  }, [t]);

  const columns = useMemo<ColumnDef<Attachment, unknown>[]>(
    () => [
      {
        accessorKey: 'name',
        header: t('attachments.col.name'),
        cell: ({ row: { original: a } }) => {
          const { cls, Icon } = VISUAL_META[classify(a)];
          const pdfSpec = a.kind === 'pdf_doc' ? parseAttachmentSpec<PDFDocSpec>(a.spec_json) : null;
          const icsSpec = a.kind === 'ics_invite' ? parseAttachmentSpec<ICSInviteSpec>(a.spec_json) : null;
          const docxSpec = a.kind === 'docx_template' ? parseAttachmentSpec<DocxTemplateSpec>(a.spec_json) : null;
          return (
            <div className="flex max-w-md min-w-0 items-center gap-3">
              <span className={cn('flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border', cls)} aria-hidden>
                <Icon className="h-4 w-4" />
              </span>
              <div className="min-w-0">
                <div className="truncate font-medium text-ink" title={a.name}>{a.name}</div>
                <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[11px] text-ink-muted">
                  {a.kind === 'pdf_doc' && (
                    <>
                      <span className="inline-flex items-center gap-0.5 text-brand-ink">
                        <Link2 className="h-2.5 w-2.5" />
                        {t('attachments.tag.clickLink')}
                      </span>
                      {pdfSpec?.include_qr && (
                        <span className="inline-flex items-center gap-0.5 text-info-ink">
                          <QrCode className="h-2.5 w-2.5" />
                          {t('attachments.tag.qrCode')}
                        </span>
                      )}
                    </>
                  )}
                  {a.kind === 'ics_invite' && (
                    <span className="inline-flex items-center gap-0.5 truncate text-info-ink" title={icsSpec?.summary}>
                      <Calendar className="h-2.5 w-2.5 shrink-0" />
                      {t('attachments.tag.calendarCard')}
                    </span>
                  )}
                  {a.kind === 'docx_template' && (
                    <>
                      {docxSpec?.has_click_link && (
                        <span className="inline-flex items-center gap-0.5 text-brand-ink">
                          <Link2 className="h-2.5 w-2.5" />
                          {t('attachments.tag.clickLink')}
                        </span>
                      )}
                      {docxSpec?.has_qr_slot && (
                        <span className="inline-flex items-center gap-0.5 text-info-ink">
                          <QrCode className="h-2.5 w-2.5" />
                          {t('attachments.tag.qrSlot')}
                        </span>
                      )}
                      {(docxSpec?.detected_vars?.length ?? 0) > 0 && (
                        <span>{t('attachments.tag.varsCount', { count: docxSpec?.detected_vars?.length ?? 0 })}</span>
                      )}
                    </>
                  )}
                  {a.sha256 && (
                    <button
                      type="button"
                      title={a.sha256}
                      onClick={() => void copyToClipboard(a.sha256).then(ok => (ok ? toast.success(t('common.copied')) : toast.error(t('common.copyFailed'))))}
                      className="inline-flex items-center gap-1 font-mono text-[11px] text-ink-muted transition-colors hover:text-brand-ink"
                    >
                      <span>SHA-256: {a.sha256.slice(0, 12)}…</span>
                      <Copy className="h-2.5 w-2.5 opacity-70" />
                    </button>
                  )}
                </div>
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
        cell: ({ row: { original: a } }) =>
          isVirtualAttachmentKind(a.kind) && a.size_bytes === 0
            ? <span className="text-xs text-ink-muted">{t('attachments.dynamicOnDemand')}</span>
            : <span className="font-mono text-xs text-ink-secondary tnum">{formatBytes(a.size_bytes)}</span>,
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
            {isPreviewableItem(a) && (
              <Button size="iconSm" variant="ghost" title={t('common.preview')} aria-label={t('common.preview')} onClick={() => setPreviewItem(a)}>
                <Eye className="h-3.5 w-3.5" />
              </Button>
            )}
            {isEditableItem(a) && (
              <Button size="iconSm" variant="ghost" title={t('common.edit')} aria-label={t('common.edit')} onClick={() => openEditDynamic(a)}>
                <Pencil className="h-3.5 w-3.5" />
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

  const items = useMemo(() => listQuery.data?.data ?? [], [listQuery.data?.data]);
  const total = listQuery.data?.total ?? 0;
  const isPristineEmpty = !listQuery.isLoading && !listQuery.error && total === 0 && !debouncedSearch.trim();
  const pageBytes = useMemo(() => items.reduce((acc, item) => acc + (item.size_bytes ?? 0), 0), [items]);
  const dynamicCount = useMemo(() => items.filter(it => isDynamicAttachmentKind(it.kind)).length, [items]);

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
            <div className="flex flex-wrap items-center gap-2">
              <Button variant="secondary" size="sm" loading={uploading} onClick={() => fileInputRef.current?.click()}>
                <Upload className="h-3.5 w-3.5" />
                {t('attachments.upload')}
              </Button>
              <Button variant="primary" size="sm" onClick={openCreateDynamic}>
                <Sparkles className="h-3.5 w-3.5" />
                {t('attachments.newDynamic')}
              </Button>
            </div>
          ) : undefined
        }
      />

      {isPristineEmpty ? (
        <div className="overflow-hidden rounded-xl border border-border bg-surface shadow-card">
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
                  <Button variant="primary" size="md" onClick={e => { e.stopPropagation(); openCreateDynamic(); }}>
                    <Sparkles className="h-3.5 w-3.5" />
                    {t('attachments.newDynamic')}
                  </Button>
                  <Button variant="secondary" size="md" loading={uploading} onClick={e => { e.stopPropagation(); fileInputRef.current?.click(); }}>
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
              <StatCard label={t('attachments.stat.dynamic')} value={formatNumber(dynamicCount)} sub={t('attachments.stat.dynamicSub')} icon={<Sparkles className="h-4 w-4" />} tone="info" />
              <StatCard label={t('attachments.stat.pageSize')} value={formatBytes(pageBytes)} sub={t('attachments.stat.pageSizeSub', { count: items.length })} icon={<HardDrive className="h-4 w-4" />} tone="success" />
            </div>
          )}
          <div className="relative" {...dragHandlers}>
            <DataSurface
              toolbar={
                <>
                  <SearchInput value={search} onChange={v => { setSearch(v); setPage(1); }} placeholder={t('attachments.searchPlaceholder')} className="w-full sm:w-64" />
                  <span className="hidden items-center gap-1.5 text-xs text-ink-muted md:inline-flex">
                    <Upload className="h-3.5 w-3.5 opacity-75" aria-hidden />
                    {t('attachments.toolbarDropHint')}
                  </span>
                </>
              }
              footer={<Pagination page={page} pageSize={pageSize} total={total} onPageChange={setPage} onPageSizeChange={setPageSize} />}
            >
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
                data={items}
                rowKey={a => a.id}
                loading={listQuery.isLoading}
                fetching={listQuery.isFetching}
                error={listQuery.error}
                onRetry={() => void listQuery.refetch()}
                emptyState={
                  <EmptyState
                    icon={<Paperclip className="h-5 w-5" />}
                    title={t('attachments.filteredEmptyTitle')}
                    description={t('attachments.filteredEmptyDesc')}
                    action={<Button variant="secondary" size="sm" onClick={() => { setSearch(''); setPage(1); }}>{t('common.resetFilters')}</Button>}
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
        {dynamicModalOpen && (
          <DynamicAttachmentModal
            open={dynamicModalOpen}
            editing={editingItem}
            onOpenChange={setDynamicModalOpen}
            onSaved={(saved, openPreview) => {
              void qc.invalidateQueries({ queryKey: queryKeys.attachments.all });
              if (openPreview) setPreviewItem(saved);
            }}
          />
        )}
        {previewItem !== null && (
          <AttachmentPreviewModal
            item={previewItem}
            typeBadgeLabel={resolveTypeBadge(previewItem).label}
            onClose={() => setPreviewItem(null)}
            onDownloadStatic={handleDownload}
          />
        )}
      </Suspense>
    </PageContainer>
  );
}
