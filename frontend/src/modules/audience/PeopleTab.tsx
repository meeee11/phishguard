import { useEffect, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef, SortingState } from '@tanstack/react-table';
import { Building2, Download, ListChecks, Pencil, Search, ShieldAlert, Sparkles, Trash2, Users } from 'lucide-react';
import { toast } from 'sonner';
import {
  addRosterVersionMembers, assignPersonMembership, batchDeletePeople, deletePerson,
  downloadPeopleCsv, getRoster, listPeople, listPeopleFacets, listRosters, resolvePeopleByAddresses,
} from '@/api/audience';
import { getErrorMessage } from '@/api/client';
import type { OrgUnitResponse, PersonResolveMatch, PersonResponse } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, Combobox, EmptyState, Field, IconButton, Modal, ModalFooter, SearchInput, Select, Switch, Textarea } from '@/design-system';
import { useT } from '@/i18n';
import { runBatchAction } from '@/lib/batch';
import { exportSelectedCsv } from '@/lib/csv';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { normalizeMailboxInput, splitTokenList } from '@/lib/format';
import { invalidateQueryKeys, useAppMutation } from '@/lib/useAppMutation';
import { useBatchAction } from '@/lib/useBatchAction';
import { useConfirmAction, useConfirmDelete } from '@/lib/useConfirmAction';
import { useTableState } from '@/lib/useTableState';
import { ActiveBadge, AudienceTableSurface, PersonIdentity, SelectionCsvBar } from './audienceShared';
import { toOrgOptions, toRosterOptions, toVersionOptions } from './audienceUtils';

const EMPTY_PEOPLE: PersonResponse[] = [];
const personRowKey = (p: PersonResponse) => p.id;

export function PeopleTab({
  initialQuery, orderedUnits, onEditPerson, onInspectRisk, onTotalChange,
}: {
  initialQuery: string | null; orderedUnits: OrgUnitResponse[];
  onEditPerson: (person: PersonResponse) => void; onInspectRisk: (person: PersonResponse) => void;
  onTotalChange: (total: number | undefined) => void;
}) {
  const { t } = useT();
  const qc = useQueryClient();
  const confirmRun = useConfirmAction();
  const confirmDelete = useConfirmDelete();

  const [orgId, setOrgId] = useState('');
  const [tag, setTag] = useState('');
  const [status, setStatus] = useState('');
  const [unplaced, setUnplaced] = useState(false);
  const [sorting, setSorting] = useState<SortingState>([]);
  const sortBy = sorting[0]?.id ?? '';
  const sortDir: 'asc' | 'desc' | undefined = sorting[0] ? (sorting[0].desc ? 'desc' : 'asc') : undefined;
  const tbl = useTableState('audience-people', 20, { initialSearch: initialQuery ?? '', resetKey: `${orgId}-${tag}-${status}-${unplaced}-${sortBy}-${sortDir ?? ''}` });

  const [batchRoster, setBatchRoster] = useState({ open: false, rosterId: '', vid: '' });
  const [batchOrg, setBatchOrg] = useState({ open: false, orgId: '', primary: true, pending: false });
  const [resolveOpen, setResolveOpen] = useState(false);
  const [resolveInput, setResolveInput] = useState('');
  const [resolveResult, setResolveResult] = useState<{ matches: PersonResolveMatch[]; unmatched: string[] } | null>(null);

  const { setSearchReset, setPage } = tbl;
  useEffect(() => { if (initialQuery !== null) setSearchReset(initialQuery); }, [initialQuery, setSearchReset]);

  const activeFilter = {
    q: tbl.debouncedSearch, org_unit_id: unplaced ? '' : orgId,
    include_descendants: !unplaced && Boolean(orgId), tag, status, unplaced,
  };

  const peopleQuery = useQuery({
    queryKey: queryKeys.people.list(tbl.page, tbl.pageSize, tbl.debouncedSearch, orgId, tag, status, unplaced, sortBy, sortDir ?? ''),
    queryFn: () => listPeople(tbl.page, tbl.pageSize, { ...activeFilter, sort_by: sortBy || undefined, sort_dir: sortDir }),
    placeholderData: prev => prev,
  });
  useEffect(() => { onTotalChange(peopleQuery.data?.total); }, [peopleQuery.data?.total, onTotalChange]);

  const facetsQuery = useQuery({
    queryKey: queryKeys.people.facets(tbl.debouncedSearch, orgId, status, unplaced),
    queryFn: () => listPeopleFacets({ q: tbl.debouncedSearch, org_unit_id: unplaced ? '' : orgId, status, unplaced }),
    placeholderData: prev => prev,
  });
  useEffect(() => {
    const tags = facetsQuery.data?.tags;
    if (tag && tags && !tags.includes(tag)) { setTag(''); setPage(1); }
  }, [facetsQuery.data?.tags, tag, setPage]);

  const rostersPickerQuery = useQuery({ queryKey: queryKeys.rosters.picker, queryFn: () => fetchAllPages((page, pageSize) => listRosters(page, pageSize)), enabled: batchRoster.open });
  const rosterDetailQuery = useQuery({ queryKey: queryKeys.rosters.detail(batchRoster.rosterId), queryFn: () => getRoster(batchRoster.rosterId), enabled: batchRoster.open && Boolean(batchRoster.rosterId) });

  const editableVersions = useMemo(() => (rosterDetailQuery.data?.versions ?? []).filter(v => v.editable), [rosterDetailQuery.data?.versions]);
  useEffect(() => {
    if (batchRoster.rosterId && !batchRoster.vid && editableVersions.length > 0) setBatchRoster(s => ({ ...s, vid: editableVersions[0]!.id }));
  }, [batchRoster.rosterId, batchRoster.vid, editableVersions]);

  const batchAddRosterMutation = useAppMutation({
    mutationFn: () => addRosterVersionMembers(batchRoster.vid, tbl.selectedIds),
    successToast: res => t('roster.detail.addedMembersToast', { count: res.added }), invalidate: [queryKeys.rosters.all],
    onSuccess: () => { setBatchRoster({ open: false, rosterId: '', vid: '' }); tbl.setSelectedIds([]); },
  });

  const resolveMutation = useAppMutation({
    mutationFn: async () => {
      const addresses = Array.from(new Set(splitTokenList(resolveInput)));
      if (addresses.length === 0) return { matches: [] as PersonResolveMatch[], unmatched: [] as string[] };
      const matches = (await resolvePeopleByAddresses(addresses)).matches ?? [];
      const matchedSet = new Set(matches.map(m => m.address.toLowerCase()));
      return { matches, unmatched: addresses.filter(a => !matchedSet.has(normalizeMailboxInput(a))) };
    },
    onSuccess: setResolveResult,
  });

  const batchDelete = useBatchAction({
    execute: ids => batchDeletePeople(ids),
    onDone: () => { tbl.setSelectedIds([]); invalidateQueryKeys(qc, queryKeys.people.all, queryKeys.orgUnits.all); },
  });

  const handleBatchAssignOrg = async () => {
    if (!batchOrg.orgId || tbl.selectedIds.length === 0) return;
    setBatchOrg(s => ({ ...s, pending: true }));
    try {
      const res = await runBatchAction(tbl.selectedIds, pid =>
        assignPersonMembership(pid, { org_unit_id: batchOrg.orgId, title: '', tags: [], is_primary: batchOrg.primary }),
      );
      if (res.failed === 0) toast.success(t('common.batchSuccess', { count: res.succeeded }));
      else toast.info(t('common.batchPartialDetail', { succeeded: res.succeeded, failed: res.failed, reason: getErrorMessage(res.firstError) }));
      setBatchOrg({ open: false, orgId: '', primary: true, pending: false });
      tbl.setSelectedIds([]);
      invalidateQueryKeys(qc, queryKeys.people.all, queryKeys.orgUnits.all);
    } finally { setBatchOrg(s => ({ ...s, pending: false })); }
  };

  const columns = useMemo<ColumnDef<PersonResponse, unknown>[]>(
    () => [
      {
        accessorKey: 'display_name', header: t('audience.people.col.person'),
        cell: ({ row }) => (
          <PersonIdentity
            name={row.original.display_name} email={row.original.primary_address}
            badge={row.original.address_count > 1 && <Badge size="sm" tone="neutral" title={t('audience.people.extraAddressesHint', { count: row.original.address_count })}>+{row.original.address_count - 1}</Badge>}
          />
        ),
      },
      {
        accessorKey: 'status', header: t('common.status'),
        cell: ({ row }) => <ActiveBadge active={row.original.status !== 'disabled' && row.original.status !== 'inactive'} />,
      },
      {
        accessorKey: 'org_path', header: t('audience.people.col.org'), enableSorting: false,
        cell: ({ row }) => (
          <div className="flex items-center gap-1.5">
            <span className="text-xs text-ink-secondary">{row.original.org_path || t('audience.people.unassigned')}</span>
            {row.original.placement_count > 1 && <Badge size="sm" tone="neutral" title={t('audience.people.extraPlacementsHint', { count: row.original.placement_count })}>+{row.original.placement_count - 1}</Badge>}
          </div>
        ),
      },
      {
        accessorKey: 'tags', header: t('audience.people.col.tags'), enableSorting: false,
        cell: ({ row }) =>
          (row.original.tags ?? []).length > 0
            ? <div className="flex flex-wrap gap-1">{(row.original.tags ?? []).map(tg => <Badge key={tg} size="sm" tone="neutral">{tg}</Badge>)}</div>
            : <span className="text-xs text-ink-muted">—</span>,
      },
      {
        id: 'actions', header: t('common.actions'), enableSorting: false,
        cell: ({ row }) => (
          <div className="flex items-center justify-end gap-1" onClick={e => e.stopPropagation()}>
            <IconButton label={t('audience.people.risk')} onClick={() => onInspectRisk(row.original)}><ShieldAlert className="h-3.5 w-3.5 text-risk" /></IconButton>
            <IconButton label={t('common.edit')} onClick={() => onEditPerson(row.original)}><Pencil className="h-3.5 w-3.5" /></IconButton>
            <IconButton
              label={t('common.delete')}
              onClick={() => void confirmDelete({
                description: t('audience.people.deleteConfirm', { name: row.original.display_name || row.original.primary_address }),
                run: () => deletePerson(row.original.id),
                invalidate: [queryKeys.people.all, queryKeys.orgUnits.all],
              })}
            >
              <Trash2 className="h-3.5 w-3.5 text-danger" />
            </IconButton>
          </div>
        ),
      },
    ],
    [confirmDelete, onEditPerson, onInspectRisk, t],
  );

  const hasFilter = Boolean(tbl.search.trim() || orgId || tag || status || unplaced);
  const resetFilters = () => { tbl.setSearchReset(''); setOrgId(''); setTag(''); setStatus(''); setUnplaced(false); };

  return (
    <>
      <AudienceTableSurface
        tbl={tbl} query={peopleQuery} emptyData={EMPTY_PEOPLE} rowKey={personRowKey} columns={columns}
        onRowClick={onInspectRisk}
        manualSorting sorting={sorting} onSortingChange={next => { setSorting(next); tbl.setPage(1); }}
        toolbar={
          <>
            <div className="flex w-full min-w-0 flex-wrap items-center gap-2 sm:w-auto">
              <SearchInput value={tbl.search} onChange={tbl.setSearchReset} placeholder={t('audience.people.searchPlaceholder')} className="w-full sm:w-56" />
              <Combobox
                value={unplaced ? '' : orgId} onValueChange={v => { setUnplaced(false); setOrgId(v); tbl.setPage(1); }}
                allowEmpty emptyLabel={t('audience.people.allOrgs')} searchPlaceholder={t('audience.people.searchOrg')} size="sm" className="w-48"
                options={toOrgOptions(orderedUnits, u => ({ badge: t('campaign.wizard.memberCount', { count: u.member_count }) }))}
              />
              <Select
                size="sm" ariaLabel={t('audience.people.statusAll')} value={status} onValueChange={v => { setStatus(v); tbl.setPage(1); }}
                allowEmpty emptyLabel={t('audience.people.statusAll')} className="w-32"
                options={[{ value: 'active', label: t('audience.people.statusActive') }, { value: 'disabled', label: t('audience.people.statusInactive') }]}
              />
              {(unplaced || (facetsQuery.data?.unplaced ?? 0) > 0) && (
                <Button size="sm" variant={unplaced ? 'soft' : 'secondary'} aria-pressed={unplaced} onClick={() => { setUnplaced(p => !p); setOrgId(''); tbl.setPage(1); }}>
                  {t('audience.people.unplacedOnly', { count: facetsQuery.data?.unplaced ?? 0 })}
                </Button>
              )}
              {(facetsQuery.data?.tags ?? []).length > 0 && (
                <Select
                  size="sm" ariaLabel={t('audience.people.allTags')} value={tag} onValueChange={v => { setTag(v); tbl.setPage(1); }}
                  allowEmpty emptyLabel={t('audience.people.allTags')} className="w-36"
                  options={(facetsQuery.data?.tags ?? []).map(tg => ({ value: tg, label: tg }))}
                />
              )}
              {hasFilter && (peopleQuery.data?.total ?? 0) > 0 && <Button size="sm" variant="ghost" onClick={resetFilters}>{t('common.resetFilters')}</Button>}
            </div>
            <div className="flex items-center gap-2">
              <Button size="sm" variant="secondary" onClick={() => { setResolveInput(''); setResolveResult(null); setResolveOpen(true); }}><Sparkles className="h-3.5 w-3.5" />{t('audience.people.resolveTitle')}</Button>
              <Button size="sm" variant="secondary" onClick={() => { void downloadPeopleCsv(activeFilter).catch(err => toast.error(getErrorMessage(err))); }}><Download className="h-3.5 w-3.5" />{t('audience.people.exportCsv')}</Button>
            </div>
          </>
        }
        selectionBar={
          <SelectionCsvBar
            count={tbl.selectedIds.length} onClear={() => tbl.setSelectedIds([])}
            beforeExport={
              <>
                <Button size="xs" variant="soft" onClick={() => setBatchRoster({ open: true, rosterId: '', vid: '' })}><ListChecks className="h-3 w-3" />{t('audience.people.batchAddRoster', { count: tbl.selectedIds.length })}</Button>
                <Button size="xs" variant="secondary" onClick={() => setBatchOrg({ open: true, orgId: '', primary: true, pending: false })}><Building2 className="h-3 w-3" />{t('audience.people.batchAssignOrg', { count: tbl.selectedIds.length })}</Button>
              </>
            }
            onExport={() => exportSelectedCsv(
              tbl.selectedIds, peopleQuery.data?.data ?? [], p => p.id, 'people_selected.csv',
              [t('audience.people.nameLabel'), t('audience.people.emailLabel'), t('audience.people.col.org'), t('audience.people.col.tags'), t('common.remark')],
              p => [p.display_name || '', p.primary_address || '', p.org_path || '', (p.tags ?? []).join('; '), p.notes || ''],
            )}
            afterExport={
              <Button
                size="xs" variant="dangerOutline" loading={batchDelete.pending}
                onClick={() => tbl.selectedIds.length > 0 && confirmRun(
                  { title: t('common.batchDeleteConfirmTitle', { count: tbl.selectedIds.length }), description: t('common.batchDeleteConfirmDesc'), confirmLabel: t('common.delete'), danger: true },
                  () => batchDelete.run(tbl.selectedIds),
                )}
              >
                <Trash2 className="h-3 w-3" />{t('common.batchDelete')}
              </Button>
            }
          />
        }
        emptyState={
          <EmptyState
            icon={<Users className="h-5 w-5" />} title={hasFilter ? t('common.noResults') : t('audience.people.empty')}
            action={hasFilter ? <Button size="sm" variant="secondary" onClick={resetFilters}>{t('common.resetFilters')}</Button> : undefined}
            className="py-10"
          />
        }
      />

      <Modal
        open={batchRoster.open} onOpenChange={open => setBatchRoster(s => ({ ...s, open }))} title={t('audience.people.batchAddRoster', { count: tbl.selectedIds.length })}
        footer={<ModalFooter onCancel={() => setBatchRoster(s => ({ ...s, open: false }))} confirmDisabled={!batchRoster.vid} confirmLoading={batchAddRosterMutation.isPending} onConfirm={() => batchAddRosterMutation.mutate()} />}
      >
        <div className="space-y-3">
          <Field label={t('campaign.wizard.selectRoster')}>
            <Combobox value={batchRoster.rosterId} onValueChange={rosterId => setBatchRoster(s => ({ ...s, rosterId, vid: '' }))} searchPlaceholder={t('campaign.wizard.searchRoster')} options={toRosterOptions(rostersPickerQuery.data ?? [], t)} />
          </Field>
          {batchRoster.rosterId && (
            <Field label={t('campaign.wizard.selectRosterVersion')}>
              {rosterDetailQuery.isLoading ? <div className="text-xs text-ink-muted">{t('common.loading')}</div>
                : editableVersions.length === 0 ? <Alert tone="warning">{t('audience.roster.noDraftVersionHint')}</Alert>
                  : <Select value={batchRoster.vid} onValueChange={vid => setBatchRoster(s => ({ ...s, vid }))} options={toVersionOptions(editableVersions, t)} />}
            </Field>
          )}
        </div>
      </Modal>

      <Modal
        open={batchOrg.open} onOpenChange={open => setBatchOrg(s => ({ ...s, open }))} title={t('audience.people.batchAssignOrg', { count: tbl.selectedIds.length })}
        footer={<ModalFooter onCancel={() => setBatchOrg(s => ({ ...s, open: false }))} confirmDisabled={!batchOrg.orgId} confirmLoading={batchOrg.pending} onConfirm={() => void handleBatchAssignOrg()} />}
      >
        <div className="space-y-4">
          <Field label={t('audience.people.orgLabel')} required>
            <Combobox value={batchOrg.orgId} onValueChange={orgId => setBatchOrg(s => ({ ...s, orgId }))} searchPlaceholder={t('audience.people.searchOrg')} options={toOrgOptions(orderedUnits)} />
          </Field>
          <Switch checked={batchOrg.primary} onCheckedChange={primary => setBatchOrg(s => ({ ...s, primary }))} label={t('orgUnit.assignPrimary')} />
        </div>
      </Modal>

      <Modal
        open={resolveOpen} onOpenChange={setResolveOpen} title={t('audience.people.resolveTitle')} size="md"
        footer={<ModalFooter onCancel={() => setResolveOpen(false)} cancelLabel={t('common.close')} confirmLabel={t('campaign.targets.resolveBtn')} confirmIcon={<Search className="h-3.5 w-3.5" />} confirmDisabled={!resolveInput.trim()} confirmLoading={resolveMutation.isPending} onConfirm={() => resolveMutation.mutate()} />}
      >
        <div className="space-y-3">
          <Textarea
            rows={4} autoFocus value={resolveInput} onChange={e => setResolveInput(e.target.value)}
            onKeyDown={e => { if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && resolveInput.trim() && !resolveMutation.isPending) { e.preventDefault(); resolveMutation.mutate(); } }}
            placeholder={t('campaign.targets.resolvePlaceholder')} className="font-mono text-xs"
          />
          {resolveResult && (
            <div className="space-y-2 text-xs">
              <div className="font-medium text-ink">{t('campaign.targets.resolvedCount', { matched: resolveResult.matches.length, unmatched: resolveResult.unmatched.length })}</div>
              {resolveResult.matches.length > 0 && (
                <div className="max-h-40 divide-y divide-border overflow-y-auto overscroll-contain rounded-lg border border-border">
                  {resolveResult.matches.map(m => (
                    <div key={`${m.person_id}-${m.address}`} className="flex items-center justify-between gap-2 px-3 py-1.5">
                      <span className="truncate font-mono text-ink">{m.address}</span>
                      <span className="shrink-0 text-ink-muted">{m.display_name || '—'}</span>
                    </div>
                  ))}
                </div>
              )}
              {resolveResult.unmatched.length > 0 && (
                <div className="rounded-lg border border-warning-border bg-warning-soft/30 p-2 font-mono text-[11px] text-warning-ink">{resolveResult.unmatched.join(', ')}</div>
              )}
            </div>
          )}
        </div>
      </Modal>
    </>
  );
}
