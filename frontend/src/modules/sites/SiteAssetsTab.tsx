import { useMemo, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { FileImage, Star, Trash2, Upload } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { clearSiteFavicon, deleteSiteAsset, listSiteAssets, setSiteFavicon, uploadSiteAsset } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, CopyButton, DataSurface, DataTable, EmptyState, IconButton } from '@/design-system';
import { useT } from '@/i18n';
import { formatBytes, formatDateTime } from '@/lib/format';
import { useConfirmDelete } from '@/lib/useConfirmAction';
import { toastErr } from './siteShared';

const MAX_SITE_ASSET_BYTES = 10 * 1024 * 1024;

export function SiteAssetsTab({ siteId, faviconAssetId, publicUrl, assetsPrefix }: {
  siteId: string; faviconAssetId?: string; publicUrl?: string; assetsPrefix?: string;
}) {
  const cleanPrefix = assetsPrefix?.trim().replace(/^\/+|\/+$/g, '') || 'assets';
  const cleanBase = publicUrl?.replace(/\/+$/, '') ?? '';
  const { t } = useT();
  const qc = useQueryClient();
  const confirmDelete = useConfirmDelete();
  const fileInputRef = useRef<HTMLInputElement>(null);
  const dragDepthRef = useRef(0);
  const [uploading, setUploading] = useState(false);
  const [dragging, setDragging] = useState(false);

  const assetsQuery = useQuery({ queryKey: queryKeys.sites.assets(siteId), queryFn: () => listSiteAssets(siteId), enabled: Boolean(siteId) });

  const handleUploadFiles = async (files: FileList | File[]) => {
    const valid = Array.from(files).filter(f => {
      if (f.size <= MAX_SITE_ASSET_BYTES) return true;
      toast.error(t('sites.detail.assetTooLarge', { name: f.name, maxMb: 10 }));
      return false;
    });
    if (!valid.length) return;
    setUploading(true);
    let okCount = 0;
    let firstErr: unknown = null;
    try {
      for (const f of valid) {
        try { await uploadSiteAsset(siteId, f); okCount += 1; } catch (err) { if (!firstErr) firstErr = err; }
      }
      if (okCount > 0) void qc.invalidateQueries({ queryKey: queryKeys.sites.assets(siteId) });
      if (firstErr) {
        toast.warning(okCount > 0 ? t('common.batchPartial', { succeeded: okCount, failed: valid.length - okCount, error: getErrorMessage(firstErr) }) : getErrorMessage(firstErr));
      } else {
        toast.success(valid.length === 1 ? t('sites.detail.assetUploadedToast') : t('common.batchDone', { succeeded: okCount }));
      }
    } finally { setUploading(false); }
  };

  const setFaviconMutation = useMutation({
    mutationFn: (assetName: string) => (assetName ? setSiteFavicon(siteId, assetName) : clearSiteFavicon(siteId)),
    onSuccess: () => { toast.success(t('sites.detail.faviconUpdatedToast')); void qc.invalidateQueries({ queryKey: queryKeys.sites.detail(siteId) }); },
    onError: toastErr,
  });

  const assetColumns = useMemo<ColumnDef<NonNullable<typeof assetsQuery.data>['assets'][number], unknown>[]>(() => [
    {
      accessorKey: 'name', header: t('attachments.col.name'),
      cell: ({ row: { original: a } }) => (
        <div className="flex items-center gap-2">
          <span className="font-mono text-xs font-medium text-ink">{a.name}</span>
          {faviconAssetId === a.id && <Badge size="sm" tone="brand">Favicon</Badge>}
        </div>
      ),
    },
    { accessorKey: 'content_type', header: t('sites.detail.col.mime'), cell: ({ row }) => <span className="font-mono text-xs text-ink-muted">{row.original.content_type}</span> },
    { accessorKey: 'size_bytes', header: t('attachments.col.size'), cell: ({ row }) => <span className="font-mono text-xs text-ink-muted tnum">{formatBytes(row.original.size_bytes)}</span> },
    { accessorKey: 'created_at', header: t('common.createdAt'), cell: ({ row }) => <span className="font-mono text-xs whitespace-nowrap text-ink-muted tnum">{formatDateTime(row.original.created_at)}</span> },
    {
      id: 'actions', header: t('common.actions'), enableSorting: false,
      cell: ({ row: { original: a } }) => {
        const isFav = faviconAssetId === a.id;
        const relPath = `/${cleanPrefix}/${a.name}`;
        return (
          <div className="flex items-center justify-end gap-1">
            <CopyButton text={relPath} label={t('sites.detail.copyPath')} tooltip={relPath} size="xs" variant="ghost" />
            {cleanBase && <CopyButton text={`${cleanBase}${relPath}`} tooltip={t('sites.detail.copyFullUrl')} />}
            <Button size="xs" variant="ghost" onClick={() => setFaviconMutation.mutate(isFav ? '' : a.name)}>
              <Star className={isFav ? 'h-3.5 w-3.5 fill-brand text-brand' : 'h-3.5 w-3.5 text-ink-muted'} />{t(isFav ? 'sites.detail.clearFavicon' : 'sites.detail.setFavicon')}
            </Button>
            <IconButton label={t('common.delete')} onClick={() => void confirmDelete({ description: t('sites.detail.deleteAssetConfirm', { name: a.name }), invalidate: [queryKeys.sites.assets(siteId)], run: () => deleteSiteAsset(siteId, a.id) })}>
              <Trash2 className="h-3.5 w-3.5 text-danger" />
            </IconButton>
          </div>
        );
      },
    },
  // eslint-disable-next-line react-hooks/exhaustive-deps
  ], [t, faviconAssetId, cleanPrefix, cleanBase, siteId, confirmDelete]);

  return (
    <>
      <input ref={fileInputRef} type="file" multiple className="hidden" onChange={e => { if (e.target.files?.length) void handleUploadFiles(e.target.files); e.target.value = ''; }} />
      <div
        className="relative"
        onDragEnter={e => {
          if (!e.dataTransfer?.types?.includes('Files')) return;
          e.preventDefault();
          dragDepthRef.current += 1;
          setDragging(true);
        }}
        onDragOver={e => {
          if (!e.dataTransfer?.types?.includes('Files')) return;
          e.preventDefault();
          if (!dragging) setDragging(true);
        }}
        onDragLeave={() => {
          dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
          if (dragDepthRef.current === 0) setDragging(false);
        }}
        onDrop={e => {
          e.preventDefault();
          dragDepthRef.current = 0;
          setDragging(false);
          if (!uploading && e.dataTransfer?.files?.length) void handleUploadFiles(e.dataTransfer.files);
        }}
      >
        <DataSurface
          toolbar={
            <>
              <span className="text-xs text-ink-muted">
                {t('sites.detail.assetsHintPrefix')} <code className="font-mono">/{cleanPrefix}/&lt;filename&gt;</code> {t('sites.detail.assetsHintSuffix')}
              </span>
              <Button size="sm" variant="soft" loading={uploading} onClick={() => fileInputRef.current?.click()}><Upload className="h-3.5 w-3.5" />{t('sites.detail.uploadAsset')}</Button>
            </>
          }
        >
          <DataTable
            data={assetsQuery.data?.assets ?? []} rowKey={a => a.id}
            loading={assetsQuery.isLoading} fetching={assetsQuery.isFetching} error={assetsQuery.error} onRetry={() => void assetsQuery.refetch()}
            emptyState={
              <EmptyState
                icon={<FileImage className="h-5 w-5" />}
                title={t('sites.detail.emptyAssets')}
                description={t('sites.detail.emptyAssetsDesc')}
                action={
                  <Button size="sm" variant="primary" loading={uploading} onClick={() => fileInputRef.current?.click()}>
                    <Upload className="h-3.5 w-3.5" />{t('sites.detail.uploadAsset')}
                  </Button>
                }
                className="py-10"
              />
            }
            columns={assetColumns}
          />
        </DataSurface>

        {dragging && (
          <div className="pointer-events-none absolute inset-0 z-20 flex flex-col items-center justify-center gap-1.5 rounded-xl border-2 border-dashed border-brand bg-brand-soft/85 px-6 text-center backdrop-blur-[2px]">
            <span className="flex h-10 w-10 items-center justify-center rounded-xl border border-brand-border bg-surface text-brand-ink shadow-xs">
              <Upload className="h-5 w-5" aria-hidden />
            </span>
            <p className="text-sm font-semibold text-brand-ink">{t('sites.detail.assetsDropTitle')}</p>
            <p className="text-xs text-ink-secondary">{t('sites.detail.assetsDropDesc')}</p>
          </div>
        )}
      </div>
    </>
  );
}
