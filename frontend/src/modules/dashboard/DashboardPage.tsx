import { lazy, Suspense, useEffect, useId, useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Activity, ArrowRight, ArrowUpRight, CheckCircle2, ChevronDown, ChevronUp, Circle,
  Globe, Play, Plus, Radio, RefreshCw, Send, Users,
} from 'lucide-react';
import { toast } from 'sonner';
import { setCampaignLifecycle } from '@/api/campaigns';
import { getErrorMessage } from '@/api/client';
import { getDashboardReadiness, getDashboardSummary, getDashboardTimeseries } from '@/api/dashboard';
import { startSite } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import {
  Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle,
  EmptyState, LoadNotice, PageContainer, PageHeader, PrivacyToggle, QueryBoundary, Segmented, Skeleton, StatCard, useConfirm,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatDateTime, formatNumber, formatPercent } from '@/lib/format';
import { useLiveInvalidation } from '@/lib/sse';
import { useLocalStorageState } from '@/lib/useLocalStorageState';
import { useUrlSearchParam } from '@/lib/useUrlSearchState';
import { prefetchRoute } from '@/app/routeLoaders';
import { campaignStatusKey, campaignStatusTone } from '@/modules/campaigns/statusMeta';
import { DashboardCommandDeck } from './DashboardCommandDeck';

const loadTrendChart = () => import('./TrendChart').then(m => ({ default: m.TrendChart }));
const TrendChart = lazy(loadTrendChart);

type RangeDays = '7' | '30' | '90';
const ONBOARDING_KEY = 'pg:onboarding:collapsed';
const TREND_DAYS_KEY = 'pg:dashboard:trendDays';
const parseRangeDays = (saved: string | null): RangeDays => (saved === '30' || saved === '90' ? saved : '7');
const serializeRangeDays = (v: RangeDays) => v;
const readOnboardingCollapsed = (saved: string | null) =>
  saved === null ? window.matchMedia('(max-width: 639px)').matches : saved === '1';
const serializeOnboardingCollapsed = (v: boolean) => (v ? '1' : '0');
const prefetchHandlers = (path: string) => ({ onMouseEnter: () => prefetchRoute(path), onFocus: () => prefetchRoute(path) });

function DashboardSkeleton() {
  const { t } = useT();
  return (
    <div role="status" className="space-y-4">
      <span className="sr-only">{t('common.loading')}</span>
      <Skeleton className="h-56 rounded-xl @4xl/page:h-28" />
      <Skeleton className="h-40 rounded-xl" />
      <Skeleton className="h-64 rounded-xl" />
    </div>
  );
}

export function DashboardPage() {
  const { t } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const [savedRange, setSavedRange] = useLocalStorageState<RangeDays>(TREND_DAYS_KEY, parseRangeDays, serializeRangeDays);
  const [rangeParam, setRangeParam] = useUrlSearchParam('days', '');
  const range: RangeDays = rangeParam === '7' || rangeParam === '30' || rangeParam === '90' ? rangeParam : savedRange;
  const handleRangeChange = (next: RangeDays) => {
    setSavedRange(next);
    setRangeParam(next === '7' ? '' : next);
  };
  const [onboardingCollapsed, setOnboardingCollapsed] = useLocalStorageState(ONBOARDING_KEY, readOnboardingCollapsed, serializeOnboardingCollapsed);
  const [maskIdentity, setMaskIdentity] = useState(true);
  const checklistId = useId();
  useEffect(() => { void loadTrendChart(); }, []);

  const toggleOnboarding = () => setOnboardingCollapsed(prev => !prev);

  const summaryQuery = useQuery({ queryKey: queryKeys.dashboard.summary, queryFn: getDashboardSummary });
  const readinessQuery = useQuery({ queryKey: queryKeys.dashboard.readiness, queryFn: getDashboardReadiness });
  const timeseriesQuery = useQuery({
    queryKey: queryKeys.dashboard.timeseries(range),
    queryFn: () => getDashboardTimeseries(Number(range)),
  });

  const onActionDone = (extraKey: readonly string[]) => () => {
    toast.success(t('common.opSuccess'));
    void qc.invalidateQueries({ queryKey: queryKeys.dashboard.all });
    void qc.invalidateQueries({ queryKey: extraKey });
  };
  const onActionError = (err: unknown) => toast.error(getErrorMessage(err, t('common.opFailed')));
  const startSiteMutation = useMutation({ mutationFn: startSite, onSuccess: onActionDone(queryKeys.sites.all), onError: onActionError });
  const campaignQuickMutation = useMutation({
    mutationFn: ({ id, action }: { id: string; action: 'pause' | 'start' }) => setCampaignLifecycle(id, action),
    onSuccess: onActionDone(queryKeys.campaigns.all),
    onError: onActionError,
  });

  const sseConnected = useLiveInvalidation({
    topics: ['dashboard'],
    debounceMs: 800,
    pollIntervalMs: 60_000,
    refresh: events => {
      if (!events || events.length === 0) return void qc.invalidateQueries({ queryKey: queryKeys.dashboard.all });
      // Dashboard displays campaign KPIs and site status/metadata (not per-visit counters);
      // skip high-frequency site.visit ticks so landing-page traffic bursts do not storm dashboard queries.
      if (!events.some(ev => ev.type !== 'site.visit')) return;
      void qc.invalidateQueries({ queryKey: queryKeys.dashboard.summary });
      void qc.invalidateQueries({ queryKey: queryKeys.dashboard.timeseriesAll });
      if (events.some(ev => ev.type === 'site.status' || ev.type === 'campaign.status')) void qc.invalidateQueries({ queryKey: queryKeys.dashboard.readiness });
    },
  });

  const onboarding = useMemo(() => {
    const byKey = new Map((readinessQuery.data?.steps ?? []).map(s => [s.key, s]));
    const siteStep = byKey.get('site');
    const steps: Array<{ id: string; labelKey: TranslationKey; done: boolean; note?: string; to: string }> = [
      { id: 'audience', labelKey: 'dashboard.onboarding.stepOrg', done: Boolean(byKey.get('org')?.done && byKey.get('people')?.done), to: '/targets' },
      { id: 'smtp', labelKey: 'dashboard.onboarding.stepSmtp', done: Boolean(byKey.get('smtp')?.done), to: '/smtp' },
      { id: 'template', labelKey: 'dashboard.onboarding.stepTemplate', done: Boolean(byKey.get('template')?.done), to: '/templates' },
      { id: 'scenario', labelKey: 'dashboard.onboarding.stepScenario', done: Boolean(byKey.get('scenario')?.done), to: '/scenarios' },
      { id: 'site', labelKey: 'dashboard.onboarding.stepSite', done: Boolean(siteStep?.done), note: siteStep?.note, to: '/sites' },
    ];
    const doneCount = steps.filter(s => s.done).length;
    return { steps, doneCount, allDone: doneCount === steps.length };
  }, [readinessQuery.data]);

  const showOnboarding = readinessQuery.data !== undefined && (!onboarding.allDone || readinessQuery.data.campaigns === 0);
  const combinedFailure = summaryQuery.isLoadingError && readinessQuery.isLoadingError;

  return (
    <PageContainer>
      <PageHeader
        layout="responsive"
        title={t('dashboard.title')}
        description={<span aria-live="polite">{t(maskIdentity ? 'dashboard.subtitle' : 'dashboard.detailsVisible')}</span>}
        badge={
          <>
            {sseConnected && <Badge tone="success" dot size="sm">{t('common.live')}</Badge>}
            <PrivacyToggle label={t('dashboard.maskIdentity')} pressed={maskIdentity} onChange={setMaskIdentity} />
          </>
        }
        actions={
          <>
            <Button variant="secondary" size="sm" {...prefetchHandlers('/war-room')} onClick={() => void navigate('/war-room')}>
              <Radio className="h-3.5 w-3.5 text-brand" />{t('warRoom.openBtn')}
            </Button>
            <Button variant="secondary" size="sm" onClick={() => void qc.invalidateQueries({ queryKey: queryKeys.dashboard.all })} loading={summaryQuery.isFetching}>
              {!summaryQuery.isFetching && <RefreshCw className="size-3.5" aria-hidden />}{t('common.refresh')}
            </Button>
            <Button variant="primary" size="sm" onClick={() => void navigate('/campaigns?new=1')}>
              <Plus className="h-3.5 w-3.5" />{t('dashboard.newCampaign')}
            </Button>
          </>
        }
      />

      {readinessQuery.isError && !combinedFailure && (
        <LoadNotice label={t('dashboard.onboarding.title')} stale={Boolean(readinessQuery.data)} onRetry={() => void readinessQuery.refetch()} className="mb-4" />
      )}

      {showOnboarding && (
        <Card className="mb-4">
          <div aria-hidden className="h-1 w-full bg-surface-muted">
            <div className="h-full bg-brand transition-[width] duration-300" style={{ width: `${(onboarding.doneCount / onboarding.steps.length) * 100}%` }} />
          </div>
          <div className={cn('flex flex-wrap items-center justify-between gap-3 px-4 py-4 @md/page:px-5', !onboardingCollapsed && 'border-b border-border')}>
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-sm font-semibold text-ink">{t('dashboard.onboarding.title')}</h2>
                <Badge tone={onboarding.allDone ? 'success' : 'brand'} size="sm">{t('dashboard.onboarding.progress', { done: onboarding.doneCount, total: onboarding.steps.length })}</Badge>
              </div>
              <p className="mt-1 text-xs leading-relaxed text-ink-muted">{t('dashboard.onboarding.subtitle')}</p>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              {onboarding.allDone && readinessQuery.data?.campaigns === 0 && (
                <Button variant="primary" size="xs" onClick={() => void navigate('/campaigns?new=1')}>
                  <Plus className="h-3.5 w-3.5" />{t('dashboard.onboarding.createFirstDrill')}
                </Button>
              )}
              <Button variant="ghost" size="xs" onClick={toggleOnboarding} aria-expanded={!onboardingCollapsed} aria-controls={checklistId}>
                {onboardingCollapsed ? t('common.expand') : t('common.collapse')}
                {onboardingCollapsed ? <ChevronDown className="h-3.5 w-3.5" aria-hidden /> : <ChevronUp className="h-3.5 w-3.5" aria-hidden />}
              </Button>
            </div>
          </div>
          <div id={checklistId} hidden={onboardingCollapsed}>
            <div className="grid gap-2 p-4 @lg/page:grid-cols-2 @4xl/page:grid-cols-5">
              {onboarding.steps.map((step, idx) => {
                const isNext = !step.done && onboarding.steps.findIndex(s => !s.done) === idx;
                return (
                  <button
                    key={step.id}
                    type="button"
                    onClick={() => void navigate(step.to)}
                    className={cn(
                      'flex flex-col justify-between gap-2.5 rounded-lg border p-3 text-left transition-[border-color,background-color,box-shadow]',
                      step.done ? 'border-success-border/70 bg-success-soft/40'
                        : isNext ? 'border-brand/70 bg-brand-soft/30 ring-1 ring-brand/20 hover:bg-brand-soft/50'
                          : 'border-border bg-surface hover:border-brand-border hover:bg-surface-hover',
                    )}
                  >
                    <div className="flex items-center justify-between">
                      <span className="font-mono text-[11px] font-medium text-ink-muted">0{idx + 1}</span>
                      {step.done ? <CheckCircle2 className="h-4 w-4 text-success" /> : <Circle className={cn('h-4 w-4', isNext ? 'text-brand' : 'text-ink-muted/50')} />}
                    </div>
                    <div className="text-xs font-medium text-ink">{t(step.labelKey)}</div>
                    <div className={cn('text-[11px] font-medium', step.done ? 'text-success-ink' : step.note === 'site_stopped' ? 'text-warning-ink' : 'text-brand-ink')}>
                      {step.done ? t('dashboard.onboarding.done') : `${t(step.note === 'site_stopped' ? 'dashboard.onboarding.siteStopped' : 'dashboard.onboarding.goConfig')} →`}
                    </div>
                  </button>
                );
              })}
            </div>
          </div>
        </Card>
      )}

      <QueryBoundary
        isLoading={summaryQuery.isLoading} error={summaryQuery.error} data={summaryQuery.data}
        loadingFallback={<DashboardSkeleton />}
        errorFallback={
          <LoadNotice
            label={t('dashboard.title')} stale={Boolean(summaryQuery.data)}
            onRetry={() => {
              void summaryQuery.refetch();
              if (combinedFailure) void readinessQuery.refetch();
            }}
          />
        }
      >
        {summary => {
          const runningCount = summary.status_counts?.running ?? 0;
          const recentSites = summary.recent_sites ?? [];
          const recentCampaigns = summary.recent_campaigns ?? [];

          return (
            <div className="space-y-4">
              <section aria-label={t('dashboard.summary')} className="grid grid-cols-2 gap-px overflow-hidden rounded-xl border border-border bg-border shadow-card @4xl/page:grid-cols-4">
                <StatCard
                  grouped label={t('dashboard.kpi.campaigns')} value={formatNumber(summary.campaign_total)}
                  sub={t('dashboard.kpi.runningSub', { running: runningCount, scheduled: summary.status_counts?.scheduled ?? 0, draft: summary.status_counts?.draft ?? 0 })}
                  icon={<Send className="size-4" />} tone="brand" onClick={() => void navigate('/campaigns')}
                />
                <StatCard
                  grouped label={t('dashboard.kpi.targets')} value={formatNumber(summary.target_total)}
                  sub={t('dashboard.kpi.targetsSub')} icon={<Users className="size-4" />} tone="info"
                  onClick={() => void navigate('/targets')}
                />
                <StatCard
                  grouped label={t('dashboard.kpi.sites')}
                  value={<span>{formatNumber(summary.running_site_total)}<span className="text-base font-normal text-ink-muted"> / {formatNumber(summary.site_total)}</span></span>}
                  sub={t('dashboard.kpi.sitesSub', { total: summary.site_total })}
                  icon={<Globe className="size-4" />} tone="success" onClick={() => void navigate('/sites')}
                />
                <StatCard
                  grouped label={t('dashboard.kpi.running')} value={formatNumber(runningCount)}
                  sub={summary.archived_total > 0 ? t('dashboard.kpi.archivedSub', { count: summary.archived_total }) : t('dashboard.kpi.runningActiveSub')}
                  icon={<Activity className="size-4" />} tone={runningCount > 0 ? 'success' : 'neutral'}
                  onClick={() => void navigate('/campaigns?status=running')}
                />
              </section>

              <DashboardCommandDeck
                summary={summary}
                maskIdentity={maskIdentity}
                readinessReady={readinessQuery.data?.ready}
                actionPending={campaignQuickMutation.isPending}
                onPause={id => campaignQuickMutation.mutate({ id, action: 'pause' })}
                onResume={(id, name) => {
                  void confirm({
                    title: t('campaign.action.startConfirmTitle'),
                    description: t('campaign.action.startConfirmDesc', { name }),
                    confirmLabel: t('campaign.action.resume'),
                  }).then(ok => { if (ok) campaignQuickMutation.mutate({ id, action: 'start' }); });
                }}
              />

              <Card>
                <CardHeader>
                  <div><CardTitle>{t('dashboard.trend.title')}</CardTitle><CardDescription>{t('dashboard.trend.subtitle')}</CardDescription></div>
                  <Segmented<RangeDays> ariaLabel={t('dashboard.trend.range')} value={range} onChange={handleRangeChange} size="sm" options={[{ value: '7', label: t('dashboard.trend.days7') }, { value: '30', label: t('dashboard.trend.days30') }, { value: '90', label: t('dashboard.trend.days90') }]} />
                </CardHeader>
                <CardContent className="min-w-0 p-3 @md/page:p-5">
                  {timeseriesQuery.isError ? (
                    <LoadNotice label={t('dashboard.trend.title')} onRetry={() => void timeseriesQuery.refetch()} />
                  ) : (
                    <div aria-busy={timeseriesQuery.isLoading}>
                      <Suspense fallback={<Skeleton className="h-64 w-full" />}>
                        {timeseriesQuery.isLoading ? <Skeleton className="h-64 w-full" /> : <TrendChart data={timeseriesQuery.data?.series ?? []} days={Number(range)} />}
                      </Suspense>
                    </div>
                  )}
                </CardContent>
              </Card>

              <div className="grid gap-4 @4xl/page:grid-cols-2">
                <Card>
                  <CardHeader>
                    <CardTitle>{t('dashboard.recentCampaigns')}</CardTitle>
                    <Button variant="ghost" size="xs" onClick={() => void navigate('/campaigns')}>{t('common.viewAll')}<ArrowRight className="h-3.5 w-3.5" /></Button>
                  </CardHeader>
                  <div className="divide-y divide-border">
                    {recentCampaigns.length === 0 ? <EmptyState icon={<Send className="h-4 w-4" />} title={t('dashboard.noRecentCampaigns')} className="py-10" /> : recentCampaigns.map(c => {
                      const f = summary.recent_funnels?.[c.id];
                      return (
                        <button key={c.id} type="button" {...prefetchHandlers(`/campaigns/${c.id}`)} onClick={() => void navigate(`/campaigns/${c.id}`)} className="group/row flex w-full items-center justify-between gap-3 px-5 py-3 text-left transition-colors hover:bg-surface-hover/70">
                          <div className="min-w-0">
                            <div className="flex items-center gap-1.5">
                              <span className="truncate text-sm font-medium text-ink group-hover/row:text-brand-ink">{c.name}</span>
                              <ArrowUpRight className="h-3 w-3 shrink-0 text-ink-placeholder opacity-0 transition-opacity group-hover/row:opacity-100 group-focus-visible/row:opacity-100" aria-hidden />
                            </div>
                            <div className="mt-0.5 flex flex-wrap items-center gap-x-2 text-xs text-ink-muted tnum">
                              <span>{formatDateTime(c.created_at)}</span>
                              {f && <span>· {f.sent}/{f.target_total}</span>}
                              {f && f.sent > 0 && <span className="text-[11px]">· {t('dashboard.recent.ratesSummary', { open: formatPercent(f.opened, f.sent), click: formatPercent(f.clicked, f.sent), submit: formatPercent(f.submitted, f.sent) })}</span>}
                            </div>
                          </div>
                          <Badge tone={campaignStatusTone(c.status)} dot pulse={c.status === 'running'} size="sm">{t(campaignStatusKey(c.status))}</Badge>
                        </button>
                      );
                    })}
                  </div>
                </Card>

                <Card>
                  <CardHeader>
                    <CardTitle>{t('dashboard.siteStatus')}</CardTitle>
                    <Button variant="ghost" size="xs" onClick={() => void navigate('/sites')}>{t('common.viewAll')}<ArrowRight className="h-3.5 w-3.5" /></Button>
                  </CardHeader>
                  <div className="divide-y divide-border">
                    {recentSites.length === 0 ? <EmptyState icon={<Globe className="h-4 w-4" />} title={t('dashboard.noRecentSites')} className="py-10" /> : recentSites.map(site => {
                      const isRunning = site.status === 'running';
                      const isError = site.status === 'error';
                      return (
                        <div key={site.id} className="flex items-center justify-between gap-3 px-5 py-3 transition-colors hover:bg-surface-hover/70">
                          <button type="button" {...prefetchHandlers(`/sites/${site.id}`)} onClick={() => void navigate(`/sites/${site.id}`)} className="min-w-0 flex-1 text-left">
                            <div className="truncate text-sm font-medium text-ink hover:text-brand-ink">{site.name}</div>
                            <div className="mt-0.5 truncate text-xs text-ink-muted">
                              {maskIdentity ? t('dashboard.addressHidden') : site.public_url || `${site.bind_addr}:${site.port}`}
                            </div>
                          </button>
                          <div className="flex shrink-0 items-center gap-2">
                            <Badge tone={isRunning ? 'success' : isError ? 'danger' : 'neutral'} dot pulse={isRunning} size="sm">
                              {t(isRunning ? 'sites.running' : isError ? 'sites.statusError' : 'sites.stopped')}
                            </Badge>
                            {!isRunning && (
                              <Button
                                size="xs"
                                variant="secondary"
                                loading={startSiteMutation.isPending && startSiteMutation.variables === site.id}
                                onClick={() => {
                                  void confirm({
                                    title: t('sites.startConfirmTitle'), description: t('sites.startConfirmDesc', { name: site.name, addr: maskIdentity ? t('dashboard.addressHidden') : `${site.bind_addr}:${site.port}` }), confirmLabel: t('sites.start'),
                                  }).then(ok => { if (ok) startSiteMutation.mutate(site.id); });
                                }}
                              >
                                <Play className="h-3 w-3" />{t('sites.start')}
                              </Button>
                            )}
                          </div>
                        </div>
                      );
                    })}
                  </div>
                </Card>
              </div>
            </div>
          );
        }}
      </QueryBoundary>
    </PageContainer>
  );
}
