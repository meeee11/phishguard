import { useEffect, useMemo, useRef, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { Building2, CheckCircle2, Copy, Download, ExternalLink, GitCompareArrows, Plus, Trash2, UserPlus } from 'lucide-react';
import { toast } from 'sonner';
import {
  addRosterVersionMembers, batchRemoveRosterVersionMembers, createRosterVersion, deleteRosterVersion,
  diffRosterVersions, downloadRosterVersionCsv, getPerson, getRoster, getRosterVersion,
  getRosterVersionUsage, listOrgUnitMembers, listOrgUnits, listPeople, listRosterVersionMembers,
  publishRosterVersion, removeRosterVersionMember,
} from '@/api/audience';
import { getErrorMessage } from '@/api/client';
import type { AddressResponse, PersonResponse, RosterMemberResponse } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import {
  Badge, Button, Card, CardHeader, CardTitle, Combobox, EmptyState, Field, IconButton, Input,
  LoadErrorAlert, Modal, ModalFooter, PageContainer, PageHeader, QueryBoundary, SearchInput, Select, Spinner,
} from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { exportSelectedCsv } from '@/lib/csv';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { formatDateTime } from '@/lib/format';
import { invalidateQueryKeys, useAppMutation } from '@/lib/useAppMutation';
import { useBatchAction } from '@/lib/useBatchAction';
import { useConfirmAction, useConfirmDelete } from '@/lib/useConfirmAction';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { useTableState } from '@/lib/useTableState';
import { useVirtualWindow } from '@/lib/useVirtualWindow';
import { ActiveBadge, AudienceTableSurface, PersonIdentity, SelectionCsvBar } from './audienceShared';
import { toOrgOptions, toVersionOptions } from './audienceUtils';

function DiffColumn({
  title, emptyText, sign, tone, members,
}: { title: string; emptyText: string; sign: '+' | '-'; tone: 'success' | 'danger'; members: RosterMemberResponse[] }) {
  const isAdd = tone === 'success';
  const { containerRef, virtualized, startIndex, endIndex, topSpacerHeight, bottomSpacerHeight, onScroll } =
    useVirtualWindow<HTMLDivElement>({ itemCount: members.length, estimateRowHeight: 22, overscan: 10, threshold: 60, fallbackViewportHeight: 224 });
  const visible = virtualized ? members.slice(startIndex, endIndex) : members;
  return (
    <div className={cn('rounded-lg border p-3', isAdd ? 'border-success-border/60 bg-success-soft/25' : 'border-danger-border/60 bg-danger-soft/25')}>
      <div className="mb-2 flex items-center justify-between text-xs font-semibold text-ink">
        <span>{title}</span><Badge size="sm" tone={tone}>{sign}{members.length}</Badge>
      </div>
      <div ref={containerRef} onScroll={virtualized ? onScroll : undefined} className="max-h-56 space-y-1.5 overflow-y-auto overscroll-contain text-xs">
        {members.length === 0 ? <div className="py-4 text-center text-ink-muted">{emptyText}</div> : (
          <>
            {topSpacerHeight > 0 && <div style={{ height: topSpacerHeight }} aria-hidden="true" />}
            {visible.map(m => (
              <div key={m.person_id} className={cn('truncate font-mono', isAdd ? 'text-success-ink' : 'text-danger-ink')}>
                {sign} {m.address} {m.display_name ? `(${m.display_name})` : ''}
              </div>
            ))}
            {bottomSpacerHeight > 0 && <div style={{ height: bottomSpacerHeight }} aria-hidden="true" />}
          </>
        )}
      </div>
    </div>
  );
}

export function RosterDetailPage() {
  const { id = '' } = useParams();
  const { t } = useT();
  const qc = useQueryClient();
  const confirmRun = useConfirmAction();
  const confirmDelete = useConfirmDelete();
  const verErrs = useFieldErrors<'note' | 'person_ids'>();

  const [selectedVid, setSelectedVid] = useState('');
  const rosterQuery = useQuery({ queryKey: queryKeys.rosters.detail(id), queryFn: () => getRoster(id), enabled: Boolean(id) });
  const versions = rosterQuery.data?.versions ?? [];
  const effectiveVid = versions.some(v => v.id === selectedVid) ? selectedVid : (versions[0]?.id ?? '');

  const memberTbl = useTableState('roster-version-members', 25, { resetKey: effectiveVid });
  const pickerTbl = useTableState('roster-people-picker', 10);

  const [newVer, setNewVer] = useState({ open: false, note: '', cloneVid: '', importOrgId: '', importing: false });
  const [newVerPersonIds, setNewVerPersonIds] = useState<string[]>([]);
  const newVerPersonIdsRef = useRef<string[]>([]);
  useEffect(() => { newVerPersonIdsRef.current = newVerPersonIds; }, [newVerPersonIds]);
  const [addMembersOpen, setAddMembersOpen] = useState(false);
  const [pickedPersonIds, setPickedPersonIds] = useState<string[]>([]);
  const [addressOverrides, setAddressOverrides] = useState<Record<string, string>>({});
  const [loadedAddresses, setLoadedAddresses] = useState<Record<string, AddressResponse[]>>({});
  const [diff, setDiff] = useState({ open: false, from: '', to: '' });

  const importSessionRef = useRef(0);
  useEffect(() => {
    importSessionRef.current += 1;
    setSelectedVid('');
    setNewVer({ open: false, note: '', cloneVid: '', importOrgId: '', importing: false });
    setNewVerPersonIds([]);
    setAddMembersOpen(false);
    setPickedPersonIds([]);
    setAddressOverrides({});
    setDiff({ open: false, from: '', to: '' });
  }, [id]);

  const { setSearchReset: resetMemberSearch } = memberTbl;
  useEffect(() => { resetMemberSearch(''); }, [effectiveVid, resetMemberSearch]);

  const membersQuery = useQuery({
    queryKey: queryKeys.rosterVersions.members(effectiveVid, memberTbl.page, memberTbl.pageSize, memberTbl.debouncedSearch),
    queryFn: () => listRosterVersionMembers(effectiveVid, memberTbl.page, memberTbl.pageSize, memberTbl.debouncedSearch),
    enabled: Boolean(effectiveVid), placeholderData: prev => prev,
  });
  const allVersionMembersQuery = useQuery({
    queryKey: queryKeys.rosterVersions.detail(effectiveVid),
    queryFn: () => getRosterVersion(effectiveVid),
    enabled: addMembersOpen && Boolean(effectiveVid),
  });
  const existingMemberIdSet = useMemo(() => {
    const list = allVersionMembersQuery.data?.members ?? membersQuery.data?.data ?? [];
    return new Set(list.map(m => m.person_id));
  }, [allVersionMembersQuery.data?.members, membersQuery.data?.data]);
  const usageQuery = useQuery({ queryKey: queryKeys.rosterVersions.usage(effectiveVid), queryFn: () => getRosterVersionUsage(effectiveVid), enabled: Boolean(effectiveVid) });
  const orgUnitsQuery = useQuery({ queryKey: queryKeys.orgUnits.picker, queryFn: () => listOrgUnits(false), enabled: newVer.open });
  const peoplePickerQuery = useQuery({
    queryKey: queryKeys.people.picker(pickerTbl.page, pickerTbl.pageSize, pickerTbl.debouncedSearch),
    queryFn: () => listPeople(pickerTbl.page, pickerTbl.pageSize, { q: pickerTbl.debouncedSearch }),
    enabled: addMembersOpen || newVer.open, placeholderData: prev => prev,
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

  const diffQuery = useQuery({
    queryKey: queryKeys.rosterVersions.diff(diff.from, diff.to),
    queryFn: () => diffRosterVersions(diff.from, diff.to),
    enabled: diff.open && Boolean(diff.from) && Boolean(diff.to) && diff.from !== diff.to,
  });

  const importSourceMembers = async (loadIds: () => Promise<string[]>) => {
    const session = importSessionRef.current;
    setNewVer(s => ({ ...s, importing: true }));
    try {
      const loaded = await loadIds();
      if (importSessionRef.current !== session) return;
      const merged = Array.from(new Set([...newVerPersonIdsRef.current, ...loaded]));
      newVerPersonIdsRef.current = merged;
      setNewVerPersonIds(merged);
      verErrs.clearField('person_ids');
      toast.success(t('roster.detail.verMembersHint', { count: merged.length }));
    } catch (err) {
      if (importSessionRef.current === session) toast.error(getErrorMessage(err));
    } finally {
      if (importSessionRef.current === session) setNewVer(s => ({ ...s, importing: false }));
    }
  };

  const versionInvalidate = [queryKeys.rosterVersions.all(effectiveVid), queryKeys.rosters.detail(id)] as const;
  const createVerMutation = useAppMutation({
    mutationFn: () => createRosterVersion(id, { note: newVer.note.trim(), person_ids: newVerPersonIds, members: [] }),
    successToast: created => t('roster.detail.createdVerToast', { no: created.version_no }), invalidate: [queryKeys.rosters.detail(id)],
    onSuccess: created => { verErrs.clearAll(); setNewVer({ open: false, note: '', cloneVid: '', importOrgId: '', importing: false }); setNewVerPersonIds([]); setSelectedVid(created.id); },
    onError: err => verErrs.setFromError(err),
  });
  const publishMutation = useAppMutation({ mutationFn: (vid: string) => publishRosterVersion(vid), successToast: t('roster.detail.publishedToast'), invalidate: versionInvalidate });
  const addMembersMutation = useAppMutation({
    mutationFn: () =>
      pickedPersonIds.some(pid => Boolean(addressOverrides[pid]))
        ? addRosterVersionMembers(effectiveVid, [], pickedPersonIds.map(pid => ({ person_id: pid, address_id: addressOverrides[pid] ?? '' })))
        : addRosterVersionMembers(effectiveVid, pickedPersonIds),
    successToast: res => t('roster.detail.addedMembersToast', { count: res.added }), invalidate: versionInvalidate,
    onSuccess: () => { setPickedPersonIds([]); setAddressOverrides({}); setAddMembersOpen(false); },
  });
  const removeMemberMutation = useAppMutation({ mutationFn: (pid: string) => removeRosterVersionMember(effectiveVid, pid), successToast: t('roster.detail.removedMemberToast'), invalidate: versionInvalidate });
  const { mutate: removeMemberMutate } = removeMemberMutation;

  const batchRemove = useBatchAction({
    execute: pids => batchRemoveRosterVersionMembers(effectiveVid, pids),
    onDone: () => { memberTbl.setSelectedIds([]); invalidateQueryKeys(qc, ...versionInvalidate); },
  });

  const activeVersion = useMemo(() => (rosterQuery.data?.versions ?? []).find(v => v.id === effectiveVid), [rosterQuery.data?.versions, effectiveVid]);

  const memberColumns = useMemo<ColumnDef<RosterMemberResponse, unknown>[]>(
    () => [
      { accessorKey: 'display_name', header: t('audience.people.nameLabel'), cell: ({ row }) => <span className="font-medium text-ink">{row.original.display_name || '—'}</span> },
      { accessorKey: 'address', header: t('campaign.detail.targets.col.email'), cell: ({ row }) => <span className="font-mono text-xs text-ink-secondary">{row.original.address}</span> },
      { accessorKey: 'status', header: t('common.status'), cell: ({ row }) => <ActiveBadge active={row.original.status === 'active'} /> },
      {
        id: 'actions', header: t('common.actions'), enableSorting: false,
        cell: ({ row }) => activeVersion?.editable ? (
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
        ) : null,
      },
    ],
    [activeVersion?.editable, confirmRun, removeMemberMutate, t],
  );

  const orgCol: ColumnDef<PersonResponse, unknown> = useMemo(
    () => ({ accessorKey: 'org_path', header: t('audience.people.col.org'), cell: ({ row }) => <span className="text-xs text-ink-secondary">{row.original.org_path || t('audience.people.unassigned')}</span> }),
    [t],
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
              <PersonIdentity compact name={hasMulti ? '' : p.display_name} email={hasMulti ? (p.display_name || p.primary_address) : p.primary_address} badge={alreadyIn && <Badge size="sm" tone="neutral">{t('roster.detail.alreadyInVersion')}</Badge>} />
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
      orgCol,
    ],
    [addressOverrides, existingMemberIdSet, loadedAddresses, orgCol, t],
  );

  const newVerPeopleColumns = useMemo<ColumnDef<PersonResponse, unknown>[]>(
    () => [{ accessorKey: 'display_name', header: t('audience.people.col.person'), cell: ({ row }) => <PersonIdentity compact name={row.original.display_name} email={row.original.primary_address} /> }, orgCol],
    [orgCol, t],
  );

  const sharedPickerProps = {
    tbl: pickerTbl, query: peoplePickerQuery, rowKey: (p: PersonResponse) => p.id, className: 'shadow-none', skeletonRows: 4,
    toolbar: <SearchInput value={pickerTbl.search} onChange={pickerTbl.setSearchReset} placeholder={t('audience.people.searchPlaceholder')} className="w-full" />,
  };

  return (
    <PageContainer>
      <QueryBoundary isLoading={rosterQuery.isLoading} error={rosterQuery.error} data={rosterQuery.data} onRetry={() => void rosterQuery.refetch()}>
        {({ roster, versions }) => {
          const versionOptions = toVersionOptions(versions, t);
          const usageCampaigns = usageQuery.data?.campaigns ?? [];
          return (
            <>
              <PageHeader
                backTo="/targets?tab=rosters" backLabel={t('audience.tab.rosters')} title={roster.name} description={roster.notes || t('roster.detail.subtitle')}
                actions={
                  <>
                    {versions.length >= 2 && (
                      <Button variant="secondary" size="sm" onClick={() => setDiff({ open: true, from: versions[1]!.id, to: versions[0]!.id })}>
                        <GitCompareArrows className="h-3.5 w-3.5" />{t('audience.rosters.diff')}
                      </Button>
                    )}
                    <Button
                      variant="primary" size="sm"
                      onClick={() => { verErrs.clearAll(); setNewVerPersonIds([]); pickerTbl.setSearchReset(''); setNewVer({ open: true, note: '', cloneVid: '', importOrgId: '', importing: false }); }}
                    >
                      <Plus className="h-3.5 w-3.5" />{t('audience.rosters.newVersion')}
                    </Button>
                  </>
                }
              />

              <div className="grid gap-6 @4xl/page:grid-cols-12">
                <Card className="self-start @4xl/page:col-span-4">
                  <CardHeader><CardTitle>{t('roster.detail.historyTitle', { count: versions.length })}</CardTitle></CardHeader>
                  <div className="divide-y divide-border">
                    {versions.length === 0 ? <EmptyState title={t('roster.detail.noVersions')} className="py-8" /> : versions.map(ver => (
                      <button
                        key={ver.id} type="button" aria-current={effectiveVid === ver.id ? 'true' : undefined} onClick={() => setSelectedVid(ver.id)}
                        className={cn('flex w-full items-center justify-between gap-2 px-4 py-3 text-left transition-colors hover:bg-surface-hover', effectiveVid === ver.id && 'bg-brand-soft/45')}
                      >
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-2">
                            <span className="font-mono text-sm font-semibold text-ink">v{ver.version_no}</span>
                            <Badge size="sm" tone={ver.status === 'published' ? 'success' : 'neutral'}>{ver.status === 'published' ? t('roster.detail.statusPublished') : t('roster.detail.statusDraft')}</Badge>
                          </div>
                          <div className="mt-0.5 text-xs text-ink-muted tnum">{t('campaign.wizard.memberCount', { count: ver.member_count })} · {formatDateTime(ver.created_at)}</div>
                          {ver.note && <div className="mt-0.5 truncate text-[11px] text-ink-muted" title={ver.note}>{ver.note}</div>}
                        </div>
                      </button>
                    ))}
                  </div>
                </Card>

                <div className="space-y-4 @4xl/page:col-span-8">
                  {activeVersion && (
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
                  )}

                  <AudienceTableSurface
                    tbl={memberTbl} query={membersQuery} hideFooter={!activeVersion} rowKey={m => m.person_id} columns={memberColumns}
                    toolbar={
                      activeVersion ? (
                        <>
                          <div className="flex flex-wrap items-center gap-2 text-xs font-semibold text-ink">
                            <span>{t('roster.detail.membersHeader', { no: activeVersion.version_no })}</span>
                            <Badge size="sm" tone="neutral">{t('campaign.wizard.memberCount', { count: activeVersion.member_count })}</Badge>
                            <SearchInput value={memberTbl.search} onChange={memberTbl.setSearchReset} placeholder={t('audience.people.searchPlaceholder')} className="w-48 font-normal" />
                          </div>
                          <div className="flex flex-wrap items-center gap-2">
                            <Button size="sm" variant="secondary" onClick={() => { void downloadRosterVersionCsv(activeVersion.id).catch(err => toast.error(getErrorMessage(err))); }}><Download className="h-3.5 w-3.5" />{t('audience.people.exportCsv')}</Button>
                            {activeVersion.editable && (
                              <Button size="sm" variant="secondary" onClick={() => { setPickedPersonIds([]); setAddressOverrides({}); pickerTbl.setSearchReset(''); setAddMembersOpen(true); }}><UserPlus className="h-3.5 w-3.5" />{t('roster.detail.addMembers')}</Button>
                            )}
                            {activeVersion.status === 'draft' && (
                              <>
                                <Button
                                  size="sm" variant="soft" loading={publishMutation.isPending}
                                  onClick={() => confirmRun({ title: t('roster.detail.publishConfirmTitle'), description: t('roster.detail.publishConfirmDesc', { no: activeVersion.version_no }), confirmLabel: t('roster.detail.publishLock') }, () => publishMutation.mutate(activeVersion.id))}
                                >
                                  <CheckCircle2 className="h-3.5 w-3.5" />{t('roster.detail.publishLock')}
                                </Button>
                                <IconButton
                                  size="icon" variant="dangerOutline" label={t('roster.detail.deleteDraftTitle')}
                                  onClick={() => {
                                    const baseDesc = t('roster.detail.deleteDraftConfirm', { no: activeVersion.version_no });
                                    void confirmDelete({
                                      title: t('roster.detail.deleteDraftTitle'),
                                      description: usageCampaigns.length > 0 ? `${t('roster.detail.deleteInUseWarn', { count: usageCampaigns.length })} ${baseDesc}` : baseDesc,
                                      run: () => deleteRosterVersion(activeVersion.id),
                                      invalidate: [queryKeys.rosters.detail(id)],
                                      onDeleted: () => setSelectedVid(''),
                                    });
                                  }}
                                >
                                  <Trash2 className="h-3.5 w-3.5" />
                                </IconButton>
                              </>
                            )}
                          </div>
                        </>
                      ) : <span className="text-xs text-ink-muted">{t('roster.detail.selectVersionPrompt')}</span>
                    }
                    selectionBar={
                      <SelectionCsvBar
                        count={memberTbl.selectedIds.length} onClear={() => memberTbl.setSelectedIds([])}
                        onExport={() => exportSelectedCsv(memberTbl.selectedIds, membersQuery.data?.data ?? [], m => m.person_id, `roster_${effectiveVid}_members_selected.csv`, [t('audience.people.nameLabel'), t('campaign.detail.targets.col.email')], m => [m.display_name || '', m.address])}
                        afterExport={
                          activeVersion?.editable && (
                            <Button
                              size="xs" variant="dangerOutline" loading={batchRemove.pending}
                              onClick={() => memberTbl.selectedIds.length > 0 && confirmRun({ title: t('common.batchDeleteConfirmTitle', { count: memberTbl.selectedIds.length }), description: t('audience.roster.batchRemoveConfirm', { count: memberTbl.selectedIds.length }), confirmLabel: t('common.delete'), danger: true }, () => batchRemove.run(memberTbl.selectedIds))}
                            >
                              <Trash2 className="h-3 w-3" />{t('common.batchDelete')}
                            </Button>
                          )
                        }
                      />
                    }
                    emptyState={
                      <EmptyState
                        title={memberTbl.debouncedSearch.trim() ? t('common.noResults') : t('roster.detail.noMembers')}
                        action={memberTbl.debouncedSearch.trim() ? <Button size="sm" variant="secondary" onClick={() => memberTbl.setSearch('')}>{t('common.resetFilters')}</Button> : undefined}
                        className="py-10"
                      />
                    }
                  />
                </div>
              </div>

              <Modal
                open={newVer.open} dirty={Boolean(newVer.note.trim() || newVerPersonIds.length > 0) && !createVerMutation.isPending} onOpenChange={open => setNewVer(s => ({ ...s, open }))} title={t('roster.detail.newVerTitle')} size="lg"
                footer={<ModalFooter confirmLabel={t('common.create')} confirmDisabled={newVerPersonIds.length === 0} confirmLoading={createVerMutation.isPending} onConfirm={() => createVerMutation.mutate()} />}
              >
                <div className="space-y-4">
                  <Field label={t('roster.detail.verNoteLabel')} error={verErrs.errors.note}>
                    <Input value={newVer.note} hasError={Boolean(verErrs.errors.note)} onChange={e => { setNewVer(s => ({ ...s, note: e.target.value })); verErrs.clearField('note'); }} placeholder={t('roster.detail.verNotePlaceholder')} />
                  </Field>
                  <div className="grid gap-3 rounded-lg border border-border bg-surface-muted/30 p-3 sm:grid-cols-2">
                    {versions.length > 0 && (
                      <Field label={t('audience.roster.cloneFrom')}>
                        <div className="flex items-center gap-1.5">
                          <Select size="sm" value={newVer.cloneVid} onValueChange={cloneVid => setNewVer(s => ({ ...s, cloneVid }))} allowEmpty emptyLabel={t('common.none')} options={versionOptions} className="min-w-0 flex-1" />
                          <Button size="sm" variant="secondary" disabled={!newVer.cloneVid || newVer.importing} loading={newVer.importing} onClick={() => void importSourceMembers(async () => ((await getRosterVersion(newVer.cloneVid)).members ?? []).map(m => m.person_id))}><Copy className="h-3.5 w-3.5" /></Button>
                        </div>
                      </Field>
                    )}
                    <Field label={t('audience.roster.importOrg')}>
                      <div className="flex items-center gap-1.5">
                        <Combobox size="sm" value={newVer.importOrgId} onValueChange={importOrgId => setNewVer(s => ({ ...s, importOrgId }))} allowEmpty emptyLabel={t('common.none')} searchPlaceholder={t('audience.people.searchOrg')} className="min-w-0 flex-1" options={toOrgOptions(orgUnitsQuery.data?.units ?? [], u => ({ badge: t('campaign.wizard.memberCount', { count: u.member_count }) }))} />
                        <Button size="sm" variant="secondary" disabled={!newVer.importOrgId || newVer.importing} loading={newVer.importing} onClick={() => void importSourceMembers(async () => (await fetchAllPages((p, s) => listOrgUnitMembers(newVer.importOrgId, p, s, '', true), { pageSize: 100, maxPages: 100 })).map(p => p.id))}><Building2 className="h-3.5 w-3.5" /></Button>
                      </div>
                    </Field>
                  </div>
                  <Field label={t('roster.detail.verMembersLabel')} required hint={t('roster.detail.verMembersHint', { count: newVerPersonIds.length })} error={verErrs.errors.person_ids}>
                    <AudienceTableSurface
                      {...sharedPickerProps} tableWrapClassName="max-h-64 overflow-y-auto overscroll-contain"
                      selectedIds={newVerPersonIds} onSelectionChange={ids => { setNewVerPersonIds(ids); verErrs.clearField('person_ids'); }}
                      emptyState={<EmptyState title={t('audience.people.empty')} className="py-6" />} columns={newVerPeopleColumns}
                    />
                  </Field>
                </div>
              </Modal>

              <Modal
                open={addMembersOpen} dirty={pickedPersonIds.length > 0 && !addMembersMutation.isPending} onOpenChange={setAddMembersOpen} title={t('roster.detail.addMembersTitle')} description={t('roster.detail.addMembersDesc')} size="lg"
                footer={<ModalFooter confirmLabel={t('roster.detail.addSelected', { count: pickedPersonIds.length })} confirmDisabled={pickedPersonIds.length === 0} confirmLoading={addMembersMutation.isPending} onConfirm={() => addMembersMutation.mutate()} />}
              >
                <AudienceTableSurface
                  {...sharedPickerProps} tableWrapClassName="max-h-72 overflow-y-auto overscroll-contain"
                  selectedIds={pickedPersonIds} onSelectionChange={ids => setPickedPersonIds(ids.filter(pid => !existingMemberIdSet.has(pid)))}
                  emptyState={<EmptyState title={t('roster.detail.noMatchPeople')} className="py-6" />} columns={addPeopleColumns}
                />
              </Modal>

              <Modal open={diff.open} onOpenChange={open => setDiff(s => ({ ...s, open }))} title={t('roster.detail.diffTitle')} size="lg" footer={<ModalFooter onCancel={() => setDiff(s => ({ ...s, open: false }))} cancelLabel={t('common.close')} />}>
                <div className="space-y-4">
                  <div className="grid gap-3 sm:grid-cols-2">
                    <Field label={t('roster.detail.diffFrom')}><Select value={diff.from} onValueChange={from => setDiff(s => ({ ...s, from }))} options={versionOptions} /></Field>
                    <Field label={t('roster.detail.diffTo')}><Select value={diff.to} onValueChange={to => setDiff(s => ({ ...s, to }))} options={versionOptions} /></Field>
                  </div>
                  {diff.from && diff.to && diff.from === diff.to ? (
                    <EmptyState title={t('roster.detail.diffSameError')} className="py-8" />
                  ) : diffQuery.isError ? (
                    <LoadErrorAlert error={diffQuery.error} onRetry={() => void diffQuery.refetch()} />
                  ) : diffQuery.data ? (
                    <div className="grid gap-4 sm:grid-cols-2">
                      <DiffColumn title={t('roster.detail.diffAdded')} emptyText={t('roster.detail.diffNoAdded')} sign="+" tone="success" members={diffQuery.data.added} />
                      <DiffColumn title={t('roster.detail.diffRemoved')} emptyText={t('roster.detail.diffNoRemoved')} sign="-" tone="danger" members={diffQuery.data.removed} />
                    </div>
                  ) : (
                    <div className="flex flex-col items-center justify-center gap-2 py-10 text-xs text-ink-muted"><Spinner size={20} /><span>{t('roster.detail.diffLoading')}</span></div>
                  )}
                </div>
              </Modal>
            </>
          );
        }}
      </QueryBoundary>
    </PageContainer>
  );
}
