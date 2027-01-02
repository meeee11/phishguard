import { lazy, Suspense, useEffect, useId, useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Activity, ArrowRight, CheckCircle2, ChevronDown, ChevronUp, Circle,
  Globe, Play, Plus, Radio, RefreshCw, Send, ShieldAlert, Users,
} from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { getDashboardReadiness, getDashboardSummary, getDashboardTimeseries } from '@/api/dashboard';
import { startSite } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import {
  Badge, Button, Card, CardContent, CardHeader, CardTitle,
  EmptyState, LoadNotice, PageContainer, PageHeader, PrivacyToggle, QueryBoundary, Segmented, Skeleton, StatCard, useConfirm,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { buildMonotonePath } from '@/lib/chartPath';
import { cn } from '@/lib/cn';
import { formatDateInput, formatNumber, formatPercent } from '@/lib/format';
import { useLiveInvalidation } from '@/lib/sse';
import { useLocalStorageState } from '@/lib/useLocalStorageState';
import { useUrlSearchParam } from '@/lib/useUrlSearchState';
import { prefetchRoute } from '@/app/routeLoaders';
import { campaignStatusKey, campaignStatusTone } from '@/modules/campaigns/statusMeta';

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

const RANK_STYLE = [
  { badge: 'bg-danger-soft text-danger-ink', bar: 'bg-danger', rate: 'text-danger-ink' },
  { badge: 'bg-warning-soft text-warning-ink', bar: 'bg-warning', rate: 'text-warning-ink' },
  { badge: 'bg-brand-soft text-brand-ink', bar: 'bg-brand', rate: 'text-brand-ink' },
] as const;

const SPARK_W = 88;
const SPARK_H = 38;

function KpiSparkline({ values, colorVar }: { values: readonly number[]; colorVar: string }) {
  const gradId = `kpi-sp-${useId().replace(/:/g, '')}`;
  const peak = values.length > 0 ? Math.max(...values) : 0;

  if (values.length < 2 || peak <= 0) {
    return (
      <svg width={SPARK_W} height={SPARK_H} viewBox={`0 0 ${SPARK_W} ${SPARK_H}`} className="block overflow-visible">
        <line
          x1={4} y1={SPARK_H - 8} x2={SPARK_W - 4} y2={SPARK_H - 8}
          stroke={colorVar} strokeWidth={1.5} strokeDasharray="3 3" strokeOpacity={0.3} strokeLinecap="round"
        />
      </svg>
    );
  }

  const padX = 3;
  const padTop = 5;
  const padBottom = 3;
  const plotW = SPARK_W - padX * 2;
  const plotH = SPARK_H - padTop - padBottom;
  const baseY = SPARK_H - padBottom;
  const pts = values.map((v, i) => ({
    x: padX + (i / (values.length - 1)) * plotW,
    y: baseY - (Math.max(0, v) / peak) * plotH,
  }));
  const linePath = buildMonotonePath(pts);
  const first = pts[0]!;
  const last = pts[pts.length - 1]!;
  const areaPath = `${linePath} L ${last.x.toFixed(1)} ${baseY.toFixed(1)} L ${first.x.toFixed(1)} ${baseY.toFixed(1)} Z`;

  return (
    <svg width={SPARK_W} height={SPARK_H} viewBox={`0 0 ${SPARK_W} ${SPARK_H}`} className="block overflow-visible">
      <defs>
        <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor={colorVar} stopOpacity={0.24} />
          <stop offset="100%" stopColor={colorVar} stopOpacity={0.01} />
        </linearGradient>
      </defs>
      <path d={areaPath} fill={`url(#${gradId})`} />
      <path d={linePath} fill="none" stroke={colorVar} strokeWidth={1.75} strokeLinecap="round" strokeLinejoin="round" />
      <circle cx={last.x} cy={last.y} r={2.2} fill={colorVar} />
    </svg>
  );
}

function KpiOnlineRing({ running, total }: { running: number; total: number }) {
  const size = 42;
  const r = 16;
  const c = 2 * Math.PI * r;
  const ratio = total > 0 ? Math.max(0, Math.min(1, running / total)) : 0;
  const dashOffset = c * (1 - ratio);
  const active = running > 0;

  return (
    <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`} className="block">
      <circle cx={size / 2} cy={size / 2} r={r} fill="none" stroke="var(--border)" strokeWidth={3.5} strokeOpacity={0.85} />
      {ratio > 0 && (
        <circle
          cx={size / 2} cy={size / 2} r={r} fill="none"
          stroke="var(--success)" strokeWidth={3.5} strokeLinecap="round"
          strokeDasharray={c} strokeDashoffset={dashOffset}
          transform={`rotate(-90 ${size / 2} ${size / 2})`}
          className="transition-[stroke-dashoffset] duration-300"
        />
      )}
      {active && <circle cx={size / 2} cy={size / 2} r={6} fill="var(--success)" fillOpacity={0.16} />}
      <circle cx={size / 2} cy={size / 2} r={2.8} fill={active ? 'var(--success)' : 'var(--border-strong)'} />
    </svg>
  );
}

function DashboardSkeleton() {
  const { t } = useT();
  return (
    <div role="status" className="space-y-4">
      <span className="sr-only">{t('common.loading')}</span>
      <div className="grid grid-cols-2 gap-4 @4xl/page:grid-cols-4">
        {[0, 1, 2, 3].map(i => <Skeleton key={i} className="h-[104px] rounded-xl" />)}
      </div>
      <div className="grid gap-4 @4xl/page:grid-cols-12">
        <Skeleton className="h-80 rounded-xl @4xl/page:col-span-8" />
        <Skeleton className="h-80 rounded-xl @4xl/page:col-span-4" />
      </div>
      <div className="grid gap-4 @4xl/page:grid-cols-12">
        <Skeleton className="h-56 rounded-xl @4xl/page:col-span-8" />
        <Skeleton className="h-56 rounded-xl @4xl/page:col-span-4" />
      </div>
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

  const startSiteMutation = useMutation({
    mutationFn: startSite,
    onSuccess: () => {
      toast.success(t('common.opSuccess'));
      void qc.invalidateQueries({ queryKey: queryKeys.dashboard.all });
      void qc.invalidateQueries({ queryKey: queryKeys.sites.all });
    },
    onError: err => toast.error(getErrorMessage(err, t('common.opFailed'))),
  });

  const sseConnected = useLiveInvalidation({
    topics: ['dashboard'],
    debounceMs: 800,
    pollIntervalMs: 60_000,
    refresh: events => {
      if (!events || events.length === 0) return void qc.invalidateQueries({ queryKey: queryKeys.dashboard.all });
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
        badge={
          <>
            {sseConnected && <Badge tone="success" dot size="sm">{t('common.live')}</Badge>}
            <PrivacyToggle label={t('dashboard.maskIdentity')} pressed={maskIdentity} onChange={setMaskIdentity} />
            <span className="sr-only" aria-live="polite">{t(maskIdentity ? 'dashboard.subtitle' : 'dashboard.detailsVisible')}</span>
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
          const completedCount = summary.status_counts?.completed ?? 0;
          const scheduledCount = summary.status_counts?.scheduled ?? 0;
          const draftCount = summary.status_counts?.draft ?? 0;
          const funnelSent = summary.workspace_funnel?.sent ?? 0;
          const funnelClicked = summary.workspace_funnel?.clicked ?? 0;
          const series = timeseriesQuery.data?.series ?? [];
          const sentSpark = series.map(d => d.sent);
          const openSpark = series.map(d => d.opened);
          const hitSpark = series.map(d => d.clicked + d.submitted);
          const siteOnlinePct = summary.site_total > 0 ? Math.round((summary.running_site_total / summary.site_total) * 100) : 0;
          const recentSites = summary.recent_sites ?? [];
          const recentCampaigns = summary.recent_campaigns ?? [];
          const topRisk = summary.top_risk_org_units ?? [];
          const maxRiskRate = Math.max(25, ...topRisk.map(d => Math.max(d.submit_rate, d.click_rate)));

          return (
            <div className="space-y-4">
              {/* 4 Independent KPI Cards */}
              <section aria-label={t('dashboard.summary')} className="grid grid-cols-2 gap-4 @4xl/page:grid-cols-4">
                <StatCard
                  label={t('dashboard.kpi.campaigns')}
                  value={formatNumber(summary.campaign_total)}
                  sub={
                    summary.archived_total > 0
                      ? t('dashboard.kpi.campaignsCompletedArchived', { completed: completedCount, archived: summary.archived_total })
                      : funnelSent > 0
                        ? t('dashboard.kpi.campaignsCompletedSent', { completed: completedCount, sent: formatNumber(funnelSent) })
                        : t('dashboard.kpi.campaignsCompleted', { completed: completedCount })
                  }
                  icon={<Send className="size-3.5" />}
                  tone="brand"
                  visual={<KpiSparkline values={sentSpark} colorVar="var(--brand)" />}
                  onClick={() => void navigate('/campaigns')}
                />
                <StatCard
                  label={t('dashboard.kpi.targets')}
                  value={formatNumber(summary.target_total)}
                  sub={
                    funnelSent > 0 ? (
                      <span>
                        {t('dashboard.kpi.targetsSentPrefix', { sent: formatNumber(funnelSent) })}{' · '}
                        <span className="font-medium text-info-ink">
                          {t('dashboard.kpi.targetsClickRate', { rate: formatPercent(funnelClicked, funnelSent) })}
                        </span>
                      </span>
                    ) : (
                      t('dashboard.kpi.targetsOrgSub', { count: formatNumber(summary.org_people_total ?? 0) })
                    )
                  }
                  icon={<Users className="size-3.5" />}
                  tone="info"
                  visual={<KpiSparkline values={openSpark} colorVar="var(--chart-2)" />}
                  onClick={() => void navigate('/targets')}
                />
                <StatCard
                  label={t('dashboard.kpi.sites')}
                  value={<span>{formatNumber(summary.running_site_total)}<span className="text-base font-medium text-ink-muted"> / {formatNumber(summary.site_total)}</span></span>}
                  sub={
                    summary.site_total > 0 ? (
                      <span>
                        {t('dashboard.kpi.sitesOnlineRate')}{' '}
                        <span className={siteOnlinePct === 100 ? 'font-medium text-success-ink' : 'font-medium text-ink-secondary'}>
                          {siteOnlinePct}%
                        </span>
                      </span>
                    ) : (
                      t('dashboard.kpi.sitesNone')
                    )
                  }
                  icon={<Globe className="size-3.5" />}
                  tone="success"
                  visual={<KpiOnlineRing running={summary.running_site_total} total={summary.site_total} />}
                  onClick={() => void navigate('/sites')}
                />
                <StatCard
                  label={t('dashboard.kpi.running')}
                  value={formatNumber(runningCount)}
                  sub={t('dashboard.kpi.runningQueueSub', { scheduled: scheduledCount, draft: draftCount })}
                  icon={<Activity className="size-3.5" />}
                  tone={runningCount > 0 ? 'success' : 'neutral'}
                  visual={<KpiSparkline values={hitSpark} colorVar="var(--success)" />}
                  onClick={() => void navigate('/campaigns?status=running')}
                />
              </section>

              {/* Middle 2:1 Split — Trend Chart + Department Risk Ranking */}
              <div className="grid gap-4 @4xl/page:grid-cols-12">
                <Card className="@4xl/page:col-span-8">
                  <CardHeader className="py-3.5">
                    <CardTitle>{t('dashboard.trend.title')}</CardTitle>
                    <Segmented<RangeDays>
                      ariaLabel={t('dashboard.trend.range')}
                      value={range}
                      onChange={handleRangeChange}
                      size="sm"
                      options={[
                        { value: '7', label: t('dashboard.trend.days7') },
                        { value: '30', label: t('dashboard.trend.days30') },
                        { value: '90', label: t('dashboard.trend.days90') },
                      ]}
                    />
                  </CardHeader>
                  <CardContent className="min-w-0 px-4 py-4 @md/page:px-5">
                    {timeseriesQuery.isError ? (
                      <LoadNotice label={t('dashboard.trend.title')} onRetry={() => void timeseriesQuery.refetch()} />
                    ) : (
                      <div aria-busy={timeseriesQuery.isLoading}>
                        <Suspense fallback={<Skeleton className="h-[268px] w-full" />}>
                          {timeseriesQuery.isLoading ? <Skeleton className="h-[268px] w-full" /> : <TrendChart data={timeseriesQuery.data?.series ?? []} days={Number(range)} />}
                        </Suspense>
                      </div>
                    )}
                  </CardContent>
                </Card>

                <Card className="flex flex-col @4xl/page:col-span-4">
                  <CardHeader className="py-3.5">
                    <CardTitle>{t('dashboard.deptRisk.title')}</CardTitle>
                    <Button variant="ghost" size="xs" onClick={() => void navigate('/targets')}>
                      {t('common.viewAll')}<ArrowRight className="h-3.5 w-3.5" />
                    </Button>
                  </CardHeader>
                  <CardContent className="flex flex-1 flex-col justify-center px-5 py-4">
                    {topRisk.length === 0 ? (
                      <EmptyState icon={<ShieldAlert className="h-4 w-4" />} title={t('dashboard.deptRisk.empty')} className="py-10" />
                    ) : (
                      <div className="space-y-4">
                        {topRisk.map((dept, idx) => {
                          const style = RANK_STYLE[idx] ?? { badge: 'bg-surface-muted text-ink-muted', bar: 'bg-brand', rate: 'text-ink-secondary' };
                          const title = maskIdentity ? t('dashboard.departmentHidden') : dept.department || dept.path || dept.company || '—';
                          const barWidth = Math.max(6, Math.min(100, (dept.submit_rate / maxRiskRate) * 100));
                          return (
                            <button
                              key={`${dept.org_unit_id || dept.path}-${idx}`}
                              type="button"
                              onClick={() => void navigate(dept.org_unit_id ? `/org/${dept.org_unit_id}` : '/targets')}
                              className="group block w-full rounded-lg p-1.5 -mx-1.5 text-left transition-colors hover:bg-surface-hover/70"
                            >
                              <div className="flex items-center justify-between gap-2">
                                <div className="flex min-w-0 items-center gap-2.5">
                                  <span className={cn('flex h-5 w-5 shrink-0 items-center justify-center rounded-md text-[11px] font-semibold tnum', style.badge)}>
                                    {idx + 1}
                                  </span>
                                  <span className="truncate text-[13px] font-medium text-ink group-hover:text-brand-ink">{title}</span>
                                </div>
                                <span className={cn('shrink-0 font-mono text-xs font-semibold tnum', style.rate)}>
                                  {dept.submit_rate.toFixed(1)}%
                                </span>
                              </div>
                              <div className="mt-2 ml-[30px] space-y-1">
                                <div className="h-1.5 w-full overflow-hidden rounded-full bg-surface-muted">
                                  <div className={cn('h-full rounded-full transition-[width] duration-300', style.bar)} style={{ width: `${barWidth}%` }} />
                                </div>
                                <div className="flex items-center justify-between text-[11px] text-ink-muted tnum">
                                  <span>{t('dashboard.deptRisk.meta', { click: `${dept.click_rate.toFixed(1)}%`, sent: dept.sent })}</span>
                                  {!maskIdentity && dept.company && dept.department && <span className="truncate max-w-[120px]">{dept.company}</span>}
                                </div>
                              </div>
                            </button>
                          );
                        })}
                      </div>
                    )}
                  </CardContent>
                </Card>
              </div>

              {/* Bottom 2:1 Split — Recent Campaigns Table + Site Status */}
              <div className="grid gap-4 @4xl/page:grid-cols-12">
                <Card className="@4xl/page:col-span-8">
                  <CardHeader className="py-3.5">
                    <CardTitle>{t('dashboard.recentCampaigns')}</CardTitle>
                    <Button variant="ghost" size="xs" onClick={() => void navigate('/campaigns')}>
                      {t('common.viewAll')}<ArrowRight className="h-3.5 w-3.5" />
                    </Button>
                  </CardHeader>
                  {recentCampaigns.length === 0 ? (
                    <EmptyState icon={<Send className="h-4 w-4" />} title={t('dashboard.noRecentCampaigns')} className="py-10" />
                  ) : (
                    <div className="overflow-x-auto">
                      <table className="w-full text-left text-xs">
                        <thead>
                          <tr className="border-b border-border bg-surface-muted/45 text-[11px] font-medium text-ink-muted">
                            <th className="px-5 py-2.5 font-medium">{t('dashboard.recent.colName')}</th>
                            <th className="px-3 py-2.5 font-medium">{t('dashboard.recent.colStatus')}</th>
                            <th className="px-3 py-2.5 text-right font-medium">{t('dashboard.recent.colTargets')}</th>
                            <th className="px-3 py-2.5 text-right font-medium">{t('dashboard.recent.colRiskRate')}</th>
                            <th className="px-5 py-2.5 text-right font-medium">{t('dashboard.recent.colCreated')}</th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-border">
                          {recentCampaigns.map(c => {
                            const f = summary.recent_funnels?.[c.id];
                            const targetTotal = f?.target_total ?? c.target_count ?? 0;
                            const hasSent = Boolean(f && f.sent > 0);
                            return (
                              <tr
                                key={c.id}
                                tabIndex={0}
                                role="link"
                                {...prefetchHandlers(`/campaigns/${c.id}`)}
                                onClick={() => void navigate(`/campaigns/${c.id}`)}
                                onKeyDown={e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); void navigate(`/campaigns/${c.id}`); } }}
                                className="group cursor-pointer transition-colors hover:bg-surface-hover/65 focus-visible:bg-surface-hover/65 focus-visible:outline-none"
                              >
                                <td className="max-w-[260px] truncate px-5 py-3 text-[13px] font-medium text-ink group-hover:text-brand-ink">
                                  {c.name}
                                </td>
                                <td className="whitespace-nowrap px-3 py-3">
                                  <Badge tone={campaignStatusTone(c.status)} dot pulse={c.status === 'running'} size="sm">
                                    {t(campaignStatusKey(c.status))}
                                  </Badge>
                                </td>
                                <td className="whitespace-nowrap px-3 py-3 text-right font-mono text-ink-secondary tnum">
                                  {formatNumber(targetTotal)}
                                </td>
                                <td className="whitespace-nowrap px-3 py-3 text-right font-mono font-medium tnum">
                                  {hasSent && f ? (
                                    <span className={f.submitted > 0 ? 'text-risk-ink' : 'text-ink-secondary'}>
                                      {formatPercent(f.submitted, f.sent)}
                                    </span>
                                  ) : (
                                    <span className="text-ink-muted">—</span>
                                  )}
                                </td>
                                <td className="whitespace-nowrap px-5 py-3 text-right font-mono text-ink-muted tnum">
                                  {formatDateInput(c.created_at) || '—'}
                                </td>
                              </tr>
                            );
                          })}
                        </tbody>
                      </table>
                    </div>
                  )}
                </Card>

                <Card className="@4xl/page:col-span-4">
                  <CardHeader className="py-3.5">
                    <CardTitle>{t('dashboard.siteStatus')}</CardTitle>
                    <Button variant="ghost" size="xs" onClick={() => void navigate('/sites')}>
                      {t('common.viewAll')}<ArrowRight className="h-3.5 w-3.5" />
                    </Button>
                  </CardHeader>
                  <div className="divide-y divide-border">
                    {recentSites.length === 0 ? <EmptyState icon={<Globe className="h-4 w-4" />} title={t('dashboard.noRecentSites')} className="py-10" /> : recentSites.map(site => {
                      const isRunning = site.status === 'running';
                      const isError = site.status === 'error';
                      return (
                        <div key={site.id} className="flex items-center justify-between gap-3 px-5 py-3 transition-colors hover:bg-surface-hover/65">
                          <button type="button" {...prefetchHandlers(`/sites/${site.id}`)} onClick={() => void navigate(`/sites/${site.id}`)} className="flex min-w-0 flex-1 items-center gap-3 text-left">
                            <span className={cn(
                              'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border',
                              isRunning ? 'border-success-border/70 bg-success-soft/60 text-success-ink' : 'border-border bg-surface-muted text-ink-muted',
                            )} aria-hidden>
                              <Globe className="h-4 w-4" />
                            </span>
                            <div className="min-w-0 flex-1">
                              <div className="truncate text-[13px] font-medium text-ink hover:text-brand-ink">{site.name}</div>
                              <div className="mt-0.5 truncate font-mono text-[11px] text-ink-muted">
                                {maskIdentity ? t('dashboard.addressHidden') : site.public_url || `${site.bind_addr}:${site.port}`}
                              </div>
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
