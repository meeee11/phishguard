import { useMemo, useRef, useState } from 'react';
import { Archive, ArchiveRestore, Download, FileCheck2, Upload } from 'lucide-react';
import { downloadCampaignArchiveZip, restoreCampaign } from '@/api/campaigns';
import type { Campaign } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle, useConfirm } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { formatBytes, formatDateTime, formatNumber } from '@/lib/format';
import { useAppMutation } from '@/lib/useAppMutation';
import { confirmArchiveAction, runBlobDownload } from './campaignHelpers';

const ARCHIVE_COUNT_DEFS: ReadonlyArray<readonly [TranslationKey, (s: Record<string, number>) => number]> = [
  ['campaign.archive.count.targets', s => s.campaign_targets ?? 0],
  ['campaign.archive.count.events', s => (s.campaign_events ?? 0) + (s.campaign_events_archive ?? 0)],
  ['campaign.archive.count.logs', s => s.campaign_send_logs ?? 0],
  ['campaign.archive.count.jobs', s => s.campaign_send_jobs ?? 0],
  ['campaign.archive.count.flow', s => s.flow_sessions ?? 0],
  ['campaign.archive.count.audits', s => s.payload_builds ?? 0],
  ['campaign.archive.count.issued', s => s.issued_payloads ?? 0],
  ['campaign.archive.count.drops', s => s.drop_events ?? 0],
  ['campaign.archive.count.payloads', s => s.payloads ?? 0],
];

function parseArchiveSummary(raw?: string): Record<string, number> {
  if (!raw) return {};
  try {
    const p: unknown = JSON.parse(raw);
    if (!p || typeof p !== 'object') return {};
    return Object.fromEntries(Object.entries(p as Record<string, unknown>).filter(([, v]) => typeof v === 'number' && Number.isFinite(v)).map(([k, v]) => [k, v as number]));
  } catch { return {}; }
}

export function CampaignArchivePanel({ campaign }: { campaign: Campaign }) {
  const { t } = useT();
  const { confirm } = useConfirm();
  const fileRef = useRef<HTMLInputElement>(null);
  const [downloading, setDownloading] = useState(false);

  const summary = useMemo(() => parseArchiveSummary(campaign.archive_summary), [campaign.archive_summary]);
  const contentRows = useMemo(() => ARCHIVE_COUNT_DEFS.map(([labelKey, pick]) => ({ labelKey, count: pick(summary) })).filter(r => r.count > 0), [summary]);
  const hasReport = (summary.report ?? 0) > 0;
  const inv = [queryKeys.campaigns.all, queryKeys.dashboard.all] as const;

  const restoreServer = useAppMutation({ mutationFn: () => restoreCampaign(campaign.id), successToast: t('campaign.detail.restoredToast'), errorFallback: t('common.opFailed'), invalidate: inv });
  const restoreUpload = useAppMutation({
    mutationFn: (file: File) => restoreCampaign(campaign.id, file),
    successToast: t('campaign.detail.restoredToast'), errorFallback: t('common.opFailed'), invalidate: inv,
    onSettled: () => { if (fileRef.current) fileRef.current.value = ''; },
  });
  const busy = restoreServer.isPending || restoreUpload.isPending;

  const handleDownload = async () => {
    setDownloading(true);
    await runBlobDownload(() => downloadCampaignArchiveZip(campaign.id), { errorMsg: t('common.opFailed') });
    setDownloading(false);
  };

  const handleUploadSelected = async (file: File) => {
    const ok = await confirm({
      title: t('campaign.archive.uploadConfirmTitle'),
      description: t('campaign.archive.uploadConfirmDesc', { filename: file.name, size: formatBytes(file.size), name: campaign.name }),
      confirmLabel: t('campaign.action.restore'),
    });
    if (!ok) { if (fileRef.current) fileRef.current.value = ''; return; }
    restoreUpload.mutate(file);
  };

  return (
    <div className="space-y-5">
      <Card>
        <CardHeader>
          <div className="min-w-0">
            <CardTitle className="flex items-center gap-2"><Archive className="h-4 w-4 shrink-0 text-brand" />{t('campaign.archive.panelTitle')}</CardTitle>
            <CardDescription className="mt-1">{t('campaign.archive.panelDesc')}</CardDescription>
          </div>
          <Button size="sm" variant="primary" loading={downloading} onClick={() => void handleDownload()}><Download className="h-3.5 w-3.5" />{t('campaign.action.downloadArchive')}</Button>
        </CardHeader>

        <CardContent className="space-y-4">
          <dl className="grid gap-4 rounded-lg border border-border bg-surface-muted/35 p-4 sm:grid-cols-3">
            <div><dt className="text-xs text-ink-muted">{t('campaign.archive.archivedAt')}</dt><dd className="mt-1 font-mono text-sm font-medium text-ink tnum">{formatDateTime(campaign.archived_at)}</dd></div>
            <div><dt className="text-xs text-ink-muted">{t('campaign.archive.zipSize')}</dt><dd className="mt-1 font-mono text-sm font-medium text-ink tnum">{campaign.archive_size ? formatBytes(campaign.archive_size) : '—'}</dd></div>
            <div>
              <dt className="text-xs text-ink-muted">{t('campaign.archive.reportStatus')}</dt>
              <dd className="mt-1"><Badge size="sm" tone={hasReport ? 'success' : 'neutral'}>{hasReport && <FileCheck2 className="h-3 w-3" />}{t(hasReport ? 'campaign.archive.reportIncluded' : 'campaign.archive.reportNotIncluded')}</Badge></dd>
            </div>
          </dl>
          {contentRows.length > 0 && (
            <div className="space-y-2">
              <div className="text-xs font-medium text-ink-muted">{t('campaign.archive.contents')}</div>
              <div className="flex flex-wrap gap-2">
                {contentRows.map(row => (
                  <div key={row.labelKey} className="inline-flex items-center gap-1.5 rounded-md border border-border bg-surface px-2.5 py-1 text-xs">
                    <span className="text-ink-muted">{t(row.labelKey)}</span>
                    <span className="font-mono font-semibold text-ink tnum">{formatNumber(row.count)}</span>
                  </div>
                ))}
              </div>
            </div>
          )}
        </CardContent>

        <CardFooter className="flex-wrap justify-between gap-3">
          <p className="text-xs text-ink-muted">{t('campaign.archive.restoreHint')}</p>
          <Button size="sm" variant="secondary" disabled={busy} loading={restoreServer.isPending} onClick={() => void confirmArchiveAction('restore', campaign.name, confirm, t).then(ok => { if (ok) restoreServer.mutate(); })}>
            <ArchiveRestore className="h-3.5 w-3.5" />{t('campaign.archive.restoreFromServer')}
          </Button>
        </CardFooter>
      </Card>

      <Card>
        <CardHeader>
          <div className="min-w-0">
            <CardTitle className="flex items-center gap-2"><Upload className="h-4 w-4 shrink-0 text-ink-muted" />{t('campaign.archive.uploadTitle')}</CardTitle>
            <CardDescription className="mt-1">{t('campaign.archive.uploadDesc')}</CardDescription>
          </div>
          <div className="shrink-0">
            <input ref={fileRef} type="file" accept=".zip,application/zip,application/x-zip-compressed" aria-label={t('campaign.archive.uploadBtn')} className="hidden" onChange={e => { const f = e.target.files?.[0]; if (f) void handleUploadSelected(f); }} />
            <Button size="sm" variant="secondary" disabled={busy} loading={restoreUpload.isPending} onClick={() => fileRef.current?.click()}>
              <Upload className="h-3.5 w-3.5" />{t(restoreUpload.isPending ? 'campaign.archive.uploading' : 'campaign.archive.uploadBtn')}
            </Button>
          </div>
        </CardHeader>
      </Card>
    </div>
  );
}
