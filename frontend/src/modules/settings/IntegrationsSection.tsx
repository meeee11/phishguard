import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Check, ChevronDown, KeyRound, Send, Trash2, Webhook } from 'lucide-react';
import { toast } from 'sonner';
import { checkMingw } from '@/api/builder';
import { WEBHOOK_EVENT_TYPES, type NotificationWebhooksResponse, type UpdateNotificationWebhooksRequest, type WebhookEventType } from '@/api/generated';
import { getAcmeSettings, getMingwSettings, getNotificationSettings, getNotificationWebhooks, testNotificationWebhook, updateAcmeSettings, updateMingwSettings, updateNotificationSettings, updateNotificationWebhooks } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, Field, PasswordInput, QueryBoundary, Skeleton, Switch } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { useAppMutation } from '@/lib/useAppMutation';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { useSaveShortcut } from '@/lib/useSaveShortcut';
import { useUnsavedTabGuard } from '@/lib/useUnsavedChangesGuard';
import { useSavedFeedback, useSyncedDraft } from './settingsHooks';
import { SaveActions, SettingsCard, SettingsChangeBar, TextField } from './settingsUi';

type WebhookChannelKey = 'feishu' | 'wecom' | 'dingtalk' | 'webhook';
interface ChannelDraft { enabled: boolean; url: string; secret: string; secretSet: boolean; clearSecret: boolean; events: WebhookEventType[]; }
type WebhooksDraft = Record<WebhookChannelKey, ChannelDraft>;

const ALL_EVENTS: ReadonlyArray<WebhookEventType> = [...WEBHOOK_EVENT_TYPES];
const DEFAULT_EVENTS: ReadonlyArray<WebhookEventType> = [
  'file_downloaded', 'credential_submitted', 'campaign_completed', 'campaign_auto_paused', 'form_submit_abuse',
];
const CRITICAL_EVENTS: ReadonlyArray<WebhookEventType> = [
  'file_downloaded', 'credential_submitted', 'campaign_auto_paused', 'form_submit_abuse',
];
const HIT_EVENTS: ReadonlyArray<WebhookEventType> = [
  'link_clicked', 'file_downloaded', 'credential_submitted',
];

const EVENT_GROUPS: ReadonlyArray<{
  labelKey: TranslationKey;
  items: ReadonlyArray<{ type: WebhookEventType; labelKey: TranslationKey; titleKey?: TranslationKey }>;
}> = [
  {
    labelKey: 'settings.int.eventsGroupBehavior',
    items: [
      { type: 'link_clicked', labelKey: 'settings.int.eventLinkClicked', titleKey: 'settings.int.eventLinkClickedHint' },
      { type: 'file_downloaded', labelKey: 'settings.int.eventFileDownloaded' },
      { type: 'credential_submitted', labelKey: 'settings.int.eventCredentialSubmitted' },
    ],
  },
  {
    labelKey: 'settings.int.eventsGroupSystem',
    items: [
      { type: 'campaign_completed', labelKey: 'settings.int.eventCampaignCompleted' },
      { type: 'campaign_auto_paused', labelKey: 'settings.int.eventCampaignAutoPaused' },
      { type: 'form_submit_abuse', labelKey: 'settings.int.eventFormSubmitAbuse' },
    ],
  },
];

const normalizeEvents = (raw?: ReadonlyArray<string>): WebhookEventType[] => {
  if (!raw) return [...DEFAULT_EVENTS];
  const set = new Set(raw);
  return ALL_EVENTS.filter(ev => set.has(ev));
};

const sameEvents = (a: ReadonlyArray<WebhookEventType>, b: ReadonlyArray<WebhookEventType>) =>
  a.length === b.length && a.every((v, i) => v === b[i]);

const makeEmptyChannel = (): ChannelDraft => ({
  enabled: false, url: '', secret: '', secretSet: false, clearSecret: false, events: [...DEFAULT_EVENTS],
});
const EMPTY_DRAFT: WebhooksDraft = {
  feishu: makeEmptyChannel(), wecom: makeEmptyChannel(), dingtalk: makeEmptyChannel(), webhook: makeEmptyChannel(),
};

const CHANNEL_META: ReadonlyArray<{ key: WebhookChannelKey; titleKey: TranslationKey; descKey: TranslationKey; urlPlaceholder: string; supportsSecret: boolean }> = [
  { key: 'feishu', titleKey: 'settings.int.channelFeishu', descKey: 'settings.int.channelFeishuDesc', urlPlaceholder: 'https://open.feishu.cn/open-apis/bot/v2/hook/...', supportsSecret: true },
  { key: 'wecom', titleKey: 'settings.int.channelWeCom', descKey: 'settings.int.channelWeComDesc', urlPlaceholder: 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...', supportsSecret: false },
  { key: 'dingtalk', titleKey: 'settings.int.channelDingTalk', descKey: 'settings.int.channelDingTalkDesc', urlPlaceholder: 'https://oapi.dingtalk.com/robot/send?access_token=...', supportsSecret: true },
  { key: 'webhook', titleKey: 'settings.int.channelWebhook', descKey: 'settings.int.channelWebhookDesc', urlPlaceholder: 'https://alerts.company.com/webhooks/phishguard', supportsSecret: true },
];

const hydrateDraft = (data: NotificationWebhooksResponse): WebhooksDraft => {
  const toCh = (v: NotificationWebhooksResponse[WebhookChannelKey]): ChannelDraft => ({
    enabled: Boolean(v?.enabled),
    url: v?.url ?? '',
    secret: '',
    secretSet: Boolean(v?.secret_set),
    clearSecret: false,
    events: normalizeEvents(v?.events && v.events.length > 0 ? v.events : undefined),
  });
  return { feishu: toCh(data.feishu), wecom: toCh(data.wecom), dingtalk: toCh(data.dingtalk), webhook: toCh(data.webhook) };
};

const buildUpdatePayload = (draft: WebhooksDraft): UpdateNotificationWebhooksRequest => {
  const pack = (c: ChannelDraft, sec: boolean) => ({
    enabled: c.enabled,
    url: c.url.trim(),
    secret: sec ? c.secret.trim() : '',
    clear_secret: sec ? c.clearSecret : false,
    events: normalizeEvents(c.events),
  });
  return { feishu: pack(draft.feishu, true), wecom: pack(draft.wecom, false), dingtalk: pack(draft.dingtalk, true), webhook: pack(draft.webhook, true) };
};

const webhooksSig = (d: WebhooksDraft) => JSON.stringify(buildUpdatePayload(d));
const channelChanged = (cur: ChannelDraft, prev: ChannelDraft | undefined) =>
  Boolean(prev && (
    cur.enabled !== prev.enabled
    || cur.url.trim() !== prev.url.trim()
    || cur.secret.trim() !== ''
    || cur.clearSecret !== prev.clearSecret
    || !sameEvents(cur.events, prev.events)
  ));

export function NotificationsWebhooksSection() {
  const { t } = useT();
  const notifSaved = useSavedFeedback();
  const webhooksSaved = useSavedFeedback();
  const notifQuery = useQuery({ queryKey: queryKeys.settings.notification, queryFn: getNotificationSettings });
  const webhooksQuery = useQuery({ queryKey: queryKeys.settings.webhooks, queryFn: getNotificationWebhooks });

  const [credOnceOverride, setCredOnceOverride] = useState<boolean | null>(null);
  const credOnce = credOnceOverride ?? notifQuery.data?.credential_alert_once ?? true;

  const webhooks = useSyncedDraft(webhooksQuery.data, hydrateDraft, webhooksSig);
  const draft = webhooks.draft ?? EMPTY_DRAFT;
  const [testingChannel, setTestingChannel] = useState<WebhookChannelKey | null>(null);
  const [expandedOverrides, setExpandedOverrides] = useState<Partial<Record<WebhookChannelKey, boolean>>>({});

  useUnsavedTabGuard(webhooks.dirty);

  const updateChannel = (key: WebhookChannelKey, patch: Partial<ChannelDraft>) =>
    webhooks.setDraft(prev => {
      const base = prev ?? EMPTY_DRAFT;
      return { ...base, [key]: { ...base[key], ...patch } };
    });

  const saveNotifMutation = useAppMutation({
    mutationFn: (v: boolean) => updateNotificationSettings(v),
    invalidate: [queryKeys.settings.notification], successToast: t('settings.int.notifSavedToast'),
    onSuccess: () => { setCredOnceOverride(null); notifSaved.markSaved(); },
    onError: () => setCredOnceOverride(null),
  });
  const saveWebhooksMutation = useAppMutation({
    mutationFn: () => updateNotificationWebhooks(buildUpdatePayload(draft)),
    invalidate: [queryKeys.settings.webhooks], successToast: t('settings.int.webhooksSavedToast'),
    onSuccess: res => { webhooks.syncFrom(res); webhooksSaved.markSaved(); },
  });
  const testChannelMutation = useAppMutation({
    mutationFn: (key: WebhookChannelKey) => {
      setTestingChannel(key);
      const item = draft[key], supportsSecret = key !== 'wecom', trimmedSecret = item.secret.trim();
      return testNotificationWebhook({ channel: key, url: item.url.trim(), secret: supportsSecret && trimmedSecret ? trimmedSecret : undefined, clear_secret: supportsSecret ? item.clearSecret : false });
    },
    onSuccess: res => { if (res.ok) toast.success(res.message || t('settings.int.webhookTestOk')); else toast.error(res.message || t('settings.int.webhookTestFail')); },
    onSettled: () => setTestingChannel(null),
  });

  const hasInvalidEvents = CHANNEL_META.some(m => draft[m.key].enabled && draft[m.key].events.length === 0);
  const canSaveWebhooks = Boolean(webhooks.dirty && !hasInvalidEvents && webhooksQuery.data && !webhooksQuery.isLoading && !webhooksQuery.isError);
  useSaveShortcut(canSaveWebhooks && !saveWebhooksMutation.isPending, () => saveWebhooksMutation.mutate(), { ignoreInDialog: true });

  const toggleChannelEvent = (key: WebhookChannelKey, ev: WebhookEventType) => {
    webhooks.setDraft(prev => {
      const base = prev ?? EMPTY_DRAFT;
      const cur = base[key].events;
      const next = cur.includes(ev)
        ? cur.filter(item => item !== ev)
        : ALL_EVENTS.filter(item => item === ev || cur.includes(item));
      return { ...base, [key]: { ...base[key], events: next } };
    });
  };

  const setChannelEvents = (key: WebhookChannelKey, events: ReadonlyArray<WebhookEventType>) =>
    updateChannel(key, { events: [...events] });

  const webhookChanges = useMemo(() => {
    if (!webhooks.dirty || !webhooks.savedDraft) return [];
    const list: string[] = [];
    for (const meta of CHANNEL_META) {
      const cur = draft[meta.key], prev = webhooks.savedDraft[meta.key];
      if (!channelChanged(cur, prev)) continue;
      const parts: string[] = [];
      if (cur.enabled !== prev.enabled) parts.push(`${prev.enabled ? t('settings.ux.on') : t('settings.ux.off')} → ${cur.enabled ? t('settings.ux.on') : t('settings.ux.off')}`);
      if (cur.url.trim() !== prev.url.trim()) parts.push(t('settings.ux.urlModified'));
      if (cur.secret.trim()) parts.push(t('settings.ux.secretModified'));
      else if (cur.clearSecret) parts.push(t('settings.ux.secretCleared'));
      if (!sameEvents(cur.events, prev.events)) parts.push(t('settings.ux.eventsModified', { count: cur.events.length }));
      list.push(`${t(meta.titleKey)}: ${parts.join(' · ')}`);
    }
    return list;
  }, [webhooks.dirty, webhooks.savedDraft, draft, t]);

  const enabledCount = CHANNEL_META.filter(m => draft[m.key].enabled && draft[m.key].url.trim()).length;

  return (
    <div className="space-y-6">
      <SettingsCard
        title={t('settings.int.alertNoiseTitle')} description={t('settings.int.alertNoiseDesc')}
        instant saving={saveNotifMutation.isPending} savedAt={notifSaved.savedAt} justSaved={notifSaved.justSaved}
        actions={
          <Switch
            checked={credOnce}
            disabled={notifQuery.isLoading || notifQuery.isError || saveNotifMutation.isPending}
            onCheckedChange={v => { setCredOnceOverride(v); saveNotifMutation.mutate(v); }}
            label={t('settings.int.alertOnceSwitch')}
          />
        }
      />

      <SettingsCard
        icon={<Webhook className="h-4 w-4 text-brand" />} title={t('settings.int.webhooksTitle')} description={t('settings.int.webhooksDesc')}
        dirty={webhooks.dirty} saving={saveWebhooksMutation.isPending} savedAt={webhooksSaved.savedAt} justSaved={webhooksSaved.justSaved}
        badges={<Badge tone={enabledCount > 0 ? 'success' : 'neutral'} size="sm">{t('settings.int.enabledCount', { count: enabledCount })}</Badge>}
        actions={
          <SaveActions
            dirty={webhooks.dirty}
            onDiscard={() => { webhooks.reset(); toast.info(t('settings.ux.discardDone')); }}
            disabled={!canSaveWebhooks}
            loading={saveWebhooksMutation.isPending}
            onSave={() => saveWebhooksMutation.mutate()}
          />
        }
        contentClassName="space-y-4"
      >
        <QueryBoundary
          inline
          isLoading={webhooksQuery.isLoading} isError={webhooksQuery.isError} error={webhooksQuery.error} onRetry={() => void webhooksQuery.refetch()}
          loadingFallback={<div className="grid gap-4 xl:grid-cols-2">{Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-32 w-full rounded-xl" />)}</div>}
        >
          <SettingsChangeBar dirty={webhooks.dirty} hasError={hasInvalidEvents} changes={webhookChanges} />
          <div className="grid gap-4 xl:grid-cols-2">
            {CHANNEL_META.map(meta => {
              const ch = draft[meta.key];
              const isModified = channelChanged(ch, webhooks.savedDraft?.[meta.key]);
              const isTesting = testChannelMutation.isPending && testingChannel === meta.key;
              const hasUrl = Boolean(ch.url.trim());
              const isActive = ch.enabled && hasUrl;
              const isOpen = expandedOverrides[meta.key] ?? (ch.enabled || isModified || hasUrl);
              const eventsMissing = ch.enabled && ch.events.length === 0;
              const allEventsSelected = ch.events.length === ALL_EVENTS.length;
              const eventSummaryText = allEventsSelected
                ? t('settings.int.eventsAllBadge')
                : t('settings.int.eventsCountBadge', { count: ch.events.length, total: ALL_EVENTS.length });
              return (
                <div
                  key={meta.key}
                  className={cn(
                    'flex flex-col justify-between rounded-xl border p-4 transition-colors',
                    eventsMissing ? 'border-danger/70 bg-danger-soft/10 shadow-xs'
                      : isModified ? 'border-warning-border/80 bg-warning-soft/15 shadow-xs'
                        : ch.enabled ? 'border-brand-border/65 bg-surface shadow-xs'
                          : 'border-border bg-surface-muted/25',
                  )}
                >
                  <div className="space-y-3">
                    <div className="flex items-start justify-between gap-3">
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="text-sm font-semibold text-ink">{t(meta.titleKey)}</span>
                          {!isOpen && <Badge tone={hasUrl ? 'info' : 'neutral'} size="sm">{hasUrl ? t('settings.ux.configured') : t('settings.ux.notConfigured')}</Badge>}
                          {(hasUrl || ch.enabled) && <Badge tone={eventsMissing ? 'danger' : 'neutral'} size="sm">{eventSummaryText}</Badge>}
                          {isModified && <Badge tone="warning" size="sm">{t('settings.ux.modifiedTag')}</Badge>}
                          {meta.supportsSecret && ch.secretSet && !ch.clearSecret && <Badge tone="success" size="sm"><KeyRound className="h-3 w-3" />{t('settings.int.secretConfigured')}</Badge>}
                          {meta.supportsSecret && ch.clearSecret && <Badge tone="warning" size="sm">{t('settings.int.clearSecretPending')}</Badge>}
                        </div>
                        <p className="mt-1 text-xs leading-relaxed text-ink-muted">{t(meta.descKey)}</p>
                      </div>
                      <div className="flex shrink-0 items-center gap-2 pt-0.5">
                        <Switch
                          checked={ch.enabled}
                          onCheckedChange={enabled => {
                            updateChannel(meta.key, { enabled });
                            if (enabled) setExpandedOverrides(prev => ({ ...prev, [meta.key]: true }));
                          }}
                          aria-label={`${t(meta.titleKey)} ${t('settings.int.channelEnabled')}`}
                        />
                        <Button
                          type="button" size="xs" variant="ghost"
                          aria-expanded={isOpen}
                          onClick={() => setExpandedOverrides(prev => ({ ...prev, [meta.key]: !isOpen }))}
                        >
                          <span>{isOpen ? t('settings.ux.collapseConfig') : t('settings.ux.expandConfig')}</span>
                          <ChevronDown className={cn('h-3.5 w-3.5 transition-transform duration-150 motion-reduce:transition-none', isOpen && 'rotate-180')} aria-hidden />
                        </Button>
                      </div>
                    </div>

                    {isOpen && (
                      <div className="space-y-3 border-t border-border/60 pt-3">
                        <TextField label={t('settings.int.webhookUrl')} value={ch.url} onChange={url => updateChannel(meta.key, { url })} placeholder={meta.urlPlaceholder} className="font-mono text-xs" />
                        {meta.supportsSecret && (
                          <Field label={t('settings.int.signingSecret')}>
                            <div className="flex items-center gap-2">
                              <PasswordInput
                                value={ch.secret}
                                autoComplete="new-password"
                                wrapperClassName="min-w-0 flex-1"
                                className="font-mono text-xs"
                                onChange={e => updateChannel(meta.key, { secret: e.target.value, clearSecret: e.target.value.trim() ? false : ch.clearSecret })}
                                placeholder={ch.secretSet && !ch.clearSecret ? t('settings.int.secretKeepPlaceholder') : t('settings.int.signingSecretPlaceholder')}
                              />
                              {ch.secretSet && (
                                <Button type="button" size="xs" variant={ch.clearSecret ? 'danger' : 'ghost'} title={t('settings.int.clearSecret')} onClick={() => updateChannel(meta.key, { clearSecret: !ch.clearSecret, secret: !ch.clearSecret ? '' : ch.secret })}>
                                  <Trash2 className="h-3.5 w-3.5" />
                                </Button>
                              )}
                            </div>
                          </Field>
                        )}
                        <div className="space-y-2 rounded-lg border border-border/70 bg-surface-muted/20 p-2.5">
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <span className="text-xs font-medium text-ink">
                              {t('settings.int.eventsLabel')}
                              <span className="ml-1.5 font-mono text-[11px] font-normal text-ink-muted tnum">
                                ({ch.events.length}/{ALL_EVENTS.length})
                              </span>
                            </span>
                            <div className="flex flex-wrap items-center gap-1">
                              {([
                                ['all', 'common.all', ALL_EVENTS],
                                ['critical', 'settings.int.eventsPresetCritical', CRITICAL_EVENTS],
                                ['hits', 'settings.int.eventsPresetHits', HIT_EVENTS],
                              ] as const).map(([presetId, presetLabelKey, presetEvents]) => {
                                const isPresetActive = sameEvents(ch.events, presetEvents);
                                return (
                                  <button
                                    key={presetId}
                                    type="button"
                                    onClick={() => setChannelEvents(meta.key, presetEvents)}
                                    className={cn(
                                      'rounded-md px-2 py-0.5 text-[11px] transition-colors',
                                      isPresetActive
                                        ? 'bg-brand-soft font-medium text-brand-ink'
                                        : 'text-ink-muted hover:bg-surface-hover hover:text-ink',
                                    )}
                                  >
                                    {t(presetLabelKey)}
                                  </button>
                                );
                              })}
                            </div>
                          </div>

                          <div className="space-y-1.5">
                            {EVENT_GROUPS.map(group => (
                              <div key={group.labelKey} className="flex flex-wrap items-center gap-1.5">
                                <span className="w-16 shrink-0 text-[11px] text-ink-muted">{t(group.labelKey)}</span>
                                <div className="flex flex-1 flex-wrap items-center gap-1.5">
                                  {group.items.map(item => {
                                    const selected = ch.events.includes(item.type);
                                    return (
                                      <button
                                        key={item.type}
                                        type="button"
                                        role="checkbox"
                                        aria-checked={selected}
                                        title={item.titleKey ? t(item.titleKey) : undefined}
                                        onClick={() => toggleChannelEvent(meta.key, item.type)}
                                        className={cn(
                                          'inline-flex items-center gap-1 rounded-md border px-2 py-1 text-[11px] leading-none transition-colors',
                                          selected
                                            ? 'border-brand-border bg-brand-soft/65 font-medium text-brand-ink'
                                            : 'border-border bg-surface text-ink-muted hover:border-border-strong hover:text-ink',
                                        )}
                                      >
                                        <span
                                          className={cn(
                                            'flex h-3 w-3 items-center justify-center rounded-[3px] border',
                                            selected ? 'border-brand bg-brand text-white' : 'border-border-strong bg-surface',
                                          )}
                                          aria-hidden
                                        >
                                          {selected && <Check className="h-2.5 w-2.5 stroke-[3]" />}
                                        </span>
                                        <span>{t(item.labelKey)}</span>
                                      </button>
                                    );
                                  })}
                                </div>
                              </div>
                            ))}
                          </div>

                          {eventsMissing && (
                            <p className="text-[11px] font-medium text-danger" role="alert">
                              {t('settings.int.eventsRequiredHint')}
                            </p>
                          )}
                        </div>
                      </div>
                    )}
                  </div>

                  <div className="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-border/70 pt-3">
                    <span className="inline-flex min-w-0 items-center gap-1.5 text-[11px] text-ink-muted">
                      <span className={cn('h-1.5 w-1.5 shrink-0 rounded-full', isActive ? 'bg-success' : ch.enabled ? 'bg-warning' : 'bg-ink-muted/40')} aria-hidden />
                      <span className="truncate">
                        {isActive ? t('settings.int.channelActive') : ch.enabled ? t('settings.ux.channelMissingUrl') : t('settings.int.channelInactive')}
                      </span>
                    </span>
                    <Button size="xs" variant="secondary" disabled={!hasUrl} loading={isTesting} onClick={() => testChannelMutation.mutate(meta.key)}>
                      <Send className="h-3 w-3" />{t('settings.int.sendTest')}
                    </Button>
                  </div>
                </div>
              );
            })}
          </div>
        </QueryBoundary>
      </SettingsCard>
    </div>
  );
}

interface AcmeDraft { enabled: boolean; email: string; }
const toAcmeDraft = (d: { enabled: boolean; email?: string }): AcmeDraft => ({ enabled: d.enabled, email: d.email ?? '' });
const acmeSig = (d: AcmeDraft) => JSON.stringify({ enabled: d.enabled, email: d.email.trim() });

function AcmeCard({
  onDirtyChange,
  onSaveActionChange,
}: {
  onDirtyChange?: (dirty: boolean) => void;
  onSaveActionChange?: (action: (() => void) | null) => void;
}) {
  const { t } = useT();
  const savedFeedback = useSavedFeedback();
  const acmeQuery = useQuery({ queryKey: queryKeys.settings.acme, queryFn: getAcmeSettings });
  const acme = useSyncedDraft(acmeQuery.data, toAcmeDraft, acmeSig);
  const acmeErrs = useFieldErrors<'email'>();
  const enabled = acme.draft?.enabled ?? false;
  const email = acme.draft?.email ?? '';

  useEffect(() => {
    onDirtyChange?.(acme.dirty);
    return () => onDirtyChange?.(false);
  }, [acme.dirty, onDirtyChange]);

  const saveMutation = useAppMutation({
    mutationFn: () => updateAcmeSettings({ enabled, email: email.trim() }),
    invalidate: [queryKeys.settings.acme], fieldErrors: acmeErrs, successToast: t('settings.int.acmeSavedToast'),
    onSuccess: saved => { acme.syncFrom(saved); savedFeedback.markSaved(); },
  });

  const canSave = Boolean(acme.dirty && acmeQuery.data && !acmeQuery.isLoading && !acmeQuery.isError);
  const saveMutateRef = useRef(saveMutation.mutate);
  useEffect(() => { saveMutateRef.current = saveMutation.mutate; });
  useEffect(() => {
    const active = canSave && !saveMutation.isPending;
    onSaveActionChange?.(active ? () => saveMutateRef.current() : null);
    return () => onSaveActionChange?.(null);
  }, [canSave, saveMutation.isPending, onSaveActionChange]);

  const changes = useMemo(() => {
    if (!acme.dirty || !acme.draft || !acme.savedDraft) return [];
    const list: string[] = [];
    if (acme.draft.enabled !== acme.savedDraft.enabled) {
      list.push(`${t('settings.int.acmeSwitch')}: ${acme.savedDraft.enabled ? t('settings.ux.on') : t('settings.ux.off')} → ${acme.draft.enabled ? t('settings.ux.on') : t('settings.ux.off')}`);
    }
    if (acme.draft.email.trim() !== acme.savedDraft.email.trim()) {
      list.push(`${t('settings.int.acmeEmail')}: ${acme.savedDraft.email.trim() || '—'} → ${acme.draft.email.trim() || '—'}`);
    }
    return list;
  }, [acme.dirty, acme.draft, acme.savedDraft, t]);

  return (
    <SettingsCard
      title={t('settings.int.acmeTitle')} description={t('settings.int.acmeDesc')} contentClassName="space-y-4"
      dirty={acme.dirty} saving={saveMutation.isPending} savedAt={savedFeedback.savedAt} justSaved={savedFeedback.justSaved}
      badges={acmeQuery.data ? <Badge size="sm" tone={acmeQuery.data.enabled ? 'success' : 'neutral'} dot>{acmeQuery.data.enabled ? t('settings.ux.on') : t('settings.ux.off')}</Badge> : undefined}
      actions={
        <SaveActions
          dirty={acme.dirty}
          onDiscard={() => { acme.reset(); acmeErrs.clearAll(); toast.info(t('settings.ux.discardDone')); }}
          disabled={!canSave}
          loading={saveMutation.isPending}
          saveLabel={t('settings.sec.saveConfig')}
          onSave={() => saveMutation.mutate()}
        />
      }
    >
      <QueryBoundary inline isLoading={acmeQuery.isLoading} isError={acmeQuery.isError} error={acmeQuery.error} onRetry={() => void acmeQuery.refetch()}>
        <SettingsChangeBar dirty={acme.dirty} changes={changes} />
        <Switch checked={enabled} onCheckedChange={v => acme.setDraft(prev => ({ enabled: v, email: prev?.email ?? '' }))} label={t('settings.int.acmeSwitch')} />
        <div className={cn(!enabled && !email.trim() && 'opacity-70')}>
          <TextField
            label={t('settings.int.acmeEmail')} hint={t('settings.int.acmeEmailHint')} error={acmeErrs.errors.email}
            type="email" value={email}
            onChange={v => { acme.setDraft(prev => ({ enabled: prev?.enabled ?? false, email: v })); acmeErrs.clearField('email'); }}
            placeholder="ops@company.com" className="font-mono text-xs"
          />
        </div>
      </QueryBoundary>
    </SettingsCard>
  );
}

interface MingwDraft { x64: string; x86: string; }
const toMingwDraft = (d: { x64?: string; x86?: string }): MingwDraft => ({ x64: d.x64 ?? '', x86: d.x86 ?? '' });
const mingwSig = (d: MingwDraft) => JSON.stringify({ x64: d.x64.trim(), x86: d.x86.trim() });

function MingwCard({
  onDirtyChange,
  onSaveActionChange,
}: {
  onDirtyChange?: (dirty: boolean) => void;
  onSaveActionChange?: (action: (() => void) | null) => void;
}) {
  const { t } = useT();
  const savedFeedback = useSavedFeedback();
  const mingwQuery = useQuery({ queryKey: queryKeys.settings.mingw, queryFn: getMingwSettings });
  const mingwCheckQuery = useQuery({ queryKey: queryKeys.builder.mingw, queryFn: checkMingw, staleTime: 60_000, retry: 0 });
  const mingw = useSyncedDraft(mingwQuery.data, toMingwDraft, mingwSig);
  const mingwErrs = useFieldErrors<'x64' | 'x86'>();
  const x64 = mingw.draft?.x64 ?? '';
  const x86 = mingw.draft?.x86 ?? '';

  useEffect(() => {
    onDirtyChange?.(mingw.dirty);
    return () => onDirtyChange?.(false);
  }, [mingw.dirty, onDirtyChange]);

  const saveMutation = useAppMutation({
    mutationFn: () => updateMingwSettings({ x64: x64.trim(), x86: x86.trim() }),
    invalidate: [queryKeys.settings.mingw, queryKeys.builder.mingw], fieldErrors: mingwErrs, successToast: t('settings.int.mingwSavedToast'),
    onSuccess: saved => { mingw.syncFrom(saved); savedFeedback.markSaved(); },
  });

  const canSave = Boolean(mingw.dirty && mingwQuery.data && !mingwQuery.isLoading && !mingwQuery.isError);
  const saveMutateRef = useRef(saveMutation.mutate);
  useEffect(() => { saveMutateRef.current = saveMutation.mutate; });
  useEffect(() => {
    const active = canSave && !saveMutation.isPending;
    onSaveActionChange?.(active ? () => saveMutateRef.current() : null);
    return () => onSaveActionChange?.(null);
  }, [canSave, saveMutation.isPending, onSaveActionChange]);

  const changes = useMemo(() => {
    if (!mingw.dirty || !mingw.draft || !mingw.savedDraft) return [];
    const list: string[] = [];
    if (mingw.draft.x64.trim() !== mingw.savedDraft.x64.trim()) list.push(`${t('settings.int.mingw64')}: ${t('settings.ux.pathsModified')}`);
    if (mingw.draft.x86.trim() !== mingw.savedDraft.x86.trim()) list.push(`${t('settings.int.mingw32')}: ${t('settings.ux.pathsModified')}`);
    return list;
  }, [mingw.dirty, mingw.draft, mingw.savedDraft, t]);

  return (
    <SettingsCard
      title={t('settings.int.mingwTitle')} description={t('settings.int.mingwDesc')} contentClassName="space-y-4"
      dirty={mingw.dirty} saving={saveMutation.isPending} savedAt={savedFeedback.savedAt} justSaved={savedFeedback.justSaved}
      badges={mingwCheckQuery.isLoading ? <Badge size="sm" tone="neutral">{t('exetools.mingwChecking')}</Badge> : mingwCheckQuery.data?.ok ? <Badge size="sm" tone="success" dot title={mingwCheckQuery.data.compiler ?? ''}>{t('exetools.mingwReady')}</Badge> : <Badge size="sm" tone="danger" dot>{t('exetools.mingwNone')}</Badge>}
      actions={
        <SaveActions
          dirty={mingw.dirty}
          onDiscard={() => { mingw.reset(); mingwErrs.clearAll(); toast.info(t('settings.ux.discardDone')); }}
          disabled={!canSave}
          loading={saveMutation.isPending}
          saveLabel={t('settings.int.savePaths')}
          onSave={() => saveMutation.mutate()}
        />
      }
    >
      {mingwCheckQuery.data?.ok && mingwCheckQuery.data.compiler && (
        <div className="rounded-lg border border-success-border/60 bg-success-soft/35 px-3 py-2 font-mono text-xs text-success-ink">{mingwCheckQuery.data.compiler}</div>
      )}
      <QueryBoundary inline isLoading={mingwQuery.isLoading} isError={mingwQuery.isError} error={mingwQuery.error} onRetry={() => void mingwQuery.refetch()} loadingFallback={<Skeleton className="h-28 w-full" />}>
        <SettingsChangeBar dirty={mingw.dirty} changes={changes} />
        <div className="grid gap-4 md:grid-cols-2">
          <TextField label={t('settings.int.mingw64')} error={mingwErrs.errors.x64} value={x64} onChange={v => { mingw.setDraft(prev => ({ x64: v, x86: prev?.x86 ?? '' })); mingwErrs.clearField('x64'); }} placeholder={t('settings.int.autoDetectPlaceholder')} className="font-mono text-xs" />
          <TextField label={t('settings.int.mingw32')} error={mingwErrs.errors.x86} value={x86} onChange={v => { mingw.setDraft(prev => ({ x64: prev?.x64 ?? '', x86: v })); mingwErrs.clearField('x86'); }} placeholder={t('settings.int.autoDetectPlaceholder')} className="font-mono text-xs" />
        </div>
      </QueryBoundary>
    </SettingsCard>
  );
}

export function ToolchainSection() {
  const [acmeDirty, setAcmeDirty] = useState(false);
  const [mingwDirty, setMingwDirty] = useState(false);
  const acmeSaveRef = useRef<(() => void) | null>(null);
  const mingwSaveRef = useRef<(() => void) | null>(null);
  const [acmeSaveable, setAcmeSaveable] = useState(false);
  const [mingwSaveable, setMingwSaveable] = useState(false);
  const onAcmeSaveAction = useCallback((fn: (() => void) | null) => { acmeSaveRef.current = fn; setAcmeSaveable(Boolean(fn)); }, []);
  const onMingwSaveAction = useCallback((fn: (() => void) | null) => { mingwSaveRef.current = fn; setMingwSaveable(Boolean(fn)); }, []);
  useUnsavedTabGuard(acmeDirty || mingwDirty);
  useSaveShortcut(acmeSaveable || mingwSaveable, () => {
    acmeSaveRef.current?.();
    mingwSaveRef.current?.();
  }, { ignoreInDialog: true });
  return (
    <div className="grid items-start gap-6 xl:grid-cols-2">
      <AcmeCard onDirtyChange={setAcmeDirty} onSaveActionChange={onAcmeSaveAction} />
      <MingwCard onDirtyChange={setMingwDirty} onSaveActionChange={onMingwSaveAction} />
    </div>
  );
}
