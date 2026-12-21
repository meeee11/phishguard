import { useEffect, useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { ListChecks, Pencil, Trash2 } from 'lucide-react';
import { batchDeleteRosters, createRoster, deleteRoster, listRosters, updateRoster } from '@/api/audience';
import type { OrgUnitResponse, RosterResponse } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { prefetchRoute } from '@/app/routeLoaders';
import { Badge, Button, Combobox, EmptyState, Field, Input, Modal, SearchInput, Textarea } from '@/design-system';
import { useT } from '@/i18n';
import { formatDateTime } from '@/lib/format';
import { useBatchAction } from '@/lib/useBatchAction';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { AudienceTableSurface, IconBtn, ModalFooter, SelectionCsvBar } from './audienceShared';
import {
  exportSelectedCsv, invalidateKeys, runToastAction, toOrgOptions,
  useConfirmRun, useTableState, useToastMutation,
} from './audienceUtils';

export function RostersTab({ onEditRoster }: { onEditRoster: (roster: RosterResponse) => void }) {
  const { t } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const confirmRun = useConfirmRun();
  const tbl = useTableState('audience-rosters', 20);

  const rostersQuery = useQuery({
    queryKey: queryKeys.rosters.list(tbl.page, tbl.pageSize, tbl.debouncedSearch),
    queryFn: () => listRosters(tbl.page, tbl.pageSize, tbl.debouncedSearch),
    placeholderData: prev => prev,
  });

  const batchDelete = useBatchAction({
    execute: ids => batchDeleteRosters(ids),
    onDone: () => { tbl.setSelectedIds([]); invalidateKeys(qc, queryKeys.rosters.all, queryKeys.orgUnits.all); },
  });

  const columns = useMemo<ColumnDef<RosterResponse, unknown>[]>(
    () => [
      {
        accessorKey: 'name', header: t('audience.rosters.col.name'),
        cell: ({ row }) => (
          <div>
            <div className="font-medium text-ink">{row.original.name}</div>
            {row.original.org_unit_name && <div className="text-xs text-ink-muted">{row.original.org_unit_name}</div>}
          </div>
        ),
      },
      {
        accessorKey: 'latest_version_no', header: t('audience.rosters.col.latest'),
        cell: ({ row }) => <Badge size="sm" tone="brand">{t('audience.rosters.versionBadge', { latest: row.original.latest_version_no, count: row.original.version_count })}</Badge>,
      },
      {
        accessorKey: 'updated_at', header: t('common.updatedAt'),
        cell: ({ row }) => <span className="font-mono text-xs text-ink-muted tnum">{formatDateTime(row.original.updated_at)}</span>,
      },
      {
        id: 'actions', header: t('common.actions'), enableSorting: false,
        cell: ({ row }) => (
          <div className="flex justify-end gap-1" onClick={e => e.stopPropagation()}>
            <IconBtn label={t('common.edit')} onClick={() => onEditRoster(row.original)}><Pencil className="h-3.5 w-3.5" /></IconBtn>
            <IconBtn
              label={t('common.delete')}
              onClick={() => confirmRun(
                { title: t('common.confirmDeleteTitle'), description: t('audience.rosters.deleteConfirm', { name: row.original.name }), danger: true },
                () => runToastAction(() => deleteRoster(row.original.id), t('common.deleted'), () => invalidateKeys(qc, ['rosters'], ['org-units'])),
              )}
            >
              <Trash2 className="h-3.5 w-3.5 text-danger" />
            </IconBtn>
          </div>
        ),
      },
    ],
    [confirmRun, onEditRoster, qc, t],
  );

  return (
    <AudienceTableSurface
      tbl={tbl} query={rostersQuery} showFetching rowKey={r => r.id} columns={columns}
      onRowClick={r => void navigate(`/rosters/${r.id}`)} onRowMouseEnter={r => prefetchRoute(`/rosters/${r.id}`)}
      toolbar={<SearchInput value={tbl.search} onChange={tbl.setSearchReset} placeholder={t('audience.rosters.searchPlaceholder')} className="w-full sm:w-60" />}
      selectionBar={
        <SelectionCsvBar
          count={tbl.selectedIds.length} onClear={() => tbl.setSelectedIds([])}
          onExport={() => exportSelectedCsv(
            tbl.selectedIds, rostersQuery.data?.data ?? [], r => r.id, 'rosters_selected.csv',
            [t('audience.rosters.col.name'), t('audience.people.col.org'), t('audience.rosters.col.latest'), t('common.updatedAt')],
            r => [r.name, r.org_unit_name || '', `v${r.latest_version_no} (${r.version_count})`, formatDateTime(r.updated_at)],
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
          icon={<ListChecks className="h-5 w-5" />} title={tbl.search.trim() ? t('common.noResults') : t('audience.rosters.empty')}
          action={tbl.search.trim() ? <Button size="sm" variant="secondary" onClick={() => tbl.setSearchReset('')}>{t('common.resetFilters')}</Button> : undefined}
          className="py-10"
        />
      }
    />
  );
}

export function RosterFormModal({
  open, onOpenChange, editingRoster, orderedUnits,
}: { open: boolean; onOpenChange: (open: boolean) => void; editingRoster: RosterResponse | null; orderedUnits: OrgUnitResponse[] }) {
  const { t } = useT();
  const navigate = useNavigate();
  const rosterErrs = useFieldErrors<'name' | 'org_unit_id' | 'notes'>();
  const [name, setName] = useState('');
  const [orgId, setOrgId] = useState('');
  const [notes, setNotes] = useState('');

  useEffect(() => {
    if (!open) return;
    setName(editingRoster?.name ?? ''); setOrgId(editingRoster?.org_unit_id ?? ''); setNotes(editingRoster?.notes ?? '');
    rosterErrs.clearAll();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, editingRoster]);

  const saveRosterMutation = useToastMutation({
    mutationFn: () => {
      const payload = { name: name.trim(), org_unit_id: orgId, notes: notes.trim() };
      return editingRoster ? updateRoster(editingRoster.id, payload) : createRoster(payload);
    },
    successMessage: () => (editingRoster ? t('audience.rosters.updatedToast') : t('common.created')),
    invalidate: [['rosters'], ['org-units']],
    onSuccess: saved => { rosterErrs.clearAll(); onOpenChange(false); if (!editingRoster) void navigate(`/rosters/${saved.id}`); },
    onError: err => rosterErrs.setFromError(err),
  });

  const isDirty = editingRoster
    ? name !== editingRoster.name || orgId !== (editingRoster.org_unit_id ?? '') || notes !== (editingRoster.notes ?? '')
    : Boolean(name.trim() || orgId || notes.trim());

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || document.querySelectorAll('[role="dialog"]').length > 1) return;
      if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === 's') {
        e.preventDefault();
        if (name.trim() && !saveRosterMutation.isPending) saveRosterMutation.mutate();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, name, saveRosterMutation]);

  return (
    <Modal
      open={open} dirty={isDirty && !saveRosterMutation.isPending} onOpenChange={onOpenChange}
      title={editingRoster ? t('audience.rosters.editTitle') : t('audience.rosters.new')}
      footer={
        <ModalFooter
          left={isDirty ? <Badge size="sm" tone="warning">{t('common.unsavedChanges')}</Badge> : undefined}
          confirmLabel={editingRoster ? t('common.save') : t('common.create')} confirmLoading={saveRosterMutation.isPending} confirmDisabled={!name.trim()} onConfirm={() => saveRosterMutation.mutate()}
        />
      }
    >
      <div className="space-y-4">
        <Field label={t('audience.rosters.col.name')} required error={rosterErrs.errors.name}>
          <Input
            value={name} autoFocus hasError={Boolean(rosterErrs.errors.name)}
            onChange={e => { setName(e.target.value); rosterErrs.clearField('name'); }}
            onKeyDown={e => { if (e.key === 'Enter' && name.trim() && !saveRosterMutation.isPending) { e.preventDefault(); saveRosterMutation.mutate(); } }}
            placeholder={t('audience.rosters.namePlaceholder')}
          />
        </Field>
        <Field label={t('audience.rosters.scopeOrgLabel')} error={rosterErrs.errors.org_unit_id}>
          <Combobox value={orgId} onValueChange={v => { setOrgId(v); rosterErrs.clearField('org_unit_id'); }} allowEmpty emptyLabel={t('audience.rosters.allOrgScope')} searchPlaceholder={t('audience.rosters.searchScopeOrg')} options={toOrgOptions(orderedUnits)} />
        </Field>
        <Field label={t('common.remark')} error={rosterErrs.errors.notes}>
          <Textarea value={notes} hasError={Boolean(rosterErrs.errors.notes)} onChange={e => { setNotes(e.target.value); rosterErrs.clearField('notes'); }} />
        </Field>
      </div>
    </Modal>
  );
}
