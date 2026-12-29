import { lazy, Suspense, useEffect, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Activity, Archive, ArchiveRestore, BarChart3, ChevronDown, Code2, Copy,
  Download, ExternalLink, FileCode2, FileSpreadsheet, FileText, KeyRound, Link2,
  MoreHorizontal, Package, PackagePlus, Pause, Pencil, Play, Radio, RefreshCw, ScrollText, Send, ShieldCheck, Trash2,
  Users, ZoomIn, ZoomOut,
} from 'lucide-react';
import { useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { toast } from 'sonner';
import {
  archiveCampaign, campaignUrls, cloneCampaign, deleteCampaign, downloadCampaignArchiveZip,
  downloadCampaignBundle, downloadCampaignReportDocx, downloadCampaignReportHtml, downloadCampaignReportJson,
  downloadCampaignReportPdf, getCampaign, getCampaignDeletionImpact, getCampaignFunnel,
  getCampaignPrecheck, restoreCampaign, setCampaignLifecycle,
} from '@/api/campaigns';
import { getErrorMessage, parseErrorEnvelope, resolveErrorMessage } from '@/api/client';
import type { TargetStats } from '@/api/generated';
import { getSite } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { prefetchRoute } from '@/app/routeLoaders';
import {
  ActionMenu, Alert, Badge, Button, Modal, PageContainer, PageHeader, PageTabs,
  QueryBoundary, Segmented, Skeleton, Spinner, Tooltip, useConfirm,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatDateTime } from '@/lib/format';
import { campaignTopic, reconnectSseNow, siteTopic, useLiveInvalidation } from '@/lib/sse';
import { useAppMutation } from '@/lib/useAppMutation';
import { confirmArchiveAction, confirmDeleteWithImpact, confirmStartCampaign, runBlobDownload } from './campaignHelpers';
import { CampaignPipelineTopology } from './CampaignPipelineTopology';
import { CampaignStatusBadge } from './campaignUi';

const CampaignEditModal = lazy(() => import('./CampaignEditModal').then(m => ({ default: m.CampaignEditModal })));
const KitEditorModal = lazy(() => import('@/modules/kits/KitEditorModal').then(m => ({ default: m.KitEditorModal })));
const CampaignTargetTimelineSheet = lazy(() => import('./CampaignTargetTimelineSheet').then(m => ({ default: m.CampaignTargetTimelineSheet })));
const CampaignArchivePanel = lazy(() => import('./CampaignArchivePanel').then(m => ({ default: m.CampaignArchivePanel })));
const CampaignDeliveryTab = lazy(() => import('./CampaignDeliveryTab').then(m => ({ default: m.CampaignDeliveryTab })));
const CampaignDistributionTab = lazy(() => import('./CampaignDistributionTab').then(m => ({ default: m.CampaignDistributionTab })));
const CampaignFormsTab = lazy(() => import('./CampaignFormsTab').then(m => ({ default: m.CampaignFormsTab })));
const CampaignLogsTab = lazy(() => import('./CampaignLogsTab').then(m => ({ default: m.CampaignLogsTab })));
const CampaignRecordsTab = lazy(() => import('./CampaignRecordsTab').then(m => ({ default: m.CampaignRecordsTab })));
const CampaignStatsTab = lazy(() => import('./CampaignStatsTab').then(m => ({ default: m.CampaignStatsTab })));
const CampaignTargetsTab = lazy(() => import('./CampaignTargetsTab').then(m => ({ default: m.CampaignTargetsTab })));

type DetailTab = 'archive' | 'stats' | 'delivery' | 'logs' | 'records' | 'forms' | 'targets' | 'distribution';
const VALID_TABS: readonly DetailTab[] = ['archive', 'stats', 'delivery', 'logs', 'records', 'forms', 'targets', 'distribution'];
type ReportKind = 'pdf' | 'docx' | 'html' | 'json';
const REPORT_FNS = { pdf: downloadCampaignReportPdf, docx: downloadCampaignReportDocx, html: downloadCampaignReportHtml, json: downloadCampaignReportJson };
const REPORT_MENU_ITEMS: ReadonlyArray<{ kind: ReportKind; label: TranslationKey; Icon: typeof Download; sep?: boolean }> = [
  { kind: 'pdf', label: 'campaign.action.reportPdf', Icon: Download, sep: true },
  { kind: 'docx', label: 'campaign.report.docx', Icon: FileSpreadsheet },
  { kind: 'html', label: 'campaign.report.html', Icon: FileCode2 },
  { kind: 'json', label: 'campaign.report.json', Icon: Code2 },
];

export function CampaignDetailPage() {
  const { id = '' } = useParams();
  const { t } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const [searchParams, setSearchParams] = useSearchParams();

  const rawTab = searchParams.get('tab') ?? '';
  const explicitTab: DetailTab | null = VALID_TABS.includes(rawTab as DetailTab) ? (rawTab as DetailTab) : null;
  const updateParams = (tab: string, opts?: { stage?: string; targetStatus?: string; push?: boolean }) => {
    const next = new URLSearchParams(searchParams);
    next.set('tab', tab);
    if (tab === 'records' && opts?.stage && opts.stage !== 'all') next.set('stage', opts.stage); else next.delete('stage');
    if (tab === 'targets' && opts?.targetStatus) next.set('ts', opts.targetStatus); else next.delete('ts');
    next.delete('page');
    setSearchParams(next, { replace: !opts?.push });
  };

  const [report, setReport] = useState({ open: false, mode: 'pdf' as 'pdf' | 'html', img: 'loading' as 'loading' | 'loaded' | 'error', zoom: 100, nonce: 0 });
  const [htmlPreview, setHtmlPreview] = useState<{ loading: boolean; doc: string; error: string }>({ loading: false, doc: '', error: '' });
  const [editOpen, setEditOpen] = useState(false);
  const [saveKitOpen, setSaveKitOpen] = useState(false);
  const [inspectTarget, setInspectTarget] = useState<TargetStats | null>(null);
  const [livePulse, setLivePulse] = useState(false);
  const pulseTimerRef = useRef<number | null>(null);
  const openReportPreview = () => setReport(r => ({ open: true, mode: 'pdf', img: 'loading', zoom: 100, nonce: r.nonce + 1 }));

  useEffect(() => () => {
    if (pulseTimerRef.current !== null) window.clearTimeout(pulseTimerRef.current);
  }, []);

  useEffect(() => {
    setReport({ open: false, mode: 'pdf', img: 'loading', zoom: 100, nonce: 0 });
    setHtmlPreview({ loading: false, doc: '', error: '' });
    setEditOpen(false);
    setSaveKitOpen(false);
    setInspectTarget(null);
  }, [id]);

  useEffect(() => {
    if (!report.open || report.mode !== 'html' || !id) {
      setHtmlPreview({ loading: false, doc: '', error: '' });
      return;
    }
    const ctrl = new AbortController();
    setHtmlPreview({ loading: true, doc: '', error: '' });
    void fetch(campaignUrls.reportHtmlPreview(id, report.nonce || undefined), { credentials: 'same-origin', signal: ctrl.signal })
      .then(async res => {
        if (ctrl.signal.aborted) return;
        const ct = (res.headers.get('content-type') ?? '').toLowerCase();
        if (!res.ok || !ct.includes('text/html')) {
          const envelope = await parseErrorEnvelope(res);
          const hasMessage = Boolean(envelope.key || envelope.detail || envelope.error);
          setHtmlPreview({
            loading: false,
            doc: '',
            error: hasMessage ? resolveErrorMessage(res.status, envelope) : (envelope.title || t('campaign.detail.report.previewLoadError')),
          });
          return;
        }
        const html = await res.text();
        if (!ctrl.signal.aborted) {
          setHtmlPreview({ loading: false, doc: html, error: '' });
        }
      })
      .catch(() => {
        if (!ctrl.signal.aborted) {
          setHtmlPreview({ loading: false, doc: '', error: t('campaign.detail.report.previewLoadError') });
        }
      });
    return () => ctrl.abort();
  }, [id, report.open, report.mode, report.nonce, t]);

  const campaignQuery = useQuery({ queryKey: queryKeys.campaigns.detail(id), queryFn: () => getCampaign(id), enabled: Boolean(id) });
  const isTerminalStatus = campaignQuery.data?.status === 'completed' || campaignQuery.data?.status === 'cancelled';
  const funnelQuery = useQuery({ queryKey: queryKeys.campaigns.funnel(id), queryFn: () => getCampaignFunnel(id), enabled: Boolean(id) && !campaignQuery.data?.archived_at });
  const precheckQuery = useQuery({
    queryKey: queryKeys.campaigns.precheck(id),
    queryFn: () => getCampaignPrecheck(id),
    enabled: Boolean(id) && Boolean(campaignQuery.data) && !campaignQuery.data?.archived_at && !isTerminalStatus,
  });
  const siteId = campaignQuery.data?.site_service_id ?? '';
  const siteQuery = useQuery({ queryKey: queryKeys.sites.detail(siteId), queryFn: () => getSite(siteId), enabled: Boolean(siteId) && !campaignQuery.data?.archived_at });

  const liveConnected = useLiveInvalidation({
    topics: id ? (siteId ? [campaignTopic(id), siteTopic(siteId)] : [campaignTopic(id)]) : [],
    enabled: Boolean(id) && !campaignQuery.data?.archived_at,
    pollIntervalMs: campaignQuery.data?.status === 'running' ? 15_000 : undefined,
    refresh: events => {
      if (!events?.length) {
        void qc.invalidateQueries({ queryKey: queryKeys.campaigns.detail(id) });
        if (siteId) void qc.invalidateQueries({ queryKey: queryKeys.sites.detail(siteId) });
        return;
      }
      setLivePulse(true);
      if (pulseTimerRef.current !== null) window.clearTimeout(pulseTimerRef.current);
      pulseTimerRef.current = window.setTimeout(() => {
        setLivePulse(false);
        pulseTimerRef.current = null;
      }, 1800);
      const has = (tp: string) => events.some(e => e.type === tp);
      const [s, p, a, siteEv, siteVisit, canaryEv] = [has('campaign.status'), has('campaign.progress'), has('campaign.activity'), has('site.status'), has('site.visit'), has('campaign.canary')];
      if (canaryEv) {
        void qc.invalidateQueries({ queryKey: queryKeys.campaigns.canary(id) });
      }
      if (siteEv && siteId) {
        void qc.invalidateQueries({ queryKey: queryKeys.sites.detail(siteId) });
        void qc.invalidateQueries({ queryKey: queryKeys.campaigns.precheck(id) });
        void qc.invalidateQueries({ queryKey: queryKeys.campaigns.canary(id) });
      }
      if (s || (!p && !a && !siteEv && !siteVisit && !canaryEv)) {
        void qc.invalidateQueries({ queryKey: queryKeys.campaigns.detail(id), exact: true });
        void qc.invalidateQueries({ queryKey: queryKeys.campaigns.precheck(id) });
      }
      if (p) for (const sub of ['funnel', 'jobs', 'logs', 'targets', 'links']) void qc.invalidateQueries({ queryKey: queryKeys.campaigns.sub(id, sub) });
      if (a) for (const sub of ['funnel', 'stats', 'org-stats', 'link-stats', 'submissions', 'flow-funnel', 'flow-branches', 'target-events', 'target-flow-status', 'target-flow-journey']) void qc.invalidateQueries({ queryKey: queryKeys.campaigns.sub(id, sub) });
    },
  });

  const lifecycleMutation = useAppMutation({
    mutationFn: (action: 'start' | 'pause' | 'complete' | 'cancel') => setCampaignLifecycle(id, action),
    successToast: t('common.opSuccess'), errorFallback: t('common.opFailed'),
    invalidate: [queryKeys.campaigns.detail(id), queryKeys.campaigns.listAll, queryKeys.campaigns.warRoomList, queryKeys.dashboard.all],
  });
  const cloneMutation = useAppMutation({
    mutationFn: () => cloneCampaign(id),
    successToast: t('common.created'), errorFallback: t('common.opFailed'),
    invalidate: [queryKeys.campaigns.all], onSuccess: c => void navigate(`/campaigns/${c.id}`),
  });
  const archiveMutation = useAppMutation({
    mutationFn: () => archiveCampaign(id),
    successToast: t('campaign.detail.archivedToast'), errorFallback: t('common.opFailed'),
    invalidate: [queryKeys.campaigns.all, queryKeys.dashboard.all],
  });
  const restoreMutation = useAppMutation({
    mutationFn: () => restoreCampaign(id),
    successToast: t('campaign.detail.restoredToast'), errorFallback: t('common.opFailed'),
    invalidate: [queryKeys.campaigns.all, queryKeys.dashboard.all],
  });

  const downloadReport = (kind: ReportKind) => {
    void runBlobDownload(() => REPORT_FNS[kind](id), {
      loadingMsg: kind === 'pdf' ? t('campaign.detail.generatingPdf') : kind === 'docx' ? t('campaign.detail.generatingDocx') : undefined,
      successMsg: t('campaign.detail.reportDownloaded'),
      errorMsg: t('campaign.detail.reportFailed'),
    });
  };

  const handleDeleteCampaign = async (name: string) => {
    if (!(await confirmDeleteWithImpact(name, () => getCampaignDeletionImpact(id), confirm, t))) return;
    try {
      await deleteCampaign(id);
      toast.success(t('common.deleted'));
      void qc.invalidateQueries({ queryKey: queryKeys.campaigns.all });
      void qc.invalidateQueries({ queryKey: queryKeys.dashboard.all });
      void navigate('/campaigns');
    } catch (err) { toast.error(getErrorMessage(err, t('common.opFailed'))); }
  };

  return (
    <PageContainer>
      <QueryBoundary isLoading={campaignQuery.isLoading} error={campaignQuery.error} data={campaignQuery.data} onRetry={() => void campaignQuery.refetch()}>
        {campaign => {
          const isArchived = Boolean(campaign.archived_at);
          const isFinished = campaign.status === 'completed' || campaign.status === 'cancelled';
          const effectiveTab: DetailTab = isArchived
            ? (explicitTab === 'targets' ? 'targets' : 'archive')
            : (explicitTab && explicitTab !== 'archive' ? explicitTab : (campaign.status === 'draft' || campaign.status === 'scheduled' ? 'delivery' : 'stats'));

          const primaryCta = isArchived ? (
            <Button size="sm" variant="primary" loading={restoreMutation.isPending} onClick={() => void confirmArchiveAction('restore', campaign.name, confirm, t).then(ok => { if (ok) restoreMutation.mutate(); })}>
              <ArchiveRestore className="h-3.5 w-3.5" />{t('campaign.action.restore')}
            </Button>
          ) : campaign.status === 'running' ? (
            <Button size="sm" variant="primary" loading={lifecycleMutation.isPending} onClick={() => lifecycleMutation.mutate('pause')}><Pause className="h-3.5 w-3.5" />{t('campaign.action.pause')}</Button>
          ) : campaign.status === 'completed' ? (
            <Button size="sm" variant="primary" onClick={openReportPreview}><FileText className="h-3.5 w-3.5" />{t('campaign.action.reportPreview')}</Button>
          ) : (
            <Button size="sm" variant="primary" loading={lifecycleMutation.isPending} disabled={campaign.status === 'cancelled'} onClick={() => void confirmStartCampaign(campaign.name, campaign.status, confirm, t).then(ok => { if (ok) lifecycleMutation.mutate('start'); })}>
              <Play className="h-3.5 w-3.5" />{t(campaign.status === 'paused' ? 'campaign.action.resume' : 'campaign.action.start')}
            </Button>
          );

          const [hasTemplate, hasSite] = [Boolean(campaign.email_template_id), Boolean(campaign.site_service_id)];
          const sentTargets = funnelQuery.data?.sent ?? 0;
          const showWarRoomPrimary = !isArchived && (campaign.status !== 'draft' || sentTargets > 0);
          const showLiveIndicator = !isArchived && !isFinished && campaign.status !== 'draft';
          const headerCount = campaign.custom_headers ? Object.keys(campaign.custom_headers).length : 0;
          const senderRouteCount = campaign.sender_routes?.length ?? 0;

          return (
            <>
              <PageHeader
                backTo="/campaigns"
                backLabel={t('campaign.title')}
                title={campaign.name}
                description={campaign.notes || t('campaign.detail.createdAt', { time: formatDateTime(campaign.created_at) })}
                badge={
                  <div className="flex flex-wrap items-center gap-1.5">
                    {campaign.code && (
                      <span className="rounded-md border border-border bg-surface-muted px-2 py-0.5 font-mono text-[11px] font-medium text-ink-secondary tnum">
                        {campaign.code}
                      </span>
                    )}
                    <CampaignStatusBadge status={campaign.status} />
                    {showLiveIndicator && (liveConnected ? (
                      <Badge
                        size="sm"
                        tone={livePulse ? 'brand' : 'info'}
                        dot
                        pulse
                        className={cn('transition-colors duration-300', livePulse && 'ring-1 ring-brand/40')}
                      >
                        {livePulse ? t('warRoom.ssePulseJustNow') : t('common.live')}
                      </Badge>
                    ) : (
                      <Tooltip content={t('common.reconnectingTip')} side="bottom">
                        <button
                          type="button"
                          onClick={() => {
                            reconnectSseNow?.();
                            void qc.invalidateQueries({ queryKey: queryKeys.campaigns.detail(id) });
                          }}
                          aria-label={t('common.reconnectingTip')}
                          className="inline-flex rounded-full focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand"
                        >
                          <Badge size="sm" tone="warning" dot className="cursor-pointer transition-opacity hover:opacity-85">
                            {campaign.status === 'running' ? t('warRoom.ssePolling') : t('common.reconnecting')}
                          </Badge>
                        </button>
                      </Tooltip>
                    ))}
                    {isArchived && <Badge tone="neutral">{t('campaign.status.archived')}</Badge>}
                    {campaign.redact_passwords === 1 && (
                      <Badge size="sm" tone="success" title={t('campaign.privacy.redactPasswordsHint')}>
                        <ShieldCheck className="h-3 w-3" />
                        {t('campaign.privacy.badge')}
                      </Badge>
                    )}
                    {senderRouteCount > 0 && <Badge size="sm" tone="info">{t('campaign.senderRoutes.headerBadge', { count: senderRouteCount })}</Badge>}
                    {headerCount > 0 && <Badge tone="neutral">{t('campaign.headers.badge', { count: headerCount })}</Badge>}
                  </div>
                }
                actions={
                  <>
                    {showWarRoomPrimary && (
                      <Button size="sm" variant="secondary" onMouseEnter={() => prefetchRoute('/war-room')} onFocus={() => prefetchRoute('/war-room')} onClick={() => void navigate(`/campaigns/${campaign.id}/war-room`)}>
                        <Radio className="h-3.5 w-3.5 text-brand" />{t('warRoom.openBtn')}
                      </Button>
                    )}
                    {!isArchived && campaign.status !== 'draft' && (
                      <ActionMenu
                        trigger={<Button size="sm" variant="secondary"><FileText className="h-3.5 w-3.5" />{t('campaign.detail.reportsBtn')}<ChevronDown className="h-3.5 w-3.5 opacity-60" /></Button>}
                        items={[
                          { label: t('campaign.action.reportPreview'), icon: <FileText className="h-3.5 w-3.5" />, onSelect: openReportPreview },
                          ...REPORT_MENU_ITEMS.map(({ kind, label, Icon, sep }) => ({ label: t(label), icon: <Icon className="h-3.5 w-3.5" />, separatorBefore: sep, onSelect: () => downloadReport(kind) })),
                        ]}
                      />
                    )}
                    {!isArchived && <Button size="sm" variant="secondary" onClick={() => setEditOpen(true)}><Pencil className="h-3.5 w-3.5" />{t('campaign.detail.editResources')}</Button>}
                    <Button
                      size="icon" variant="secondary" title={t('common.refresh')} aria-label={t('common.refresh')} loading={campaignQuery.isFetching}
                      onClick={() => {
                        void qc.invalidateQueries({ queryKey: queryKeys.campaigns.detail(id) });
                        if (siteId) void qc.invalidateQueries({ queryKey: queryKeys.sites.detail(siteId) });
                      }}
                    >
                      {!campaignQuery.isFetching && <RefreshCw className="h-3.5 w-3.5" />}
                    </Button>
                    {primaryCta}
                    <ActionMenu
                      trigger={<Button variant="secondary" size="icon" title={t('common.more')} aria-label={t('common.more')}><MoreHorizontal className="h-4 w-4" /></Button>}
                      items={[
                        ...(!isArchived && !showWarRoomPrimary ? [{ label: t('warRoom.openBtn'), icon: <Radio className="h-3.5 w-3.5 text-brand" />, onSelect: () => void navigate(`/campaigns/${campaign.id}/war-room`) }] : []),
                        ...(!isArchived && campaign.status === 'draft' ? [{ label: t('campaign.action.reportPreview'), icon: <FileText className="h-3.5 w-3.5" />, onSelect: openReportPreview }] : []),
                        { label: t('campaign.action.clone'), icon: <Copy className="h-3.5 w-3.5" />, onSelect: () => cloneMutation.mutate() },
                        ...(!isArchived && (hasTemplate || hasSite) ? [
                          { label: t('kits.packageCampaign'), icon: <PackagePlus className="h-3.5 w-3.5" />, onSelect: () => setSaveKitOpen(true) },
                          {
                            label: t('campaign.bundle.exportAction'),
                            icon: <Package className="h-3.5 w-3.5" />,
                            onSelect: () => {
                              void runBlobDownload(() => downloadCampaignBundle(id), {
                                loadingMsg: t('campaign.bundle.exporting'),
                                successMsg: t('campaign.bundle.exportedToast'),
                                errorMsg: t('campaign.bundle.exportFailed'),
                              });
                            },
                          },
                        ] : []),
                        ...(!isFinished && !isArchived && campaign.status !== 'draft' ? [
                          ...(campaign.status === 'running' || campaign.status === 'paused' ? [{
                            label: t('campaign.action.complete'), separatorBefore: true,
                            onSelect: () => { void confirm({ title: t('campaign.action.completeConfirmTitle'), description: t('campaign.action.completeConfirmDesc', { name: campaign.name }), confirmLabel: t('campaign.action.complete') }).then(ok => { if (ok) lifecycleMutation.mutate('complete'); }); },
                          }] : []),
                          {
                            label: t('campaign.action.cancel'), separatorBefore: campaign.status !== 'running' && campaign.status !== 'paused', tone: 'danger' as const,
                            onSelect: () => { void confirm({ title: t('campaign.action.cancelConfirmTitle'), description: t('campaign.action.cancelConfirmDesc', { name: campaign.name }), confirmLabel: t('campaign.action.cancel'), danger: true }).then(ok => { if (ok) lifecycleMutation.mutate('cancel'); }); },
                          },
                        ] : []),
                        ...(isFinished && !isArchived ? [{ label: t('campaign.action.archive'), icon: <Archive className="h-3.5 w-3.5" />, separatorBefore: true, onSelect: () => { void confirmArchiveAction('archive', campaign.name, confirm, t).then(ok => { if (ok) archiveMutation.mutate(); }); } }] : []),
                        ...(isArchived ? [{ label: t('campaign.action.downloadArchive'), icon: <Download className="h-3.5 w-3.5" />, separatorBefore: true, onSelect: () => { void runBlobDownload(() => downloadCampaignArchiveZip(id)); } }] : []),
                        { label: t('common.delete'), icon: <Trash2 className="h-3.5 w-3.5" />, tone: 'danger', disabled: campaign.status === 'running', separatorBefore: true, onSelect: () => { void handleDeleteCampaign(campaign.name); } },
                      ]}
                    />
                  </>
                }
              />

              {!isArchived && (
                <CampaignPipelineTopology
                  campaign={campaign}
                  funnel={funnelQuery.data}
                  precheck={precheckQuery.data}
                  precheckLoading={precheckQuery.isFetching}
                  site={siteQuery.data}
                  onRefresh={() => {
                    void precheckQuery.refetch();
                    if (siteId) void siteQuery.refetch();
                  }}
                  onEditResources={() => setEditOpen(true)}
                  onSelectTab={tab => updateParams(tab)}
                />
              )}

              <PageTabs
                value={effectiveTab}
                onValueChange={v => updateParams(v)}
                className="mb-5"
                items={
                  isArchived
                    ? [{ value: 'archive', label: t('campaign.tab.archive'), icon: <Archive className="h-3.5 w-3.5" /> }, { value: 'targets', label: t('campaign.tab.targets'), icon: <Users className="h-3.5 w-3.5" />, count: campaign.target_count }]
                    : [
                        { value: 'stats', label: t('campaign.tab.stats'), icon: <BarChart3 className="h-3.5 w-3.5" /> },
                        { value: 'targets', label: t('campaign.tab.targets'), icon: <Users className="h-3.5 w-3.5" />, count: funnelQuery.data?.target_total, separatorBefore: true },
                        { value: 'delivery', label: t('campaign.tab.delivery'), icon: <Send className="h-3.5 w-3.5" /> },
                        { value: 'logs', label: t('campaign.tab.logs'), icon: <ScrollText className="h-3.5 w-3.5" /> },
                        { value: 'distribution', label: t('campaign.tab.distribution'), icon: <Link2 className="h-3.5 w-3.5" /> },
                        { value: 'records', label: t('campaign.tab.records'), icon: <Activity className="h-3.5 w-3.5" />, separatorBefore: true },
                        { value: 'forms', label: t('campaign.tab.forms'), icon: <KeyRound className="h-3.5 w-3.5" />, count: funnelQuery.data?.submitted },
                      ]
                }
              />

              <Suspense fallback={<div className="animate-delayed-reveal"><Skeleton className="h-64 w-full rounded-xl" /></div>}>
                {effectiveTab === 'archive' && <CampaignArchivePanel key={id} campaign={campaign} />}
                {effectiveTab === 'stats' && (
                  <CampaignStatsTab
                    key={id}
                    campaign={campaign}
                    funnel={funnelQuery.data}
                    precheck={precheckQuery.data}
                    onSelectStage={st => updateParams('records', { stage: st, push: true })}
                    onSelectTargetStatus={ts => updateParams('targets', { targetStatus: ts, push: true })}
                    onOpenDelivery={() => updateParams('delivery', { push: true })}
                    onOpenTargets={() => updateParams('targets', { push: true })}
                    onEditResources={() => setEditOpen(true)}
                  />
                )}
                {effectiveTab === 'delivery' && <CampaignDeliveryTab key={id} campaign={campaign} funnel={funnelQuery.data} onOpenLogs={() => updateParams('logs', { push: true })} />}
                {effectiveTab === 'logs' && <CampaignLogsTab key={id} campaignId={id} />}
                {effectiveTab === 'records' && <CampaignRecordsTab key={id} campaignId={id} onInspectTarget={setInspectTarget} />}
                {effectiveTab === 'forms' && <CampaignFormsTab key={id} campaignId={id} onInspectTarget={setInspectTarget} />}
                {effectiveTab === 'targets' && <CampaignTargetsTab key={id} campaignId={id} campaignStatus={campaign.status} isArchived={isArchived} funnel={funnelQuery.data} onInspectTarget={setInspectTarget} />}
                {effectiveTab === 'distribution' && <CampaignDistributionTab key={id} campaignId={id} />}
              </Suspense>

              <Suspense fallback={null}>
                {inspectTarget !== null && <CampaignTargetTimelineSheet campaignId={id} target={inspectTarget} onClose={() => setInspectTarget(null)} />}
                {editOpen && <CampaignEditModal campaign={campaign} open={editOpen} onOpenChange={setEditOpen} />}
                {saveKitOpen && <KitEditorModal open={saveKitOpen} onOpenChange={setSaveKitOpen} initialSource={{ kind: 'bundle', name: campaign.name, fromCampaignId: campaign.id }} />}
              </Suspense>

              <Modal
                open={report.open}
                onOpenChange={open => setReport(r => ({ ...r, open }))}
                title={t('campaign.detail.report.title')}
                size="xl"
                expandable
                footer={
                  <div className="flex w-full flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <Segmented
                        size="sm" value={report.mode}
                        onChange={v => setReport(r => ({ ...r, mode: v, img: v === 'pdf' ? 'loading' : r.img }))}
                        options={[{ value: 'pdf', label: t('campaign.detail.report.modePdf') }, { value: 'html', label: t('campaign.detail.report.modeHtml') }]}
                      />
                      {report.mode === 'pdf' && (
                        <div className="flex items-center gap-1">
                          <Button size="iconSm" variant="secondary" disabled={report.zoom <= 60} onClick={() => setReport(r => ({ ...r, zoom: Math.max(60, r.zoom - 20) }))} title={t('campaign.detail.report.zoomOut')} aria-label={t('campaign.detail.report.zoomOut')}><ZoomOut className="h-3.5 w-3.5" /></Button>
                          <button
                            type="button"
                            disabled={report.zoom === 100}
                            onClick={() => setReport(r => ({ ...r, zoom: 100 }))}
                            title="100%"
                            className="w-12 rounded py-0.5 text-center font-mono text-xs text-ink-secondary transition-colors tnum enabled:hover:bg-surface-hover enabled:hover:text-ink disabled:cursor-default"
                          >
                            {report.zoom}%
                          </button>
                          <Button size="iconSm" variant="secondary" disabled={report.zoom >= 180} onClick={() => setReport(r => ({ ...r, zoom: Math.min(180, r.zoom + 20) }))} title={t('campaign.detail.report.zoomIn')} aria-label={t('campaign.detail.report.zoomIn')}><ZoomIn className="h-3.5 w-3.5" /></Button>
                        </div>
                      )}
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                      <Button variant="secondary" size="sm" asChild>
                        <a href={report.mode === 'html' ? campaignUrls.reportHtmlPreview(id, report.nonce || undefined) : campaignUrls.reportSvg(id, report.nonce || undefined)} target="_blank" rel="noopener noreferrer">
                          <ExternalLink className="h-3.5 w-3.5" />{t('campaign.detail.report.openNewTab')}
                        </a>
                      </Button>
                      {(['html', 'docx', 'json', 'pdf'] as const).map(kind => {
                        const item = REPORT_MENU_ITEMS.find(x => x.kind === kind)!;
                        const Icon = item.Icon;
                        return <Button key={kind} variant={kind === 'pdf' ? 'primary' : 'secondary'} size="sm" onClick={() => downloadReport(kind)}><Icon className="h-3.5 w-3.5" />{t(item.label)}</Button>;
                      })}
                    </div>
                  </div>
                }
              >
                {report.mode === 'html' ? (
                  htmlPreview.loading || (!htmlPreview.error && !htmlPreview.doc) ? (
                    <div className="flex min-h-[360px] items-center justify-center rounded-xl border border-border bg-surface-muted/45 p-4">
                      <div className="flex items-center gap-2 text-xs text-ink-muted"><Spinner size={16} /><span>{t('common.loading')}</span></div>
                    </div>
                  ) : htmlPreview.error ? (
                    <div className="flex min-h-[360px] items-center justify-center rounded-xl border border-border bg-surface-muted/45 p-4">
                      <div className="w-full max-w-md">
                        <Alert tone="danger" title={t('campaign.detail.reportFailed')} action={<Button size="xs" variant="secondary" onClick={() => setReport(r => ({ ...r, nonce: r.nonce + 1 }))}>{t('common.retry')}</Button>}>
                          {htmlPreview.error}
                        </Alert>
                      </div>
                    </div>
                  ) : (
                    <div className="overflow-hidden rounded-xl border border-border bg-white shadow-xs">
                      <iframe
                        key={`html-${report.nonce}`}
                        title={t('campaign.detail.report.title')}
                        srcDoc={htmlPreview.doc}
                        sandbox="allow-scripts allow-modals"
                        className="h-[65vh] min-h-[420px] w-full border-0 group-data-[expanded=true]/modal:h-[calc(94vh-190px)]"
                      />
                    </div>
                  )
                ) : (
                  <div className="flex max-h-[65vh] min-h-[360px] flex-col items-center overflow-auto overscroll-contain rounded-xl border border-border bg-surface-muted/45 p-4 group-data-[expanded=true]/modal:max-h-[calc(94vh-190px)]">
                    {report.img === 'loading' && <div className="my-auto flex items-center gap-2 py-8 text-xs text-ink-muted"><Spinner size={16} /><span>{t('common.loading')}</span></div>}
                    {report.img === 'error' ? (
                      <div className="my-auto w-full max-w-md">
                        <Alert tone="danger" title={t('campaign.detail.reportFailed')} action={<Button size="xs" variant="secondary" onClick={() => setReport(r => ({ ...r, img: 'loading', nonce: r.nonce + 1 }))}>{t('common.retry')}</Button>}>
                          {t('campaign.detail.report.previewLoadError')}
                        </Alert>
                      </div>
                    ) : (
                      <div className={`shrink-0 overflow-hidden rounded-lg border border-border-strong bg-white p-3 shadow-xs transition-[width] duration-150 ${report.img === 'loading' ? 'hidden' : ''}`} style={{ width: `${report.zoom}%` }}>
                        <img key={report.nonce} src={campaignUrls.reportSvg(id, report.nonce || undefined)} alt={t('campaign.detail.report.previewAlt')} onLoad={() => setReport(r => ({ ...r, img: 'loaded' }))} onError={() => setReport(r => ({ ...r, img: 'error' }))} className="mx-auto w-full" />
                      </div>
                    )}
                  </div>
                )}
              </Modal>
            </>
          );
        }}
      </QueryBoundary>
    </PageContainer>
  );
}
