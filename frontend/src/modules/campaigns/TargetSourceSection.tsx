import { useEffect, useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { Search, UserCheck, X } from 'lucide-react';
import { toast } from 'sonner';
import { getRoster, listOrgUnits, listPeople, listRosters, resolvePeopleByAddresses } from '@/api/audience';
import { getErrorMessage } from '@/api/client';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, Checkbox, Combobox, Field, SearchInput, Segmented, Select, Skeleton, Textarea, type ComboboxOption } from '@/design-system';
import { useT } from '@/i18n';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { normalizeMailboxInput } from '@/lib/format';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { toOrgOptions, toRosterOptions, toVersionOptions } from '@/modules/audience/audienceUtils';
import { parseEmailList, type PickedPerson, type TargetSource, type TargetSourceController } from './campaignHelpers';
import { RowErrorsAlert } from './campaignUi';

function PeopleTargetPicker({ selected, onChange }: { selected: PickedPerson[]; onChange: (next: PickedPerson[]) => void }) {
  const { t } = useT();
  const [search, setSearch] = useState('');
  const debouncedSearch = useDebouncedValue(search, 250);
  const [showResolver, setShowResolver] = useState(false);
  const [pasteEmails, setPasteEmails] = useState('');
  const [summary, setSummary] = useState<{ matched: number; unmatched: number } | null>(null);

  const peopleQuery = useQuery({ queryKey: queryKeys.people.targetPicker(debouncedSearch), queryFn: () => listPeople(1, 30, { q: debouncedSearch }), placeholderData: prev => prev });
  const selectedIds = new Set(selected.map(p => p.id));
  const togglePerson = (p: PickedPerson) => onChange(selectedIds.has(p.id) ? selected.filter(x => x.id !== p.id) : [...selected, p]);

  const resolveMutation = useMutation({
    mutationFn: async () => {
      const addresses = parseEmailList(pasteEmails);
      return { addresses, matches: addresses.length ? ((await resolvePeopleByAddresses(addresses)).matches ?? []) : [] };
    },
    onSuccess: ({ addresses, matches }) => {
      const existing = new Map(selected.map(p => [p.id, p]));
      const matched = new Set<string>();
      for (const m of matches) {
        matched.add(m.address.toLowerCase());
        if (!existing.has(m.person_id)) existing.set(m.person_id, { id: m.person_id, label: m.display_name || m.address, email: m.address });
      }
      onChange(Array.from(existing.values()));
      setSummary({ matched: matches.length, unmatched: addresses.filter(a => !matched.has(normalizeMailboxInput(a))).length });
    },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const rows = peopleQuery.data?.data ?? [];

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <SearchInput value={search} onChange={setSearch} placeholder={t('audience.people.searchPlaceholder')} className="flex-1" />
        <Button type="button" size="sm" variant={showResolver ? 'soft' : 'secondary'} onClick={() => setShowResolver(v => !v)}>
          <UserCheck className="h-3.5 w-3.5" />{t('campaign.targets.resolveEmails')}
        </Button>
      </div>
      {showResolver && (
        <div className="space-y-2 rounded-lg border border-border bg-surface-muted/35 p-3">
          <Textarea rows={3} value={pasteEmails} onChange={e => { setPasteEmails(e.target.value); setSummary(null); }} placeholder={t('campaign.targets.resolvePlaceholder')} className="font-mono text-xs" />
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-[11px] text-ink-muted">{summary ? t('campaign.targets.resolvedCount', summary) : ''}</span>
            <Button type="button" size="xs" variant="primary" loading={resolveMutation.isPending} disabled={!pasteEmails.trim()} onClick={() => resolveMutation.mutate()}>
              <Search className="h-3 w-3" />{t('campaign.targets.resolveBtn')}
            </Button>
          </div>
        </div>
      )}
      {selected.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5 rounded-lg border border-border bg-surface-muted/30 p-2">
          {selected.slice(0, 12).map(p => (
            <Badge key={p.id} size="sm" tone="brand" className="gap-1">
              <span className="max-w-[160px] truncate">{p.label}</span>
              <button type="button" className="rounded-full p-0.5 hover:bg-black/10" onClick={() => togglePerson(p)} aria-label={t('common.delete')}><X className="h-2.5 w-2.5" /></button>
            </Badge>
          ))}
          {selected.length > 12 && <Badge size="sm" tone="neutral">+{selected.length - 12}</Badge>}
          <Button type="button" size="xs" variant="ghost" className="ml-auto" onClick={() => onChange([])}>{t('picker.clear')}</Button>
        </div>
      )}
      <div className="max-h-56 divide-y divide-border overflow-y-auto overscroll-contain rounded-lg border border-border bg-surface">
        {peopleQuery.isLoading ? (
          <div className="space-y-2 p-3">{[0, 1, 2].map(i => <Skeleton key={i} className="h-8 w-full" />)}</div>
        ) : rows.length === 0 ? (
          <div className="py-6 text-center text-xs text-ink-muted">{t('common.noResults')}</div>
        ) : (
          rows.map(p => {
            const email = p.primary_address || p.addresses?.find(a => a.is_primary)?.address || p.addresses?.[0]?.address || '';
            const label = p.display_name || email || p.id;
            return (
              <label key={p.id} className="flex cursor-pointer items-center gap-2.5 px-3 py-2 text-xs hover:bg-surface-hover/50">
                <Checkbox checked={selectedIds.has(p.id)} onCheckedChange={() => togglePerson({ id: p.id, label, email })} />
                <div className="min-w-0 flex-1">
                  <div className="truncate font-medium text-ink">{label}</div>
                  <div className="truncate font-mono text-[11px] text-ink-muted">{email}{p.org_path ? ` · ${p.org_path}` : ''}</div>
                </div>
              </label>
            );
          })
        )}
      </div>
    </div>
  );
}

export function TargetSourceSection({
  open, state: s, emailsLabel, titledErrors, labelSourceField, autoPickRosterVersion, orgOptions: externalOrgOptions, errors, onClearError,
}: {
  open: boolean; state: TargetSourceController; emailsLabel: string;
  titledErrors?: boolean; labelSourceField?: boolean; autoPickRosterVersion?: boolean;
  orgOptions?: ComboboxOption[]; errors?: { emails?: string; org?: string; rosterVersion?: string };
  onClearError?: (field: 'all' | 'emails' | 'org' | 'rosterVersion') => void;
}) {
  const { t } = useT();
  const orgUnitsQuery = useQuery({ queryKey: queryKeys.orgUnits.picker, queryFn: () => listOrgUnits(false), enabled: open && s.source === 'org' && !externalOrgOptions });
  const rostersQuery = useQuery({ queryKey: queryKeys.rosters.picker, queryFn: () => fetchAllPages((page, pageSize) => listRosters(page, pageSize)), enabled: open && s.source === 'roster' });
  const rosterDetailQuery = useQuery({ queryKey: queryKeys.rosters.detail(s.rosterId), queryFn: () => getRoster(s.rosterId), enabled: open && s.source === 'roster' && Boolean(s.rosterId) });

  useEffect(() => {
    if (!autoPickRosterVersion || !s.rosterId || s.rosterVerId) return;
    const versions = rosterDetailQuery.data?.versions ?? [];
    const pick = versions.find(v => v.status === 'published') ?? versions[0];
    if (pick) s.setRosterVerId(pick.id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [autoPickRosterVersion, s.rosterId, s.rosterVerId, rosterDetailQuery.data]);

  const orgOptions = externalOrgOptions ?? toOrgOptions(orgUnitsQuery.data?.units ?? [], u => ({ badge: t('campaign.wizard.memberCount', { count: u.member_count }) }));

  const segmented = (
    <Segmented<TargetSource>
      value={s.source}
      onChange={v => { s.setSource(v); s.setRowErrors([]); onClearError?.('all'); }}
      options={[
        { value: 'emails', label: t('campaign.wizard.sourceEmails') },
        { value: 'org', label: t('campaign.wizard.sourceOrg') },
        { value: 'roster', label: t('campaign.wizard.sourceRoster') },
        { value: 'people', label: t('campaign.targets.byPersons') },
      ]}
    />
  );

  return (
    <>
      {labelSourceField ? <Field label={t('campaign.wizard.targetSource')}>{segmented}</Field> : segmented}
      {s.source === 'emails' && (
        <div className="space-y-2">
          <Field
            label={emailsLabel}
            hint={s.parsedEmails.length > 0 ? t('campaign.detail.addModal.parsedCount', { count: s.validEmailCount }) : t('campaign.wizard.emailsHint')}
            error={errors?.emails}
          >
            <Textarea
              rows={7} className="font-mono text-xs" value={s.emails} hasError={Boolean(errors?.emails)}
              onChange={e => { s.setEmails(e.target.value); s.setRowErrors([]); onClearError?.('emails'); }}
              placeholder={'alice@example.com\nbob@example.com'}
            />
          </Field>
          {s.invalidEmails.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5 rounded-lg border border-warning-border/70 bg-warning-soft/45 px-2.5 py-1.5 text-[11px] text-warning-ink">
              <Badge size="sm" tone="warning">{t('campaign.wizard.invalidEmailsBadge', { count: s.invalidEmails.length })}</Badge>
              <span className="min-w-0 flex-1 truncate font-mono" title={s.invalidEmails.join(', ')}>
                {s.invalidEmails.slice(0, 3).join(', ')}{s.invalidEmails.length > 3 ? ` +${s.invalidEmails.length - 3}` : ''}
              </span>
            </div>
          )}
        </div>
      )}
      {titledErrors && <RowErrorsAlert errors={s.rowErrors} titled />}
      {s.source === 'org' && (
        <div className="space-y-3">
          <Field label={t('campaign.wizard.selectOrg')} error={errors?.org}>
            <Combobox value={s.orgUnitId} hasError={Boolean(errors?.org)} onValueChange={v => { s.setOrgUnitId(v); onClearError?.('org'); }} searchPlaceholder={t('campaign.wizard.searchOrgPath')} options={orgOptions} />
          </Field>
          <Checkbox checked={s.includeDesc} onCheckedChange={s.setIncludeDesc} label={t('campaign.wizard.includeSubDepts')} />
        </div>
      )}
      {s.source === 'roster' && (
        <div className="space-y-3">
          <Field label={t('campaign.wizard.selectRoster')}>
            <Combobox
              value={s.rosterId}
              onValueChange={v => { s.setRosterId(v); s.setRosterVerId(''); }}
              searchPlaceholder={t('campaign.wizard.searchRoster')}
              options={toRosterOptions(rostersQuery.data ?? [], t)}
            />
          </Field>
          {s.rosterId && (
            <Field label={t('campaign.wizard.selectRosterVersion')} error={errors?.rosterVersion}>
              <Select
                value={s.rosterVerId}
                onValueChange={v => { s.setRosterVerId(v); onClearError?.('rosterVersion'); }}
                options={toVersionOptions(rosterDetailQuery.data?.versions ?? [], t, true)}
              />
            </Field>
          )}
        </div>
      )}
      {s.source === 'people' && <PeopleTargetPicker selected={s.pickedPeople} onChange={s.setPickedPeople} />}
      {!titledErrors && <RowErrorsAlert errors={s.rowErrors} />}
    </>
  );
}
