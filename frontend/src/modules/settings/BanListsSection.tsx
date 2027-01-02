import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { MailX, Plus, ShieldBan, Unlock } from 'lucide-react';
import {
  addAccessGuardBan, addBannedEmail, getAccessGuard, listBannedEmails, removeAccessGuardBan,
  removeBannedEmail, unbanAccessGuard, type BannedEmailSourceFilter,
} from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import {
  Badge, Button, EmptyState, Field, Pagination, QueryBoundary, SearchInput, Segmented, Select, Skeleton,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { formatDateTime, formatNumber } from '@/lib/format';
import { useLiveInvalidation } from '@/lib/sse';
import { useAppMutation } from '@/lib/useAppMutation';
import { useConfirmAction } from '@/lib/useConfirmAction';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { SettingsCard, SettingsSummaryStrip, TextField } from './settingsUi';

type IpBanSourceFilter = '' | 'auto' | 'manual';

interface UnifiedIpBanRow {
  id: string;
  target: string;
  source: 'auto' | 'manual';
  reason: string;
  hits?: number;
  at?: string;
  until?: string;
  permanent?: boolean;
  rule?: string;
}

const RULE_LABEL_KEY: Record<string, TranslationKey> = {
  'form_submit.ip': 'settings.sec.ruleLabelFormIp',
  'form_submit.target': 'settings.sec.ruleLabelFormTarget',
  'c2.ip': 'settings.sec.ruleLabelC2Ip',
  'c2.payload': 'settings.sec.ruleLabelC2Payload',
  'anon_visit_log.ip': 'settings.sec.ruleLabelAnonIp',
};

const DURATION_OPTIONS: ReadonlyArray<{ value: string; hours: number; permanent: boolean; labelKey: TranslationKey }> = [
  { value: '1', hours: 1, permanent: false, labelKey: 'settings.sec.banDuration1h' },
  { value: '24', hours: 24, permanent: false, labelKey: 'settings.sec.banDuration24h' },
  { value: '168', hours: 168, permanent: false, labelKey: 'settings.sec.banDuration7d' },
  { value: '720', hours: 720, permanent: false, labelKey: 'settings.sec.banDuration30d' },
  { value: 'permanent', hours: 0, permanent: true, labelKey: 'settings.sec.banDurationPermanent' },
];

export function BanListsSection() {
  const { t } = useT();
  const qc = useQueryClient();
  const askConfirm = useConfirmAction();

  // Live updates when auto-bans trigger or manual/email bans change
  useLiveInvalidation({
    topics: ['security'],
    debounceMs: 600,
    pollIntervalMs: 60_000,
    refresh: () => {
      void qc.invalidateQueries({ queryKey: queryKeys.settings.accessGuard });
      void qc.invalidateQueries({ queryKey: queryKeys.settings.bannedEmailsAll });
    },
  });

  // ── IP Bans state ──
  const guardQuery = useQuery({ queryKey: queryKeys.settings.accessGuard, queryFn: getAccessGuard });
  const [ipInput, setIpInput] = useState('');
  const [ipDuration, setIpDuration] = useState('24');
  const [ipReason, setIpReason] = useState('');
  const [ipSearch, setIpSearch] = useState('');
  const [ipSourceFilter, setIpSourceFilter] = useState<IpBanSourceFilter>('');
  const ipErrs = useFieldErrors<'ip' | 'note'>();

  const guardKey = [queryKeys.settings.accessGuard];
  const addIpBanMutation = useAppMutation({
    mutationFn: () => {
      const opt = DURATION_OPTIONS.find(o => o.value === ipDuration) ?? DURATION_OPTIONS[1]!;
      return addAccessGuardBan(ipInput.trim(), ipReason.trim(), opt.hours, opt.permanent);
    },
    invalidate: guardKey,
    fieldErrors: ipErrs,
    successToast: t('settings.sec.banAddedToast'),
    onSuccess: () => { setIpInput(''); setIpReason(''); },
  });
  const removeManualIpMutation = useAppMutation({
    mutationFn: (ip: string) => removeAccessGuardBan(ip),
    invalidate: guardKey,
    successToast: t('settings.sec.banRemovedToast'),
  });
  const releaseAutoIpMutation = useAppMutation({
    mutationFn: (ev: { rule: string; key: string }) => unbanAccessGuard(ev.rule, ev.key),
    invalidate: guardKey,
    successToast: t('settings.sec.unbannedToast'),
  });

  // ── Email Bans state ──
  const [emailInput, setEmailInput] = useState('');
  const [emailReason, setEmailReason] = useState('');
  const [emailPage, setEmailPage] = useState(1);
  const [emailSearch, setEmailSearch] = useState('');
  const debouncedEmailSearch = useDebouncedValue(emailSearch, 250);
  const [emailSourceFilter, setEmailSourceFilter] = useState<BannedEmailSourceFilter>('');
  const emailErrs = useFieldErrors<'email' | 'reason'>();

  const bannedEmailsQuery = useQuery({
    queryKey: queryKeys.settings.bannedEmails(emailPage, debouncedEmailSearch, emailSourceFilter),
    queryFn: () => listBannedEmails(emailPage, 10, debouncedEmailSearch, emailSourceFilter),
    placeholderData: prev => prev,
  });

  const addEmailBanMutation = useAppMutation({
    mutationFn: () => addBannedEmail(emailInput.trim(), emailReason.trim()),
    invalidate: [queryKeys.settings.bannedEmailsAll, queryKeys.settings.accessGuard],
    fieldErrors: emailErrs,
    successToast: t('settings.sec.banEmailAddedToast'),
    onSuccess: () => { setEmailInput(''); setEmailReason(''); setEmailPage(1); },
  });
  const removeEmailBanMutation = useAppMutation({
    mutationFn: (addr: string) => removeBannedEmail(addr),
    invalidate: [queryKeys.settings.bannedEmailsAll, queryKeys.settings.accessGuard],
    successToast: t('settings.sec.banEmailRemovedToast'),
  });

  // ── Derived unified IP ban rows ──
  const { allIpRows, autoIpCount, manualIpCount } = useMemo(() => {
    const manualList = guardQuery.data?.manual_bans ?? [];
    const events = guardQuery.data?.events ?? [];
    const seenAuto = new Set<string>();
    const autoRows: UnifiedIpBanRow[] = [];

    for (const ev of events) {
      if (!ev.active || ev.released || ev.manual) continue;
      const dedupeKey = `${ev.rule}:${ev.key}`;
      if (seenAuto.has(dedupeKey)) continue;
      seenAuto.add(dedupeKey);
      const ruleKey = RULE_LABEL_KEY[ev.rule];
      const ruleLabel = ruleKey ? t(ruleKey) : ev.rule;
      autoRows.push({
        id: `auto:${ev.id}`,
        target: ev.key,
        source: 'auto',
        reason: `${ruleLabel} · ${t('settings.sec.hitCount', { count: ev.hits })}`,
        hits: ev.hits,
        at: ev.at,
        until: ev.until,
        rule: ev.rule,
      });
    }

    const manualRows: UnifiedIpBanRow[] = manualList.map(b => ({
      id: `manual:${b.ip}`,
      target: b.ip,
      source: 'manual',
      reason: b.note?.trim() || t('settings.sec.banManualDefaultReason'),
      at: b.created_at,
      until: b.until,
      permanent: b.permanent || !b.until,
    }));

    return {
      allIpRows: [...autoRows, ...manualRows],
      autoIpCount: autoRows.length,
      manualIpCount: manualRows.length,
    };
  }, [guardQuery.data, t]);

  const filteredIpRows = useMemo(() => {
    const q = ipSearch.trim().toLowerCase();
    return allIpRows.filter(row => {
      if (ipSourceFilter && row.source !== ipSourceFilter) return false;
      if (!q) return true;
      return row.target.toLowerCase().includes(q) || row.reason.toLowerCase().includes(q);
    });
  }, [allIpRows, ipSearch, ipSourceFilter]);

  const emailRows = bannedEmailsQuery.data?.data ?? [];
  const emailTotal = bannedEmailsQuery.data?.total ?? 0;
  const emailCounts = bannedEmailsQuery.data?.counts ?? { total: 0, auto: 0, manual: 0 };

  const stats = guardQuery.data?.stats ?? {};
  const formDrops = stats['form_submit'] ?? 0;
  const c2Drops = stats['c2_callback'] ?? 0;
  const anonDrops = stats['anon_visit_log'] ?? 0;
  const emailDrops = bannedEmailsQuery.data?.dropped ?? stats['email_block'] ?? 0;
  const totalDrops = formDrops + c2Drops + anonDrops + emailDrops;

  const sourceOptions = useMemo(() => [
    { value: '' as const, label: t('common.all') },
    { value: 'auto' as const, label: t('settings.sec.sourceAuto') },
    { value: 'manual' as const, label: t('settings.sec.sourceManual') },
  ], [t]);

  const durationSelectOptions = useMemo(
    () => DURATION_OPTIONS.map(o => ({ value: o.value, label: t(o.labelKey) })),
    [t],
  );

  const submitIpBan = () => {
    if (!ipInput.trim() || addIpBanMutation.isPending) return;
    addIpBanMutation.mutate();
  };

  const submitEmailBan = () => {
    if (!emailInput.trim() || addEmailBanMutation.isPending) return;
    addEmailBanMutation.mutate();
  };

  return (
    <div className="space-y-6">
      <SettingsSummaryStrip
        items={[
          {
            label: t('settings.sec.banIpTitle'),
            value: formatNumber(allIpRows.length),
            sub: t('settings.ux.banSummaryIpSub', { auto: autoIpCount, manual: manualIpCount }),
            tone: allIpRows.length > 0 ? 'warning' : 'neutral',
          },
          {
            label: t('settings.sec.banEmailTitle'),
            value: formatNumber(emailCounts.total),
            sub: t('settings.ux.banSummaryIpSub', { auto: emailCounts.auto, manual: emailCounts.manual }),
            tone: emailCounts.total > 0 ? 'brand' : 'neutral',
          },
          {
            label: t('settings.ux.banSummaryHits'),
            value: formatNumber(totalDrops),
            sub: t('settings.ux.banSummaryHitsSub', {
              form: formatNumber(formDrops),
              c2: formatNumber(c2Drops),
              email: formatNumber(emailDrops),
            }),
            tone: totalDrops > 0 ? 'info' : 'neutral',
          },
        ]}
      />

      {/* ── Card 1: Banned IPs ── */}
      <SettingsCard
        title={t('settings.sec.banIpTitle')}
        description={t('settings.sec.banIpDesc')}
        badges={allIpRows.length > 0 ? <Badge size="sm" tone="neutral">{allIpRows.length}</Badge> : undefined}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <SearchInput
              value={ipSearch}
              onChange={setIpSearch}
              placeholder={t('settings.sec.banIpSearch')}
              className="w-full sm:w-48"
            />
            <Segmented<IpBanSourceFilter>
              size="sm"
              value={ipSourceFilter}
              onChange={setIpSourceFilter}
              options={sourceOptions}
              ariaLabel={t('settings.sec.banIpTitle')}
            />
          </div>
        }
        contentClassName="space-y-4"
      >
        <div className="rounded-xl border border-border bg-surface-muted/25 p-3.5">
          <div className="flex flex-wrap items-start gap-2.5">
            <TextField
              label={t('settings.sec.ipCidrLabel')}
              fieldClassName="w-full sm:w-52"
              error={ipErrs.errors.ip}
              value={ipInput}
              onChange={v => { setIpInput(v); ipErrs.clearField('ip'); }}
              onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); submitIpBan(); } }}
              placeholder={t('settings.sec.banIpPlaceholder')}
              className="font-mono text-xs"
            />
            <Field label={t('settings.sec.banDurationLabel')} className="w-36">
              <Select
                size="md"
                value={ipDuration}
                onValueChange={setIpDuration}
                options={durationSelectOptions}
                ariaLabel={t('settings.sec.banDurationLabel')}
              />
            </Field>
            <TextField
              label={t('settings.sec.banReasonLabel')}
              fieldClassName="min-w-44 flex-1"
              error={ipErrs.errors.note}
              value={ipReason}
              onChange={v => { setIpReason(v); ipErrs.clearField('note'); }}
              onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); submitIpBan(); } }}
              placeholder={t('settings.sec.banIpReasonPlaceholder')}
            />
            <Button
              size="md"
              variant="secondary"
              className="sm:mt-[22px]"
              disabled={!ipInput.trim()}
              loading={addIpBanMutation.isPending}
              onClick={submitIpBan}
            >
              <Plus className="h-3.5 w-3.5" />{t('settings.sec.addBan')}
            </Button>
          </div>
        </div>

        <QueryBoundary
          inline
          isLoading={guardQuery.isLoading}
          isError={guardQuery.isError}
          error={guardQuery.error}
          onRetry={() => void guardQuery.refetch()}
          loadingFallback={<Skeleton className="h-24 w-full rounded-lg" />}
        >
          {filteredIpRows.length === 0 ? (
            <EmptyState
              icon={<ShieldBan className="h-4 w-4" />}
              title={allIpRows.length === 0 ? t('settings.sec.banIpEmpty') : t('settings.sec.banIpNoMatch')}
              className="py-6"
            />
          ) : (
            <div className="divide-y divide-border rounded-lg border border-border">
              {filteredIpRows.map(row => (
                <div key={row.id} className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-xs">
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <span className="font-mono font-medium text-ink">{row.target}</span>
                    <Badge size="sm" tone={row.source === 'auto' ? 'warning' : 'brand'}>
                      {row.source === 'auto' ? t('settings.sec.sourceAuto') : t('settings.sec.sourceManual')}
                    </Badge>
                    <span className="truncate text-ink-muted" title={row.reason}>{row.reason}</span>
                  </div>
                  <div className="flex shrink-0 items-center gap-2">
                    {row.permanent ? (
                      <Badge size="sm" tone="neutral">{t('settings.sec.banPermanentTag')}</Badge>
                    ) : row.until ? (
                      <Badge size="sm" tone="neutral" title={formatDateTime(row.until, true)}>
                        {t('settings.sec.expiresUntil', { time: formatDateTime(row.until) })}
                      </Badge>
                    ) : null}
                    <Button
                      size="xs"
                      variant="ghost"
                      onClick={() => askConfirm(
                        {
                          title: t('settings.sec.unbanConfirmTitle'),
                          description: t('settings.sec.unbanConfirmDesc', { target: row.target }),
                          confirmLabel: t('settings.sec.unban'),
                        },
                        () => {
                          if (row.source === 'auto' && row.rule) {
                            releaseAutoIpMutation.mutate({ rule: row.rule, key: row.target });
                          } else {
                            removeManualIpMutation.mutate(row.target);
                          }
                        },
                      )}
                    >
                      <Unlock className="h-3 w-3" />{t('settings.sec.unban')}
                    </Button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </QueryBoundary>
      </SettingsCard>

      {/* ── Card 2: Banned Emails ── */}
      <SettingsCard
        title={t('settings.sec.banEmailTitle')}
        description={t('settings.sec.banEmailDesc')}
        badges={emailCounts.total > 0 ? <Badge size="sm" tone="neutral">{emailCounts.total}</Badge> : undefined}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <SearchInput
              value={emailSearch}
              onChange={v => { setEmailSearch(v); setEmailPage(1); }}
              placeholder={t('settings.sec.banEmailSearch')}
              className="w-full sm:w-48"
            />
            <Segmented<BannedEmailSourceFilter>
              size="sm"
              value={emailSourceFilter}
              onChange={v => { setEmailSourceFilter(v); setEmailPage(1); }}
              options={sourceOptions}
              ariaLabel={t('settings.sec.banEmailTitle')}
            />
          </div>
        }
        contentClassName="space-y-4"
      >
        <div className="rounded-xl border border-border bg-surface-muted/25 p-3.5">
          <div className="flex flex-wrap items-start gap-2.5">
            <TextField
              label={t('settings.sec.emailAddrLabel')}
              fieldClassName="w-full sm:w-60"
              type="email"
              error={emailErrs.errors.email}
              value={emailInput}
              onChange={v => { setEmailInput(v); emailErrs.clearField('email'); }}
              onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); submitEmailBan(); } }}
              placeholder={t('settings.sec.banEmailPlaceholder')}
              className="font-mono text-xs"
            />
            <TextField
              label={t('settings.sec.banReasonLabel')}
              fieldClassName="min-w-44 flex-1"
              error={emailErrs.errors.reason}
              value={emailReason}
              onChange={v => { setEmailReason(v); emailErrs.clearField('reason'); }}
              onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); submitEmailBan(); } }}
              placeholder={t('settings.sec.banEmailReasonPlaceholder')}
            />
            <Button
              size="md"
              variant="secondary"
              className="sm:mt-[22px]"
              disabled={!emailInput.trim()}
              loading={addEmailBanMutation.isPending}
              onClick={submitEmailBan}
            >
              <Plus className="h-3.5 w-3.5" />{t('settings.sec.addBan')}
            </Button>
          </div>
        </div>

        <QueryBoundary
          inline
          isLoading={bannedEmailsQuery.isLoading}
          isError={bannedEmailsQuery.isError}
          error={bannedEmailsQuery.error}
          onRetry={() => void bannedEmailsQuery.refetch()}
          loadingFallback={<Skeleton className="h-24 w-full rounded-lg" />}
        >
          {emailRows.length === 0 ? (
            <EmptyState
              icon={<MailX className="h-4 w-4" />}
              title={emailCounts.total === 0 ? t('settings.sec.banEmailEmpty') : t('settings.sec.banEmailNoMatch')}
              className="py-6"
            />
          ) : (
            <>
              <div className="divide-y divide-border rounded-lg border border-border">
                {emailRows.map(b => {
                  const isAuto = b.source === 'auto';
                  const reasonText = b.reason?.trim()
                    || (isAuto ? t('settings.sec.banAutoBounceDefaultReason') : t('settings.sec.banManualDefaultReason'));
                  return (
                    <div key={b.email} className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-xs">
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <span className="font-mono font-medium text-ink">{b.email}</span>
                        <Badge size="sm" tone={isAuto ? 'warning' : 'brand'}>
                          {isAuto ? t('settings.sec.sourceAuto') : t('settings.sec.sourceManual')}
                        </Badge>
                        {isAuto && b.hit_count > 1 && <Badge size="sm" tone="danger">×{b.hit_count}</Badge>}
                        <span className="truncate text-ink-muted" title={reasonText}>{reasonText}</span>
                      </div>
                      <div className="flex shrink-0 items-center gap-2">
                        <span className="font-mono text-[11px] text-ink-muted tnum">
                          {formatDateTime(b.last_hit_at || b.created_at)}
                        </span>
                        <Button
                          size="xs"
                          variant="ghost"
                          onClick={() => askConfirm(
                            {
                              title: t('settings.sec.unbanConfirmTitle'),
                              description: t('settings.sec.unbanEmailConfirmDesc', { email: b.email }),
                              confirmLabel: t('settings.sec.unban'),
                            },
                            () => removeEmailBanMutation.mutate(b.email),
                          )}
                        >
                          <Unlock className="h-3 w-3" />{t('settings.sec.unban')}
                        </Button>
                      </div>
                    </div>
                  );
                })}
              </div>
              {emailTotal > 10 && <Pagination page={emailPage} pageSize={10} total={emailTotal} onPageChange={setEmailPage} />}
            </>
          )}
        </QueryBoundary>
      </SettingsCard>
    </div>
  );
}
