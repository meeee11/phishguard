import { useMemo } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { Activity, ArrowUpRight, Cpu, Database, Folder, HardDrive, Layers, RefreshCw, Server } from 'lucide-react';
import { getHealthDetail, getMetricsText, getOperationsStatus, type OperationsStatus } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, Card, CardFooter, DisclosurePanel, QueryBoundary, Skeleton, type BadgeTone } from '@/design-system';
import { useT, type Locale } from '@/i18n';
import { useCopyFeedback } from '@/lib/clipboard';
import { formatBytes, formatDateTime, formatDurationSeconds, formatNumber, formatShortTime } from '@/lib/format';
import { campaignStatusKey, campaignStatusTone } from '@/modules/campaigns/statusMeta';
import { OpsMaintenanceCard } from './OpsMaintenanceCard';
import { CopyButton, MetricTile, QueryBody, SettingsCard } from './settingsUi';

const HEALTH_CHECK_LABELS: Record<string, [string, string]> = {
  database: ['数据库 (SQLite)', 'Database (SQLite)'], sqlite: ['数据库 (SQLite)', 'Database (SQLite)'],
  scheduler: ['发信调度器', 'Mail Scheduler'], disk: ['磁盘空间', 'Disk Space'], storage: ['存储目录', 'Data Storage'],
  sites: ['落地站点', 'Landing Sites'], site_certs: ['站点证书', 'Site Certificates'], certs: ['TLS 证书', 'TLS Certificates'],
  certificates: ['TLS 证书', 'TLS Certificates'], campaigns: ['演练统计', 'Campaigns'], smtp: ['SMTP 通道', 'SMTP Accounts'],
  beacon: ['受控端监听', 'Beacon Listeners'], memory: ['内存使用', 'Memory Usage'],
};

const getHealthCheckLabel = (key: string, locale: Locale) => HEALTH_CHECK_LABELS[key.toLowerCase()]?.[locale === 'en-US' ? 1 : 0] ?? key;
const formatAppVersion = (raw: string) => { const s = raw.trim(); return !s ? 'dev' : /^\d/.test(s) ? `v${s}` : s; };

function parsePrometheusText(raw: string): Map<string, number> {
  const out = new Map<string, number>();
  for (const line of raw.split('\n')) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith('#')) continue;
    const m = /^([^\s]+)\s+([-+]?\d+(?:\.\d+)?(?:[eE][-+]?\d+)?)$/.exec(trimmed);
    const val = m ? Number(m[2]) : NaN;
    if (m && Number.isFinite(val)) out.set(m[1]!, val);
  }
  return out;
}

function extractCampaignStatusCounts(metrics: Map<string, number>) {
  const rows: Array<{ status: string; count: number }> = [];
  for (const [k, v] of metrics.entries()) {
    const m = /^fishtool_campaigns_total\{status="([^"]+)"\}$/.exec(k);
    if (m?.[1]) rows.push({ status: m[1], count: v });
  }
  return rows.sort((a, b) => b.count - a.count);
}

function classifyHealthTone(value: string): BadgeTone {
  const v = value.trim().toLowerCase();
  if (v === 'ok' || v.startsWith('ok ') || v.startsWith('ok(')) return 'success';
  return v.startsWith('expiring') || v.startsWith('warn') || v.includes('degraded') ? 'warning' : 'danger';
}

function hasDiskCapacity(storage: OperationsStatus['storage']) {
  const { disk_available_bytes: available, disk_total_bytes: total } = storage;
  return storage.status === 'ok' && Number.isFinite(total) && total > 0 && available >= 0 && available <= total;
}

function OperationsSummary({ ops, refreshing, onRefresh }: {
  ops: OperationsStatus; refreshing: boolean; onRefresh: () => void;
}) {
  const { t, locale } = useT();
  const { application, database, storage, scheduler } = ops;
  const healthy = ops.status === 'ok';
  const metrics = [
    {
      label: t('settings.ops.statusLabel'), icon: Server,
      value: healthy ? t('settings.ops.healthy') : t('settings.ops.degraded'),
      color: healthy ? 'text-success-ink' : 'text-warning-ink',
      detail: t('settings.ops.uptimeSub', { uptime: formatDurationSeconds(application.uptime_seconds, locale) }),
    },
    {
      label: t('settings.ops.dbSize'), icon: Database,
      value: database.status === 'ok' ? formatBytes(database.allocated_bytes) : '—',
      detail: t(database.status === 'ok' ? 'settings.ops.sqliteOk' : 'settings.ops.sqliteUnavailable'),
    },
    {
      label: t('settings.ops.dataUsage'), icon: Folder,
      value: storage.status === 'ok' ? formatBytes(storage.data_usage_bytes) : '—',
      detail: hasDiskCapacity(storage)
        ? t('settings.ops.diskAvailSub', { size: formatBytes(storage.disk_available_bytes) })
        : t('settings.ops.diskUnavailable'),
    },
    {
      label: t('settings.ops.scheduler'), icon: Cpu,
      value: formatNumber(scheduler.pending_jobs + scheduler.running_jobs),
      color: scheduler.failed_jobs > 0 || !scheduler.running ? 'text-warning-ink' : undefined,
      detail: t('settings.ops.schedulerSub', { sent: scheduler.emails_sent, failed: scheduler.emails_failed }),
    },
  ];

  return (
    <Card>
      <dl className="grid grid-cols-2 gap-y-5 py-5 @3xl/ops:grid-cols-4">
        {metrics.map(({ label, icon: Icon, value, color, detail }) => (
          <div key={label} className="row-span-2 grid min-w-0 grid-rows-subgrid gap-y-2 border-border px-4 even:border-l @md/ops:px-5 @3xl/ops:not-first:border-l">
            <dt className="flex items-start gap-2 text-xs font-medium text-ink-secondary">
              <Icon aria-hidden className="size-4 shrink-0 text-brand-ink" />{label}
            </dt>
            <dd className="space-y-1 [overflow-wrap:anywhere] tnum">
              <div className={`text-xl leading-8 font-semibold tracking-tight @md/ops:text-2xl ${color ?? 'text-ink'}`}>{value}</div>
              <div className="text-xs leading-5 text-ink-muted">{detail}</div>
            </dd>
          </div>
        ))}
      </dl>
      <CardFooter className="gap-x-4 gap-y-2 px-4 py-2.5 text-xs text-ink-muted @md/ops:px-5">
        <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 [overflow-wrap:anywhere]">
          <span>{t('settings.ops.versionPrefix')} <span className="font-mono font-medium text-ink">{formatAppVersion(application.version)}</span>
            {application.commit && <span className="font-mono"> ({application.commit}{application.dirty && '-dirty'})</span>}
          </span>
          <span className="font-mono">{application.go_version} · {application.os}/{application.architecture}</span>
        </div>
        <div className="flex grow flex-wrap items-center justify-between gap-3 @3xl/ops:grow-0">
          <time className="tnum" dateTime={ops.refreshed_at} title={formatDateTime(ops.refreshed_at, true)}>
            {t('settings.ops.updatedAt', { time: formatShortTime(ops.refreshed_at) })}
          </time>
          <Button size="sm" variant="secondary" loading={refreshing} onClick={onRefresh}>
            {!refreshing && <RefreshCw className="size-3.5" aria-hidden />}{t('common.refresh')}
          </Button>
        </div>
      </CardFooter>
    </Card>
  );
}

function StorageCard({ storage, database }: Pick<OperationsStatus, 'storage' | 'database'>) {
  const { t } = useT();
  const { disk_available_bytes: available, disk_total_bytes: total } = storage;
  const hasSpaceInfo = hasDiskCapacity(storage);
  const used = total - available;
  const percent = hasSpaceInfo ? Math.round(used / total * 100) : 0;
  const color = percent >= 90 ? 'text-danger' : percent >= 75 ? 'text-warning' : 'text-brand';
  const usedLabel = t(storage.disk_free_bytes > available ? 'settings.ops.diskUsedReserved' : 'settings.ops.diskUsed', { used: formatBytes(used) });
  const totalLabel = t('settings.ops.diskTotal', { total: formatBytes(total) });

  return (
    <SettingsCard
      title={t('settings.ops.storageTitle')}
      icon={<HardDrive className="size-4 text-brand-ink" aria-hidden />}
      contentClassName="flex flex-wrap items-center gap-x-5 gap-y-4"
    >
      {hasSpaceInfo ? (
        <div className="flex min-w-0 flex-[2_1_12rem] items-center gap-3">
          <div
            role="meter" aria-label={t('settings.ops.diskUsage')} aria-valuemin={0} aria-valuemax={100} aria-valuenow={percent}
            aria-valuetext={`${percent}% · ${usedLabel} · ${totalLabel}`}
            className="relative grid size-20 shrink-0 place-items-center"
          >
            <svg viewBox="0 0 80 80" className="absolute inset-0 -rotate-90" fill="none" strokeWidth="7" stroke="currentColor" aria-hidden>
              <circle cx="40" cy="40" r="35" className="text-surface-hover" />
              <circle cx="40" cy="40" r="35" className={color} pathLength="100" strokeDasharray={`${percent} 100`} />
            </svg>
            <span className="text-lg font-semibold tracking-tight tnum">{percent}%</span>
          </div>
          <div className="space-y-1 text-xs leading-5 text-ink-secondary tnum">
            <div className="font-medium text-ink">{t('settings.ops.diskUsage')}</div>
            <div>{usedLabel}</div>
            <div>{totalLabel}</div>
          </div>
        </div>
      ) : (
        <p className="flex-1 basis-36 text-xs text-ink-muted">{t('settings.ops.diskUnavailable')}</p>
      )}
      <dl className="min-w-0 flex-1 basis-32 space-y-2 text-xs">
        {([
          ['settings.ops.dbSize', database.status === 'ok' ? database.allocated_bytes : null],
          ['settings.ops.entAttachments', storage.status === 'ok' ? storage.attachment_bytes : null],
          ['settings.ops.screenshots', storage.status === 'ok' ? storage.screenshot_bytes : null],
        ] as const).map(([key, value]) => (
          <div key={key} className="flex items-baseline justify-between gap-2">
            <dt className="text-ink-muted">{t(key)}</dt>
            <dd className="font-medium whitespace-nowrap tnum">{formatBytes(value)}</dd>
          </div>
        ))}
      </dl>
    </SettingsCard>
  );
}

export function OpsSection() {
  const { t } = useT();
  const navigate = useNavigate();
  const opsQuery = useQuery({ queryKey: queryKeys.ops.status, queryFn: getOperationsStatus, refetchInterval: 30_000 });

  return (
    <QueryBoundary isLoading={opsQuery.isLoading} error={opsQuery.error} data={opsQuery.data} onRetry={() => void opsQuery.refetch()}>
      {ops => {
        const entities = [
          { label: t('settings.ops.entCampaigns'), val: formatNumber(ops.entities.campaigns), to: '/campaigns' },
          { label: t('settings.ops.entTemplates'), val: formatNumber(ops.entities.email_templates), to: '/templates' },
          { label: t('settings.ops.entSmtp'), val: formatNumber(ops.entities.smtp_accounts), sub: t('settings.ops.activeCount', { count: ops.entities.active_smtp }), to: '/smtp' },
          { label: t('settings.ops.entSites'), val: formatNumber(ops.entities.site_services), sub: t('settings.ops.runningCount', { count: ops.entities.running_sites }), to: '/sites' },
          { label: t('settings.ops.entScenarios'), val: formatNumber(ops.entities.scenarios), to: '/scenarios' },
          { label: t('settings.ops.entAttachments'), val: formatNumber(ops.entities.attachments), to: '/attachments' },
          { label: t('settings.ops.entListeners'), val: formatNumber(ops.entities.beacon_listeners), sub: t('settings.ops.runningCount', { count: ops.entities.running_listeners }), to: '/beacon' },
          { label: t('settings.ops.entHosts'), val: formatNumber(ops.entities.beacon_victims), to: '/beacon' },
        ];

        return (
          <div className="@container/ops space-y-4">
            <OperationsSummary ops={ops} refreshing={opsQuery.isFetching} onRefresh={() => void opsQuery.refetch()} />

            <div className="grid gap-4 @3xl/ops:grid-cols-2">
              <SettingsCard
                title={t('settings.ops.schedulerTitle')}
                icon={<Cpu className="size-4 text-brand-ink" aria-hidden />}
                actions={<Badge size="sm" tone={ops.scheduler.running ? 'success' : 'danger'} dot>{ops.scheduler.running ? t('settings.ops.schedulerRunning') : t('settings.ops.schedulerStopped')}</Badge>}
                contentClassName="space-y-3"
              >
                <dl className="grid grid-cols-3 gap-3 text-xs">
                  {([
                    ['settings.ops.jobsProcessed', ops.scheduler.jobs_processed],
                    ['settings.ops.pendingTargets', ops.scheduler.pending_targets],
                    ['settings.ops.failedJobs', ops.scheduler.failed_jobs],
                  ] as const).map(([key, value]) => (
                    <div key={key} className="flex flex-col justify-between gap-1">
                      <dt className="text-ink-muted">{t(key)}</dt>
                      <dd className="text-lg font-semibold [overflow-wrap:anywhere] tnum">{formatNumber(value)}</dd>
                    </div>
                  ))}
                </dl>
                <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-3 text-xs">
                  <span className="text-ink-muted">{t('settings.ops.lastRun')}</span>
                  <span className="font-medium text-ink tnum">{ops.scheduler.last_run_at ? formatDateTime(ops.scheduler.last_run_at, true) : '—'}</span>
                </div>
                {ops.scheduler.last_run_error && <Alert tone="danger">{ops.scheduler.last_run_error}</Alert>}
              </SettingsCard>
              <StorageCard storage={ops.storage} database={ops.database} />
            </div>

            <DisclosurePanel
              title={t('settings.ops.entitiesTitle')}
              icon={<Layers className="h-4 w-4" />}
              summary={t('settings.ux.entitiesSummary', {
                total: formatNumber(
                  ops.entities.campaigns + ops.entities.email_templates + ops.entities.smtp_accounts + ops.entities.site_services
                    + ops.entities.scenarios + ops.entities.attachments + ops.entities.beacon_listeners + ops.entities.beacon_victims,
                ),
              })}
              badge={
                <span className="hidden flex-wrap items-center gap-1.5 sm:inline-flex">
                  <Badge size="sm" tone="neutral">{t('settings.ops.entCampaigns')} {formatNumber(ops.entities.campaigns)}</Badge>
                  <Badge size="sm" tone="neutral">{t('settings.ops.entSites')} {formatNumber(ops.entities.site_services)}</Badge>
                  <Badge size="sm" tone="neutral">{t('settings.ops.entListeners')} {formatNumber(ops.entities.beacon_listeners)}</Badge>
                </span>
              }
              bodyClassName="grid grid-cols-2 gap-3 sm:grid-cols-4"
            >
              {entities.map(item => (
                <button key={item.label} type="button" onClick={() => void navigate(item.to)} className="group rounded-lg border border-border bg-surface p-3 text-left transition-[border-color,background-color] hover:border-brand-border hover:bg-surface-hover/60">
                  <div className="flex items-center justify-between gap-1 text-[11px] text-ink-muted">
                    <span className="truncate">{item.label}</span>
                    <ArrowUpRight className="h-3.5 w-3.5 shrink-0 text-brand opacity-0 transition-opacity group-hover:opacity-100" aria-hidden />
                  </div>
                  <div className="mt-1 font-mono text-base font-semibold text-ink tnum">{item.val}</div>
                  {item.sub && <div className="mt-0.5 text-[11px] text-ink-muted tnum">{item.sub}</div>}
                </button>
              ))}
            </DisclosurePanel>

            <OpsMaintenanceCard />
          </div>
        );
      }}
    </QueryBoundary>
  );
}

export function HealthSection() {
  const { t, locale } = useT();
  const { copiedKey, copy } = useCopyFeedback();

  const healthQuery = useQuery({ queryKey: queryKeys.ops.healthDetail, queryFn: getHealthDetail, refetchInterval: 30_000 });
  const metricsQuery = useQuery({ queryKey: queryKeys.ops.metricsText, queryFn: getMetricsText, refetchInterval: 30_000, gcTime: 30_000 });
  const parsedMetrics = useMemo(() => (metricsQuery.data ? parsePrometheusText(metricsQuery.data) : new Map<string, number>()), [metricsQuery.data]);
  const campaignCounts = useMemo(() => extractCampaignStatusCounts(parsedMetrics), [parsedMetrics]);
  const failedEmails = parsedMetrics.get('fishtool_scheduler_emails_failed_total') ?? 0;
  const rawMetricsLineCount = useMemo(() => (metricsQuery.data ? metricsQuery.data.trim().split('\n').length : 0), [metricsQuery.data]);

  return (
    <div className="space-y-6">
      <SettingsCard
        title={t('settings.health.title')} description={t('settings.health.desc')}
        actions={
          <Button size="sm" variant="secondary" loading={healthQuery.isFetching || metricsQuery.isFetching} onClick={() => { void healthQuery.refetch(); void metricsQuery.refetch(); }}>
            <RefreshCw className="h-3.5 w-3.5" />{t('settings.health.recheck')}
          </Button>
        }
      >
        <QueryBoundary isLoading={healthQuery.isLoading} error={healthQuery.error} data={healthQuery.data} onRetry={() => void healthQuery.refetch()}>
          {data => {
            const entries = Object.entries(data.checks ?? {}).sort(([, a], [, b]) => {
              const rank = (s: string) => { const tone = classifyHealthTone(s); return tone === 'danger' ? 0 : tone === 'warning' ? 1 : 2; };
              return rank(a) - rank(b);
            });
            const okCount = entries.filter(([, v]) => classifyHealthTone(v) === 'success').length;
            const issueCount = entries.length - okCount;
            return (
              <div className="space-y-3">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-xs text-ink-muted">{t('settings.health.overall')}</span>
                  <Badge tone={data.status === 'ok' ? 'success' : 'danger'} dot>{data.status === 'ok' ? t('settings.ops.healthy') : t('settings.ops.degraded')}</Badge>
                  <Badge size="sm" tone="neutral">{t('settings.ux.healthPassed', { ok: okCount, total: entries.length })}</Badge>
                  {issueCount > 0 && <Badge size="sm" tone="warning">{t('settings.ux.healthIssues', { count: issueCount })}</Badge>}
                </div>
                <div className="grid gap-2.5 sm:grid-cols-2">
                  {entries.map(([k, v]) => {
                    const tone = classifyHealthTone(v);
                    return (
                      <div key={k} className={`flex items-center justify-between gap-2 rounded-lg border px-3.5 py-2.5 text-xs ${tone === 'danger' ? 'border-danger-border/70 bg-danger-soft/25' : tone === 'warning' ? 'border-warning-border/70 bg-warning-soft/25' : 'border-border bg-surface-muted/35'}`}>
                        <span className="font-medium text-ink" title={k}>{getHealthCheckLabel(k, locale)}</span>
                        <Badge size="sm" tone={tone}>{v}</Badge>
                      </div>
                    );
                  })}
                </div>
              </div>
            );
          }}
        </QueryBoundary>
      </SettingsCard>

      <SettingsCard
        title={t('settings.health.metricsTitle')} description={t('settings.health.metricsDesc')}
        contentClassName="space-y-4"
      >
        <QueryBody
          isLoading={metricsQuery.isLoading} isError={metricsQuery.isError} error={metricsQuery.error} onRetry={() => void metricsQuery.refetch()}
          skeleton={<div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5">{Array.from({ length: 5 }, (_, i) => <Skeleton key={i} className="h-20 rounded-lg" />)}</div>}
        >
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
            <MetricTile label={t('settings.ops.jobsProcessed')} value={formatNumber(parsedMetrics.get('fishtool_scheduler_jobs_processed_total') ?? 0)} />
            <MetricTile label={t('settings.health.emailsSent')} value={formatNumber(parsedMetrics.get('fishtool_scheduler_emails_sent_total') ?? 0)} valueClassName="text-success-ink" />
            <MetricTile label={t('settings.health.emailsFailed')} value={formatNumber(failedEmails)} valueClassName={failedEmails > 0 ? 'text-danger-ink' : 'text-ink'} />
            <MetricTile label={t('settings.ops.entSites')} value={`${formatNumber(parsedMetrics.get('fishtool_sites_running') ?? 0)} / ${formatNumber(parsedMetrics.get('fishtool_sites_total') ?? 0)}`} />
            <MetricTile label={t('settings.health.activeSmtp')} value={formatNumber(parsedMetrics.get('fishtool_smtp_accounts_active') ?? 0)} />
          </div>
          {campaignCounts.length > 0 && (
            <div className="flex flex-wrap items-center gap-2 rounded-lg border border-border bg-surface-muted/25 px-3.5 py-2.5 text-xs">
              <span className="font-medium text-ink-muted">{t('settings.health.campaignsByStatus')}:</span>
              {campaignCounts.map(row => <Badge key={row.status} size="sm" tone={campaignStatusTone(row.status)}>{t(campaignStatusKey(row.status))}: {formatNumber(row.count)}</Badge>)}
            </div>
          )}
          <DisclosurePanel
            title={t('settings.health.showMetrics')}
            icon={<Activity className="h-4 w-4" />}
            summary={t('settings.ux.rawMetricsSummary', { lines: rawMetricsLineCount })}
            headerAction={metricsQuery.data ? <CopyButton copied={copiedKey === 'metrics'} label={t('common.copy')} onClick={() => void copy(metricsQuery.data, t('common.copied'), 'metrics')} /> : undefined}
          >
            <pre className="max-h-96 overflow-auto overscroll-contain rounded-lg border border-border bg-surface-muted/40 p-3 font-mono text-[11px] leading-relaxed text-ink-secondary">
              {metricsQuery.data || t('settings.health.noMetrics')}
            </pre>
          </DisclosurePanel>
        </QueryBody>
      </SettingsCard>
    </div>
  );
}
