import { useEffect, useMemo, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@/design-system';
import { Building2, Download, ExternalLink, Trash2, UserPlus } from 'lucide-react';
import { toast } from 'sonner';
import {
  addRosterMembers, batchRemoveRosterMembers, downloadRosterCsv, getPerson, getRoster,
  getRosterUsage, listOrgUnitMembers, listOrgUnits, listPeople, listRosterMembers, removeRosterMember,
} from '@/api/audience';
import { getErrorMessage } from '@/api/client';
import type { AddressResponse, PersonResponse, RosterMemberResponse } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import {
  Badge, Button, Card, Combobox, EmptyState, Field, IconButton, Modal, ModalFooter,
  PageContainer, PageHeader, QueryBoundary, SearchInput, Select,
} from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { exportSelectedCsv } from '@/lib/csv';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { invalidateQueryKeys, useAppMutation } from '@/lib/useAppMutation';
import { useBatchAction } from '@/lib/useBatchAction';
import { useConfirmAction } from '@/lib/useConfirmAction';
import { useTableState } from '@/lib/useTableState';
import { ActiveBadge, AudienceTableSurface, PersonIdentity, SelectionCsvBar } from './audienceShared';
import { toOrgOptions } from './audienceUtils';

export function RosterDetailPage() {
  const { id = '' } = useParams();
  const { t } = useT();
  const qc = useQueryClient();
  const confirmRun = useConfirmAction();

  const rosterQuery = useQuery({ queryKey: queryKeys.rosters.detail(id), queryFn: () => getRoster(id), enabled: Boolean(id) });
  const memberTbl = useTableState('roster-members', 25, { resetKey: id });
  const pickerTbl = useTableState('roster-people-picker', 10);

  const [addMembersOpen, setAddMembersOpen] = useState(false);
  const [importOrgOpen, setImportOrgOpen] = useState(false);
  const [importOrgId, setImportOrgId] = useState('');
  const [importingOrg, setImportingOrg] = useState(false);
  const [pickedPersonIds, setPickedPersonIds] = useState<string[]>([]);
  const [addressOverrides, setAddressOverrides] = useState<Record<string, string>>({});
  const [loadedAddresses, setLoadedAddresses] = useState<Record<string, AddressResponse[]>>({});

  useEffect(() => {
    setAddMembersOpen(false);
    setImportOrgOpen(false);
    setImportOrgId('');
    setPickedPersonIds([]);
    setAddressOverrides({});
  }, [id]);

  const membersQuery = useQuery({
    queryKey: queryKeys.rosters.members(id, memberTbl.page, memberTbl.pageSize, memberTbl.debouncedSearch),
    queryFn: () => listRosterMembers(id, memberTbl.page, memberTbl.pageSize, memberTbl.debouncedSearch),
    enabled: Boolean(id), placeholderData: prev => prev,
  });
  const allMembersQuery = useQuery({
    queryKey: queryKeys.rosters.members(id, 'existing-ids'),
    queryFn: () => fetchAllPages((p, s) => listRosterMembers(id, p, s), { pageSize: 100, maxPages: 200 }),
    enabled: addMembersOpen && Boolean(id),
  });
  const existingMemberIdSet = useMemo(
    () => new Set((allMembersQuery.data ?? membersQuery.data?.data ?? []).map(m => m.person_id)),
    [allMembersQuery.data, membersQuery.data?.data],
  );
  const usageQuery = useQuery({ queryKey: queryKeys.rosters.usage(id), queryFn: () => getRosterUsage(id), enabled: Boolean(id) });
  const orgUnitsQuery = useQuery({ queryKey: queryKeys.orgUnits.picker, queryFn: () => listOrgUnits(false), enabled: importOrgOpen });
  const peoplePickerQuery = useQuery({
    queryKey: queryKeys.people.picker(pickerTbl.page, pickerTbl.pageSize, pickerTbl.debouncedSearch),
    queryFn: () => listPeople(pickerTbl.page, pickerTbl.pageSize, { q: pickerTbl.debouncedSearch }),
    enabled: addMembersOpen, placeholderData: prev => prev,
  });

  useEffect(() => {
    if (!addMembersOpen) return;
    const missing = (peoplePickerQuery.data?.data ?? []).filter(p => (p.address_count ?? 0) > 1 && (p.addresses?.length ?? 0) <= 1 && !loadedAddresses[p.id]);
    if (missing.length === 0) return;
    let cancelled = false;
    void Promise.allSettled(missing.map(async p => ({ id: p.id, addresses: (await getPerson(p.id)).person?.addresses ?? [] }))).then(results => {
      if (cancelled) return;
      const patch: Record<string, AddressResponse[]> = {};
      for (const r of results) if (r.status === 'fulfilled' && r.value.addresses.length > 0) patch[r.value.id] = r.value.addresses;
      if (Object.keys(patch).length > 0) setLoadedAddresses(prev => ({ ...prev, ...patch }));
    });
    return () => { cancelled = true; };
  }, [addMembersOpen, peoplePickerQuery.data?.data, loadedAddresses]);

  const rosterInvalidate = [queryKeys.rosters.all] as const;
  const addMembersMutation = useAppMutation({
    mutationFn: () =>
      pickedPersonIds.some(pid => Boolean(addressOverrides[pid]))
        ? addRosterMembers(id, [], pickedPersonIds.map(pid => ({ person_id: pid, address_id: addressOverrides[pid] ?? '' })))
        : addRosterMembers(id, pickedPersonIds),
    successToast: res => t('roster.detail.addedMembersToast', { count: res.added }),
    invalidate: rosterInvalidate,
    onSuccess: () => { setPickedPersonIds([]); setAddressOverrides({}); setAddMembersOpen(false); },
  });
  const removeMemberMutation = useAppMutation({
    mutationFn: (pid: string) => removeRosterMember(id, pid),
    successToast: t('roster.detail.removedMemberToast'),
    invalidate: rosterInvalidate,
  });
  const { mutate: removeMemberMutate } = removeMemberMutation;

  const batchRemove = useBatchAction({
    execute: pids => batchRemoveRosterMembers(id, pids),
    onDone: () => { memberTbl.setSelectedIds([]); invalidateQueryKeys(qc, ...rosterInvalidate); },
  });

  const handleImportOrg = async () => {
    if (!importOrgId) return;
    setImportingOrg(true);
    try {
      const people = await fetchAllPages((p, s) => listOrgUnitMembers(importOrgId, p, s, '', true), { pageSize: 100, maxPages: 100 });
      const ids = Array.from(new Set(people.map(p => p.id)));
      if (ids.length === 0) {
        toast.info(t('orgUnit.empty'));
        return;
      }
      const res = await addRosterMembers(id, ids);
      toast.success(t('roster.detail.addedMembersToast', { count: res.added }));
      setImportOrgOpen(false);
      setImportOrgId('');
      invalidateQueryKeys(qc, ...rosterInvalidate);
    } catch (err) {
      toast.error(getErrorMessage(err));
    } finally {
      setImportingOrg(false);
    }
  };

  const memberColumns = useMemo<ColumnDef<RosterMemberResponse, unknown>[]>(
    () => [
      { accessorKey: 'display_name', header: t('audience.people.nameLabel'), cell: ({ row }) => <span className="font-medium text-ink">{row.original.display_name || '—'}</span> },
      { accessorKey: 'address', header: t('campaign.detail.targets.col.email'), cell: ({ row }) => <span className="font-mono text-xs text-ink-secondary">{row.original.address}</span> },
      { accessorKey: 'status', header: t('common.status'), cell: ({ row }) => <ActiveBadge active={row.original.status === 'active'} /> },
      {
        id: 'actions', header: t('common.actions'), enableSorting: false,
        cell: ({ row }) => (
          <div className="flex justify-end">
            <IconButton
              label={t('common.delete')}
              onClick={() => confirmRun(
                { title: t('roster.detail.removeMemberConfirmTitle'), description: t('roster.detail.removeMemberConfirmDesc', { name: row.original.display_name || row.original.address }), confirmLabel: t('common.delete'), danger: true },
                () => removeMemberMutate(row.original.person_id),
              )}
            >
              <Trash2 className="h-3.5 w-3.5 text-danger" />
            </IconButton>
          </div>
        ),
      },
    ],
    [confirmRun, removeMemberMutate, t],
  );

  const addPeopleColumns = useMemo<ColumnDef<PersonResponse, unknown>[]>(
    () => [
      {
        accessorKey: 'display_name', header: t('audience.people.col.person'),
        cell: ({ row }) => {
          const p = row.original;
          const alreadyIn = existingMemberIdSet.has(p.id);
          const rowAddresses = (p.addresses?.length ?? 0) > 1 ? p.addresses : (loadedAddresses[p.id] ?? p.addresses ?? []);
          const hasMulti = rowAddresses.length > 1 && !alreadyIn;
          return (
            <div className={cn('min-w-0 space-y-1', alreadyIn && 'opacity-60')}>
              <PersonIdentity
                compact
                name={hasMulti ? '' : p.display_name}
                email={hasMulti ? (p.display_name || p.primary_address) : p.primary_address}
                badge={alreadyIn && <Badge size="sm" tone="neutral">{t('roster.detail.alreadyInRoster')}</Badge>}
              />
              {hasMulti && (
                <div onClick={e => e.stopPropagation()}>
                  <Select
                    size="sm" ariaLabel={t('audience.roster.addressSelect')} value={addressOverrides[p.id] ?? ''}
                    onValueChange={val => setAddressOverrides(prev => ({ ...prev, [p.id]: val }))}
                    options={rowAddresses.map(a => ({ value: a.id, label: `${a.address}${a.is_primary ? ` (${t('audience.risk.primaryBadge')})` : ''}` }))}
                    allowEmpty emptyLabel={p.primary_address} className="max-w-[260px]"
                  />
                </div>
              )}
            </div>
          );
        },
      },
      {
        accessorKey: 'org_path', header: t('audience.people.col.org'),
        cell: ({ row }) => <span className="text-xs text-ink-secondary">{row.original.org_path || t('audience.people.unassigned')}</span>,
      },
    ],
    [addressOverrides, existingMemberIdSet, loadedAddresses, t],
  );

  const openAddMembers = () => {
    setPickedPersonIds([]);
    setAddressOverrides({});
    pickerTbl.setSearchReset('');
    setAddMembersOpen(true);
  };

  return (
    <PageContainer>
      <QueryBoundary isLoading={rosterQuery.isLoading} error={rosterQuery.error} data={rosterQuery.data} onRetry={() => void rosterQuery.refetch()}>
        {roster => {
          const usageCampaigns = usageQuery.data?.campaigns ?? [];
          const desc = [roster.org_unit_name, roster.notes].filter(Boolean).join(' · ') || t('roster.detail.subtitle');
          return (
            <div className="space-y-5">
              <PageHeader
                backTo="/targets?tab=rosters" backLabel={t('audience.tab.rosters')} title={roster.name} description={desc}
                actions={
                  <>
                    <Button size="sm" variant="secondary" onClick={() => { void downloadRosterCsv(roster.id).catch(err => toast.error(getErrorMessage(err))); }}>
                      <Download className="h-3.5 w-3.5" />{t('audience.people.exportCsv')}
                    </Button>
                    <Button size="sm" variant="secondary" onClick={() => { setImportOrgId(''); setImportOrgOpen(true); }}>
                      <Building2 className="h-3.5 w-3.5" />{t('audience.roster.importOrg')}
                    </Button>
                    <Button size="sm" variant="primary" onClick={openAddMembers}>
                      <UserPlus className="h-3.5 w-3.5" />{t('roster.detail.addMembers')}
                    </Button>
                  </>
                }
              />

              <Card className="p-4">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-xs font-semibold text-ink">{t('roster.detail.usageTitle')}</span>
                  <Badge size="sm" tone={usageCampaigns.length > 0 ? 'brand' : 'neutral'}>
                    {usageCampaigns.length > 0 ? t('roster.detail.usageCount', { count: usageCampaigns.length }) : t('roster.detail.usageNone')}
                  </Badge>
                </div>
                {usageCampaigns.length > 0 && (
                  <div className="mt-2.5 flex flex-wrap gap-2">
                    {usageCampaigns.map(c => (
                      <Link key={c.campaign_id} to={`/campaigns/${c.campaign_id}`} className="inline-flex items-center gap-1.5 rounded-lg border border-border bg-surface-muted/40 px-2.5 py-1 text-xs text-ink transition-colors hover:border-brand hover:text-brand-ink">
                        <span className="font-medium">{c.campaign_name}</span>
                        <span className="font-mono text-[11px] text-ink-muted tnum">({c.target_count})</span>
                        <ExternalLink className="h-3 w-3 text-ink-muted" />
                      </Link>
                    ))}
                  </div>
                )}
              </Card>

              <AudienceTableSurface
                tbl={memberTbl} query={membersQuery} rowKey={m => m.person_id} columns={memberColumns}
                toolbar={
                  <div className="flex flex-wrap items-center gap-2 text-xs font-semibold text-ink">
                    <span>{t('roster.detail.membersHeader')}</span>
                    <Badge size="sm" tone="neutral">{t('campaign.wizard.memberCount', { count: roster.member_count })}</Badge>
                    <SearchInput value={memberTbl.search} onChange={memberTbl.setSearchReset} placeholder={t('audience.people.searchPlaceholder')} className="w-56 font-normal" />
                  </div>
                }
                selectionBar={
                  <SelectionCsvBar
                    count={memberTbl.selectedIds.length} onClear={() => memberTbl.setSelectedIds([])}
                    onExport={() => exportSelectedCsv(memberTbl.selectedIds, membersQuery.data?.data ?? [], m => m.person_id, `roster_${roster.id}_members_selected.csv`, [t('audience.people.nameLabel'), t('campaign.detail.targets.col.email')], m => [m.display_name || '', m.address])}
                    afterExport={
                      <Button
                        size="xs" variant="dangerOutline" loading={batchRemove.pending}
                        onClick={() => memberTbl.selectedIds.length > 0 && confirmRun({ title: t('common.batchDeleteConfirmTitle', { count: memberTbl.selectedIds.length }), description: t('audience.roster.batchRemoveConfirm', { count: memberTbl.selectedIds.length }), confirmLabel: t('common.delete'), danger: true }, () => batchRemove.run(memberTbl.selectedIds))}
                      >
                        <Trash2 className="h-3 w-3" />{t('common.batchDelete')}
                      </Button>
                    }
                  />
                }
                emptyState={
                  <EmptyState
                    title={memberTbl.debouncedSearch.trim() ? t('common.noResults') : t('roster.detail.noMembers')}
                    action={
                      memberTbl.debouncedSearch.trim()
                        ? <Button size="sm" variant="secondary" onClick={() => memberTbl.setSearch('')}>{t('common.resetFilters')}</Button>
                        : <Button size="sm" variant="primary" onClick={openAddMembers}><UserPlus className="h-3.5 w-3.5" />{t('roster.detail.addMembers')}</Button>
                    }
                    className="py-10"
                  />
                }
              />

              <Modal
                open={addMembersOpen} dirty={pickedPersonIds.length > 0 && !addMembersMutation.isPending} onOpenChange={setAddMembersOpen}
                title={t('roster.detail.addMembersTitle')} description={t('roster.detail.addMembersDesc')} size="lg"
                footer={<ModalFooter confirmLabel={t('roster.detail.addSelected', { count: pickedPersonIds.length })} confirmDisabled={pickedPersonIds.length === 0} confirmLoading={addMembersMutation.isPending} onConfirm={() => addMembersMutation.mutate()} />}
              >
                <AudienceTableSurface
                  tbl={pickerTbl} query={peoplePickerQuery} rowKey={(p: PersonResponse) => p.id} className="shadow-none" skeletonRows={4}
                  toolbar={<SearchInput value={pickerTbl.search} onChange={pickerTbl.setSearchReset} placeholder={t('audience.people.searchPlaceholder')} className="w-full" />}
                  tableWrapClassName="max-h-72 overflow-y-auto overscroll-contain"
                  selectedIds={pickedPersonIds} onSelectionChange={ids => setPickedPersonIds(ids.filter(pid => !existingMemberIdSet.has(pid)))}
                  emptyState={<EmptyState title={t('roster.detail.noMatchPeople')} className="py-6" />} columns={addPeopleColumns}
                />
              </Modal>

              <Modal
                open={importOrgOpen} onOpenChange={setImportOrgOpen}
                title={t('roster.detail.importOrgTitle')} description={t('roster.detail.importOrgDesc')} size="md"
                footer={<ModalFooter confirmLabel={t('roster.detail.importOrgBtn')} confirmDisabled={!importOrgId} confirmLoading={importingOrg} onConfirm={() => void handleImportOrg()} />}
              >
                <Field label={t('campaign.wizard.selectOrg')} required>
                  <Combobox
                    value={importOrgId} onValueChange={setImportOrgId}
                    searchPlaceholder={t('audience.people.searchOrg')}
                    options={toOrgOptions(orgUnitsQuery.data?.units ?? [], u => ({ badge: t('campaign.wizard.memberCount', { count: u.member_count }) }))}
                  />
                </Field>
              </Modal>
            </div>
          );
        }}
      </QueryBoundary>
    </PageContainer>
  );
}
