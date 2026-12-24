import { useMemo, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import {
  AlertTriangle, ArrowUpRight, Building2, CheckCircle2, ChevronDown, ChevronRight,
  Globe, Mail, RefreshCw, Send, Server, Workflow, XCircle,
} from 'lucide-react';
import type { Campaign, CampaignFunnel, PrecheckItem, PrecheckResult, SiteService } from '@/api/generated';
import { Badge, Button, Tooltip } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';

type NodeHealth = 'passed' | 'warning' | 'failed' | 'neutral';

interface TopologyNode {
  id: 'smtp' | 'template' | 'queue' | 'site' | 'scenario';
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
  template: new Set(['email_template', 'attachments', 'code_attachment', 'qr_reachability', 'qr_payload']),
  queue: new Set(['targets', 'schedule', 'delivery_check']),
  site: new Set(['site', 'site_url', 'site_url_reachability', 'site_access_window', 'site_geoip', 'site_prefix_mismatch']),
  scenario: new Set(['scenario', 'tracking']),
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
    const routeCount = campaign.sender_routes?.length ?? 0;

    // 1. SMTP Sender Channel (+ optional department route count)
    const smtpItems = byNode('smtp');
    const smtpStatus = computeHealth(smtpItems, hasSender ? 'passed' : 'failed');
    const senderName = campaign.smtp_pool_id
      ? (campaign.smtp_pool_name || campaign.smtp_pool_id)
      : (campaign.smtp_account_name || campaign.smtp_account_id || t('campaign.detail.resourceMissing'));
    const senderKindText = campaign.smtp_pool_id ? t('campaign.wizard.senderPool') : hasSender ? t('campaign.wizard.senderAccount') : '';
    const senderSub = [senderKindText, routeCount > 0 ? t('campaign.topology.deptRoutesSub', { count: routeCount }) : ''].filter(Boolean).join(' · ') || undefined;

    // 2. Email Template & Attachments
    const templateItems = byNode('template');
    const templateStatus = computeHealth(templateItems, hasTemplate ? 'passed' : 'failed');
    const templateName = campaign.email_template_name || campaign.email_template_id || t('campaign.detail.resourceMissing');

    // 3. Targets & Schedule Queue
    const queueItems = byNode('queue');
    const queueStatus = computeHealth(queueItems, totalTargets > 0 ? 'passed' : 'warning');
    const queueHasTargetIssue = queueItems.some(it => it.key === 'targets' && it.status !== 'passed');
    const scheduleLabel = campaign.batch_schedule
      ? t('campaign.topology.scheduleWaves')
      : campaign.scheduled_at
        ? t('campaign.topology.scheduleTimed')
        : t('campaign.topology.scheduleImmediate');

    // 4. Landing Site
    const siteItems = byNode('site');
    const siteFallback: NodeHealth = !hasSite ? 'failed' : site?.status === 'running' ? 'passed' : site ? 'warning' : 'neutral';
    const siteStatus = computeHealth(siteItems, siteFallback);
    const siteEndpoint = site?.public_url
      ? site.public_url.replace(/^https?:\/\//, '')
      : site
        ? `${site.bind_addr}:${site.port}`
        : (campaign.site_service_name || campaign.site_service_id || t('campaign.detail.resourceMissing'));
    const sitePrefixIssue = siteItems.some(it => it.key === 'site_prefix_mismatch' && it.status !== 'passed');

    // 5. Scenario & Tracking / Callbacks
    const scenarioItems = byNode('scenario');
    const scenarioFallback: NodeHealth = site?.scenario_id ? 'passed' : hasSite && site ? 'warning' : 'neutral';
    const scenarioStatus = computeHealth(scenarioItems, scenarioFallback);
    const scenarioName = site?.scenario_name
      || (site?.scenario_id ? site.scenario_id : hasSite && site ? t('campaign.topology.scenarioUnbound') : t('campaign.topology.scenarioViaSite'));
    const cbCfg = site?.config?.callback_capture;
    const cbCount = cbCfg?.enabled ? (cbCfg.rules?.length ?? 0) : 0;
    const trackingSub = cbCount > 0
      ? t('campaign.topology.callbacksActive', { count: cbCount })
      : campaign.track_pixel !== 0
        ? t('campaign.topology.pixelOn')
        : t('campaign.topology.pixelOff');

    const linesFor = (list: PrecheckItem[]) =>
      list.map(it => `${it.status === 'failed' ? '✕' : it.status === 'warning' ? '!' : '✓'} ${it.label}: ${it.message}`);

    return [
      {
        id: 'smtp',
        title: t('campaign.topology.nodeSmtp'),
        meta: senderName,
        subDetail: senderSub,
        ...smtpStatus,
        tooltipLines: linesFor(smtpItems),
        Icon: Server,
        onClick: () => {
          if (!hasSender) { onEditResources(); return; }
          void navigate(campaign.smtp_pool_id ? '/smtp?tab=pools' : '/smtp');
        },
      },
      {
        id: 'template',
        title: t('campaign.topology.nodeTemplate'),
        meta: templateName,
        subDetail: hasTemplate
          ? (campaign.custom_headers && Object.keys(campaign.custom_headers).length > 0
              ? t('campaign.headers.badge', { count: Object.keys(campaign.custom_headers).length })
              : t('campaign.topology.templateBound'))
          : undefined,
        ...templateStatus,
        tooltipLines: linesFor(templateItems),
        Icon: Mail,
        onClick: () => {
          if (!hasTemplate) { onEditResources(); return; }
          void navigate('/templates');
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
          if (sitePrefixIssue) { void navigate(`/sites/${campaign.site_service_id}?tab=routes`); return; }
          void navigate(`/sites/${campaign.site_service_id}`);
        },
      },
      {
        id: 'scenario',
        title: t('campaign.topology.nodeScenarioTracking'),
        meta: scenarioName,
        subDetail: trackingSub,
        ...scenarioStatus,
        tooltipLines: linesFor(scenarioItems),
        Icon: Workflow,
        onClick: () => {
          if (cbCount > 0 && hasSite) { void navigate(`/sites/${campaign.site_service_id}?tab=callbacks`); return; }
          if (site?.scenario_id) { void navigate(`/scenarios/${site.scenario_id}`); return; }
          if (hasSite) { void navigate(`/sites/${campaign.site_service_id}`); return; }
          onEditResources();
        },
      },
    ];
  }, [campaign, effectiveItems, sentTargets, totalTargets, site, t, navigate, onEditResources, onSelectTab]);

  const blockers = effectiveItems.filter(it => it.blocking && it.status === 'failed').length;
  const warnings = effectiveItems.filter(it => it.status === 'warning').length;
  const orgLabel = campaign.org_name || campaign.org_unit_id;

  const defaultExpanded = campaign.status === 'draft' || blockers > 0 || warnings > 0;
  const [manualToggle, setManualToggle] = useState<{ id: string; open: boolean } | null>(null);
  const expanded = manualToggle && manualToggle.id === campaign.id ? manualToggle.open : defaultExpanded;
  const toggleExpanded = () => setManualToggle({ id: campaign.id, open: !expanded });

  return (
    <section
      aria-label={t('campaign.topology.title')}
      className="mb-4 overflow-hidden rounded-xl border border-border-strong/75 bg-surface shadow-xs"
    >
      <div className={cn('flex flex-wrap items-center justify-between gap-2 bg-surface-muted/30 px-4 py-2', expanded && 'border-b border-border/70')}>
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={toggleExpanded}
            aria-expanded={expanded}
            className="inline-flex items-center gap-1.5 text-xs font-semibold text-ink transition-colors hover:text-brand-ink focus-visible:outline-none"
          >
            <ChevronDown className={cn('h-3.5 w-3.5 text-ink-muted transition-transform', !expanded && '-rotate-90')} aria-hidden />
            <span>{t('campaign.topology.title')}</span>
          </button>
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
                <span className="max-w-[140px] truncate">{orgLabel}</span>
              </Link>
            ) : (
              <span className="inline-flex items-center gap-1 rounded-md border border-border bg-surface px-2 py-0.5 text-[11px] text-ink-secondary">
                <Building2 className="h-3 w-3 text-ink-muted" aria-hidden />
                <span className="max-w-[140px] truncate">{orgLabel}</span>
              </span>
            )
          )}

          {/* Compact 1-line resource breadcrumb when collapsed */}
          {!expanded && (
            <div className="hidden min-w-0 flex-wrap items-center gap-1.5 pl-1 text-[11px] text-ink-secondary lg:flex">
              {nodes.map((node, idx) => (
                <div key={node.id} className="inline-flex min-w-0 items-center gap-1">
                  {idx > 0 && <ChevronRight className="h-2.5 w-2.5 shrink-0 text-ink-muted/60" aria-hidden />}
                  <button
                    type="button"
                    onClick={node.onClick}
                    title={`${node.title}: ${node.meta}`}
                    className="inline-flex max-w-[150px] items-center gap-1 rounded px-1 py-0.5 transition-colors hover:bg-surface hover:text-ink"
                  >
                    <span className={cn('h-1.5 w-1.5 shrink-0 rounded-full', HEALTH_DOT_CLS[node.health])} aria-hidden />
                    <span className="truncate">{node.meta}</span>
                  </button>
                </div>
              ))}
            </div>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-1">
          <Button variant="ghost" size="xs" loading={Boolean(precheckLoading)} onClick={onRefresh}>
            {!precheckLoading && <RefreshCw className="h-3 w-3" />}{t('campaign.topology.recheck')}
          </Button>
          <Button variant="ghost" size="xs" onClick={toggleExpanded}>
            {t(expanded ? 'campaign.topology.collapse' : 'campaign.topology.expand')}
          </Button>
        </div>
      </div>

      {expanded && (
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
      )}
    </section>
  );
}
