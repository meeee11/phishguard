import { useMemo } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { BarChart3, Download, ExternalLink } from 'lucide-react';
import { compareCampaigns, type CampaignCompareItem } from '@/api/campaigns';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, EmptyState, Modal, Skeleton } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { downloadCsv } from '@/lib/csv';
import { formatDateTime, formatNumber } from '@/lib/format';
import { fmtRate } from './campaignHelpers';
import { LoadErrorAlert } from './campaignUi';
import { campaignStatusKey, campaignStatusTone } from './statusMeta';

const RATE_SERIES: ReadonlyArray<readonly [TranslationKey, 'open_rate' | 'click_rate' | 'submit_rate', string]> = [
  ['campaign.compare.openRate', 'open_rate', 'bg-info'],
  ['campaign.compare.clickRate', 'click_rate', 'bg-warning'],
  ['campaign.compare.submitRate', 'submit_rate', 'bg-risk'],
];

export function CampaignCompareModal({ open, onOpenChange, campaignIds }: { open: boolean; onOpenChange: (open: boolean) => void; campaignIds: string[] }) {
  const { t } = useT();
  const sortedIds = useMemo(() => [...campaignIds].sort(), [campaignIds]);
  const compareQuery = useQuery({ queryKey: queryKeys.campaigns.compare(sortedIds), queryFn: () => compareCampaigns(sortedIds), enabled: open && sortedIds.length >= 2 });
  const items: CampaignCompareItem[] = compareQuery.data?.campaigns ?? [];

  const handleExportCsv = () => {
    if (!items.length) return;
    downloadCsv(
      'campaigns_compare.csv',
      [t('campaign.col.name'), t('campaign.col.status'), t('campaign.col.targets'), t('campaign.detail.funnel.sent'), t('campaign.detail.funnel.opened'), t('campaign.detail.funnel.clicked'), t('campaign.detail.funnel.downloaded'), t('campaign.detail.funnel.submitted'), t('campaign.compare.openRate'), t('campaign.compare.clickRate'), t('campaign.compare.submitRate'), t('common.createdAt')],
      items.map(i => [i.name, t(campaignStatusKey(i.status)), i.target_count, i.funnel.sent, i.funnel.opened, i.funnel.clicked, i.funnel.downloaded, i.funnel.submitted, fmtRate(i.open_rate), fmtRate(i.click_rate), fmtRate(i.submit_rate), formatDateTime(i.created_at)]),
    );
  };

  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      title={t('campaign.compare.title')}
      description={t('campaign.compare.desc')}
      size="xl"
      footer={
        <>
          <Button variant="secondary" size="sm" disabled={items.length === 0} onClick={handleExportCsv}><Download className="h-3.5 w-3.5" />{t('common.exportCsv')}</Button>
          <Button variant="primary" size="sm" onClick={() => onOpenChange(false)}>{t('common.close')}</Button>
        </>
      }
    >
      {compareQuery.isLoading ? (
        <div className="animate-delayed-reveal space-y-3"><Skeleton className="h-36 w-full rounded-xl" /><Skeleton className="h-44 w-full rounded-xl" /></div>
      ) : compareQuery.isError ? (
        <LoadErrorAlert error={compareQuery.error} onRetry={() => void compareQuery.refetch()} />
      ) : items.length === 0 ? (
        <EmptyState icon={<BarChart3 className="h-5 w-5" />} title={t('common.empty')} description={t('campaign.compare.needTwo')} />
      ) : (
        <div className="space-y-5">
          <div className="rounded-xl border border-border bg-surface-muted/30 p-4">
            <div className="mb-3 flex flex-wrap items-center justify-between gap-2 text-xs">
              <span className="font-semibold text-ink">{t('campaign.compare.title')}</span>
              <div className="flex flex-wrap items-center gap-3 text-[11px] text-ink-secondary">
                {RATE_SERIES.map(([lk, , cls]) => <span key={lk} className="inline-flex items-center gap-1.5"><span className={`h-2.5 w-2.5 rounded-xs ${cls}`} />{t(lk)}</span>)}
              </div>
            </div>
            <div className="space-y-3.5">
              {items.map(item => (
                <div key={item.id} className="space-y-1.5">
                  <div className="flex items-center justify-between gap-2 text-xs">
                    <div className="flex min-w-0 items-center gap-2">
                      <span className="truncate font-medium text-ink">{item.name}</span>
                      <Badge size="sm" tone={campaignStatusTone(item.status)}>{t(campaignStatusKey(item.status))}</Badge>
                    </div>
                    <span className="shrink-0 font-mono text-[11px] text-ink-muted tnum">{fmtRate(item.open_rate)} / {fmtRate(item.click_rate)} / {fmtRate(item.submit_rate)}</span>
                  </div>
                  <div className="space-y-1">
                    {RATE_SERIES.map(([, field, cls]) => (
                      <div key={field} className="flex items-center gap-2">
                        <div className="h-2 flex-1 overflow-hidden rounded-full bg-surface-muted">
                          <div className={`h-full rounded-full ${cls} transition-[width] duration-300`} style={{ width: `${Math.min(100, Math.max(0, item[field]))}%` }} />
                        </div>
                        <span className="w-11 text-right font-mono text-[10px] text-ink-secondary tnum">{fmtRate(item[field])}</span>
                      </div>
                    ))}
                  </div>
                </div>
              ))}
            </div>
          </div>

          <div className="overflow-x-auto overscroll-x-contain rounded-xl border border-border">
            <table className="w-full border-collapse text-left text-xs">
              <thead>
                <tr className="border-b border-border bg-surface-muted/45 text-[11px] font-medium text-ink-muted">
                  <th className="px-3 py-2.5">{t('campaign.col.name')}</th>
                  <th className="px-3 py-2.5 text-right">{t('campaign.col.targets')}</th>
                  <th className="px-3 py-2.5 text-right">{t('campaign.compare.funnelCol')}</th>
                  <th className="px-3 py-2.5 text-right">{t('campaign.compare.openRate')}</th>
                  <th className="px-3 py-2.5 text-right">{t('campaign.compare.clickRate')}</th>
                  <th className="px-3 py-2.5 text-right">{t('campaign.compare.submitRate')}</th>
                  <th className="px-3 py-2.5 text-right">{t('campaign.compare.deptCol')}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border bg-surface">
                {items.map(item => (
                  <tr key={item.id} className="hover:bg-surface-hover/50">
                    <td className="px-3 py-2.5">
                      <div className="flex items-center gap-1.5">
                        <Link to={`/campaigns/${item.id}`} onClick={() => onOpenChange(false)} className="inline-flex items-center gap-1 font-medium text-brand-ink hover:underline">
                          <span className="max-w-[200px] truncate">{item.name}</span><ExternalLink className="h-3 w-3 shrink-0" />
                        </Link>
                        {item.archived_at ? <Badge size="sm" tone="neutral">{t('campaign.status.archived')}</Badge> : null}
                      </div>
                      {item.org_name && <div className="text-[11px] text-ink-muted">{item.org_name}</div>}
                    </td>
                    <td className="px-3 py-2.5 text-right font-mono text-ink-secondary tnum">{formatNumber(item.target_count)}</td>
                    <td className="px-3 py-2.5 text-right font-mono text-ink-secondary tnum">
                      <div>{item.funnel.sent} / {item.funnel.opened} / {item.funnel.clicked} / <span className={item.funnel.submitted > 0 ? 'font-semibold text-risk-ink' : ''}>{item.funnel.submitted}</span></div>
                      {item.funnel.downloaded > 0 && <div className="mt-0.5 text-[10px] text-danger-ink">{t('campaign.records.downloadShort', { count: item.funnel.downloaded })} ({fmtRate(item.funnel.download_rate)})</div>}
                    </td>
                    <td className="px-3 py-2.5 text-right font-mono text-info-ink tnum">{fmtRate(item.open_rate)}</td>
                    <td className="px-3 py-2.5 text-right font-mono text-warning-ink tnum">{fmtRate(item.click_rate)}</td>
                    <td className="px-3 py-2.5 text-right font-mono font-medium text-risk-ink tnum">{fmtRate(item.submit_rate)}</td>
                    <td className="px-3 py-2.5 text-right font-mono text-ink-muted tnum">{formatNumber(item.org_unit_stats?.length ?? 0)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </Modal>
  );
}
