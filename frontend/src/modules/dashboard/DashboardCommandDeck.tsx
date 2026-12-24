import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  Activity, ArrowRight, ArrowUpRight, Building2, CheckCircle2, Flame, Package, Pause,
  Play, Plus, Radio, Send, ShieldAlert, TrendingDown, TrendingUp,
} from 'lucide-react';
import type { DashboardLiveHitEvent, DashboardSummary } from '@/api/generated';
import { prefetchRoute } from '@/app/routeLoaders';
import { Badge, Button, Card, Tooltip } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatDateTime, formatPercent, formatRelativeTime } from '@/lib/format';

const HIT_META: Record<string, { labelKey: TranslationKey; tone: 'danger' | 'warning' | 'info' | 'brand' }> = {
  form_submitted: { labelKey: 'dashboard.pulse.hitSubmitted', tone: 'danger' },
  payload_executed: { labelKey: 'dashboard.pulse.hitPayload', tone: 'danger' },
  file_downloaded: { labelKey: 'dashboard.pulse.hitDownloaded', tone: 'warning' },
  link_clicked: { labelKey: 'dashboard.pulse.hitClicked', tone: 'warning' },
  qr_scanned: { labelKey: 'dashboard.pulse.hitQr', tone: 'warning' },
  email_opened: { labelKey: 'dashboard.pulse.hitOpened', tone: 'info' },
};

function hitTargetUrl(campaignId: string, eventType: string): string {
  switch (eventType) {
    case 'form_submitted': return `/campaigns/${campaignId}?tab=forms`;
    case 'file_downloaded': return `/campaigns/${campaignId}?tab=records&stage=downloaded`;
    case 'link_clicked':
    case 'qr_scanned': return `/campaigns/${campaignId}?tab=records&stage=clicked`;
    case 'email_opened': return `/campaigns/${campaignId}?tab=records&stage=opened`;
    case 'page_link_clicked': return `/campaigns/${campaignId}?tab=records&stage=page_linked`;
    default: return `/campaigns/${campaignId}?tab=records`;
  }
}

function HitEventRow({ hit, maskIdentity, onClick }: { hit: DashboardLiveHitEvent; maskIdentity: boolean; onClick: () => void }) {
  const { t, locale } = useT();
  const meta = HIT_META[hit.event_type] ?? { labelKey: 'dashboard.pulse.hitClicked', tone: 'brand' as const };
  const label = maskIdentity ? t('dashboard.identityHidden') : hit.target_name || hit.target_email || '—';
  return (
    <button
      type="button"
      onClick={onClick}
      className="flex w-full items-center justify-between gap-2 rounded-lg border border-border/70 bg-surface-muted/35 px-2.5 py-1.5 text-left transition-colors hover:border-brand-border hover:bg-surface-hover/70"
    >
      <div className="flex min-w-0 items-center gap-2">
        <Badge size="sm" tone={meta.tone} className="shrink-0">{t(meta.labelKey)}</Badge>
        <div className="min-w-0">
          <div className="truncate text-xs font-medium text-ink">{label}</div>
          {!maskIdentity && (hit.department || (hit.target_name && hit.target_email)) && (
            <div className="truncate text-[10.5px] text-ink-muted">
              {hit.department || hit.target_email}
            </div>
          )}
        </div>
      </div>
      <span
        className="shrink-0 font-mono text-[10.5px] text-ink-muted tnum"
        title={formatDateTime(hit.created_at)}
      >
        {formatRelativeTime(hit.created_at, locale)}
      </span>
    </button>
  );
}

export function DashboardCommandDeck({
  summary,
  maskIdentity,
  readinessReady,
  actionPending,
  onPause,
  onResume,
}: {
  summary: DashboardSummary;
  maskIdentity: boolean;
  readinessReady?: boolean;
  actionPending: boolean;
  onPause: (id: string) => void;
  onResume: (id: string, name: string) => void;
}) {
  const { t } = useT();
  const navigate = useNavigate();
  const liveCampaigns = summary.live_campaigns ?? [];
  const [selectedIdx, setSelectedIdx] = useState(0);

  // Mode 1: Active Running Campaigns — pinned Live Campaign Pulse Strip
  if (liveCampaigns.length > 0) {
    const safeIdx = selectedIdx < liveCampaigns.length ? selectedIdx : 0;
    const current = liveCampaigns[safeIdx]!;
    const { campaign, funnel, recent_hits: hits } = current;
    const sent = funnel.sent ?? 0;
    const targetTotal = funnel.target_total ?? 0;
    const denom = targetTotal > 0 ? targetTotal : sent;
    const progressPct = denom > 0 ? Math.min(100, (sent / denom) * 100) : 0;

    const tiles = [
      { stage: 'opened', label: t('dashboard.active.opened'), count: funnel.opened, denom: sent, cls: 'text-info-ink' },
      { stage: 'clicked', label: t('dashboard.active.clicked'), count: funnel.clicked, denom: sent, cls: 'text-warning-ink' },
      { stage: 'submitted', label: t('dashboard.active.submitted'), count: funnel.submitted, denom: sent, cls: 'text-risk-ink' },
      { stage: 'interacted', label: t('dashboard.active.interacted'), count: funnel.interacted, denom: sent, cls: 'text-brand-ink' },
    ];

    return (
      <Card className="overflow-hidden border-success-border/75 shadow-xs">
        <div className="h-1 w-full bg-surface-muted">
          <div className="h-full bg-success transition-[width] duration-300" style={{ width: `${progressPct}%` }} />
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2.5 border-b border-border bg-success-soft/25 px-4 py-3">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <Badge tone="success" dot pulse size="sm">{t('dashboard.pulse.liveBadge')}</Badge>
            <button
              type="button"
              onClick={() => void navigate(`/campaigns/${campaign.id}`)}
              className="max-w-[320px] truncate text-sm font-semibold text-ink hover:text-brand-ink hover:underline"
            >
              {campaign.name}
            </button>
            {!maskIdentity && campaign.org_name && (
              <span className="hidden items-center gap-1 rounded bg-surface/80 px-1.5 py-0.5 text-[11px] text-ink-secondary @md/page:inline-flex">
                <Building2 className="h-3 w-3 text-ink-muted" aria-hidden />{campaign.org_name}
              </span>
            )}
            {liveCampaigns.length > 1 && (
              <div className="flex items-center gap-1 rounded-lg border border-border bg-surface/90 p-0.5">
                {liveCampaigns.map((lc, i) => (
                  <button
                    key={lc.campaign.id}
                    type="button"
                    onClick={() => setSelectedIdx(i)}
                    className={cn(
                      'max-w-[120px] truncate rounded-md px-2 py-0.5 text-[11px] font-medium transition-colors',
                      i === safeIdx ? 'bg-brand text-on-brand' : 'text-ink-secondary hover:bg-surface-hover hover:text-ink',
                    )}
                  >
                    {lc.campaign.name}
                  </button>
                ))}
              </div>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              size="xs"
              variant="primary"
              onMouseEnter={() => prefetchRoute('/war-room')}
              onFocus={() => prefetchRoute('/war-room')}
              onClick={() => void navigate(`/campaigns/${campaign.id}/war-room`)}
            >
              <Radio className="h-3 w-3" />{t('warRoom.openBtn')}
            </Button>
            <Button size="xs" variant="secondary" onClick={() => void navigate(`/campaigns/${campaign.id}`)}>
              {t('common.viewDetails')}<ArrowRight className="h-3 w-3" />
            </Button>
            <Button size="xs" variant="secondary" loading={actionPending} onClick={() => onPause(campaign.id)}>
              <Pause className="h-3 w-3" />{t('campaign.action.pause')}
            </Button>
          </div>
        </div>

        <div className="grid gap-4 p-4 @4xl/page:grid-cols-12">
          <div className="flex flex-col justify-between gap-3 @4xl/page:col-span-7">
            <div>
              <div className="flex items-baseline justify-between gap-2 text-xs">
                <span className="font-medium text-ink-secondary">{t('dashboard.pulse.sendProgress')}</span>
                <span className="font-mono font-semibold text-ink tnum">
                  {sent} / {denom} ({formatPercent(sent, denom)})
                </span>
              </div>
              <div className="mt-1.5 h-2 w-full overflow-hidden rounded-full bg-surface-muted">
                <div className="h-full rounded-full bg-brand transition-[width] duration-300" style={{ width: `${progressPct}%` }} />
              </div>
            </div>

            <div className="grid grid-cols-2 gap-2.5 @md/page:grid-cols-4">
              {tiles.map(tile => (
                <button
                  key={tile.stage}
                  type="button"
                  onClick={() => void navigate(`/campaigns/${campaign.id}?tab=records&stage=${tile.stage}`)}
                  className="group/tile rounded-lg border border-border bg-surface-muted/35 px-3 py-2 text-left transition-[border-color,background-color] hover:border-brand-border hover:bg-surface-hover/70 focus-visible:outline-2 focus-visible:outline-brand"
                >
                  <div className="flex items-center justify-between gap-1 text-[11px] text-ink-muted">
                    <span className="truncate group-hover/tile:text-ink-secondary">{tile.label}</span>
                    <ArrowUpRight className="h-3 w-3 shrink-0 text-ink-placeholder opacity-0 transition-opacity group-hover/tile:text-brand-ink group-hover/tile:opacity-100 group-focus-visible/tile:opacity-100" aria-hidden />
                  </div>
                  <div className={cn('mt-0.5 text-lg font-semibold tnum', tile.cls)}>
                    {formatPercent(tile.count, tile.denom)}
                  </div>
                  <div className="font-mono text-[10.5px] text-ink-muted tnum">
                    {tile.count} / {tile.denom}
                  </div>
                </button>
              ))}
            </div>
          </div>

          <div className="flex flex-col justify-between gap-2 border-t border-border pt-3 @4xl/page:col-span-5 @4xl/page:border-l @4xl/page:border-t-0 @4xl/page:pl-4 @4xl/page:pt-0">
            <div className="flex items-center justify-between">
              <span className="flex items-center gap-1.5 text-xs font-semibold text-ink">
                <Activity className="h-3.5 w-3.5 text-brand" aria-hidden />
                {t('dashboard.pulse.latestHits')}
              </span>
              <button
                type="button"
                onClick={() => void navigate(`/campaigns/${campaign.id}?tab=records`)}
                className="text-[11px] font-medium text-brand-ink hover:underline"
              >
                {t('common.viewAll')}
              </button>
            </div>
            {hits && hits.length > 0 ? (
              <div className="space-y-1.5">
                {hits.slice(0, 3).map(hit => (
                  <HitEventRow
                    key={hit.id}
                    hit={hit}
                    maskIdentity={maskIdentity}
                    onClick={() => void navigate(hitTargetUrl(campaign.id, hit.event_type))}
                  />
                ))}
              </div>
            ) : (
              <div className="flex flex-1 items-center justify-center rounded-lg border border-dashed border-border bg-surface-muted/20 px-3 py-5 text-center text-xs text-ink-muted">
                {t('dashboard.pulse.noHitsYet')}
              </div>
            )}
          </div>
        </div>
      </Card>
    );
  }

  // Mode 2: Idle / Preparation Phase — Action & Risk Insights Command Deck
  const topRisk = summary.top_risk_org_units ?? [];
  const trend = summary.recent_campaign_trend ?? [];
  const pausedCampaign = summary.active_campaign?.status === 'paused' ? summary.active_campaign : null;
  const draftCount = summary.status_counts?.draft ?? 0;
  const scheduledCount = summary.status_counts?.scheduled ?? 0;

  const latestPoint = trend.length > 0 ? trend[trend.length - 1]! : null;
  const avgSubmit = trend.length > 0 ? trend.reduce((acc, p) => acc + p.submit_rate, 0) / trend.length : 0;
  const trendDelta = latestPoint && trend.length >= 2 ? latestPoint.submit_rate - avgSubmit : null;
  const maxTrendPct = Math.max(20, ...trend.map(p => Math.max(p.click_rate, p.submit_rate)));

  return (
    <div className="grid gap-4 @4xl/page:grid-cols-12">
      {/* 1. Quick Launch / Prep Action Card */}
      <Card className="flex flex-col justify-between p-4 @4xl/page:col-span-4">
        <div className="space-y-2.5">
          <div className="flex items-center justify-between gap-2">
            <span className="flex items-center gap-1.5 text-xs font-semibold text-ink">
              <Send className="h-3.5 w-3.5 text-brand" aria-hidden />
              {t('dashboard.prep.title')}
            </span>
            <Badge size="sm" tone={readinessReady ? 'success' : 'neutral'} dot={Boolean(readinessReady)}>
              {t(readinessReady ? 'dashboard.prep.readyBadge' : 'dashboard.prep.standbyBadge')}
            </Badge>
          </div>
          <p className="text-xs leading-relaxed text-ink-secondary">
            {pausedCampaign
              ? t('dashboard.prep.pausedHint', { name: pausedCampaign.name })
              : draftCount > 0 || scheduledCount > 0
                ? t('dashboard.prep.pendingHint', { draft: draftCount, scheduled: scheduledCount })
                : t('dashboard.prep.idleHint', { sites: summary.running_site_total })}
          </p>
          {readinessReady && (
            <div className="flex items-center gap-1.5 text-[11px] text-success-ink">
              <CheckCircle2 className="h-3.5 w-3.5 shrink-0" aria-hidden />
              <span>{t('dashboard.prep.infraReadyNote', { sites: summary.running_site_total })}</span>
            </div>
          )}
        </div>

        <div className="mt-4 flex flex-wrap items-center gap-2">
          <Button variant="primary" size="sm" onClick={() => void navigate('/campaigns?new=1')}>
            <Plus className="h-3.5 w-3.5" />{t('dashboard.newCampaign')}
          </Button>
          <Button variant="secondary" size="sm" onClick={() => void navigate('/campaigns?importBundle=1')}>
            <Package className="h-3.5 w-3.5" />{t('campaign.bundle.importBtn')}
          </Button>
          {pausedCampaign && (
            <Button
              variant="soft"
              size="sm"
              loading={actionPending}
              onClick={() => onResume(pausedCampaign.id, pausedCampaign.name)}
            >
              <Play className="h-3.5 w-3.5" />{t('campaign.action.resume')}
            </Button>
          )}
        </div>
      </Card>

      {/* 2. Top 3 High-Risk Departments */}
      <Card className="flex flex-col justify-between p-4 @4xl/page:col-span-4">
        <div className="mb-3 flex items-center justify-between gap-2">
          <span className="flex items-center gap-1.5 text-xs font-semibold text-ink">
            <ShieldAlert className="h-3.5 w-3.5 text-risk" aria-hidden />
            {t('dashboard.prep.topRiskTitle')}
          </span>
          <button
            type="button"
            onClick={() => void navigate('/targets')}
            className="text-[11px] font-medium text-brand-ink hover:underline"
          >
            {t('common.viewAll')}
          </button>
        </div>

        {topRisk.length === 0 ? (
          <div className="flex flex-1 items-center justify-center rounded-lg border border-dashed border-border bg-surface-muted/20 px-3 py-6 text-center text-xs text-ink-muted">
            {t('dashboard.prep.topRiskEmpty')}
          </div>
        ) : (
          <div className="space-y-2">
            {topRisk.map((dept, idx) => {
              const title = maskIdentity ? t('dashboard.departmentHidden') : dept.department || dept.path || dept.company || '—';
              const sub = dept.company && dept.department ? dept.company : t('dashboard.prep.deptMeta', { campaigns: dept.campaigns, sent: dept.sent });
              return (
                <button
                  key={`${dept.org_unit_id || dept.path}-${idx}`}
                  type="button"
                  onClick={() => void navigate(dept.org_unit_id ? `/org/${dept.org_unit_id}` : '/targets')}
                  className="group w-full rounded-lg border border-border/80 bg-surface-muted/30 px-3 py-2 text-left transition-colors hover:border-risk-border hover:bg-risk-soft/20"
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-2">
                      <span className={cn(
                        'flex h-4 w-4 shrink-0 items-center justify-center rounded text-[10px] font-bold tnum',
                        idx === 0 ? 'bg-risk text-on-brand' : 'bg-surface-muted text-ink-secondary',
                      )}>
                        {idx + 1}
                      </span>
                      <span className="truncate text-xs font-medium text-ink group-hover:text-brand-ink">{title}</span>
                    </div>
                    <div className="flex shrink-0 items-center gap-2 font-mono text-[11px] tnum">
                      <span className="font-semibold text-risk-ink">{dept.submit_rate.toFixed(1)}%</span>
                      <span className="text-ink-muted">/ {dept.click_rate.toFixed(1)}%</span>
                    </div>
                  </div>
                  <div className="mt-1.5 flex items-center gap-2">
                    <div className="h-1 flex-1 overflow-hidden rounded-full bg-border/60">
                      <div className="relative h-full w-full">
                        <div className="absolute inset-y-0 left-0 rounded-full bg-warning/65" style={{ width: `${Math.min(100, dept.click_rate)}%` }} />
                        <div className="absolute inset-y-0 left-0 rounded-full bg-risk" style={{ width: `${Math.min(100, dept.submit_rate)}%` }} />
                      </div>
                    </div>
                    {!maskIdentity && <span className="max-w-[110px] truncate text-[10px] text-ink-muted">{sub}</span>}
                  </div>
                </button>
              );
            })}
          </div>
        )}
      </Card>

      {/* 3. Historical Compromise Rate Trajectory */}
      <Card className="flex flex-col justify-between p-4 @4xl/page:col-span-4">
        <div className="mb-3 flex items-center justify-between gap-2">
          <span className="flex items-center gap-1.5 text-xs font-semibold text-ink">
            <Flame className="h-3.5 w-3.5 text-warning" aria-hidden />
            {t('dashboard.prep.compromiseTrendTitle')}
          </span>
          {trendDelta !== null && (
            <span className={cn(
              'inline-flex items-center gap-0.5 rounded px-1.5 py-0.5 font-mono text-[10.5px] font-medium tnum',
              trendDelta <= 0 ? 'bg-success-soft text-success-ink' : 'bg-risk-soft text-risk-ink',
            )}>
              {trendDelta <= 0 ? <TrendingDown className="h-3 w-3" /> : <TrendingUp className="h-3 w-3" />}
              {trendDelta > 0 ? '+' : ''}{trendDelta.toFixed(1)}%
            </span>
          )}
        </div>

        {trend.length === 0 ? (
          <div className="flex flex-1 items-center justify-center rounded-lg border border-dashed border-border bg-surface-muted/20 px-3 py-6 text-center text-xs text-ink-muted">
            {t('dashboard.prep.compromiseTrendEmpty')}
          </div>
        ) : (
          <div className="flex flex-1 flex-col justify-between gap-2.5">
            <div className="flex h-28 items-end gap-1.5 pt-2">
              {trend.map(pt => {
                const clickH = Math.max(4, Math.round((pt.click_rate / maxTrendPct) * 100));
                const submitH = Math.max(pt.submit_rate > 0 ? 6 : 2, Math.round((pt.submit_rate / maxTrendPct) * 100));
                return (
                  <Tooltip
                    key={pt.campaign_id}
                    content={
                      <div className="space-y-0.5 text-[11px]">
                        <div className="font-semibold">{pt.name}</div>
                        <div className="font-mono tnum">
                          {t('dashboard.prep.trendTooltip', {
                            submit: `${pt.submit_rate.toFixed(1)}%`,
                            click: `${pt.click_rate.toFixed(1)}%`,
                            sent: pt.sent,
                          })}
                        </div>
                      </div>
                    }
                  >
                    <button
                      type="button"
                      onClick={() => void navigate(`/campaigns/${pt.campaign_id}`)}
                      className="group flex h-full min-w-0 flex-1 flex-col items-center justify-end gap-1"
                    >
                      <div className="relative flex h-full w-full items-end justify-center gap-0.5 rounded-t px-0.5 transition-colors group-hover:bg-surface-hover/70">
                        <div
                          className="w-2.5 rounded-t bg-warning/55 transition-all group-hover:bg-warning/80"
                          style={{ height: `${clickH}%` }}
                        />
                        <div
                          className="w-2.5 rounded-t bg-risk transition-all group-hover:brightness-110"
                          style={{ height: `${submitH}%` }}
                        />
                      </div>
                      <span className="w-full truncate text-center text-[10px] text-ink-muted group-hover:text-ink">
                        {pt.name}
                      </span>
                    </button>
                  </Tooltip>
                );
              })}
            </div>
            <div className="flex items-center justify-between border-t border-border/70 pt-2 text-[10.5px] text-ink-muted">
              <div className="flex items-center gap-3">
                <span className="inline-flex items-center gap-1"><span className="h-2 w-2 rounded-xs bg-risk" />{t('dashboard.active.submitted')}</span>
                <span className="inline-flex items-center gap-1"><span className="h-2 w-2 rounded-xs bg-warning/70" />{t('dashboard.active.clicked')}</span>
              </div>
              {latestPoint && (
                <span className="font-mono tnum">
                  {t('dashboard.prep.avgSubmit', { avg: `${avgSubmit.toFixed(1)}%` })}
                </span>
              )}
            </div>
          </div>
        )}
      </Card>
    </div>
  );
}
