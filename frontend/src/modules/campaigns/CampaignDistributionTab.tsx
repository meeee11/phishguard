import { useCallback, useEffect, useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import type { ColumnDef } from '@/design-system';
import { Copy, Download, Link2, QrCode } from 'lucide-react';
import {
  campaignDownloads, downloadTargetAttachment, exportTargetAttachmentsZip,
  generateTargetLinks, getAttachmentDistStatus, listTargetLinks, revokeTargetLinks,
} from '@/api/campaigns';
import { getErrorMessage, triggerBlobDownload } from '@/api/client';
import { fetchSampleQrBlob } from '@/api/content';
import { queryKeys } from '@/api/queryKeys';
import {
  Alert, Badge, Button, Card, CardDescription, CardHeader, CardTitle, Checkbox, CopyButton,
  DataSurface, DataTable, EmptyState, Modal, Pagination, SearchInput, SelectionBar, Spinner, useConfirm,
} from '@/design-system';
import { useT } from '@/i18n';
import { copyWithToast } from '@/lib/clipboard';
import { exportSelectedCsv } from '@/lib/csv';
import { useAppMutation } from '@/lib/useAppMutation';
import { useTableState } from '@/lib/useTableState';
import { runBlobDownload, useExportAction } from './campaignHelpers';
import { TargetCell } from './campaignUi';

export function CampaignDistributionTab({ campaignId }: { campaignId: string }) {
  const { t } = useT();
  const navigate = useNavigate();
  const { confirm } = useConfirm();
  const exp = useExportAction();
  const tbl = useTableState('campaign-links', 20);
  const [markSent, setMarkSent] = useState(false);
  const [exportingZip, setExportingZip] = useState<'all' | 'selected' | null>(null);
  const [qrTarget, setQrTarget] = useState<{ email: string; url: string } | null>(null);
  const [qrState, setQrState] = useState<{ loading: boolean; error: string | null; blob: Blob | null; dataUrl: string | null }>({ loading: false, error: null, blob: null, dataUrl: null });

  useEffect(() => {
    if (!qrTarget) { setQrState({ loading: false, error: null, blob: null, dataUrl: null }); return; }
    let cancelled = false;
    setQrState({ loading: true, error: null, blob: null, dataUrl: null });
    void fetchSampleQrBlob(qrTarget.url)
      .then(blob => new Promise<{ blob: Blob; dataUrl: string }>((resolve, reject) => {
        const reader = new FileReader();
        reader.onload = () => (typeof reader.result === 'string' ? resolve({ blob, dataUrl: reader.result }) : reject(new Error(t('campaign.detail.dist.qrDecodeFailed'))));
        reader.onerror = () => reject(new Error(t('campaign.detail.dist.qrReadFailed')));
        reader.readAsDataURL(blob);
      }))
      .then(({ blob, dataUrl }) => { if (!cancelled) setQrState({ loading: false, error: null, blob, dataUrl }); })
      .catch(err => { if (!cancelled) setQrState({ loading: false, error: getErrorMessage(err), blob: null, dataUrl: null }); });
    return () => { cancelled = true; };
  }, [qrTarget, t]);

  const linksQuery = useQuery({
    queryKey: queryKeys.campaigns.links(campaignId, tbl.page, tbl.pageSize, tbl.debouncedSearch),
    queryFn: () => listTargetLinks(campaignId, tbl.page, tbl.pageSize, tbl.debouncedSearch),
    enabled: Boolean(campaignId),
    placeholderData: prev => prev,
  });
  const attachStatusQuery = useQuery({ queryKey: queryKeys.campaigns.attachmentStatus(campaignId), queryFn: () => getAttachmentDistStatus(campaignId), enabled: Boolean(campaignId) });

  const linksInv = [queryKeys.campaigns.sub(campaignId, 'links'), queryKeys.campaigns.funnel(campaignId), queryKeys.campaigns.sub(campaignId, 'targets'), queryKeys.campaigns.sub(campaignId, 'stats')] as const;
  const generateAll = useAppMutation({ mutationFn: () => generateTargetLinks(campaignId, { targets: [], all: true, mark_sent: markSent }), successToast: r => t('campaign.detail.generatedLinksToast', { count: r.links.length }), errorFallback: t('common.opFailed'), invalidate: linksInv });
  const generateSelected = useAppMutation({ mutationFn: (targets: string[]) => generateTargetLinks(campaignId, { targets, all: false, mark_sent: markSent }), successToast: r => t('campaign.detail.generatedLinksToast', { count: r.links.length }), errorFallback: t('common.opFailed'), invalidate: linksInv, onSuccess: () => tbl.setSelectedIds([]) });
  const revokeMutation = useAppMutation({ mutationFn: (targets: string[]) => revokeTargetLinks(campaignId, targets), successToast: r => t('campaign.detail.revokedLinksToast', { count: r.revoked }), errorFallback: t('common.opFailed'), invalidate: linksInv, onSuccess: () => tbl.setSelectedIds([]) });

  const handleExportSelectedCsv = () => {
    exportSelectedCsv(
      tbl.selectedIds, linksQuery.data?.data ?? [], r => r.target_id, `campaign_${campaignId}_links_selected.csv`,
      [t('campaign.detail.dist.col.target'), t('campaign.detail.dist.col.latestUrl'), t('campaign.dist.col.activeLinks'), t('campaign.dist.col.revokedLinks')],
      r => [r.email, r.url || '', r.active_links, r.revoked_links],
    );
  };

  const handleExportZip = async (all: boolean) => {
    if (exportingZip || (!all && !tbl.selectedIds.length)) return;
    const ok = await confirm({
      title: t('campaign.detail.dist.exportZipConfirmTitle'),
      description: all ? t(markSent ? 'campaign.detail.dist.exportAllZipMarkSentDesc' : 'campaign.detail.dist.exportAllZipDesc') : t(markSent ? 'campaign.detail.dist.exportSelectedZipMarkSentDesc' : 'campaign.detail.dist.exportSelectedZipDesc', { count: tbl.selectedIds.length }),
      confirmLabel: t(all ? 'campaign.detail.dist.exportAllZip' : 'common.exportSelectedZip'),
    });
    if (!ok) return;
    setExportingZip(all ? 'all' : 'selected');
    const done = await runBlobDownload(() => exportTargetAttachmentsZip(campaignId, { targets: all ? [] : tbl.selectedIds, all, mark_sent: markSent }), { loadingMsg: t('campaign.detail.dist.buildingZip'), successMsg: t('campaign.detail.dist.zipDownloaded') });
    if (done && !all) tbl.setSelectedIds([]);
    setExportingZip(null);
  };

  const handleGenerate = async (all: boolean) => {
    if (!all && !tbl.selectedIds.length) return;
    const ok = await confirm({
      title: t(all ? 'campaign.detail.dist.generateAllConfirmTitle' : 'campaign.detail.dist.generateSelectedConfirmTitle'),
      description: all ? t(markSent ? 'campaign.detail.dist.generateAllMarkSentDesc' : 'campaign.detail.dist.generateAllConfirmDesc') : t(markSent ? 'campaign.detail.dist.generateSelectedMarkSentDesc' : 'campaign.detail.dist.generateSelectedConfirmDesc', { count: tbl.selectedIds.length }),
      confirmLabel: t(all ? 'campaign.detail.dist.generateAll' : 'common.generateSelectedLinks'),
    });
    if (!ok) return;
    if (all) generateAll.mutate(); else generateSelected.mutate(tbl.selectedIds);
  };

  const confirmRevoke = useCallback((targets: string[], description: string) => {
    void confirm({ title: t('campaign.detail.dist.revokeConfirmTitle'), description, confirmLabel: t('campaign.detail.dist.revoke'), danger: true }).then(ok => { if (ok) revokeMutation.mutate(targets); });
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [confirm, t]);

  const attachEnabled = Boolean(attachStatusQuery.data?.enabled);

  const linkColumns = useMemo<ColumnDef<NonNullable<typeof linksQuery.data>['data'][number], unknown>[]>(() => [
    { accessorKey: 'email', header: t('campaign.detail.dist.col.target'), cell: ({ row: { original: r } }) => <TargetCell email={r.email} sub={t('campaign.detail.dist.linkStats', { active: r.active_links, revoked: r.revoked_links })} /> },
    {
      accessorKey: 'url', header: t('campaign.detail.dist.col.latestUrl'),
      cell: ({ row: { original: r } }) =>
        r.url ? (
          <div className="flex items-center gap-1.5">
            <code className="max-w-md truncate rounded bg-surface-muted px-2 py-0.5 font-mono text-[11px] text-ink">{r.url}</code>
            <CopyButton text={r.url} stopPropagation />
            <Button size="iconSm" variant="ghost" title={t('campaign.detail.dist.qrCode')} aria-label={t('campaign.detail.dist.qrCode')} onClick={() => setQrTarget({ email: r.email, url: r.url! })}><QrCode className="h-3.5 w-3.5" /></Button>
          </div>
        ) : <span className="text-xs text-ink-muted">—</span>,
    },
    {
      id: 'actions', header: t('common.actions'), enableSorting: false,
      cell: ({ row: { original: r } }) => (
        <div className="flex items-center justify-end gap-1">
          {!r.url && (
            <Button size="xs" variant="soft" loading={generateSelected.isPending && generateSelected.variables?.includes(r.target_id)} onClick={() => generateSelected.mutate([r.target_id])}>
              <Link2 className="h-3 w-3" />{t('campaign.detail.dist.generateOne')}
            </Button>
          )}
          {attachEnabled && (
            <Button size="xs" variant="secondary" onClick={() => void runBlobDownload(() => downloadTargetAttachment(campaignId, r.target_id), { loadingMsg: t('campaign.detail.dist.buildingExe'), successMsg: t('campaign.detail.dist.downloadOk') })}>
              <Download className="h-3 w-3" />EXE
            </Button>
          )}
          {r.active_links > 0 && (
            <Button size="xs" variant="ghost" className="text-danger-ink hover:bg-danger-soft" onClick={() => confirmRevoke([r.target_id], t('campaign.detail.dist.revokeOneConfirmDesc', { email: r.email }))}>
              {t('campaign.detail.dist.revoke')}
            </Button>
          )}
        </div>
      ),
    },
  // eslint-disable-next-line react-hooks/exhaustive-deps
  ], [t, campaignId, attachEnabled, confirmRevoke, generateSelected.isPending, generateSelected.variables]);

  return (
    <div className="space-y-6">
      {attachStatusQuery.data && (
        <Card>
          <CardHeader>
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <CardTitle>{t('campaign.detail.dist.attachTitle')}</CardTitle>
                <Badge size="sm" tone={attachEnabled ? 'success' : 'neutral'} dot>{t(attachEnabled ? 'common.enabled' : 'common.disabled')}</Badge>
              </div>
              <CardDescription>{attachEnabled ? t('campaign.detail.dist.attachEnabledDesc') : attachStatusQuery.data.reason || t('campaign.detail.dist.attachDisabledDesc')}</CardDescription>
            </div>
            {attachEnabled ? (
              <Button size="sm" variant="secondary" loading={exportingZip === 'all'} onClick={() => void handleExportZip(true)}><Download className="h-3.5 w-3.5" />{t('campaign.detail.dist.exportAllZip')}</Button>
            ) : (
              <div className="flex flex-wrap items-center gap-2">
                <Button size="sm" variant="secondary" onClick={() => void navigate('/templates')}>{t('campaign.detail.dist.goTemplates')}</Button>
                <Button size="sm" variant="secondary" onClick={() => void navigate('/builder')}>{t('campaign.detail.dist.goBuilder')}</Button>
              </div>
            )}
          </CardHeader>
        </Card>
      )}

      <DataSurface
        toolbar={
          <>
            <div className="flex w-full min-w-0 flex-wrap items-center gap-2 sm:w-auto">
              <SearchInput value={tbl.search} onChange={tbl.setSearchReset} placeholder={t('campaign.detail.dist.searchPlaceholder')} className="w-full sm:w-56" />
              {tbl.search.trim() && !(!linksQuery.isLoading && (linksQuery.data?.data.length ?? 0) === 0) && (
                <Button size="sm" variant="ghost" onClick={() => { tbl.setSearch(''); tbl.setPage(1); }}>{t('common.resetFilters')}</Button>
              )}
            </div>
            <div className="flex flex-wrap items-center gap-2.5">
              <Checkbox checked={markSent} onCheckedChange={setMarkSent} label={t('campaign.detail.dist.markSent')} />
              <Button
                size="sm"
                variant="secondary"
                loading={exp.isExporting('links')}
                onClick={() => void exp.runExport('links', () => campaignDownloads.linksCsv(campaignId, tbl.debouncedSearch))}
              >
                {!exp.isExporting('links') && <Download className="h-3.5 w-3.5" />}
                {t('campaign.detail.dist.exportLinksCsv')}
              </Button>
              <Button size="sm" variant="soft" loading={generateAll.isPending} onClick={() => void handleGenerate(true)}><Link2 className="h-3.5 w-3.5" />{t('campaign.detail.dist.generateAll')}</Button>
            </div>
          </>
        }
        footer={<Pagination page={tbl.page} pageSize={tbl.pageSize} total={linksQuery.data?.total ?? 0} onPageChange={tbl.setPage} onPageSizeChange={tbl.setPageSize} />}
      >
        <SelectionBar count={tbl.selectedIds.length} onClear={() => tbl.setSelectedIds([])}>
          <Button size="xs" variant="primary" loading={generateSelected.isPending} onClick={() => void handleGenerate(false)}><Link2 className="h-3 w-3" />{t('common.generateSelectedLinks')}</Button>
          {attachEnabled && <Button size="xs" variant="secondary" loading={exportingZip === 'selected'} onClick={() => void handleExportZip(false)}><Download className="h-3 w-3" />{t('common.exportSelectedZip')}</Button>}
          <Button size="xs" variant="secondary" onClick={handleExportSelectedCsv}><Download className="h-3 w-3" />{t('common.exportSelectedCsv')}</Button>
          <Button size="xs" variant="dangerOutline" loading={revokeMutation.isPending} onClick={() => confirmRevoke(tbl.selectedIds, t('campaign.detail.dist.revokeBatchConfirmDesc', { count: tbl.selectedIds.length }))}>{t('common.revokeSelectedLinks')}</Button>
        </SelectionBar>
        <DataTable
          selectable selectedIds={tbl.selectedIds} onSelectionChange={tbl.setSelectedIds}
          data={linksQuery.data?.data ?? []} rowKey={r => r.target_id}
          loading={linksQuery.isLoading} error={linksQuery.error} onRetry={() => void linksQuery.refetch()}
          emptyState={
            <EmptyState
              title={tbl.search.trim() ? t('common.noResults') : t('campaign.detail.dist.emptyLinks')}
              action={tbl.search.trim() ? <Button size="sm" variant="secondary" onClick={() => { tbl.setSearch(''); tbl.setPage(1); }}>{t('common.resetFilters')}</Button> : undefined}
              className="py-10"
            />
          }
          columns={linkColumns}
        />
      </DataSurface>

      <Modal
        open={qrTarget !== null}
        onOpenChange={open => { if (!open) setQrTarget(null); }}
        title={t('campaign.detail.dist.qrModalTitle')}
        description={qrTarget?.email}
        size="sm"
        footer={
          <>
            <Button variant="secondary" size="sm" onClick={() => setQrTarget(null)}>{t('common.close')}</Button>
            {qrTarget && <Button variant="secondary" size="sm" onClick={() => void copyWithToast(qrTarget.url, t('common.copied'), t('common.copyFailed'))}><Copy className="h-3.5 w-3.5" />{t('common.copy')}</Button>}
            <Button variant="primary" size="sm" disabled={!qrState.blob} onClick={() => { if (qrState.blob && qrTarget) triggerBlobDownload(qrState.blob, `qr-${qrTarget.email.replace(/[^a-zA-Z0-9._-]+/g, '_')}.png`); }}>
              <Download className="h-3.5 w-3.5" />{t('campaign.detail.dist.downloadQrPng')}
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <div className="flex min-h-[220px] items-center justify-center rounded-xl border border-border bg-surface-muted/40 p-4">
            {qrState.loading ? <Spinner size={20} /> : qrState.error ? <Alert tone="danger" title={t('common.loadFailed')}>{qrState.error}</Alert> : qrState.dataUrl ? <img src={qrState.dataUrl} alt={t('campaign.detail.dist.qrCode')} className="h-52 w-52 rounded-lg border border-border-strong bg-white p-2 shadow-xs" /> : null}
          </div>
          {qrTarget && <div className="rounded-lg border border-border bg-surface-muted/45 px-2.5 py-2 font-mono text-[11px] break-all text-ink-secondary select-all">{qrTarget.url}</div>}
        </div>
      </Modal>
    </div>
  );
}
