import { useEffect, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowRight, Clock, Download, ExternalLink, Eye, EyeOff, Filter, GitBranch, MousePointerClick, ShieldCheck, Star } from 'lucide-react';
import { campaignDownloads, getFlowJourneyByTarget, getFlowStatusByTarget, getTargetEvents } from '@/api/campaigns';
import { ApiError } from '@/api/client';
import { getScenario } from '@/api/content';
import type { PaginatedResponse, TargetStats } from '@/api/generated';
import { getUaFilters } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, CopyButton, EmptyState, LoadErrorAlert, Pagination, Sheet, Skeleton, Switch, useConfirm, type BadgeTone } from '@/design-system';
import { useT, type Locale } from '@/i18n';
import { formatDateTime, formatDwellMs } from '@/lib/format';
import { isSensitiveFormField, maskSensitiveValue, parseRedactedPasswordLen } from './sensitiveFields';
import { useExportAction } from './campaignHelpers';

const NOISY_TIMELINE_EVENTS = new Set(['page_heartbeat', 'input_focused', 'input_blurred', 'page_left']);

const EVENT_LABELS: Record<string, [string, string, BadgeTone]> = {
  email_queued: ['邮件入队', 'Email Queued', 'neutral'], email_sent: ['邮件发送', 'Email Sent', 'success'],
  email_failed: ['发送失败', 'Email Failed', 'danger'], email_opened: ['邮件打开', 'Email Opened', 'info'],
  link_scanned: ['链接扫描', 'Link Scanned', 'neutral'], link_clicked: ['链接点击', 'Link Clicked', 'warning'],
  page_link_clicked: ['页内链接', 'Page Link', 'warning'], file_downloaded: ['下载文件', 'File Downloaded', 'danger'],
  qr_scanned: ['扫码访问', 'QR Scanned', 'warning'], page_visited: ['页面访问', 'Page Visited', 'brand'],
  input_focused: ['输入聚焦', 'Input Focused', 'info'], input_blurred: ['输入失焦', 'Input Blurred', 'neutral'],
  input_typed: ['输入内容', 'Input Typed', 'info'], button_clicked: ['按钮点击', 'Button Clicked', 'warning'],
  page_heartbeat: ['页面心跳', 'Heartbeat', 'neutral'], page_left: ['页面离开', 'Page Left', 'neutral'],
  form_submitted: ['表单提交', 'Form Submitted', 'danger'], education_opened: ['教育页打开', 'Education Opened', 'success'],
  flow_completed: ['流程完成', 'Flow Completed', 'success'], payload_executed: ['载荷执行', 'Payload Executed', 'danger'],
  callback_captured: ['回调捕获', 'Callback Captured', 'danger'],
};

const getEventDisplay = (type: string, locale: Locale): { label: string; tone: BadgeTone } => {
  const e = EVENT_LABELS[type];
  return e ? { label: locale === 'en-US' ? e[1] : e[0], tone: e[2] } : { label: type, tone: 'brand' };
};

function parseMeta(raw: string | undefined, maskSensitive: boolean): { obj: Record<string, unknown> | null; pretty: string } {
  if (!raw || raw === '{}' || raw === 'null') return { obj: null, pretty: '' };
  try {
    const p: unknown = JSON.parse(raw);
    const obj = p && typeof p === 'object' && !Array.isArray(p) ? (p as Record<string, unknown>) : null;
    if (obj && Object.keys(obj).length === 0) return { obj, pretty: '' };
    const display = maskSensitive ? maskSensitiveValue(p) : p;
    return { obj, pretty: JSON.stringify(display, null, 2) };
  } catch { return { obj: null, pretty: raw }; }
}

const strMeta = (meta: Record<string, unknown> | null, key: string) => (typeof meta?.[key] === 'string' ? meta[key].trim() : '');
const isInternalSessionVarKey = (k: string) =>
  k === '__sc_total' || k === '_page_load_chain' || k.startsWith('__sc:') || k.startsWith('__v:');
const ignore404 = async <T,>(fn: () => Promise<T>, fallback: T): Promise<T> => {
  try { return await fn(); } catch (err) { if (err instanceof ApiError && err.status === 404) return fallback; throw err; }
};

export function CampaignTargetTimelineSheet({ campaignId, target, onClose }: { campaignId: string; target: TargetStats | null; onClose: () => void }) {
  const { t, locale } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const exp = useExportAction();
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(25);
  const [applyUaFilter, setApplyUaFilter] = useState(true);
  const [keyEventsOnly, setKeyEventsOnly] = useState(false);
  const [showAllJourney, setShowAllJourney] = useState(false);
  const [maskSensitive, setMaskSensitive] = useState(true);

  useEffect(() => { setPage(1); setShowAllJourney(false); setMaskSensitive(true); }, [target?.target_id]);

  const uaFiltersQuery = useQuery({ queryKey: queryKeys.settings.uaFilters, queryFn: getUaFilters, enabled: Boolean(target), staleTime: 60_000 });
  const activeUaPatterns = useMemo(() => (uaFiltersQuery.data?.rules ?? []).filter(r => r.enabled && r.pattern.trim()).map(r => r.pattern.trim()), [uaFiltersQuery.data]);
  const uaFilterParam = applyUaFilter ? activeUaPatterns.join(',') : '';

  const targetEventsQuery = useQuery({
    queryKey: queryKeys.campaigns.targetEvents(campaignId, target?.target_id, page, pageSize, uaFilterParam),
    queryFn: () => getTargetEvents(campaignId, target!.target_id, page, pageSize, uaFilterParam),
    enabled: Boolean(campaignId && target) && (!applyUaFilter || !uaFiltersQuery.isLoading),
    placeholderData: prev => prev,
  });
  const flowStatusQuery = useQuery({
    queryKey: queryKeys.campaigns.targetFlowStatus(campaignId, target?.target_id),
    queryFn: () => ignore404(() => getFlowStatusByTarget(target!.target_id), null),
    enabled: Boolean(campaignId && target), retry: false,
  });
  const flowJourneyQuery = useQuery({
    queryKey: queryKeys.campaigns.targetFlowJourney(campaignId, target?.target_id),
    queryFn: () => ignore404(() => getFlowJourneyByTarget(target!.target_id), null),
    enabled: Boolean(campaignId && target), retry: false,
  });
  const scenarioId = flowStatusQuery.data?.scenario_id ?? '';
  const scenarioQuery = useQuery({
    queryKey: queryKeys.scenarios.detail(scenarioId), queryFn: () => getScenario(scenarioId),
    enabled: Boolean(target && scenarioId), staleTime: 5 * 60_000, retry: false,
  });

  const pageLabelMap = useMemo(() => new Map((scenarioQuery.data?.pages ?? []).map(p => [p.id, p.title || p.path || p.id])), [scenarioQuery.data?.pages]);
  const resolvePageName = (pageId?: string) => (pageId ? (pageLabelMap.get(pageId) ?? pageId) : '—');
  const events = useMemo(() => targetEventsQuery.data?.data ?? [], [targetEventsQuery.data?.data]);
  const parsedEvents = useMemo(
    () => events.map(ev => ({ ev, ...parseMeta(ev.metadata_json, maskSensitive) })),
    [events, maskSensitive],
  );
  const visibleEvents = useMemo(
    () => (keyEventsOnly ? parsedEvents.filter(item => !NOISY_TIMELINE_EVENTS.has(item.ev.event_type)) : parsedEvents),
    [parsedEvents, keyEventsOnly],
  );
  const effectiveDwellMs = useMemo(() => {
    if (!target) return 0;
    if (target.dwell_ms > 0) return target.dwell_ms;
    const cachedPages = qc.getQueriesData<PaginatedResponse<TargetStats>>({ queryKey: queryKeys.campaigns.sub(campaignId, 'stats') });
    for (const [, pageData] of cachedPages) {
      const hit = pageData?.data?.find(r => r.target_id === target.target_id);
      if (hit && hit.dwell_ms > 0) return hit.dwell_ms;
    }
    return events.reduce((max, ev) => (ev.duration_ms > max ? ev.duration_ms : max), 0);
  }, [target, qc, campaignId, events]);
  const flow = flowStatusQuery.data;
  const journey = flowJourneyQuery.data?.data ?? [];
  const publicFlowVars = useMemo(
    () => Object.entries(flow?.variables ?? {}).filter(([k]) => !isInternalSessionVarKey(k)),
    [flow?.variables],
  );

  const handleExportTargetEvents = async () => {
    if (!target || exp.isExporting('target-events')) return;
    const ok = await confirm({
      title: t('campaign.stats.sensitiveExportWarnTitle'),
      description: t('campaign.stats.sensitiveExportWarnDesc'),
      confirmLabel: t('campaign.detail.timeline.exportCsv'),
      danger: true,
    });
    if (ok) void exp.runExport('target-events', () => campaignDownloads.targetEventsCsv(campaignId, target.target_id, uaFilterParam));
  };

  return (
    <Sheet
      open={target !== null}
      onOpenChange={open => { if (!open) onClose(); }}
      title={target?.email ?? ''}
      description={t('campaign.detail.timeline.desc')}
      width="lg"
      footer={
        target && (
          <Button size="sm" variant="secondary" loading={exp.isExporting('target-events')} onClick={() => void handleExportTargetEvents()}>
            {!exp.isExporting('target-events') && <Download className="h-3.5 w-3.5" />}
            {t('campaign.detail.timeline.exportCsv')}
          </Button>
        )
      }
    >
      <div className="space-y-4">
        {flow && (
          <div className="rounded-xl border border-brand-border/60 bg-brand-soft/25 p-3.5 text-xs">
            <div className="flex items-center justify-between gap-2">
              <span className="flex items-center gap-1.5 font-semibold text-ink"><GitBranch className="h-3.5 w-3.5 text-brand-ink" />{t('campaign.detail.flow.sessionTitle')}</span>
              <Badge size="sm" tone={flow.status === 'completed' ? 'success' : flow.status === 'expired' ? 'neutral' : 'brand'}>
                {t(flow.status === 'completed' ? 'campaign.detail.flow.statusCompleted' : flow.status === 'expired' ? 'campaign.detail.flow.statusExpired' : 'campaign.detail.flow.statusActive')}
              </Badge>
            </div>
            <div className="mt-2.5 grid grid-cols-2 gap-2 text-[11px]">
              <div><span className="text-ink-muted">{t('campaign.detail.flow.currentPage')}: </span><span className="font-mono font-medium text-ink">{resolvePageName(flow.current_page)}</span></div>
              <div><span className="text-ink-muted">{t('campaign.detail.flow.startedAt')}: </span><span className="font-mono text-ink tnum">{formatDateTime(flow.started_at, true)}</span></div>
              <div><span className="text-ink-muted">{t('campaign.detail.flow.lastActive')}: </span><span className="font-mono text-ink tnum">{formatDateTime(flow.last_active_at, true)}</span></div>
              {flow.finished_at ? <div><span className="text-ink-muted">{t('campaign.detail.flow.finishedAt')}: </span><span className="font-mono text-ink tnum">{formatDateTime(flow.finished_at, true)}</span></div> : null}
            </div>
            {publicFlowVars.length > 0 && (
              <div className="mt-2.5 border-t border-border/60 pt-2">
                <div className="mb-1 text-[11px] font-medium text-ink-muted">{t('campaign.detail.flow.variables')}</div>
                <div className="flex flex-wrap gap-1.5">
                  {publicFlowVars.map(([k, v]) => {
                    const redactedLen = parseRedactedPasswordLen(v);
                    const maskedVal = redactedLen !== null
                      ? t('campaign.privacy.redactedValue', { len: redactedLen })
                      : maskSensitive && isSensitiveFormField(k) && v
                        ? '••••••••'
                        : v;
                    return (
                      <span key={k} className="inline-flex items-center gap-1 rounded border border-border bg-surface px-1.5 py-0.5 font-mono text-[11px] text-ink">
                        {redactedLen !== null && <ShieldCheck className="h-3 w-3 text-success-ink" />}
                        <span>{k}={maskedVal}</span>
                      </span>
                    );
                  })}
                </div>
              </div>
            )}
            {journey.length > 0 && (
              <div className="mt-2.5 border-t border-border/60 pt-2.5">
                <div className="mb-1.5 flex items-center justify-between gap-2 text-[11px] font-medium text-ink-muted">
                  <span>{t('campaign.detail.flow.journeyTitle')} ({journey.length})</span>
                  {journey.length > 12 && <button type="button" className="text-brand hover:underline" onClick={() => setShowAllJourney(v => !v)}>{t(showAllJourney ? 'common.showLess' : 'common.showAll')}</button>}
                </div>
                <ol className="space-y-1">
                  {(showAllJourney ? journey : journey.slice(0, 12)).map((step, idx) => (
                    <li key={`${step.event_type}-${String(step.time ?? idx)}-${idx}`} className="flex items-center justify-between gap-2 rounded bg-surface/80 px-2 py-1 text-[11px]">
                      <span className="truncate text-ink">{idx + 1}. {getEventDisplay(step.event_type, locale).label}</span>
                      <span className="shrink-0 font-mono text-ink-muted tnum">{formatDateTime(step.time, true)}</span>
                    </li>
                  ))}
                </ol>
              </div>
            )}
          </div>
        )}

        <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-surface-muted/30 px-3 py-2 text-xs">
          <div className="flex flex-wrap items-center gap-2.5 text-ink-secondary">
            {effectiveDwellMs > 0 && (
              <Badge size="sm" tone="neutral" className="gap-1 font-mono tnum" title={`${(effectiveDwellMs / 1000).toFixed(1)}s (${effectiveDwellMs} ms)`}>
                <Clock className="h-3 w-3 text-ink-muted" aria-hidden />
                {t('campaign.records.col.dwell')}: {formatDwellMs(effectiveDwellMs, locale)}
              </Badge>
            )}
            <Switch checked={keyEventsOnly} onCheckedChange={setKeyEventsOnly} label={t('campaign.detail.timeline.keyEventsOnly')} />
            {activeUaPatterns.length > 0 && (
              <>
                <Filter className="h-3.5 w-3.5 text-ink-muted" />
                <Switch checked={applyUaFilter} onCheckedChange={checked => { setApplyUaFilter(checked); setPage(1); }} label={t('campaign.detail.timeline.applyUaFilters', { count: activeUaPatterns.length })} />
                {applyUaFilter && <Badge size="sm" tone="info">{t('campaign.detail.timeline.serverFiltered')}</Badge>}
              </>
            )}
          </div>
          <Button size="xs" variant="ghost" aria-pressed={!maskSensitive} onClick={() => setMaskSensitive(m => !m)}>
            {maskSensitive ? <Eye className="h-3 w-3" /> : <EyeOff className="h-3 w-3" />}
            {maskSensitive ? t('campaign.detail.forms.revealSensitive') : t('campaign.detail.forms.maskSensitive')}
          </Button>
        </div>

        {targetEventsQuery.isLoading ? (
          <div className="space-y-2.5">{[0, 1, 2, 3].map(i => <Skeleton key={i} className="h-20 rounded-lg" />)}</div>
        ) : targetEventsQuery.isError ? (
          <LoadErrorAlert error={targetEventsQuery.error} onRetry={() => void targetEventsQuery.refetch()} />
        ) : (
          <div className="space-y-2.5">
            {visibleEvents.length === 0 ? (
              keyEventsOnly && parsedEvents.length > 0 ? (
                <EmptyState
                  title={t('campaign.detail.timeline.noKeyEventsOnPage')}
                  action={<Button size="xs" variant="secondary" onClick={() => setKeyEventsOnly(false)}>{t('common.showAll')}</Button>}
                  className="py-10"
                />
              ) : <EmptyState title={t('campaign.detail.timeline.empty')} className="py-10" />
            ) : visibleEvents.map(({ ev, obj: metaObj, pretty: metaPretty }) => {
              const evDisplay = getEventDisplay(ev.event_type, locale);
              const metaHref = strMeta(metaObj, 'href');
              const metaLabel = strMeta(metaObj, 'label') || strMeta(metaObj, 'file_name') || strMeta(metaObj, 'text');
              const metaKind = strMeta(metaObj, 'link_kind');
              const metaId = strMeta(metaObj, 'id');
              const metaRedirectTo = strMeta(metaObj, 'redirect_to');
              const isDl = ev.event_type === 'file_downloaded';
              return (
                <div key={ev.id} className="rounded-lg border border-border bg-surface-muted/35 p-3 text-xs">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Badge size="sm" tone={evDisplay.tone} title={ev.event_type}>{evDisplay.label}</Badge>
                      {metaObj?.goal === true && <Badge size="sm" tone="warning" className="gap-1"><Star className="h-2.5 w-2.5 fill-current" />{t('campaign.linkStats.goalBadge')}</Badge>}
                      {ev.scanner_suspected > 0 && <Badge size="sm" tone="warning">{t('campaign.detail.timeline.scannerSuspected')}</Badge>}
                      {ev.invalid_token_suspected > 0 && <Badge size="sm" tone="danger">{t('campaign.detail.timeline.invalidToken')}</Badge>}
                    </div>
                    <span className="font-mono text-ink-muted tnum">{formatDateTime(ev.created_at, true)}</span>
                  </div>
                  {(ev.event_type === 'page_link_clicked' || isDl) && (metaHref || metaLabel) && (
                    <div className={`mt-2 flex flex-col gap-1 rounded-md border px-2.5 py-2 text-[11px] ${isDl ? 'border-danger-border/60 bg-danger-soft/35' : 'border-warning-border/60 bg-warning-soft/35'}`}>
                      <div className="flex flex-wrap items-center gap-1.5 font-medium text-ink">
                        {isDl ? <Download className="h-3.5 w-3.5 shrink-0 text-danger-ink" /> : <ExternalLink className="h-3.5 w-3.5 shrink-0 text-warning-ink" />}
                        <span>{metaLabel || metaHref}</span>
                        {metaKind && <Badge size="sm" tone="neutral">{metaKind}</Badge>}
                      </div>
                      {metaHref && <code className="break-all font-mono text-[10px] text-ink-secondary">{metaHref}</code>}
                    </div>
                  )}
                  {ev.event_type === 'button_clicked' && (metaLabel || metaId) && (
                    <div className="mt-2 flex items-center gap-1.5 rounded-md border border-border bg-surface px-2.5 py-1.5 text-[11px] text-ink">
                      <MousePointerClick className="h-3.5 w-3.5 shrink-0 text-brand-ink" />
                      <span className="font-medium">{metaLabel || metaId}</span>
                      {metaId && metaLabel && <code className="font-mono text-[10px] text-ink-muted">#{metaId}</code>}
                    </div>
                  )}
                  {ev.event_type === 'page_visited' && metaRedirectTo && (
                    <div className="mt-2 flex items-center gap-1.5 rounded-md border border-brand-border/50 bg-brand-soft/30 px-2.5 py-1.5 text-[11px] text-ink">
                      <ArrowRight className="h-3.5 w-3.5 shrink-0 text-brand-ink" />
                      <span className="text-ink-muted">{t('campaign.detail.timeline.redirectTarget')}:</span>
                      <code className="break-all font-mono text-[10px] text-brand-ink">{metaRedirectTo}</code>
                    </div>
                  )}
                  <div className="mt-1.5 font-mono text-[11px] text-ink-secondary">
                    IP: {ev.ip || '—'} · {t('campaign.detail.forms.colPage')}: {resolvePageName(ev.page_id)}
                    {ev.duration_ms > 0 && (
                      <>
                        {' · '}
                        <span title={`${ev.duration_ms} ms`}>{formatDwellMs(ev.duration_ms, locale)}</span>
                      </>
                    )}
                  </div>
                  {ev.user_agent && <div className="mt-1 break-all text-[11px] text-ink-muted">UA: {ev.user_agent}</div>}
                  {metaPretty && (
                    <div className="mt-2 overflow-hidden rounded-md border border-border/70 bg-surface">
                      <div className="flex items-center justify-end border-b border-border/60 bg-surface-muted/35 px-2 py-1">
                        <CopyButton text={metaPretty} label={t('common.copyJson')} size="xs" variant="ghost" className="h-6 px-1.5 text-[10.5px]" />
                      </div>
                      <pre className="max-h-32 overflow-auto overscroll-contain p-2 font-mono text-[10px] leading-relaxed text-ink-secondary">{metaPretty}</pre>
                    </div>
                  )}
                </div>
              );
            })}
            {(targetEventsQuery.data?.total ?? 0) > pageSize && (
              <Pagination page={page} pageSize={pageSize} total={targetEventsQuery.data?.total ?? 0} onPageChange={setPage} onPageSizeChange={setPageSize} />
            )}
          </div>
        )}
      </div>
    </Sheet>
  );
}
