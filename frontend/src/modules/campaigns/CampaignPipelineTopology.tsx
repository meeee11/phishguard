import { useMemo } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import {
  Activity, AlertTriangle, ArrowUpRight, Building2, CheckCircle2, ChevronRight,
  Globe, Pencil, RefreshCw, Send, Server, Workflow, XCircle,
} from 'lucide-react';
import type { Campaign, CampaignFunnel, PrecheckItem, PrecheckResult, SiteService } from '@/api/generated';
import { Badge, Button, Tooltip } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';

type NodeHealth = 'passed' | 'warning' | 'failed' | 'neutral';

interface TopologyNode {
  id: 'smtp' | 'queue' | 'site' | 'scenario' | 'tracking';
  title: string;
  meta: string;
  subDetail?: string;
  health: NodeHealth;
  issueCount: number;
  primaryIssue?: string;
  tooltipLines: string[];
  Icon: typeof Server;
  onClick: () => void;
}

const NODE_KEY_GROUPS: Record<TopologyNode['id'], ReadonlySet<string>> = {
  smtp: new Set(['smtp', 'smtp_direct_mx']),
  queue: new Set(['targets', 'schedule', 'delivery_check']),
  site: new Set(['site', 'site_url', 'site_url_reachability', 'site_access_window', 'site_geoip']),
  scenario: new Set(['scenario']),
  tracking: new Set(['email_template', 'attachments', 'code_attachment', 'site_prefix_mismatch', 'qr_reachability', 'qr_payload', 'tracking']),
};

function computeHealth(items: PrecheckItem[], fallback: NodeHealth): { health: NodeHealth; issueCount: number; primaryIssue?: string } {
  const failed = items.filter(it => it.status === 'failed');
  const warnings = items.filter(it => it.status === 'warning');
  if (failed.length > 0) {
    return { health: 'failed', issueCount: failed.length + warnings.length, primaryIssue: failed[0]?.message || failed[0]?.label };
  }
  if (warnings.length > 0) {
    return { health: 'warning', issueCount: warnings.length, primaryIssue: warnings[0]?.message || warnings[0]?.label };
  }
  if (items.length > 0) {
    return { health: 'passed', issueCount: 0 };
  }
  return { health: fallback, issueCount: 0 };
}

const HEALTH_CARD_CLS: Record<NodeHealth, string> = {
  passed: 'border-border bg-surface hover:border-success-border hover:bg-success-soft/20',
  warning: 'border-warning-border/80 bg-warning-soft/30 hover:border-warning hover:bg-warning-soft/50',
  failed: 'border-danger-border/80 bg-danger-soft/30 hover:border-danger hover:bg-danger-soft/50',
  neutral: 'border-border bg-surface-muted/35 hover:border-border-strong hover:bg-surface-hover/60',
};

const HEALTH_DOT_CLS: Record<NodeHealth, string> = {
  passed: 'bg-success',
  warning: 'bg-warning',
  failed: 'bg-danger',
  neutral: 'bg-ink-muted/40',
};

function HealthStatusIcon({ health }: { health: NodeHealth }) {
  if (health === 'failed') return <XCircle className="h-3.5 w-3.5 shrink-0 text-danger" aria-hidden />;
  if (health === 'warning') return <AlertTriangle className="h-3.5 w-3.5 shrink-0 text-warning" aria-hidden />;
  if (health === 'passed') return <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-success" aria-hidden />;
  return <span className="h-2 w-2 shrink-0 rounded-full bg-ink-muted/40" aria-hidden />;
}

export function CampaignPipelineTopology({
  campaign,
  funnel,
  precheck,
  precheckLoading,
  site,
  onRefresh,
  onEditResources,
  onSelectTab,
}: {
  campaign: Campaign;
  funnel?: CampaignFunnel;
  precheck?: PrecheckResult;
  precheckLoading?: boolean;
  site?: SiteService;
  onRefresh: () => void;
  onEditResources: () => void;
  onSelectTab: (tab: 'targets' | 'delivery' | 'records' | 'stats') => void;
}) {
  const { t } = useT();
  const navigate = useNavigate();

  const isTerminal = campaign.status === 'completed' || campaign.status === 'cancelled';
  const totalTargets = funnel?.target_total ?? campaign.target_count ?? 0;
  const sentTargets = funnel?.sent ?? 0;
  const allTargetsDispatched = totalTargets > 0 && sentTargets >= totalTargets;

  const effectiveItems = useMemo<PrecheckItem[]>(() => {
    const raw = precheck?.items ?? [];
    if (!isTerminal && !allTargetsDispatched) return raw;
    return raw.map(it => {
      // Once all targets have been sent (or campaign finished), "no pending targets" is normal, not a red blocker.
      if (it.key === 'targets' && it.status === 'failed' && allTargetsDispatched) {
        return { ...it, status: 'passed', blocking: false, message: t('campaign.topology.allDispatched', { sent: sentTargets, total: totalTargets }) };
      }
      return it;
    });
  }, [precheck?.items, isTerminal, allTargetsDispatched, sentTargets, totalTargets, t]);

  const nodes = useMemo<TopologyNode[]>(() => {
    const items = effectiveItems;
    const byNode = (id: TopologyNode['id']) => items.filter(it => NODE_KEY_GROUPS[id].has(it.key));

    const hasSender = Boolean(campaign.smtp_pool_id || campaign.smtp_account_id);
    const hasTemplate = Boolean(campaign.email_template_id);
    const hasSite = Boolean(campaign.site_service_id);

    // 1. SMTP Sender Channel
    const smtpItems = byNode('smtp');
    const smtpStatus = computeHealth(smtpItems, hasSender ? 'passed' : 'failed');
    const senderName = campaign.smtp_pool_id
      ? (campaign.smtp_pool_name || campaign.smtp_pool_id)
      : (campaign.smtp_account_name || campaign.smtp_account_id || t('campaign.detail.resourceMissing'));

    // 2. Delivery Queue (Targets + Schedule)
    const queueItems = byNode('queue');
    const queueStatus = computeHealth(queueItems, totalTargets > 0 ? 'passed' : 'warning');
    const queueHasTargetIssue = queueItems.some(it => it.key === 'targets' && it.status !== 'passed');
    const scheduleLabel = campaign.batch_schedule
      ? t('campaign.topology.scheduleWaves')
      : campaign.scheduled_at
        ? t('campaign.topology.scheduleTimed')
        : t('campaign.topology.scheduleImmediate');

    // 3. Landing Site
    const siteItems = byNode('site');
    const siteFallback: NodeHealth = !hasSite ? 'failed' : site?.status === 'running' ? 'passed' : site ? 'warning' : 'neutral';
    const siteStatus = computeHealth(siteItems, siteFallback);
    const siteEndpoint = site?.public_url
      ? site.public_url.replace(/^https?:\/\//, '')
      : site
        ? `${site.bind_addr}:${site.port}`
        : (campaign.site_service_name || campaign.site_service_id || t('campaign.detail.resourceMissing'));

    // 4. Scenario Flow
    const scenarioItems = byNode('scenario');
    const scenarioFallback: NodeHealth = site?.scenario_id ? 'passed' : hasSite && site ? 'warning' : 'neutral';
    const scenarioStatus = computeHealth(scenarioItems, scenarioFallback);
    const scenarioName = site?.scenario_name
      || (site?.scenario_id ? site.scenario_id : hasSite && site ? t('campaign.topology.scenarioUnbound') : t('campaign.topology.scenarioViaSite'));

    // 5. Tracking & Callback
    const trackingItems = byNode('tracking');
    const trackingStatus = computeHealth(trackingItems, hasTemplate ? 'passed' : 'failed');
    const cbCfg = site?.config?.callback_capture;
    const cbCount = cbCfg?.enabled ? (cbCfg.rules?.length ?? 0) : 0;
    const templateName = campaign.email_template_name || campaign.email_template_id || t('campaign.detail.resourceMissing');
    const trackingTemplateIssue = trackingItems.some(it => (it.key === 'email_template' || it.key === 'attachments' || it.key === 'code_attachment') && it.status !== 'passed');
    const trackingPrefixIssue = trackingItems.some(it => it.key === 'site_prefix_mismatch' && it.status !== 'passed');

    const linesFor = (list: PrecheckItem[]) =>
      list.map(it => `${it.status === 'failed' ? '✕' : it.status === 'warning' ? '!' : '✓'} ${it.label}: ${it.message}`);

    return [
      {
        id: 'smtp',
        title: t('campaign.topology.nodeSmtp'),
        meta: senderName,
        subDetail: campaign.smtp_pool_id ? t('campaign.wizard.senderPool') : hasSender ? t('campaign.wizard.senderAccount') : undefined,
        ...smtpStatus,
        tooltipLines: linesFor(smtpItems),
        Icon: Server,
        onClick: () => {
          if (!hasSender) { onEditResources(); return; }
          void navigate(campaign.smtp_pool_id ? '/smtp?tab=pools' : '/smtp');
        },
      },
      {
        id: 'queue',
        title: t('campaign.topology.nodeQueue'),
        meta: t('campaign.topology.queueMeta', { sent: sentTargets, total: totalTargets }),
        subDetail: scheduleLabel,
        ...queueStatus,
        tooltipLines: linesFor(queueItems),
        Icon: Send,
        onClick: () => onSelectTab(queueHasTargetIssue || totalTargets === 0 ? 'targets' : 'delivery'),
      },
      {
        id: 'site',
        title: t('campaign.topology.nodeSite'),
        meta: campaign.site_service_name || siteEndpoint,
        subDetail: site
          ? `${site.status === 'running' ? t('sites.running') : t('sites.stopped')} · ${siteEndpoint}`
          : undefined,
        ...siteStatus,
        tooltipLines: linesFor(siteItems),
        Icon: Globe,
        onClick: () => {
          if (!hasSite) { onEditResources(); return; }
          void navigate(`/sites/${campaign.site_service_id}`);
        },
      },
      {
        id: 'scenario',
        title: t('campaign.topology.nodeScenario'),
        meta: scenarioName,
        subDetail: site?.scenario_id ? t('campaign.topology.scenarioBound') : undefined,
        ...scenarioStatus,
        tooltipLines: linesFor(scenarioItems),
        Icon: Workflow,
        onClick: () => {
          if (site?.scenario_id) { void navigate(`/scenarios/${site.scenario_id}`); return; }
          if (hasSite) { void navigate(`/sites/${campaign.site_service_id}`); return; }
          onEditResources();
        },
      },
      {
        id: 'tracking',
        title: t('campaign.topology.nodeTracking'),
        meta: templateName,
        subDetail: cbCount > 0
          ? t('campaign.topology.callbacksActive', { count: cbCount })
          : campaign.track_pixel !== 0
            ? t('campaign.topology.pixelOn')
            : t('campaign.topology.pixelOff'),
        ...trackingStatus,
        tooltipLines: linesFor(trackingItems),
        Icon: Activity,
        onClick: () => {
          if (!hasTemplate) { onEditResources(); return; }
          if (trackingTemplateIssue) { void navigate('/templates'); return; }
          if (trackingPrefixIssue && hasSite) { void navigate(`/sites/${campaign.site_service_id}?tab=routes`); return; }
          if (cbCount > 0 && hasSite) { void navigate(`/sites/${campaign.site_service_id}?tab=callbacks`); return; }
          onSelectTab('records');
        },
      },
    ];
  }, [campaign, effectiveItems, sentTargets, totalTargets, site, t, navigate, onEditResources, onSelectTab]);

  const blockers = effectiveItems.filter(it => it.blocking && it.status === 'failed').length;
  const warnings = effectiveItems.filter(it => it.status === 'warning').length;
  const orgLabel = campaign.org_name || campaign.org_unit_id;

  return (
    <section
      aria-label={t('campaign.topology.title')}
      className="mb-5 overflow-hidden rounded-xl border border-border bg-surface shadow-xs"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 bg-surface-muted/30 px-4 py-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs font-semibold text-ink">{t('campaign.topology.title')}</span>
          {precheck ? (
            blockers > 0 ? (
              <Badge size="sm" tone="danger" dot>{t('campaign.topology.statusBlocked', { blockers, warnings })}</Badge>
            ) : warnings > 0 ? (
              <Badge size="sm" tone="warning" dot>{t('campaign.topology.statusWarn', { warnings })}</Badge>
            ) : (
              <Badge size="sm" tone="success" dot>{t('campaign.topology.statusHealthy')}</Badge>
            )
          ) : isTerminal ? (
            <Badge size="sm" tone="neutral">{t('campaign.topology.statusFinished')}</Badge>
          ) : (
            <Badge size="sm" tone="neutral">{precheckLoading ? t('common.loading') : t('campaign.topology.statusPending')}</Badge>
          )}
          {orgLabel && (
            campaign.org_unit_id ? (
              <Link
                to={`/org/${campaign.org_unit_id}`}
                className="inline-flex items-center gap-1 rounded-md border border-border bg-surface px-2 py-0.5 text-[11px] font-medium text-ink-secondary transition-colors hover:border-brand-border hover:text-brand-ink"
              >
                <Building2 className="h-3 w-3 text-ink-muted" aria-hidden />
                <span className="max-w-[160px] truncate">{orgLabel}</span>
              </Link>
            ) : (
              <span className="inline-flex items-center gap-1 rounded-md border border-border bg-surface px-2 py-0.5 text-[11px] text-ink-secondary">
                <Building2 className="h-3 w-3 text-ink-muted" aria-hidden />
                <span className="max-w-[160px] truncate">{orgLabel}</span>
              </span>
            )
          )}
        </div>
        <div className="flex items-center gap-1">
          <Button variant="ghost" size="xs" onClick={onEditResources}>
            <Pencil className="h-3 w-3" />{t('campaign.detail.editResources')}
          </Button>
          <Button variant="ghost" size="xs" loading={Boolean(precheckLoading)} onClick={onRefresh}>
            {!precheckLoading && <RefreshCw className="h-3 w-3" />}{t('campaign.topology.recheck')}
          </Button>
        </div>
      </div>

      <div className="grid gap-2 p-3 @md/page:grid-cols-2 @4xl/page:grid-cols-5">
        {nodes.map((node, idx) => {
          const Icon = node.Icon;
          const tip = node.tooltipLines.length > 0
            ? node.tooltipLines.join('\n')
            : `${node.title}: ${node.meta}`;
          return (
            <div key={node.id} className="relative flex items-stretch">
              <Tooltip content={<div className="max-w-xs whitespace-pre-line text-[11px] leading-relaxed">{tip}</div>} side="bottom">
                <button
                  type="button"
                  onClick={node.onClick}
                  className={cn(
                    'group flex w-full flex-col justify-between gap-1.5 rounded-lg border px-3 py-2.5 text-left transition-[border-color,background-color,box-shadow]',
                    HEALTH_CARD_CLS[node.health],
                  )}
                >
                  <div className="flex items-center justify-between gap-1.5">
                    <div className="flex min-w-0 items-center gap-1.5">
                      <span className={cn('h-1.5 w-1.5 shrink-0 rounded-full', HEALTH_DOT_CLS[node.health])} aria-hidden />
                      <Icon className="h-3.5 w-3.5 shrink-0 text-ink-muted group-hover:text-brand-ink" aria-hidden />
                      <span className="truncate text-[11px] font-semibold text-ink">{node.title}</span>
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      <HealthStatusIcon health={node.health} />
                      <ArrowUpRight className="h-3 w-3 text-ink-muted opacity-0 transition-opacity group-hover:opacity-100" aria-hidden />
                    </div>
                  </div>

                  <div className="truncate text-xs font-medium text-ink" title={node.meta}>
                    {node.meta}
                  </div>

                  {node.primaryIssue ? (
                    <div className={cn(
                      'truncate text-[11px] font-medium',
                      node.health === 'failed' ? 'text-danger-ink' : 'text-warning-ink',
                    )} title={node.primaryIssue}>
                      {node.primaryIssue}
                    </div>
                  ) : (
                    <div className="truncate font-mono text-[10.5px] text-ink-muted tnum" title={node.subDetail}>
                      {node.subDetail || '—'}
                    </div>
                  )}
                </button>
              </Tooltip>
              {idx < nodes.length - 1 && (
                <span
                  aria-hidden
                  className="pointer-events-none absolute -right-2.5 top-1/2 z-10 hidden -translate-y-1/2 items-center justify-center rounded-full border border-border bg-surface p-0.5 text-ink-muted @4xl/page:flex"
                >
                  <ChevronRight className="h-2.5 w-2.5" />
                </span>
              )}
            </div>
          );
        })}
      </div>
    </section>
  );
}
