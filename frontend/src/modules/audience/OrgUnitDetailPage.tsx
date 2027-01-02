import { Fragment, lazy, Suspense, useCallback, useEffect, useMemo, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@/design-system';
import { ChevronRight, Pencil, Trash2, UserPlus, Users } from 'lucide-react';
import {
  assignOrgUnitMembership, batchEndOrgUnitMemberships, endOrgUnitMembership,
  getOrgUnit, listOrgUnitMemberships, listOrgUnits, listPeople, promoteOrgUnitMembership,
} from '@/api/audience';
import type { MembershipResponse } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import {
  Badge, Button, Checkbox, Combobox, DatePicker, EmptyState, Field, Input,
  Modal, ModalFooter, PageContainer, PageHeader, QueryBoundary, SearchInput, Switch,
} from '@/design-system';
import { useT } from '@/i18n';
import { exportSelectedCsv } from '@/lib/csv';
import { formatDateTime, splitTokenList } from '@/lib/format';
import { invalidateQueryKeys, useAppMutation } from '@/lib/useAppMutation';
import { useBatchAction } from '@/lib/useBatchAction';
import { useConfirmAction } from '@/lib/useConfirmAction';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { useTableState } from '@/lib/useTableState';
import { ActiveBadge, AudienceTableSurface, OrgPurgeDeleteModal, PersonIdentity, SelectionCsvBar } from './audienceShared';
import { parseDateMs, parseEndOfDayMs, useOrgUnitDelete } from './audienceUtils';
import { OrgRiskTrendChart } from './OrgRiskTrendChart';

const OrgUnitFormModal = lazy(() => import('./OrgUnitFormModal').then(m => ({ default: m.OrgUnitFormModal })));

const INITIAL_ASSIGN = { personId: '', title: '', tags: '', validFrom: '', validTo: '', primary: true };

export function OrgUnitDetailPage() {
  const { t, locale } = useT();
  const { id = '' } = useParams();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const confirmRun = useConfirmAction();

  const [includeDescendants, setIncludeDescendants] = useState(true);
  const [includeEnded, setIncludeEnded] = useState(false);
  const [asOfDate, setAsOfDate] = useState('');
  const tbl = useTableState('org-unit-members', 20, { resetKey: `${id}-${includeDescendants}-${includeEnded}-${asOfDate}` });
  const [editOpen, setEditOpen] = useState(false);
  const [assignOpen, setAssignOpen] = useState(false);
  const [assign, setAssign] = useState(INITIAL_ASSIGN);
  const [pickerSearch, setPickerSearch] = useState('');
  const debouncedPickerSearch = useDebouncedValue(pickerSearch, 250);
  const [selectedPersonOpt, setSelectedPersonOpt] = useState<{ value: string; label: string; description?: string } | null>(null);
  const assignErrs = useFieldErrors<'person_id' | 'org_unit_id'>();

  useEffect(() => {
    setEditOpen(false);
    setAssignOpen(false);
    setAssign(INITIAL_ASSIGN);
    setPickerSearch('');
    setSelectedPersonOpt(null);
    assignErrs.clearAll();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);

  const onDeleted = useCallback(() => { void navigate('/targets?tab=org'); }, [navigate]);
  const orgDelete = useOrgUnitDelete(onDeleted);

  const unitQuery = useQuery({ queryKey: queryKeys.orgUnits.detail(id), queryFn: () => getOrgUnit(id), enabled: Boolean(id) });
  const allUnitsQuery = useQuery({ queryKey: queryKeys.orgUnits.picker, queryFn: () => listOrgUnits(false), enabled: editOpen });
  const asOfMs = useMemo(() => parseEndOfDayMs(asOfDate), [asOfDate]);

  const membershipsQuery = useQuery({
    queryKey: queryKeys.orgUnits.memberships(id, tbl.page, tbl.pageSize, tbl.debouncedSearch, includeDescendants, includeEnded, asOfMs ?? ''),
    queryFn: () => listOrgUnitMemberships(id, { page: tbl.page, pageSize: tbl.pageSize, q: tbl.debouncedSearch, includeDescendants, includeEnded, asOf: asOfMs }),
    enabled: Boolean(id), placeholderData: prev => prev,
  });

  const peoplePickerQuery = useQuery({
    queryKey: queryKeys.people.assignPickerSearch(debouncedPickerSearch),
    queryFn: () => listPeople(1, 50, { q: debouncedPickerSearch }),
    enabled: assignOpen,
    placeholderData: prev => prev,
  });

  const peoplePickerOptions = useMemo(() => {
    const opts = (peoplePickerQuery.data?.data ?? []).map(p => ({
      value: p.id,
      label: p.display_name ? `${p.display_name} (${p.primary_address})` : p.primary_address,
      description: p.org_path || undefined,
    }));
    if (selectedPersonOpt && assign.personId === selectedPersonOpt.value && !opts.some(o => o.value === selectedPersonOpt.value)) {
      return [selectedPersonOpt, ...opts];
    }
    return opts;
  }, [peoplePickerQuery.data?.data, selectedPersonOpt, assign.personId]);

  const assignMutation = useAppMutation({
    mutationFn: () => assignOrgUnitMembership(id, {
      person_id: assign.personId, org_unit_id: id, title: assign.title.trim(), tags: splitTokenList(assign.tags, /[,，]+/),
      valid_from: parseDateMs(assign.validFrom, false) ?? undefined, valid_to: parseDateMs(assign.validTo, true) ?? undefined, is_primary: assign.primary,
    }),
    successToast: t('orgUnit.assignToast'), invalidate: [queryKeys.orgUnits.all, queryKeys.people.all],
    onSuccess: () => { assignErrs.clearAll(); setAssignOpen(false); setAssign(INITIAL_ASSIGN); setPickerSearch(''); setSelectedPersonOpt(null); },
    onError: err => assignErrs.setFromError(err),
  });
  const endMutation = useAppMutation({
    mutationFn: ({ orgUnitId, mid }: { orgUnitId: string; mid: string }) => endOrgUnitMembership(orgUnitId, mid),
    successToast: t('orgUnit.endedToast'), invalidate: [queryKeys.orgUnits.all, queryKeys.people.all],
  });
  const promoteMutation = useAppMutation({
    mutationFn: ({ orgUnitId, mid }: { orgUnitId: string; mid: string }) => promoteOrgUnitMembership(orgUnitId, mid),
    successToast: t('orgUnit.promotedToast'), invalidate: [queryKeys.orgUnits.detail(id), queryKeys.people.all],
  });

  const { mutate: endMutate } = endMutation;
  const pendingEndId = endMutation.isPending ? endMutation.variables?.mid : undefined;
  const { mutate: promoteMutate } = promoteMutation;
  const pendingPromoteId = promoteMutation.isPending ? promoteMutation.variables?.mid : undefined;

  const batchEnd = useBatchAction({
    execute: async ids => {
      const rowsById = new Map((membershipsQuery.data?.data ?? []).map(m => [m.id, m]));
      const grouped = new Map<string, string[]>();
      for (const mid of new Set(ids)) {
        const unitId = rowsById.get(mid)?.org_unit_id || id;
        const arr = grouped.get(unitId) ?? []; arr.push(mid); grouped.set(unitId, arr);
      }
      const succeeded: string[] = []; const failed: Array<{ id: string; error: string }> = [];
      for (const [unitId, unitMemberIds] of grouped.entries()) {
        const res = await batchEndOrgUnitMemberships(unitId, unitMemberIds);
        succeeded.push(...(res.succeeded ?? [])); failed.push(...(res.failed ?? []));
      }
      return { succeeded, failed };
    },
    onDone: () => { tbl.setSelectedIds([]); invalidateQueryKeys(qc, queryKeys.orgUnits.all, queryKeys.people.all); },
  });

  const selectedActiveIds = useMemo(() => {
    const idSet = new Set(tbl.selectedIds);
    return (membershipsQuery.data?.data ?? []).filter(m => idSet.has(m.id) && m.active).map(m => m.id);
  }, [membershipsQuery.data?.data, tbl.selectedIds]);

  const unitNameFallback = unitQuery.data?.name ?? '';

  const columns = useMemo<ColumnDef<MembershipResponse, unknown>[]>(
    () => [
      {
        accessorKey: 'person_name', header: t('orgUnit.col.member'),
        cell: ({ row }) => (
          <PersonIdentity name={row.original.person_name} email={row.original.primary_address} badge={row.original.title && <Badge size="sm" tone="neutral">{row.original.title}</Badge>}>
            {(row.original.tags ?? []).length > 0 && (
              <div className="mt-1 flex flex-wrap gap-1">{(row.original.tags ?? []).map(tg => <Badge key={tg} size="sm" tone="neutral">{tg}</Badge>)}</div>
            )}
          </PersonIdentity>
        ),
      },
      {
        accessorKey: 'unit_name', header: t('orgUnit.col.unit'),
        cell: ({ row }) => (
          <div className="flex items-center gap-1.5">
            <span className="text-xs text-ink-secondary">{row.original.unit_name || unitNameFallback}</span>
            {row.original.is_primary && <Badge size="sm" tone="brand">{t('audience.risk.primaryBadge')}</Badge>}
          </div>
        ),
      },
      {
        accessorKey: 'active', header: t('orgUnit.col.status'),
        cell: ({ row }) => <ActiveBadge active={row.original.active} activeLabel={t('orgUnit.status.active')} inactiveLabel={t('orgUnit.status.ended')} />,
      },
      {
        accessorKey: 'valid_from', header: t('orgUnit.col.validFrom'),
        cell: ({ row }) => (
          <span className="font-mono text-xs whitespace-nowrap text-ink-muted tnum">
            {formatDateTime(row.original.valid_from)}{row.original.valid_to ? ` → ${formatDateTime(row.original.valid_to)}` : ''}
          </span>
        ),
      },
      {
        id: 'actions', header: t('common.actions'), enableSorting: false,
        cell: ({ row }) =>
          row.original.active ? (
            <div className="flex justify-end gap-1">
              {!row.original.is_primary && (
                <Button size="xs" variant="ghost" loading={pendingPromoteId === row.original.id} onClick={() => promoteMutate({ orgUnitId: row.original.org_unit_id || id, mid: row.original.id })}>
                  {t('orgUnit.promote')}
                </Button>
              )}
              <Button
                size="xs" variant="ghost" className="text-danger-ink hover:bg-danger-soft" loading={pendingEndId === row.original.id}
                onClick={() => confirmRun(
                  { title: t('orgUnit.removeConfirmTitle'), description: t('orgUnit.removeConfirmDesc', { name: row.original.person_name || row.original.primary_address || '' }), confirmLabel: t('orgUnit.remove'), danger: true },
                  () => endMutate({ orgUnitId: row.original.org_unit_id || id, mid: row.original.id }),
                )}
              >
                {t('orgUnit.remove')}
              </Button>
            </div>
          ) : null,
      },
    ],
    [confirmRun, endMutate, id, pendingEndId, pendingPromoteId, promoteMutate, t, unitNameFallback],
  );

  return (
    <PageContainer>
      <QueryBoundary isLoading={unitQuery.isLoading} error={unitQuery.error} data={unitQuery.data} onRetry={() => void unitQuery.refetch()}>
        {unit => {
          const pathIds = (unit.path ?? '').split('/').filter(Boolean);
          const pathNames = (unit.name_path ?? '').split(' / ').filter(Boolean);
          const hasBreadcrumbs = pathIds.length > 1 && pathIds.length === pathNames.length;
          const headerDescription = hasBreadcrumbs ? (
            <span className="inline-flex flex-wrap items-center gap-1">
              {pathIds.map((segId, idx) => (
                <Fragment key={segId}>
                  {idx > 0 && <ChevronRight className="h-3 w-3 shrink-0 text-ink-placeholder" aria-hidden />}
                  {idx < pathIds.length - 1 ? (
                    <Link to={`/org/${segId}`} className="transition-colors hover:text-brand-ink hover:underline">
                      {pathNames[idx]}
                    </Link>
                  ) : (
                    <span className="font-medium text-ink">{pathNames[idx]}</span>
                  )}
                </Fragment>
              ))}
            </span>
          ) : (
            unit.name_path || unit.notes || t('orgUnit.subtitle')
          );

          return (
          <>
            <PageHeader
              backTo="/targets?tab=org" backLabel={t('audience.tab.org')} title={unit.name} description={headerDescription}
              badge={
                <Badge tone={unit.kind === 'company' ? 'brand' : 'neutral'}>
                  {t('orgUnit.memberBadge', { kind: unit.kind === 'company' ? t('audience.org.company') : t('audience.org.department'), count: unit.member_count })}
                </Badge>
              }
              actions={
                <>
                  <Button size="sm" variant="secondary" onClick={() => setEditOpen(true)}><Pencil className="h-3.5 w-3.5" />{t('common.edit')}</Button>
                  <Button size="sm" variant="dangerOutline" onClick={() => void orgDelete.requestDelete({ id, name: unit.name })}><Trash2 className="h-3.5 w-3.5" />{t('common.delete')}</Button>
                  <Button size="sm" variant="primary" onClick={() => { assignErrs.clearAll(); setAssign(INITIAL_ASSIGN); setPickerSearch(''); setSelectedPersonOpt(null); setAssignOpen(true); }}><UserPlus className="h-3.5 w-3.5" />{t('orgUnit.assignBtn')}</Button>
                </>
              }
            />

            <OrgRiskTrendChart orgUnitId={id} />

            <AudienceTableSurface
              tbl={tbl} query={membershipsQuery} rowKey={m => m.id} columns={columns}
              toolbar={
                <>
                  <div className="flex w-full min-w-0 flex-wrap items-center gap-2 sm:w-auto">
                    <SearchInput value={tbl.search} onChange={tbl.setSearchReset} placeholder={t('orgUnit.searchPlaceholder')} className="w-full sm:w-56" />
                    <DatePicker value={asOfDate} locale={locale} size="sm" placeholder={t('orgUnit.asOfPlaceholder')} className="w-40" onChange={v => { setAsOfDate(v); tbl.setPage(1); }} />
                  </div>
                  <div className="flex flex-wrap items-center gap-4">
                    <Checkbox checked={includeDescendants} onCheckedChange={v => { setIncludeDescendants(v); tbl.setPage(1); }} label={t('orgUnit.includeDescendants')} />
                    <Checkbox checked={includeEnded} onCheckedChange={v => { setIncludeEnded(v); tbl.setPage(1); }} label={t('orgUnit.includeEnded')} />
                  </div>
                </>
              }
              selectionBar={
                <SelectionCsvBar
                  count={tbl.selectedIds.length} onClear={() => tbl.setSelectedIds([])}
                  onExport={() => exportSelectedCsv(
                    tbl.selectedIds, membershipsQuery.data?.data ?? [], m => m.id, `org_${id}_members_selected.csv`,
                    [t('orgUnit.col.member'), t('audience.people.emailLabel'), t('orgUnit.col.unit'), t('audience.org.memberTitle'), t('orgUnit.col.status'), t('orgUnit.col.validFrom')],
                    m => [m.person_name || m.primary_address || '', m.primary_address || '', m.unit_name || unit.name, m.title || '', m.active ? t('orgUnit.status.active') : t('orgUnit.status.ended'), formatDateTime(m.valid_from)],
                  )}
                  afterExport={
                    <Button
                      size="xs" variant="dangerOutline" disabled={selectedActiveIds.length === 0} loading={batchEnd.pending}
                      onClick={() => selectedActiveIds.length > 0 && confirmRun(
                        { title: t('audience.org.batchEnd', { count: selectedActiveIds.length }), description: t('audience.org.batchEndConfirm', { count: selectedActiveIds.length }), confirmLabel: t('orgUnit.remove'), danger: true },
                        () => batchEnd.run(selectedActiveIds),
                      )}
                    >
                      <Trash2 className="h-3 w-3" />{t('audience.org.batchEnd', { count: selectedActiveIds.length })}
                    </Button>
                  }
                />
              }
              emptyState={
                <EmptyState
                  icon={<Users className="h-5 w-5" />}
                  title={tbl.debouncedSearch.trim() || asOfDate ? t('common.noResults') : t('orgUnit.empty')}
                  action={
                    tbl.debouncedSearch.trim() || asOfDate ? (
                      <Button size="sm" variant="secondary" onClick={() => { tbl.setSearchReset(''); setAsOfDate(''); }}>{t('common.resetFilters')}</Button>
                    ) : undefined
                  }
                  className="py-10"
                />
              }
            />

            <Modal
              open={assignOpen} dirty={Boolean(assign.personId || assign.title.trim() || assign.tags.trim() || assign.validFrom || assign.validTo) && !assignMutation.isPending}
              onOpenChange={setAssignOpen} title={t('orgUnit.assignTitle')} description={t('orgUnit.assignDesc')}
              footer={<ModalFooter confirmDisabled={!assign.personId} confirmLoading={assignMutation.isPending} onConfirm={() => assignMutation.mutate()} />}
            >
              <div className="space-y-4">
                <Field label={t('orgUnit.assignPersonLabel')} required error={assignErrs.errors.person_id}>
                  <Combobox
                    value={assign.personId}
                    onValueChange={personId => {
                      setAssign(s => ({ ...s, personId }));
                      setSelectedPersonOpt(peoplePickerOptions.find(o => o.value === personId) ?? null);
                      assignErrs.clearField('person_id');
                    }}
                    onSearchChange={setPickerSearch}
                    shouldFilter={false}
                    searchPlaceholder={t('orgUnit.assignPersonSearch')}
                    options={peoplePickerOptions}
                  />
                </Field>
                <div className="grid gap-3 sm:grid-cols-2">
                  <Field label={t('audience.org.memberTitle')}><Input value={assign.title} onChange={e => setAssign(s => ({ ...s, title: e.target.value }))} placeholder={t('audience.org.memberTitle')} /></Field>
                  <Field label={t('audience.org.memberTags')}><Input value={assign.tags} onChange={e => setAssign(s => ({ ...s, tags: e.target.value }))} placeholder="security, finance" /></Field>
                </div>
                <div className="grid gap-3 sm:grid-cols-2">
                  <Field label={t('audience.org.memberValidFrom')}><DatePicker value={assign.validFrom} locale={locale} onChange={validFrom => setAssign(s => ({ ...s, validFrom }))} /></Field>
                  <Field label={t('audience.org.memberValidTo')}><DatePicker value={assign.validTo} locale={locale} onChange={validTo => setAssign(s => ({ ...s, validTo }))} /></Field>
                </div>
                <Switch checked={assign.primary} onCheckedChange={primary => setAssign(s => ({ ...s, primary }))} label={t('orgUnit.assignPrimary')} />
              </div>
            </Modal>

            <Suspense fallback={null}>
              {editOpen && <OrgUnitFormModal open={editOpen} onOpenChange={setEditOpen} editingUnit={unit} initialParentId={unit.parent_id} orderedUnits={allUnitsQuery.data?.units ?? []} />}
            </Suspense>
            <OrgPurgeDeleteModal target={orgDelete.purgeTarget} onClose={orgDelete.closePurge} checked={orgDelete.purgeChecked} onCheckedChange={orgDelete.setPurgeChecked} purging={orgDelete.purging} onConfirm={() => void orgDelete.confirmPurge()} />
          </>
          );
        }}
      </QueryBoundary>
    </PageContainer>
  );
}
