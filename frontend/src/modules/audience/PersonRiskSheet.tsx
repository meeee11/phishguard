import { useEffect, useState, type ReactNode } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { ChevronRight, Eye, EyeOff, FileText, ShieldAlert, ShieldCheck } from 'lucide-react';
import {
  assignPersonMembership, endOrgUnitMembership, getPersonRisk, listPersonMemberships,
  listPersonRosters, listPersonSubmissions, promoteOrgUnitMembership,
} from '@/api/audience';
import type { OrgUnitResponse, PersonResponse } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import {
  Badge, Button, Combobox, CopyButton, EmptyState, Field, IconButton, Pagination, QueryBoundary, Segmented, Sheet, Switch,
} from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatDateTime, formatNumber } from '@/lib/format';
import { useAppMutation } from '@/lib/useAppMutation';
import { useConfirmAction } from '@/lib/useConfirmAction';
import { isSensitiveFormField, parseRedactedPasswordLen } from '@/modules/campaigns/sensitiveFields';
import { SubmissionClientMeta } from '@/modules/campaigns/SubmissionClientMeta';
import { toOrgOptions } from './audienceUtils';

const RISK_REASON_KEYS = {
  submitted_credentials: 'audience.risk.reason.submitted_credentials',
  clicked_repeatedly: 'audience.risk.reason.clicked_repeatedly',
  clicked_link: 'audience.risk.reason.clicked_link',
  opened_repeatedly: 'audience.risk.reason.opened_repeatedly',
} as const;

function RiskSection({ title, empty, emptyText, extra, children }: { title: string; empty: boolean; emptyText?: string; extra?: ReactNode; children: ReactNode }) {
  return (
    <div className="space-y-2">
      <div className="text-xs font-semibold text-ink-secondary">{title}</div>
      {empty && emptyText ? (
        <div className="rounded-xl border border-border bg-surface-muted/35 px-4 py-3 text-xs text-ink-muted">{emptyText}</div>
      ) : (
        <div className="divide-y divide-border overflow-hidden rounded-xl border border-border">{children}</div>
      )}
      {extra}
    </div>
  );
}

export function PersonRiskSheet({
  person, onClose, orderedUnits,
}: { person: PersonResponse | null; onClose: () => void; orderedUnits: OrgUnitResponse[] }) {
  const { t } = useT();
  const navigate = useNavigate();
  const confirmRun = useConfirmAction();
  const [assignUnitId, setAssignUnitId] = useState('');
  const [assignUnitPrimary, setAssignUnitPrimary] = useState(true);
  const [activeTab, setActiveTab] = useState<'overview' | 'submissions'>('overview');
  const [subPage, setSubPage] = useState(1);
  const [maskSensitive, setMaskSensitive] = useState(true);
  const [revealedKeys, setRevealedKeys] = useState<Set<string>>(() => new Set());

  useEffect(() => {
    if (!person) return;
    setAssignUnitId(''); setAssignUnitPrimary(true); setActiveTab('overview'); setSubPage(1); setMaskSensitive(true); setRevealedKeys(new Set());
  }, [person]);

  const riskQuery = useQuery({ queryKey: queryKeys.people.risk(person?.id), queryFn: () => getPersonRisk(person!.id), enabled: Boolean(person) });
  const submissionsQuery = useQuery({ queryKey: queryKeys.people.submissions(person?.id, subPage), queryFn: () => listPersonSubmissions(person!.id, subPage, 10), enabled: Boolean(person) && activeTab === 'submissions', placeholderData: prev => prev });
  const personRostersQuery = useQuery({ queryKey: queryKeys.people.rosters(person?.id), queryFn: () => listPersonRosters(person!.id), enabled: Boolean(person) });
  const personMembershipsQuery = useQuery({ queryKey: queryKeys.people.memberships(person?.id), queryFn: () => listPersonMemberships(person!.id, true), enabled: Boolean(person) });

  const membershipInvalidate = [queryKeys.people.membershipsAll(person?.id), queryKeys.people.all, queryKeys.orgUnits.all] as const;
  const assignPersonUnitMutation = useAppMutation({
    mutationFn: () => assignPersonMembership(person!.id, { org_unit_id: assignUnitId, title: '', tags: [], is_primary: assignUnitPrimary }),
    successToast: t('audience.risk.assignedToast'), invalidate: membershipInvalidate, onSuccess: () => setAssignUnitId(''),
  });
  const promoteMembershipMutation = useAppMutation({
    mutationFn: ({ unitId, membershipId }: { unitId: string; membershipId: string }) => promoteOrgUnitMembership(unitId, membershipId),
    successToast: t('orgUnit.promotedToast'), invalidate: membershipInvalidate,
  });
  const endMembershipMutation = useAppMutation({
    mutationFn: ({ unitId, membershipId }: { unitId: string; membershipId: string }) => endOrgUnitMembership(unitId, membershipId),
    successToast: t('orgUnit.endedToast'), invalidate: membershipInvalidate,
  });

  const toggleSubFieldReveal = (cellKey: string) =>
    setRevealedKeys(prev => { const next = new Set(prev); if (next.has(cellKey)) next.delete(cellKey); else next.add(cellKey); return next; });
  const goTo = (path: string) => { onClose(); void navigate(path); };

  return (
    <Sheet
      open={person !== null}
      onOpenChange={open => { if (!open) onClose(); }}
      title={person?.display_name || person?.primary_address || ''}
      description={
        person?.primary_address ? (
          <span className="inline-flex max-w-full items-center gap-1.5 font-mono">
            <span className="truncate">{person.primary_address}</span>
            <CopyButton text={person.primary_address} tooltip={t('common.copyAddress')} className="h-5 w-5 shrink-0" />
          </span>
        ) : undefined
      }
    >
      <QueryBoundary isLoading={riskQuery.isLoading} error={riskQuery.error} data={riskQuery.data} onRetry={() => void riskQuery.refetch()}>
        {risk => {
          const levelMeta = risk.risk_level === 'high' ? { tone: 'risk' as const, label: t('audience.risk.level.high') }
            : risk.risk_level === 'medium' ? { tone: 'warning' as const, label: t('audience.risk.level.medium') }
              : { tone: 'success' as const, label: t('audience.risk.level.low') };
          const memberships = personMembershipsQuery.data?.memberships ?? [];
          const rosters = personRostersQuery.data?.rosters ?? [];
          return (
            <div className="space-y-5">
              <div className="rounded-xl border border-border bg-surface-muted/35 p-3.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2"><ShieldAlert className="h-4 w-4 text-ink-muted" aria-hidden /><span className="text-xs font-semibold text-ink">{t('audience.risk.gradeTitle')}</span></div>
                  <Badge size="sm" tone={levelMeta.tone} dot>{levelMeta.label}</Badge>
                </div>
                {(risk.risk_reasons ?? []).length > 0 && (
                  <div className="mt-2.5 flex flex-wrap gap-1.5">
                    {(risk.risk_reasons ?? []).map(r => <Badge key={r} size="sm" tone="neutral">{r in RISK_REASON_KEYS ? t(RISK_REASON_KEYS[r as keyof typeof RISK_REASON_KEYS]) : r}</Badge>)}
                  </div>
                )}
                <div className="mt-2.5 flex flex-wrap items-center gap-x-4 gap-y-1 text-[11px] text-ink-muted">
                  <span>{t('audience.risk.lastCompromise')}: <span className="font-mono text-ink-secondary tnum">{risk.last_compromise_at ? formatDateTime(risk.last_compromise_at) : t('audience.risk.neverCompromised')}</span></span>
                  {risk.excluded_campaigns > 0 && <span>{t('audience.risk.excludedCampaigns', { count: risk.excluded_campaigns })}</span>}
                </div>
              </div>

              <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                {[
                  { label: t('audience.risk.campaigns'), val: risk.total_campaigns, cls: 'text-ink' },
                  { label: t('audience.risk.opens'), val: risk.total_opens, cls: 'text-info-ink' },
                  { label: t('audience.risk.clicks'), val: risk.total_clicks, cls: 'text-warning-ink' },
                ].map(tile => (
                  <div key={tile.label} className="rounded-lg border border-border bg-surface-muted/40 p-3">
                    <div className="text-[11px] text-ink-muted">{tile.label}</div>
                    <div className={cn('mt-1 text-lg font-semibold tnum', tile.cls)}>{formatNumber(tile.val)}</div>
                  </div>
                ))}
                <button
                  type="button" disabled={risk.total_submits === 0} onClick={() => setActiveTab('submissions')}
                  className={cn('rounded-lg border border-border bg-surface-muted/40 p-3 text-left transition-colors', risk.total_submits > 0 && 'cursor-pointer hover:border-risk-border hover:bg-risk-soft/30')}
                >
                  <div className="text-[11px] text-ink-muted">{t('audience.risk.submits')}</div>
                  <div className="mt-1 text-lg font-semibold text-risk-ink tnum">{formatNumber(risk.total_submits)}</div>
                </button>
              </div>

              <Segmented size="sm" value={activeTab} onChange={setActiveTab} options={[{ value: 'overview', label: t('audience.risk.tabOverview') }, { value: 'submissions', label: t('audience.risk.tabSubmissions', { count: risk.total_submits }) }]} />

              {activeTab === 'submissions' ? (
                <div className="space-y-3 text-xs">
                  <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface-muted/35 px-3.5 py-2">
                    <span className="text-[11px] text-ink-muted">{t('audience.risk.submissionsHint')}</span>
                    <Button size="xs" variant="ghost" aria-pressed={!maskSensitive} onClick={() => setMaskSensitive(m => !m)}>
                      {maskSensitive ? <Eye className="h-3 w-3" /> : <EyeOff className="h-3 w-3" />}
                      {maskSensitive ? t('campaign.detail.forms.revealSensitive') : t('campaign.detail.forms.maskSensitive')}
                    </Button>
                  </div>
                  <QueryBoundary isLoading={submissionsQuery.isLoading} error={submissionsQuery.error} data={submissionsQuery.data} onRetry={() => void submissionsQuery.refetch()}>
                    {subData => subData.submissions.length === 0 ? (
                      <EmptyState title={t('audience.risk.submissionsEmpty')} description={t('audience.risk.submissionsEmptyDesc')} className="rounded-xl border border-border py-10" />
                    ) : (
                      <div className="space-y-3">
                        {subData.submissions.map(item => {
                          const entries = Object.entries(item.fields ?? {});
                          const pageLabel = item.page_title || item.page_path || t('campaign.detail.forms.defaultPage');
                          return (
                            <div key={item.event_id} className="overflow-hidden rounded-xl border border-border bg-surface">
                              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-surface-muted/35 px-3.5 py-2.5">
                                <div className="min-w-0 flex-1 space-y-0.5">
                                  <button type="button" onClick={() => goTo(`/campaigns/${item.campaign_id}`)} className="inline-flex max-w-full items-center gap-1 font-medium text-ink transition-colors hover:text-brand-ink">
                                    <span className="truncate">{item.campaign_name}</span><ChevronRight className="h-3.5 w-3.5 shrink-0 text-ink-muted" />
                                  </button>
                                  <div className="flex flex-wrap items-center gap-2 text-[11px] text-ink-muted">
                                    <span className="inline-flex items-center gap-1"><FileText className="h-3 w-3 shrink-0" /><span>{pageLabel}</span></span>
                                    {item.page_path && item.page_path !== pageLabel && <span className="font-mono text-[10px]">{item.page_path}</span>}
                                    {item.email && <span className="font-mono text-[10px]">{t('audience.risk.submittedEmail')}: {item.email}</span>}
                                  </div>
                                </div>
                                <span className="font-mono text-[11px] whitespace-nowrap text-ink-muted tnum">{formatDateTime(item.submitted_at, true)}</span>
                              </div>
                              <SubmissionClientMeta meta={item} onNavigateSettings={onClose} />
                              <div className="divide-y divide-border">
                                {entries.length === 0 ? <EmptyState title={t('common.empty')} className="py-5" /> : entries.map(([k, v]) => {
                                  const cellKey = `${item.event_id}:${k}`;
                                  const redactedLen = parseRedactedPasswordLen(v);
                                  const sensitive = isSensitiveFormField(k);
                                  const revealed = !maskSensitive || !sensitive || revealedKeys.has(cellKey);
                                  return (
                                    <div key={k} className="flex items-start justify-between gap-3 px-3.5 py-2">
                                      <div className="min-w-0 flex-1">
                                        <div className="font-mono text-[11px] font-medium text-ink-muted">{k}</div>
                                        {redactedLen !== null ? (
                                          <div className="mt-1">
                                            <Badge size="sm" tone="success" title={t('campaign.privacy.redactedTooltip')}>
                                              <ShieldCheck className="h-3 w-3" />
                                              {t('campaign.privacy.redactedValue', { len: redactedLen })}
                                            </Badge>
                                          </div>
                                        ) : (
                                          <div className="mt-0.5 font-mono text-xs break-all text-ink">{v ? (revealed ? v : '••••••••') : '—'}</div>
                                        )}
                                      </div>
                                      {redactedLen === null && (
                                        <div className="flex shrink-0 items-center gap-0.5">
                                          {v && sensitive && maskSensitive && (
                                            <IconButton label={revealed ? t('campaign.detail.forms.maskOne') : t('campaign.detail.forms.revealOne')} onClick={() => toggleSubFieldReveal(cellKey)}>
                                              {revealed ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                                            </IconButton>
                                          )}
                                          {v && revealed && (
                                            <CopyButton text={v} />
                                          )}
                                        </div>
                                      )}
                                    </div>
                                  );
                                })}
                              </div>
                            </div>
                          );
                        })}
                        {subData.total > subData.page_size && <Pagination page={subPage} pageSize={subData.page_size} total={subData.total} onPageChange={setSubPage} />}
                      </div>
                    )}
                  </QueryBoundary>
                </div>
              ) : (
                <>
                  <RiskSection
                    title={t('audience.risk.membershipsTitle')} empty={memberships.length === 0} emptyText={t('audience.risk.membershipsEmpty')}
                    extra={
                      <div className="space-y-2.5 rounded-xl border border-border bg-surface-muted/25 p-3">
                        <Field label={t('audience.risk.assignUnitLabel')}>
                          <div className="flex items-center gap-2">
                            <Combobox value={assignUnitId} onValueChange={setAssignUnitId} searchPlaceholder={t('audience.people.searchOrg')} size="sm" className="min-w-0 flex-1" options={toOrgOptions(orderedUnits)} />
                            <Button size="sm" variant="primary" disabled={!assignUnitId} loading={assignPersonUnitMutation.isPending} onClick={() => assignPersonUnitMutation.mutate()}>{t('audience.risk.assignBtn')}</Button>
                          </div>
                        </Field>
                        <Switch checked={assignUnitPrimary} onCheckedChange={setAssignUnitPrimary} label={t('orgUnit.assignPrimary')} />
                      </div>
                    }
                  >
                    {memberships.map(m => (
                      <div key={m.id} className="flex flex-wrap items-center justify-between gap-2 px-4 py-2.5 text-xs">
                        <button type="button" onClick={() => goTo(`/org/${m.org_unit_id}`)} className="min-w-0 flex-1 text-left transition-colors hover:text-brand-ink">
                          <div className="truncate font-medium text-ink">{m.unit_name || m.org_unit_id}</div>
                          <div className="font-mono text-[11px] text-ink-muted tnum">{formatDateTime(m.valid_from)}{m.valid_to ? ` → ${formatDateTime(m.valid_to)}` : ''}</div>
                        </button>
                        <div className="flex shrink-0 items-center gap-1.5">
                          {m.is_primary && <Badge size="sm" tone="brand">{t('audience.risk.primaryBadge')}</Badge>}
                          <Badge size="sm" tone={m.active ? 'success' : 'neutral'}>{m.active ? t('orgUnit.status.active') : t('audience.people.endedBadge')}</Badge>
                          {m.active && !m.is_primary && (
                            <Button size="xs" variant="ghost" loading={promoteMembershipMutation.isPending && promoteMembershipMutation.variables?.membershipId === m.id} onClick={() => promoteMembershipMutation.mutate({ unitId: m.org_unit_id, membershipId: m.id })}>{t('orgUnit.promote')}</Button>
                          )}
                          {m.active && (
                            <Button
                              size="xs" variant="ghost" className="text-danger-ink hover:bg-danger-soft"
                              loading={endMembershipMutation.isPending && endMembershipMutation.variables?.membershipId === m.id}
                              onClick={() => confirmRun({ title: t('orgUnit.removeConfirmTitle'), description: t('orgUnit.removeConfirmDesc', { name: person?.display_name || person?.primary_address || '' }), confirmLabel: t('orgUnit.remove'), danger: true }, () => endMembershipMutation.mutate({ unitId: m.org_unit_id, membershipId: m.id }))}
                            >
                              {t('orgUnit.remove')}
                            </Button>
                          )}
                        </div>
                      </div>
                    ))}
                  </RiskSection>

                  <RiskSection title={t('audience.risk.rostersTitle')} empty={rosters.length === 0} emptyText={t('audience.risk.rostersEmpty')}>
                    {rosters.map(ref => (
                      <button key={ref.roster_id} type="button" onClick={() => goTo(`/rosters/${ref.roster_id}`)} className="flex w-full items-center justify-between gap-2 px-4 py-2.5 text-left text-xs transition-colors hover:bg-surface-hover">
                        <div className="min-w-0">
                          <div className="truncate font-medium text-ink">{ref.roster_name}</div>
                          <div className="text-[11px] text-ink-muted tnum">{t('audience.risk.rosterMeta', { latest: ref.latest_version_no, count: ref.version_count })}</div>
                        </div>
                        <ChevronRight className="h-3.5 w-3.5 shrink-0 text-ink-muted" />
                      </button>
                    ))}
                  </RiskSection>

                  <RiskSection title={t('audience.risk.campaignsTitle')} empty={false}>
                    {(risk.campaigns ?? []).length === 0 ? <EmptyState title={t('audience.risk.empty')} className="py-8" /> : risk.campaigns.map(c => (
                      <button key={c.campaign_id} type="button" onClick={() => goTo(`/campaigns/${c.campaign_id}`)} className="flex w-full items-center justify-between gap-3 px-4 py-3 text-left text-xs transition-colors hover:bg-surface-hover">
                        <div className="min-w-0">
                          <div className="truncate font-medium text-ink">{c.campaign_name}</div>
                          <div className="text-ink-muted tnum">{t('audience.risk.sentAt', { time: formatDateTime(c.sent_at) })}</div>
                        </div>
                        <div className="flex shrink-0 items-center gap-1.5">
                          <Badge size="sm" tone={c.opens > 0 ? 'info' : 'neutral'}>{t('audience.risk.openShort', { count: c.opens })}</Badge>
                          <Badge size="sm" tone={c.clicks > 0 ? 'warning' : 'neutral'}>{t('audience.risk.clickShort', { count: c.clicks })}</Badge>
                          <Badge size="sm" tone={c.submits > 0 ? 'risk' : 'neutral'}>{t('audience.risk.submitShort', { count: c.submits })}</Badge>
                          <ChevronRight className="h-3.5 w-3.5 text-ink-muted" />
                        </div>
                      </button>
                    ))}
                  </RiskSection>
                </>
              )}
            </div>
          );
        }}
      </QueryBoundary>
    </Sheet>
  );
}
