import { lazy, Suspense, useEffect, useState } from 'react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Copy, ExternalLink, MoreHorizontal, Pencil, Play, RefreshCw, Square, Trash2, Workflow, X } from 'lucide-react';
import { toast } from 'sonner';
import { getScenario } from '@/api/content';
import type { SiteService } from '@/api/generated';
import { createSitePreviewLink, getSite, listSiteAssets, startSite, stopSite } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { ActionMenu, Badge, Button, Card, CardContent, CopyButton, PageContainer, PageHeader, PageTabs, QueryBoundary, Skeleton, useConfirm } from '@/design-system';
import { useT } from '@/i18n';
import { copyWithToast } from '@/lib/clipboard';
import { formatDateTime } from '@/lib/format';
import { siteTopic, useLiveInvalidation } from '@/lib/sse';
import { SiteTunnelCard } from './SiteTunnelCard';
import { confirmAndDeleteSite, confirmStartSite, formatSiteAddr, resolveSiteUrl, toastErr } from './siteShared';
import { SiteStatusBadge, UrlActions } from './siteUi';

const SiteTimelineTab = lazy(() => import('./SiteTimelineTab').then(m => ({ default: m.SiteTimelineTab })));
const SiteAssetsTab = lazy(() => import('./SiteAssetsTab').then(m => ({ default: m.SiteAssetsTab })));
const SiteCallbacksTab = lazy(() => import('./SiteCallbacksTab').then(m => ({ default: m.SiteCallbacksTab })));
const SiteFormModal = lazy(() => import('./SiteFormModal').then(m => ({ default: m.SiteFormModal })));
const SiteRoutesTab = lazy(() => import('./SiteRoutesTab').then(m => ({ default: m.SiteRoutesTab })));
const SitePolicyTab = lazy(() => import('./SitePolicyTab').then(m => ({ default: m.SitePolicyTab })));
const SiteTlsTab = lazy(() => import('./SiteTlsTab').then(m => ({ default: m.SiteTlsTab })));

const SITE_TABS = ['timeline', 'routes', 'policy', 'callbacks', 'assets', 'tls'] as const;
type SiteTab = (typeof SITE_TABS)[number];

function countPolicyRules(site: SiteService): number | undefined {
  const p = site.config?.access_policy;
  if (!p) return undefined;
  const total = (p.allow_cidrs?.length ?? 0) + (p.deny_cidrs?.length ?? 0) + (p.allow_regions?.length ?? 0) + (p.deny_regions?.length ?? 0) + (p.active_from || p.active_until ? 1 : 0);
  return total > 0 ? total : undefined;
}

export function SiteDetailPage() {
  const { id = '' } = useParams();
  const { t } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const [searchParams, setSearchParams] = useSearchParams();
  const [previewLink, setPreviewLink] = useState<{ url: string; expiresAt?: string } | null>(null);
  const [editOpen, setEditOpen] = useState(false);
  const [timelineTotal, setTimelineTotal] = useState<number | undefined>(undefined);

  useEffect(() => { setPreviewLink(null); setEditOpen(false); setTimelineTotal(undefined); }, [id]);

  const rawTab = searchParams.get('tab') ?? '';
  const tab: SiteTab = (SITE_TABS as readonly string[]).includes(rawTab) ? (rawTab as SiteTab) : 'timeline';
  const setTab = (next: string) => { const sp = new URLSearchParams(searchParams); sp.set('tab', next); setSearchParams(sp, { replace: true }); };

  const siteQuery = useQuery({ queryKey: queryKeys.sites.detail(id), queryFn: () => getSite(id), enabled: Boolean(id) });
  const scenarioId = siteQuery.data?.scenario_id ?? '';
  const scenarioQuery = useQuery({ queryKey: queryKeys.scenarios.summary(scenarioId), queryFn: () => getScenario(scenarioId), enabled: Boolean(scenarioId) && !siteQuery.data?.scenario_name });
  const assetsCountQuery = useQuery({ queryKey: queryKeys.sites.assets(id), queryFn: () => listSiteAssets(id), enabled: Boolean(id) && tab === 'assets' });

  const liveConnected = useLiveInvalidation({
    topics: id ? [siteTopic(id)] : [], enabled: Boolean(id), debounceMs: 800, pollIntervalMs: 30_000,
    refresh: events => {
      const all = !events?.length;
      const hasStatus = all || events.some(e => e.type === 'site.status');
      const hasTraffic = all || events.some(e => e.type === 'site.visit' || e.type === 'campaign.activity');
      if (hasStatus || hasTraffic) void qc.invalidateQueries({ queryKey: queryKeys.sites.detail(id), exact: true });
      if (hasStatus) void qc.invalidateQueries({ queryKey: queryKeys.sites.tunnel(id) });
      if (hasTraffic) for (const k of ['timeline', 'timeline-targets', 'visit-logs', 'callbacks']) void qc.invalidateQueries({ queryKey: queryKeys.sites.sub(id, k) });
    },
  });

  const toggleMutation = useMutation({
    mutationFn: (running: boolean) => (running ? stopSite(id) : startSite(id)),
    onSuccess: (_res, running) => {
      toast.success(t(running ? 'sites.stoppedToast' : 'sites.startedToast'));
      for (const queryKey of [queryKeys.sites.detail(id), queryKeys.sites.tunnel(id), queryKeys.sites.listAll, queryKeys.sites.stats, queryKeys.sites.picker, queryKeys.dashboard.summary]) void qc.invalidateQueries({ queryKey });
    },
    onError: toastErr,
  });

  const previewMutation = useMutation({
    mutationFn: () => createSitePreviewLink(id),
    onSuccess: res => {
      setPreviewLink({ url: res.url, expiresAt: res.expires_at });
      void copyWithToast(res.url, t('sites.detail.previewCopiedToast'), t('common.copyFailed'));
    },
    onError: toastErr,
  });

  const handleToggleSite = async (site: SiteService) => {
    const running = site.status === 'running';
    if (!running && !(await confirmStartSite(site, confirm, t))) return;
    toggleMutation.mutate(running);
  };

  return (
    <PageContainer>
      <QueryBoundary isLoading={siteQuery.isLoading} error={siteQuery.error} data={siteQuery.data} onRetry={() => void siteQuery.refetch()}>
        {site => {
          const isRunning = site.status === 'running';
          const siteUrl = resolveSiteUrl(site);
          return (
            <>
              <PageHeader
                backTo="/sites"
                backLabel={t('sites.title')}
                title={site.name}
                description={
                  <span className="inline-flex max-w-full items-center gap-1.5">
                    <span className="truncate font-mono">{formatSiteAddr(site, true)}</span>
                    {siteUrl && <CopyButton text={siteUrl} tooltip={t('sites.detail.copyUrl')} className="h-6 w-6 shrink-0" />}
                  </span>
                }
                badge={
                  <div className="flex items-center gap-1.5">
                    <SiteStatusBadge status={site.status} />
                    {liveConnected && <Badge size="sm" tone="info" dot pulse>{t('common.live')}</Badge>}
                  </div>
                }
                actions={
                  <>
                    <Button size="icon" variant="secondary" title={t('common.refresh')} aria-label={t('common.refresh')} loading={siteQuery.isFetching} onClick={() => void qc.invalidateQueries({ queryKey: queryKeys.sites.detail(id) })}>
                      {!siteQuery.isFetching && <RefreshCw className="h-3.5 w-3.5" />}
                    </Button>
                    {isRunning && (
                      <Button size="sm" variant="secondary" loading={previewMutation.isPending} onClick={() => previewMutation.mutate()}>
                        <ExternalLink className="h-3.5 w-3.5" />{t('sites.previewLink')}
                      </Button>
                    )}
                    <Button size="sm" variant={isRunning ? 'secondary' : 'primary'} loading={toggleMutation.isPending} onClick={() => void handleToggleSite(site)}>
                      {isRunning ? <><Square className="h-3.5 w-3.5" />{t('sites.detail.stopSite')}</> : <><Play className="h-3.5 w-3.5" />{t('sites.detail.startSite')}</>}
                    </Button>
                    <ActionMenu
                      trigger={<Button variant="secondary" size="icon" title={t('common.more')} aria-label={t('common.more')}><MoreHorizontal className="h-4 w-4" /></Button>}
                      items={[
                        { label: t('common.edit'), icon: <Pencil className="h-3.5 w-3.5" />, onSelect: () => setEditOpen(true) },
                        ...(siteUrl ? [
                          { label: t('sites.detail.copyUrl'), icon: <Copy className="h-3.5 w-3.5" />, onSelect: () => void copyWithToast(siteUrl, t('common.copied'), t('common.copyFailed')) },
                          { label: t('sites.detail.openLink'), icon: <ExternalLink className="h-3.5 w-3.5" />, onSelect: () => { window.open(siteUrl, '_blank', 'noopener,noreferrer'); } },
                        ] : []),
                        { label: t('common.delete'), icon: <Trash2 className="h-3.5 w-3.5" />, tone: 'danger', separatorBefore: true, onSelect: () => void confirmAndDeleteSite(site, confirm, qc, t, () => void navigate('/sites')) },
                      ]}
                    />
                  </>
                }
              />

              <div className="mb-5 grid gap-3 rounded-xl border border-border bg-surface-muted/30 px-4 py-3 text-xs @xl/page:grid-cols-2 @4xl/page:grid-cols-4">
                <div className="min-w-0">
                  <div className="text-[11px] text-ink-muted">{t('sites.modal.bindScenario')}</div>
                  {site.scenario_id ? (
                    <Link to={`/scenarios/${site.scenario_id}`} className="mt-0.5 inline-flex max-w-full items-center gap-1 truncate font-medium text-brand-ink hover:underline">
                      <Workflow className="h-3 w-3 shrink-0" />
                      <span className="truncate">{site.scenario_name || scenarioQuery.data?.scenario.name || site.scenario_id}</span>
                    </Link>
                  ) : <div className="mt-0.5 text-ink-muted">{t('sites.modal.noScenario')}</div>}
                </div>
                <div className="min-w-0">
                  <div className="text-[11px] text-ink-muted">{t('sites.col.mode')}</div>
                  <div className="mt-0.5 truncate font-mono text-ink">
                    {site.scheme.toUpperCase()} · {site.serving_mode === 'domain' ? (site.hostnames ?? []).join(', ') || '—' : `${site.bind_addr}:${site.port}`}
                  </div>
                </div>
                <div className="min-w-0">
                  <div className="text-[11px] text-ink-muted">{t('sites.col.traffic')}</div>
                  <div className="mt-0.5 font-medium text-ink tnum">{t('sites.col.trafficVal', { requests: site.requests, submissions: site.submissions })}</div>
                </div>
                <div className="min-w-0">
                  <div className="text-[11px] text-ink-muted">{t('sites.detail.startedAt')} / {t('common.createdAt')}</div>
                  <div className="mt-0.5 font-mono text-ink-secondary tnum">{site.started_at ? formatDateTime(site.started_at) : '—'}</div>
                  <div className="font-mono text-[10px] text-ink-muted tnum">{formatDateTime(site.created_at)}</div>
                </div>
              </div>

              <SiteTunnelCard site={site} onPreviewLink={setPreviewLink} onEditSite={() => setEditOpen(true)} />

              {previewLink && (
                <Card className="mb-5">
                  <CardContent className="flex flex-wrap items-center justify-between gap-3 py-3">
                    <div className="flex min-w-0 flex-wrap items-center gap-2 text-xs">
                      <Badge size="sm" tone="brand">{t('sites.detail.previewBadge')}</Badge>
                      <code className="truncate font-mono text-ink">{previewLink.url}</code>
                      {previewLink.expiresAt && <span className="text-[11px] text-ink-muted tnum">({t('sites.detail.previewExpiresAt', { time: formatDateTime(previewLink.expiresAt) })})</span>}
                    </div>
                    <UrlActions url={previewLink.url} extra={<Button size="iconSm" variant="ghost" title={t('common.close')} aria-label={t('common.close')} onClick={() => setPreviewLink(null)}><X className="h-3.5 w-3.5" /></Button>} />
                  </CardContent>
                </Card>
              )}

              <PageTabs
                value={tab} onValueChange={setTab} className="mb-6"
                items={[
                  { value: 'timeline', label: t('sites.detail.tab.timeline'), count: timelineTotal ?? site.requests },
                  { value: 'routes', label: t('sites.detail.tab.routes') },
                  { value: 'policy', label: t('sites.detail.tab.policy'), count: countPolicyRules(site) },
                  { value: 'callbacks', label: t('sites.detail.tab.callbacks'), count: site.config?.callback_capture?.enabled ? (site.config.callback_capture.rules?.length || undefined) : undefined },
                  { value: 'assets', label: t('sites.tab.assets'), count: assetsCountQuery.data?.assets.length },
                  { value: 'tls', label: t('sites.tab.certs') },
                ]}
              />

              <Suspense fallback={<Skeleton className="animate-delayed-reveal h-64 w-full rounded-xl" />}>
                {tab === 'timeline' && <SiteTimelineTab siteId={id} onTotalChange={setTimelineTotal} />}
                {tab === 'routes' && <SiteRoutesTab site={site} />}
                {tab === 'policy' && <SitePolicyTab site={site} />}
                {tab === 'callbacks' && <SiteCallbacksTab site={site} />}
                {tab === 'assets' && <SiteAssetsTab siteId={id} faviconAssetId={site.favicon_asset_id} publicUrl={site.public_url} assetsPrefix={site.config?.route_prefixes?.assets} />}
                {tab === 'tls' && <SiteTlsTab site={site} />}
              </Suspense>
              <Suspense fallback={null}>{editOpen && <SiteFormModal open={editOpen} onOpenChange={setEditOpen} editing={site} />}</Suspense>
            </>
          );
        }}
      </QueryBoundary>
    </PageContainer>
  );
}
