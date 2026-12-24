import { Link } from 'react-router-dom';
import { Plus, Send } from 'lucide-react';
import type { DashboardSummary } from '@/api/generated';
import { Button } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatNumber, formatPercent, toDate } from '@/lib/format';

function formatShortSchedule(value: number | string | null | undefined): string {
  const d = toDate(value);
  if (!d) return '';
  const p = (n: number) => String(n).padStart(2, '0');
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

export function CampaignMetricStrip({
  summary,
  onSelectStatus,
}: {
  summary: DashboardSummary;
  onSelectStatus: (status: '' | 'running' | 'scheduled') => void;
}) {
  const { t } = useT();
  const totalCampaigns = summary.campaign_total ?? 0;
  const sc = summary.status_counts ?? {};
  const running = sc.running ?? 0;
  const scheduled = sc.scheduled ?? 0;
  const draft = sc.draft ?? 0;
  const completed = sc.completed ?? 0;

  const wf = summary.workspace_funnel;
  const sent = wf?.sent ?? 0;
  const failed = wf?.failed ?? 0;
  const clicked = wf?.clicked ?? 0;
  const submitted = wf?.submitted ?? 0;
  const attempted = sent + failed;
  const beaconHits = summary.campaign_beacon_hits ?? 0;
  const triggered = submitted + beaconHits;
  const pendingQueue = (summary.pending_jobs ?? 0) + (summary.running_jobs ?? 0);

  const orgPeople = summary.org_people_total ?? 0;
  const uniqueCovered = summary.unique_targets_covered ?? 0;
  const smtpTotal = (summary.smtp_account_total ?? 0) + (summary.smtp_pool_total ?? 0);
  const siteTotal = summary.site_total ?? 0;
  const runningSites = summary.running_site_total ?? 0;
  const beaconHosts = summary.beacon_host_total ?? 0;

  const isEmpty = totalCampaigns === 0 && (summary.archived_total ?? 0) === 0;
  const nextSchedStr = formatShortSchedule(summary.next_scheduled_at);

  const activeSub = isEmpty
    ? t('campaign.list.metricActiveEmpty')
    : scheduled > 0
      ? `${t('campaign.list.metricScheduledSub', { count: scheduled })}${nextSchedStr ? ` · ${nextSchedStr}` : ''}`
      : t('campaign.list.metricIdleSub', { draft, completed });

  const queueLabel = pendingQueue > 0
    ? t('campaign.list.queueBusy', { count: pendingQueue })
    : t('campaign.list.queueIdle');

  const coveragePct = orgPeople > 0 ? formatPercent(Math.min(uniqueCovered, orgPeople), orgPeople, 1) : '';

  return (
    <div className="mb-5 grid grid-cols-1 overflow-hidden rounded-xl border border-border-strong/80 bg-surface shadow-card divide-y divide-border-strong/60 @xl/page:grid-cols-2 @xl/page:divide-y-0 @4xl/page:grid-cols-4 @4xl/page:divide-x">
      {/* 1. Active & Scheduled */}
      <button
        type="button"
        onClick={() => onSelectStatus(running > 0 ? 'running' : scheduled > 0 ? 'scheduled' : '')}
        className="group flex flex-col justify-between px-5 py-4 text-left transition-colors hover:bg-surface-muted/50 @xl/page:border-r @xl/page:border-b @xl/page:border-border-strong/60 @4xl/page:border-r-0 @4xl/page:border-b-0"
      >
        <div className="text-xs font-semibold text-ink-secondary">{t('campaign.list.metricActive')}</div>
        <div className="mt-2 flex items-baseline gap-1.5">
          {isEmpty ? (
            <span className="text-2xl leading-none font-medium text-ink-muted">—</span>
          ) : running > 0 || scheduled === 0 ? (
            <>
              <span className="font-mono text-2xl leading-none font-bold tracking-tight text-ink tnum">{formatNumber(running)}</span>
              <span className="text-xs font-medium text-ink-secondary">{t('campaign.list.metricRunningUnit')}</span>
            </>
          ) : (
            <>
              <span className="font-mono text-2xl leading-none font-bold tracking-tight text-ink tnum">{formatNumber(scheduled)}</span>
              <span className="text-xs font-medium text-ink-secondary">{t('campaign.list.metricScheduledUnit')}</span>
            </>
          )}
        </div>
        <div className="mt-2 truncate text-xs text-ink-secondary tnum" title={activeSub}>{activeSub}</div>
      </button>

      {/* 2. Delivery & Rate */}
      <div className="flex flex-col justify-between px-5 py-4 @xl/page:border-b @xl/page:border-border-strong/60 @4xl/page:border-b-0">
        <div className="text-xs font-semibold text-ink-secondary">{t('campaign.list.metricDelivery')}</div>
        <div className="mt-2 flex items-baseline gap-2">
          {attempted === 0 ? (
            <span className="text-2xl leading-none font-medium text-ink-muted">—</span>
          ) : (
            <>
              <span className="font-mono text-2xl leading-none font-bold tracking-tight text-ink tnum">
                {formatPercent(sent, attempted, 1)}
              </span>
              <span className="truncate font-mono text-xs font-medium text-ink-secondary tnum">
                {t('campaign.list.metricDeliveryRatio', { sent: formatNumber(sent), total: formatNumber(attempted) })}
              </span>
            </>
          )}
        </div>
        <div className="mt-2 truncate text-xs text-ink-secondary tnum">
          {attempted === 0
            ? t('campaign.list.metricDeliveryEmpty')
            : t('campaign.list.metricDeliverySub', { failed: formatNumber(failed), queue: queueLabel })}
        </div>
      </div>

      {/* 3. Compromise Rate (sole danger focal metric) */}
      <div className="flex flex-col justify-between px-5 py-4 @xl/page:border-r @xl/page:border-border-strong/60 @4xl/page:border-r-0">
        <div className="text-xs font-semibold text-ink-secondary">{t('campaign.list.metricCompromise')}</div>
        <div className="mt-2 flex items-baseline gap-2">
          {sent === 0 ? (
            <span className="text-2xl leading-none font-medium text-ink-muted">—</span>
          ) : (
            <>
              <span className={cn('font-mono text-2xl leading-none font-bold tracking-tight tnum', triggered > 0 ? 'text-danger' : 'text-ink')}>
                {formatPercent(triggered, sent, 1)}
              </span>
              <span className="truncate text-xs font-medium text-ink-secondary tnum">
                {t('campaign.list.metricCompromiseUnit', { count: formatNumber(triggered) })}
              </span>
            </>
          )}
        </div>
        <div className="mt-2 truncate text-xs text-ink-secondary tnum">
          {sent === 0
            ? t('campaign.list.metricCompromiseEmpty')
            : t('campaign.list.metricCompromiseSub', {
              clickRate: formatPercent(clicked, sent, 1),
              submitted: formatNumber(submitted),
              beacon: formatNumber(beaconHits),
            })}
        </div>
      </div>

      {/* 4. Audience Coverage & Infrastructure */}
      <div className="flex flex-col justify-between px-5 py-4">
        <div className="text-xs font-semibold text-ink-secondary">{t('campaign.list.metricCoverage')}</div>
        <div className="mt-2 flex items-baseline gap-2">
          {isEmpty ? (
            <span className="text-2xl leading-none font-medium text-ink-muted">—</span>
          ) : orgPeople > 0 ? (
            <>
              <span className="font-mono text-2xl leading-none font-bold tracking-tight text-ink tnum">{coveragePct}</span>
              <span className="truncate font-mono text-xs font-medium text-ink-secondary tnum">
                {t('campaign.list.metricCoverageRatio', { covered: formatNumber(uniqueCovered), total: formatNumber(orgPeople) })}
              </span>
            </>
          ) : (
            <>
              <span className="font-mono text-2xl leading-none font-bold tracking-tight text-ink tnum">{formatNumber(summary.target_total ?? 0)}</span>
              <span className="text-xs font-medium text-ink-secondary">{t('campaign.list.metricCoverageTargetsUnit')}</span>
            </>
          )}
        </div>
        <div className="mt-2 truncate text-xs text-ink-secondary tnum">
          {isEmpty
            ? (orgPeople > 0
              ? t('campaign.list.metricCoverageEmpty', { count: formatNumber(orgPeople) })
              : t('campaign.list.metricCoverageNoPeople'))
            : t('campaign.list.metricCoverageSub', {
              smtp: formatNumber(smtpTotal),
              sites: `${runningSites}/${siteTotal}`,
              hosts: formatNumber(beaconHosts),
            })}
        </div>
      </div>
    </div>
  );
}

export function CampaignReadinessEmptyState({
  summary,
  onCreateNew,
  onOpenKits,
}: {
  summary?: DashboardSummary;
  onCreateNew: () => void;
  onOpenKits: () => void;
}) {
  const { t } = useT();
  const smtpTotal = (summary?.smtp_account_total ?? 0) + (summary?.smtp_pool_total ?? 0);
  const siteTotal = summary?.site_total ?? 0;
  const runningSites = summary?.running_site_total ?? 0;
  const orgPeople = summary?.org_people_total ?? 0;

  return (
    <div className="flex flex-col items-center justify-center px-6 py-16 text-center">
      <div className="flex h-11 w-11 items-center justify-center rounded-xl border border-border-strong/75 bg-surface-muted/70 text-ink shadow-xs">
        <Send className="h-4.5 w-4.5" />
      </div>
      <h3 className="mt-4 text-sm font-semibold text-ink">{t('campaign.list.emptyTitle')}</h3>
      <p className="mt-1.5 max-w-md text-xs leading-relaxed text-ink-secondary">
        {t('campaign.list.emptyReadinessDesc')}
      </p>

      {summary && (
        <div className="mt-5 inline-flex max-w-full flex-wrap items-center justify-center gap-x-3 gap-y-1.5 rounded-full border border-border-strong/75 bg-surface-muted/60 px-4 py-1.5 text-xs font-medium text-ink">
          <span className="inline-flex items-center gap-1.5">
            <span className={cn('h-1.5 w-1.5 rounded-full', smtpTotal > 0 ? 'bg-success' : 'bg-warning')} />
            {smtpTotal > 0 ? (
              <span>{t('campaign.list.readySmtpOk', { count: formatNumber(smtpTotal) })}</span>
            ) : (
              <>
                <span>{t('campaign.list.readySmtpMissing')}</span>
                <Link to="/smtp" className="font-medium text-brand-ink hover:underline">{t('campaign.list.readyConfigureLink')}</Link>
              </>
            )}
          </span>

          <span aria-hidden className="hidden h-3 w-px bg-border sm:inline-block" />

          <span className="inline-flex items-center gap-1.5">
            <span className={cn('h-1.5 w-1.5 rounded-full', runningSites > 0 ? 'bg-success' : 'bg-warning')} />
            {runningSites > 0 ? (
              <span>{t('campaign.list.readySiteOk', { count: formatNumber(runningSites) })}</span>
            ) : siteTotal > 0 ? (
              <>
                <span>{t('campaign.list.readySiteStopped', { count: formatNumber(siteTotal) })}</span>
                <Link to="/sites" className="font-medium text-brand-ink hover:underline">{t('campaign.list.readyStartLink')}</Link>
              </>
            ) : (
              <>
                <span>{t('campaign.list.readySiteMissing')}</span>
                <Link to="/sites" className="font-medium text-brand-ink hover:underline">{t('campaign.list.readyConfigureLink')}</Link>
              </>
            )}
          </span>

          <span aria-hidden className="hidden h-3 w-px bg-border sm:inline-block" />

          <span className="inline-flex items-center gap-1.5">
            <span className={cn('h-1.5 w-1.5 rounded-full', orgPeople > 0 ? 'bg-success' : 'bg-warning')} />
            {orgPeople > 0 ? (
              <span>{t('campaign.list.readyAudienceOk', { count: formatNumber(orgPeople) })}</span>
            ) : (
              <>
                <span>{t('campaign.list.readyAudienceMissing')}</span>
                <Link to="/targets" className="font-medium text-brand-ink hover:underline">{t('campaign.list.readyImportLink')}</Link>
              </>
            )}
          </span>
        </div>
      )}

      <div className="mt-5 flex flex-wrap items-center justify-center gap-2.5">
        <Button variant="primary" size="sm" onClick={onCreateNew}>
          <Plus className="h-3.5 w-3.5" />{t('campaign.new')}
        </Button>
        <Button variant="secondary" size="sm" onClick={onOpenKits}>
          {t('campaign.list.emptyFromKit')}
        </Button>
      </div>
    </div>
  );
}
