import { useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import * as Collapsible from '@radix-ui/react-collapsible';
import {
  ArrowRight, CheckCircle2, ChevronDown, FlaskConical, Globe, MailCheck,
  MousePointerClick, RefreshCw, Rocket, RotateCcw, Send, ShieldCheck, Trash2, XCircle,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  clearCampaignCanary, getCampaignCanary, sendCampaignCanary,
  type CanaryEvent, type CanaryTarget,
} from '@/api/campaigns';
import { getErrorMessage } from '@/api/client';
import type { Campaign, MillisTime } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import {
  Alert, Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle,
  Checkbox, CopyButton, Field, LoadErrorAlert, Skeleton, Textarea, useConfirm,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatDateTime, formatShortTime } from '@/lib/format';
import { parseCanaryRecipients } from './campaignHelpers';

const MAX_CANARY_RECIPIENTS = 10;

const CANARY_EVENT_KEYS: Record<string, TranslationKey> = {
  email_sent: 'campaign.canary.ev.email_sent',
  email_failed: 'campaign.canary.ev.email_failed',
  email_opened: 'campaign.canary.ev.email_opened',
  link_clicked: 'campaign.canary.ev.link_clicked',
  qr_scanned: 'campaign.canary.ev.qr_scanned',
  page_visited: 'campaign.canary.ev.page_visited',
  file_downloaded: 'campaign.canary.ev.file_downloaded',
  button_clicked: 'campaign.canary.ev.button_clicked',
  page_link_clicked: 'campaign.canary.ev.page_link_clicked',
  form_submitted: 'campaign.canary.ev.form_submitted',
  education_opened: 'campaign.canary.ev.education_opened',
  flow_completed: 'campaign.canary.ev.flow_completed',
  callback_captured: 'campaign.canary.ev.callback_captured',
};

function eventTone(eventType: string): 'success' | 'brand' | 'info' | 'warning' | 'danger' | 'neutral' {
  switch (eventType) {
    case 'form_submitted':
    case 'callback_captured':
    case 'flow_completed':
      return 'success';
    case 'link_clicked':
    case 'qr_scanned':
    case 'page_visited':
    case 'file_downloaded':
      return 'brand';
    case 'email_opened':
    case 'email_sent':
      return 'info';
    case 'email_failed':
      return 'danger';
    default:
      return 'neutral';
  }
}

function isSetTime(ts?: MillisTime | null): boolean {
  return typeof ts === 'number' && Number.isFinite(ts) && ts > 0;
}

function MilestoneCell({ ts, sub }: { ts?: MillisTime | null; sub?: string }) {
  if (!isSetTime(ts)) {
    return <span className="text-ink-muted">—</span>;
  }
  return (
    <div className="inline-flex items-center gap-1 font-mono text-[11px] text-success-ink tnum" title={formatDateTime(ts ?? undefined, true)}>
      <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-success" aria-hidden />
      <span>{formatShortTime(ts ?? undefined)}</span>
      {sub && <span className="rounded bg-success-soft px-1 text-[10px] font-medium">{sub}</span>}
    </div>
  );
}

function convertTimestamp(tgt: CanaryTarget): { ts?: MillisTime | null; tag?: string } {
  if (isSetTime(tgt.submitted_at)) return { ts: tgt.submitted_at };
  if (isSetTime(tgt.callback_at)) return { ts: tgt.callback_at, tag: 'CB' };
  if (isSetTime(tgt.downloaded_at)) return { ts: tgt.downloaded_at, tag: 'DL' };
  return {};
}

function summarizeEventMeta(ev: CanaryEvent): string {
  if (!ev.metadata_json || ev.metadata_json === '{}') return '';
  try {
    const obj = JSON.parse(ev.metadata_json) as Record<string, unknown>;
    const path = typeof obj.path === 'string' ? obj.path : typeof obj.request_path === 'string' ? obj.request_path : '';
    const label = typeof obj.label === 'string' ? obj.label : '';
    const err = typeof obj.error === 'string' ? obj.error : '';
    const parts = [path, label ? `[${label}]` : '', err].filter(Boolean);
    return parts.join(' · ');
  } catch {
    return '';
  }
}

export function CampaignCanaryCard({
  campaign,
  precheckReady,
  onLaunchOfficial,
  launchingOfficial,
}: {
  campaign: Campaign;
  precheckReady: boolean;
  onLaunchOfficial?: () => void;
  launchingOfficial?: boolean;
}) {
  const { t } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { confirm } = useConfirm();

  const isTerminal = campaign.status === 'completed' || campaign.status === 'cancelled' || Boolean(campaign.archived_at);
  const isDraftOrScheduled = campaign.status === 'draft' || campaign.status === 'scheduled';
  const [rawInput, setRawInput] = useState('');
  const [resetPrevious, setResetPrevious] = useState(false);
  const [eventsOpen, setEventsOpen] = useState(false);
  const [userExpanded, setUserExpanded] = useState<boolean | null>(null);

  const canaryQuery = useQuery({
    queryKey: queryKeys.campaigns.canary(campaign.id),
    queryFn: () => getCampaignCanary(campaign.id),
    enabled: !campaign.archived_at,
  });

  const data = canaryQuery.data;
  const targets = useMemo(() => data?.targets ?? [], [data?.targets]);
  const events = data?.events ?? [];
  const hasRecords = targets.length > 0;
  const expanded = userExpanded ?? (isDraftOrScheduled || hasRecords);
  const lastTargetLines = useMemo(
    () => targets.map(tgt => (tgt.display_name ? `${tgt.display_name} <${tgt.email}>` : tgt.email)).join('\n'),
    [targets],
  );

  const parsed = useMemo(() => parseCanaryRecipients(rawInput), [rawInput]);
  const hasSender = Boolean(campaign.smtp_account_id || campaign.smtp_pool_id);
  const hasTemplate = Boolean(campaign.email_template_id);
  const hasSite = Boolean(campaign.site_service_id);
  const siteRunning = data ? data.site_running : true;

  const canSend =
    !isTerminal &&
    hasSender &&
    hasTemplate &&
    hasSite &&
    siteRunning &&
    parsed.recipients.length > 0 &&
    parsed.recipients.length <= MAX_CANARY_RECIPIENTS &&
    parsed.invalid.length === 0;

  const sendMutation = useMutation({
    mutationFn: () => sendCampaignCanary(campaign.id, {
      recipients: parsed.recipients,
      reset_previous: hasRecords ? resetPrevious : false,
    }),
    onSuccess: res => {
      qc.setQueryData(queryKeys.campaigns.canary(campaign.id), res.status);
      if (res.sent > 0) {
        toast.success(t('campaign.canary.sendSuccessToast', { sent: res.sent, failed: res.failed }));
      } else {
        toast.error(t('campaign.canary.sendAllFailedToast', { failed: res.failed }));
      }
      setUserExpanded(true);
    },
    onError: err => toast.error(getErrorMessage(err, t('common.opFailed'))),
  });

  const clearMutation = useMutation({
    mutationFn: () => clearCampaignCanary(campaign.id),
    onSuccess: res => {
      toast.success(t('campaign.canary.clearedToast', { count: res.cleared }));
      void qc.invalidateQueries({ queryKey: queryKeys.campaigns.canary(campaign.id) });
    },
    onError: err => toast.error(getErrorMessage(err, t('common.opFailed'))),
  });

  if (campaign.archived_at || (isTerminal && !canaryQuery.isLoading && !hasRecords)) {
    return null;
  }

  const statusBadge = data?.full_chain_verified
    ? { tone: 'success' as const, label: t('campaign.canary.badgeFullVerified') }
    : data?.link_verified
      ? { tone: 'info' as const, label: t('campaign.canary.badgeLinkVerified') }
      : (data?.summary.sent ?? 0) > 0
        ? { tone: 'warning' as const, label: t('campaign.canary.badgeWaiting') }
        : { tone: 'neutral' as const, label: t('campaign.canary.badgeIsolated') };

  const stages = [
    {
      key: 'delivered',
      label: t('campaign.canary.stage.delivered'),
      done: Boolean(data?.stages.delivered),
      value: `${data?.summary.sent ?? 0}/${data?.summary.total ?? 0}`,
      sub: (data?.summary.failed ?? 0) > 0 ? `${t('campaign.canary.statusFailed')} ${data?.summary.failed}` : undefined,
      Icon: Send,
    },
    {
      key: 'opened',
      label: t('campaign.canary.stage.opened'),
      done: Boolean(data?.stages.opened),
      value: String(data?.summary.opened ?? 0),
      sub: data && !data.track_pixel_enabled ? t('campaign.canary.stage.pixelOff') : undefined,
      Icon: MailCheck,
    },
    {
      key: 'clicked',
      label: t('campaign.canary.stage.clicked'),
      done: Boolean(data?.stages.clicked),
      value: String(data?.summary.clicked ?? 0),
      sub: (data?.summary.qr_scanned ?? 0) > 0 ? t('campaign.canary.stage.qrSub', { count: data?.summary.qr_scanned ?? 0 }) : undefined,
      Icon: MousePointerClick,
    },
    {
      key: 'completed',
      label: t('campaign.canary.stage.completed'),
      done: Boolean(data?.stages.completed || data?.full_chain_verified),
      value: String((data?.summary.submitted ?? 0) + (data?.summary.callback_captured ?? 0)),
      sub: [
        t('campaign.canary.stage.visitSub', { visited: data?.summary.visited ?? 0, submitted: data?.summary.submitted ?? 0 }),
        (data?.summary.callback_captured ?? 0) > 0 ? t('campaign.canary.stage.cbSub', { count: data?.summary.callback_captured ?? 0 }) : '',
        (data?.summary.downloaded ?? 0) > 0 ? t('campaign.canary.stage.dlSub', { count: data?.summary.downloaded ?? 0 }) : '',
      ].filter(Boolean).join(' · '),
      Icon: ShieldCheck,
    },
  ];

  const handleClear = async () => {
    const ok = await confirm({
      title: t('campaign.canary.clearConfirmTitle'),
      description: t('campaign.canary.clearConfirmDesc'),
      confirmLabel: t('campaign.canary.clearBtn'),
      danger: true,
    });
    if (ok) clearMutation.mutate();
  };

  return (
    <Card className={cn(data?.full_chain_verified && 'border-success-border/80')}>
      <CardHeader className={cn(data?.full_chain_verified && 'bg-success-soft/20')}>
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <FlaskConical className="h-4 w-4 shrink-0 text-brand" aria-hidden />
            <CardTitle>{t('campaign.canary.title')}</CardTitle>
            <Badge size="sm" tone={statusBadge.tone} dot={statusBadge.tone === 'warning'} pulse={statusBadge.tone === 'warning'}>
              {statusBadge.label}
            </Badge>
          </div>
          <CardDescription>{t('campaign.canary.desc')}</CardDescription>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button
            size="xs"
            variant="secondary"
            loading={canaryQuery.isFetching}
            onClick={() => void canaryQuery.refetch()}
          >
            {!canaryQuery.isFetching && <RefreshCw className="h-3 w-3" />}
            {t('common.refresh')}
          </Button>
          {hasRecords && (
            <Button
              size="xs"
              variant="ghost"
              loading={clearMutation.isPending}
              onClick={() => void handleClear()}
            >
              <Trash2 className="h-3 w-3 text-danger" />
              {t('campaign.canary.clearBtn')}
            </Button>
          )}
          <Button
            size="xs"
            variant="ghost"
            onClick={() => setUserExpanded(!expanded)}
          >
            <ChevronDown className={cn('h-3.5 w-3.5 transition-transform', expanded && 'rotate-180')} />
            {t(expanded ? 'campaign.canary.collapse' : 'campaign.canary.expand')}
          </Button>
        </div>
      </CardHeader>

      {expanded && (
        <CardContent className="space-y-4">
          {canaryQuery.isLoading ? (
            <Skeleton className="h-32 w-full rounded-xl" />
          ) : canaryQuery.isError ? (
            <LoadErrorAlert error={canaryQuery.error} onRetry={() => void canaryQuery.refetch()} />
          ) : (
            <>
              {!isTerminal && (!hasSender || !hasTemplate) && (
                <Alert tone="warning">{t('campaign.canary.missingSenderOrTemplate')}</Alert>
              )}
              {!isTerminal && hasSender && hasTemplate && !hasSite && (
                <Alert tone="warning">{t('campaign.canary.missingSite')}</Alert>
              )}
              {!isTerminal && hasSender && hasTemplate && hasSite && data && !data.site_running && (
                <Alert tone="warning">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span>{t('campaign.canary.siteStopped')}</span>
                    <Button size="xs" variant="secondary" onClick={() => void navigate(`/sites/${campaign.site_service_id}`)}>
                      {t('campaign.canary.goSite')}<ArrowRight className="h-3 w-3" />
                    </Button>
                  </div>
                </Alert>
              )}

              <div className="grid gap-4 @4xl/page:grid-cols-12">
                {!isTerminal && (
                  <div className="space-y-3 @4xl/page:col-span-5">
                    <Field
                      label={
                        <span className="flex w-full items-center justify-between gap-2">
                          <span>{t('campaign.canary.recipientsLabel')}</span>
                          <span className={cn('font-mono text-[11px] tnum', parsed.recipients.length > MAX_CANARY_RECIPIENTS ? 'text-danger-ink' : 'text-ink-muted')}>
                            {t('campaign.canary.recipientsCount', { count: parsed.recipients.length })}
                          </span>
                        </span>
                      }
                      error={
                        parsed.recipients.length > MAX_CANARY_RECIPIENTS
                          ? t('campaign.canary.tooMany')
                          : parsed.invalid.length > 0
                            ? t('campaign.canary.invalidLines', { count: parsed.invalid.length, sample: parsed.invalid.slice(0, 2).join(', ') })
                            : undefined
                      }
                    >
                      <Textarea
                        rows={3}
                        value={rawInput}
                        hasError={parsed.invalid.length > 0 || parsed.recipients.length > MAX_CANARY_RECIPIENTS}
                        onChange={e => setRawInput(e.target.value)}
                        placeholder={t('campaign.canary.recipientsPlaceholder')}
                        className="font-mono text-xs"
                      />
                    </Field>

                    {hasRecords && (
                      <label className="flex cursor-pointer items-center gap-2 text-xs text-ink-secondary">
                        <Checkbox checked={resetPrevious} onCheckedChange={v => setResetPrevious(Boolean(v))} />
                        <span>{t('campaign.canary.resetBeforeSend')}</span>
                      </label>
                    )}

                    <div className="flex flex-wrap items-center gap-2">
                      <Button
                        size="sm"
                        variant="primary"
                        disabled={!canSend}
                        loading={sendMutation.isPending}
                        onClick={() => sendMutation.mutate()}
                      >
                        <Send className="h-3.5 w-3.5" />
                        {parsed.recipients.length > 0
                          ? t('campaign.canary.sendBtnCount', { count: parsed.recipients.length })
                          : t('campaign.canary.sendBtn')}
                      </Button>
                      {hasRecords && !rawInput.trim() && (
                        <Button
                          size="sm"
                          variant="secondary"
                          onClick={() => setRawInput(lastTargetLines)}
                        >
                          <RotateCcw className="h-3.5 w-3.5" />
                          {t('campaign.canary.fillLastBtn', { count: targets.length })}
                        </Button>
                      )}
                    </div>
                    <p className="text-[11px] leading-relaxed text-ink-muted">{t('campaign.canary.footnote')}</p>
                  </div>
                )}

                <div className={cn('space-y-3', isTerminal ? '@4xl/page:col-span-12' : '@4xl/page:col-span-7')}>
                  <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-4">
                    {stages.map(({ key, label, done, value, sub, Icon }) => (
                      <div
                        key={key}
                        className={cn(
                          'rounded-xl border p-3 transition-colors',
                          done ? 'border-success-border/80 bg-success-soft/25' : 'border-border bg-surface-muted/25',
                        )}
                      >
                        <div className="flex items-center justify-between gap-1.5 text-[11px] text-ink-secondary">
                          <span className="truncate font-medium">{label}</span>
                          {done
                            ? <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-success" aria-hidden />
                            : <Icon className="h-3.5 w-3.5 shrink-0 text-ink-muted" aria-hidden />}
                        </div>
                        <div className="mt-1.5 font-mono text-lg font-semibold text-ink tnum">{value}</div>
                        {sub && <div className="mt-0.5 truncate text-[11px] text-ink-muted" title={sub}>{sub}</div>}
                      </div>
                    ))}
                  </div>

                  {data?.tracking_base_url && (
                    <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-surface-muted/25 px-3 py-2 text-[11px]">
                      <div className="flex min-w-0 items-center gap-1.5 text-ink-secondary">
                        <Globe className="h-3.5 w-3.5 shrink-0 text-ink-muted" aria-hidden />
                        <span className="shrink-0">{t('campaign.canary.endpointLabel')}:</span>
                        <span className="truncate font-mono text-ink" title={data.tracking_base_url}>{data.tracking_base_url}</span>
                        <CopyButton text={data.tracking_base_url} tooltip={t('common.copyUrl')} size="iconSm" className="h-6 w-6 shrink-0" />
                      </div>
                      {(data.summary.sent > 0 && !data.full_chain_verified && !isTerminal) && (
                        <span className="inline-flex shrink-0 items-center gap-1.5 text-brand-ink">
                          <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-brand" aria-hidden />
                          {t('campaign.canary.liveListening')}
                        </span>
                      )}
                    </div>
                  )}

                  {data?.link_verified && !isTerminal && onLaunchOfficial && (
                    <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-success-border bg-success-soft/35 px-3.5 py-3">
                      <div className="min-w-0 space-y-0.5">
                        <div className="flex items-center gap-1.5 text-xs font-semibold text-success-ink">
                          <CheckCircle2 className="h-4 w-4 shrink-0 text-success" aria-hidden />
                          <span>{t(data.full_chain_verified ? 'campaign.canary.readyBannerFull' : 'campaign.canary.readyBannerLink')}</span>
                        </div>
                        {!precheckReady && (
                          <div className="text-[11px] text-ink-secondary">{t('campaign.canary.launchBlockedHint')}</div>
                        )}
                      </div>
                      <Button
                        size="sm"
                        variant="primary"
                        disabled={!precheckReady}
                        loading={launchingOfficial}
                        onClick={onLaunchOfficial}
                        className="shrink-0"
                      >
                        <Rocket className="h-3.5 w-3.5" />
                        {t('campaign.canary.launchOfficialBtn')}
                      </Button>
                    </div>
                  )}
                </div>
              </div>

              {hasRecords && (
                <div className="space-y-3 border-t border-border pt-4">
                  <div className="overflow-x-auto rounded-xl border border-border">
                    <table className="w-full border-collapse text-left text-xs">
                      <thead>
                        <tr className="border-b border-border bg-surface-muted/40 text-[11px] font-medium text-ink-secondary">
                          <th className="px-3 py-2">{t('campaign.canary.colEmail')}</th>
                          <th className="px-3 py-2">{t('campaign.canary.colDelivery')}</th>
                          <th className="px-3 py-2">{t('campaign.canary.colOpen')}</th>
                          <th className="px-3 py-2">{t('campaign.canary.colClick')}</th>
                          <th className="px-3 py-2">{t('campaign.canary.colVisit')}</th>
                          <th className="px-3 py-2">{t('campaign.canary.colConvert')}</th>
                          <th className="px-3 py-2">{t('campaign.canary.colLatest')}</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-border bg-surface">
                        {targets.map(tgt => {
                          const conv = convertTimestamp(tgt);
                          const evKey = CANARY_EVENT_KEYS[tgt.last_event_type];
                          return (
                            <tr key={tgt.id} className="hover:bg-surface-hover/40">
                              <td className="px-3 py-2">
                                <div className="font-mono text-xs font-medium text-ink">{tgt.email}</div>
                                <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[11px] text-ink-muted">
                                  {tgt.display_name && <span>{tgt.display_name}</span>}
                                  {tgt.smtp_account_name && <span>· {tgt.smtp_account_name}</span>}
                                </div>
                              </td>
                              <td className="px-3 py-2">
                                {tgt.send_status === 'sent' ? (
                                  <Badge size="sm" tone="success">{t('campaign.canary.statusSent')}</Badge>
                                ) : tgt.send_status === 'failed' ? (
                                  <div className="space-y-0.5">
                                    <Badge size="sm" tone="danger">
                                      <XCircle className="h-3 w-3" />
                                      {t('campaign.canary.statusFailed')}
                                    </Badge>
                                    {tgt.send_error && (
                                      <div className="max-w-[200px] truncate text-[11px] text-danger-ink" title={tgt.send_error}>
                                        {tgt.send_error}
                                      </div>
                                    )}
                                  </div>
                                ) : (
                                  <Badge size="sm" tone="neutral">{t('campaign.canary.statusPending')}</Badge>
                                )}
                              </td>
                              <td className="px-3 py-2"><MilestoneCell ts={tgt.opened_at} /></td>
                              <td className="px-3 py-2">
                                <MilestoneCell ts={tgt.clicked_at ?? tgt.qr_scanned_at} sub={isSetTime(tgt.qr_scanned_at) ? 'QR' : undefined} />
                              </td>
                              <td className="px-3 py-2"><MilestoneCell ts={tgt.visited_at} /></td>
                              <td className="px-3 py-2"><MilestoneCell ts={conv.ts} sub={conv.tag} /></td>
                              <td className="px-3 py-2">
                                <div className="flex flex-wrap items-center gap-1.5">
                                  {tgt.last_event_type ? (
                                    <Badge size="sm" tone={eventTone(tgt.last_event_type)}>
                                      {evKey ? t(evKey) : tgt.last_event_type}
                                    </Badge>
                                  ) : <span className="text-ink-muted">—</span>}
                                  {tgt.last_ip && <span className="font-mono text-[11px] text-ink-muted">{tgt.last_ip}</span>}
                                </div>
                              </td>
                            </tr>
                          );
                        })}
                      </tbody>
                    </table>
                  </div>

                  {events.length > 0 && (
                    <Collapsible.Root open={eventsOpen} onOpenChange={setEventsOpen} className="rounded-lg border border-border bg-surface-muted/20">
                      <Collapsible.Trigger asChild>
                        <button type="button" className="flex w-full items-center justify-between gap-2 px-3 py-2 text-xs font-medium text-ink-secondary transition-colors hover:text-ink">
                          <span>{t('campaign.canary.eventsToggle', { count: events.length })}</span>
                          <ChevronDown className={cn('h-3.5 w-3.5 transition-transform', eventsOpen && 'rotate-180')} />
                        </button>
                      </Collapsible.Trigger>
                      <Collapsible.Content className="max-h-56 divide-y divide-border overflow-y-auto border-t border-border">
                        {events.map(ev => {
                          const evKey = CANARY_EVENT_KEYS[ev.event_type];
                          const detail = summarizeEventMeta(ev);
                          return (
                            <div key={ev.id} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs">
                              <div className="flex min-w-0 flex-wrap items-center gap-2">
                                <Badge size="sm" tone={eventTone(ev.event_type)}>{evKey ? t(evKey) : ev.event_type}</Badge>
                                <span className="font-mono text-[11px] text-ink">{ev.target_email || ev.canary_target_id}</span>
                                {ev.ip && <span className="font-mono text-[11px] text-ink-muted">{ev.ip}</span>}
                                {detail && <span className="max-w-xs truncate font-mono text-[11px] text-ink-secondary" title={detail}>{detail}</span>}
                              </div>
                              <span className="font-mono text-[11px] text-ink-muted tnum">{formatDateTime(ev.created_at, true)}</span>
                            </div>
                          );
                        })}
                      </Collapsible.Content>
                    </Collapsible.Root>
                  )}
                </div>
              )}
            </>
          )}
        </CardContent>
      )}
    </Card>
  );
}
