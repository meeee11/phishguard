import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  Building2, ChevronDown, ChevronRight, ChevronsDownUp, ChevronsUpDown,
  FolderInput, FolderTree, Pencil, Plus, Trash2,
} from 'lucide-react';
import { createOrgUnit, moveOrgUnit, updateOrgUnit } from '@/api/audience';
import type { OrgUnitResponse } from '@/api/generated';
import {
  Badge, Button, Combobox, DataSurface, DatePicker, EmptyState,
  Field, Input, Modal, SearchInput, Textarea,
} from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { useVirtualWindow } from '@/lib/useVirtualWindow';
import { IconBtn, ModalFooter, OrgPurgeDeleteModal, UnitKindBadge } from './audienceShared';
import { toOrgOptions, useOrgUnitDelete, useToastMutation } from './audienceUtils';

interface OrgTreeRowProps {
  unit: OrgUnitResponse; hasChildren: boolean; isCollapsed: boolean; isSearching: boolean;
  onToggleCollapse: (id: string) => void; onNavigate: (id: string) => void;
  onCreateUnit: (parent?: OrgUnitResponse) => void; onEditUnit: (unit: OrgUnitResponse) => void;
  onMoveUnit: (unit: OrgUnitResponse) => void; onDeleteUnit: (unit: OrgUnitResponse) => void;
}

const OrgTreeRow = memo(function OrgTreeRow({
  unit, hasChildren, isCollapsed, isSearching,
  onToggleCollapse, onNavigate, onCreateUnit, onEditUnit, onMoveUnit, onDeleteUnit,
}: OrgTreeRowProps) {
  const { t } = useT();
  const cappedDepth = Math.min(unit.depth, 5);
  const isCompany = unit.kind === 'company';

  return (
    <div className="group flex items-center justify-between gap-3 px-4 py-3 transition-colors hover:bg-surface-hover/70" style={{ paddingLeft: `${16 + cappedDepth * 20}px` }}>
      <div className={cn('flex min-w-0 flex-1 items-center gap-2', cappedDepth > 0 && 'border-l border-border-strong pl-2.5')}>
        {hasChildren && !isSearching ? (
          <button
            type="button" onClick={() => onToggleCollapse(unit.id)}
            aria-expanded={!isCollapsed}
            aria-label={isCollapsed ? t('audience.org.expandNode') : t('audience.org.collapseNode')}
            className="hit-target flex h-6 w-6 shrink-0 items-center justify-center rounded-md text-ink-muted transition-colors hover:bg-surface-muted hover:text-ink"
          >
            {isCollapsed ? <ChevronRight className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
          </button>
        ) : <span className="h-6 w-6 shrink-0" aria-hidden />}
        <button type="button" onClick={() => onNavigate(unit.id)} className="flex min-w-0 flex-1 items-center gap-3 text-left">
          <span
            className={cn(
              'flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border',
              isCompany ? 'border-brand-border/60 bg-brand-soft text-brand-ink' : 'border-border bg-surface-muted text-ink-muted',
            )}
            aria-hidden
          >
            {isCompany ? <Building2 className="h-3.5 w-3.5" /> : <FolderTree className="h-3.5 w-3.5" />}
          </span>
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-2">
              <span className="truncate text-sm font-medium text-ink group-hover:text-brand-ink">{unit.name}</span>
              <UnitKindBadge kind={unit.kind} />
            </div>
            {unit.name_path && unit.depth > 0 && <div className="mt-0.5 truncate text-[11px] text-ink-muted">{unit.name_path}</div>}
          </div>
          <ChevronRight className="hidden h-4 w-4 shrink-0 text-ink-muted opacity-0 transition-opacity group-hover:opacity-100 sm:block" />
        </button>
      </div>
      <div className="flex shrink-0 items-center gap-1">
        <span className="mr-2 text-xs text-ink-muted tnum">{t('campaign.wizard.memberCount', { count: unit.member_count })}</span>
        <IconBtn label={t('audience.org.addChild')} onClick={() => onCreateUnit(unit)}><Plus className="h-3.5 w-3.5" /></IconBtn>
        {!isCompany && <IconBtn label={t('audience.org.moveAction')} onClick={() => onMoveUnit(unit)}><FolderInput className="h-3.5 w-3.5" /></IconBtn>}
        <IconBtn label={t('common.edit')} onClick={() => onEditUnit(unit)}><Pencil className="h-3.5 w-3.5" /></IconBtn>
        <IconBtn label={t('common.delete')} onClick={() => onDeleteUnit(unit)}><Trash2 className="h-3.5 w-3.5 text-danger" /></IconBtn>
      </div>
    </div>
  );
});

export function OrgTreeTab({
  orderedUnits, asOfDate = '', onAsOfDateChange, onCreateUnit, onEditUnit, onMoveUnit,
}: {
  orderedUnits: OrgUnitResponse[]; asOfDate?: string; onAsOfDateChange?: (next: string) => void;
  onCreateUnit: (parent?: OrgUnitResponse) => void; onEditUnit: (unit: OrgUnitResponse) => void;
  onMoveUnit: (unit: OrgUnitResponse) => void;
}) {
  const { t, locale } = useT();
  const navigate = useNavigate();
  const [search, setSearch] = useState('');
  const [collapsedIds, setCollapsedIds] = useState<Set<string>>(() => new Set());
  const orgDelete = useOrgUnitDelete();

  const { parentIdsWithChildren, parentById, indexedUnits } = useMemo(() => {
    const parents = new Set<string>();
    const byId = new Map<string, string>();
    const indexed = orderedUnits.map(unit => {
      if (unit.parent_id) { parents.add(unit.parent_id); byId.set(unit.id, unit.parent_id); }
      return { unit, nameLower: unit.name.toLowerCase(), pathLower: (unit.name_path ?? '').toLowerCase() };
    });
    return { parentIdsWithChildren: parents, parentById: byId, indexedUnits: indexed };
  }, [orderedUnits]);

  const toggleCollapse = useCallback((id: string) => {
    setCollapsedIds(prev => { const next = new Set(prev); if (next.has(id)) next.delete(id); else next.add(id); return next; });
  }, []);
  const handleNavigate = useCallback((id: string) => { void navigate(`/org/${id}`); }, [navigate]);
  const { requestDelete } = orgDelete;
  const onDeleteUnitClick = useCallback((u: OrgUnitResponse) => { void requestDelete(u); }, [requestDelete]);

  const trimmedSearch = search.trim();
  const isSearching = trimmedSearch.length > 0;

  const visibleUnits = useMemo(() => {
    const q = trimmedSearch.toLowerCase();
    if (q) {
      const matched: OrgUnitResponse[] = [];
      for (const entry of indexedUnits) if (entry.nameLower.includes(q) || entry.pathLower.includes(q)) matched.push(entry.unit);
      return matched;
    }
    if (collapsedIds.size === 0) return orderedUnits;
    const stateById = new Map<string, 0 | 1 | 2>();
    const chain: string[] = [];
    const out: OrgUnitResponse[] = [];
    for (const u of orderedUnits) {
      let cur = u.parent_id;
      let hidden = false;
      chain.length = 0;
      while (cur) {
        if (collapsedIds.has(cur)) { hidden = true; break; }
        const st = stateById.get(cur);
        if (st !== undefined) { hidden = st === 2; break; }
        stateById.set(cur, 0);
        chain.push(cur);
        cur = parentById.get(cur) ?? '';
      }
      const resolved: 1 | 2 = hidden ? 2 : 1;
      for (let i = 0; i < chain.length; i++) stateById.set(chain[i]!, resolved);
      if (!hidden) out.push(u);
    }
    return out;
  }, [orderedUnits, indexedUnits, trimmedSearch, collapsedIds, parentById]);

  const { containerRef, virtualized, startIndex, endIndex, topSpacerHeight, bottomSpacerHeight, onScroll } =
    useVirtualWindow<HTMLDivElement>({ itemCount: visibleUnits.length, estimateRowHeight: 58, overscan: 8, threshold: 80 });

  return (
    <>
      <DataSurface
        toolbar={
          orderedUnits.length > 0 || asOfDate ? (
            <div className="flex w-full min-w-0 flex-wrap items-center justify-between gap-2">
              <div className="flex w-full min-w-0 flex-wrap items-center gap-2 sm:w-auto">
                <SearchInput value={search} onChange={setSearch} placeholder={t('audience.org.searchPlaceholder')} className="w-full sm:w-64" />
                {onAsOfDateChange && <DatePicker value={asOfDate} locale={locale} size="sm" placeholder={t('audience.org.asOf')} className="w-44" onChange={onAsOfDateChange} />}
                {asOfDate && <Badge size="sm" tone="info">{t('audience.org.asOf')}: {asOfDate}</Badge>}
                {(isSearching || asOfDate) && visibleUnits.length > 0 && (
                  <Button size="sm" variant="ghost" onClick={() => { setSearch(''); onAsOfDateChange?.(''); }}>{t('common.resetFilters')}</Button>
                )}
              </div>
              {parentIdsWithChildren.size > 0 && !isSearching && (
                <div className="flex items-center gap-1">
                  {collapsedIds.size > 0 ? (
                    <Button size="xs" variant="ghost" onClick={() => setCollapsedIds(new Set())}><ChevronsUpDown className="h-3.5 w-3.5" />{t('audience.org.expandAll')}</Button>
                  ) : (
                    <Button size="xs" variant="ghost" onClick={() => setCollapsedIds(new Set(parentIdsWithChildren))}><ChevronsDownUp className="h-3.5 w-3.5" />{t('audience.org.collapseAll')}</Button>
                  )}
                </div>
              )}
            </div>
          ) : undefined
        }
      >
        {orderedUnits.length === 0 ? (
          <EmptyState
            icon={<Building2 className="h-5 w-5" />} title={t('audience.org.emptyTitle')} description={t('audience.org.emptyDesc')}
            action={<Button variant="primary" size="sm" onClick={() => onCreateUnit()}><Plus className="h-3.5 w-3.5" />{t('audience.org.newUnit')}</Button>}
          />
        ) : visibleUnits.length === 0 ? (
          <EmptyState
            icon={<Building2 className="h-5 w-5" />} title={t('common.noResults')}
            action={<Button variant="secondary" size="sm" onClick={() => { setSearch(''); onAsOfDateChange?.(''); }}>{t('common.resetFilters')}</Button>}
          />
        ) : (
          <div ref={containerRef} onScroll={virtualized ? onScroll : undefined} className={virtualized ? 'max-h-[72vh] overflow-y-auto overscroll-contain' : undefined}>
            {topSpacerHeight > 0 && <div style={{ height: topSpacerHeight }} aria-hidden="true" />}
            <div className="divide-y divide-border">
              {(virtualized ? visibleUnits.slice(startIndex, endIndex) : visibleUnits).map(unit => (
                <OrgTreeRow
                  key={unit.id} unit={unit} hasChildren={parentIdsWithChildren.has(unit.id)}
                  isCollapsed={collapsedIds.has(unit.id)} isSearching={isSearching}
                  onToggleCollapse={toggleCollapse} onNavigate={handleNavigate}
                  onCreateUnit={onCreateUnit} onEditUnit={onEditUnit} onMoveUnit={onMoveUnit} onDeleteUnit={onDeleteUnitClick}
                />
              ))}
            </div>
            {bottomSpacerHeight > 0 && <div style={{ height: bottomSpacerHeight }} aria-hidden="true" />}
          </div>
        )}
      </DataSurface>

      <OrgPurgeDeleteModal
        target={orgDelete.purgeTarget} onClose={orgDelete.closePurge}
        checked={orgDelete.purgeChecked} onCheckedChange={orgDelete.setPurgeChecked}
        purging={orgDelete.purging} onConfirm={() => void orgDelete.confirmPurge()}
      />
    </>
  );
}

export function OrgUnitFormModal({
  open, onOpenChange, editingUnit, initialParentId, orderedUnits,
}: {
  open: boolean; onOpenChange: (open: boolean) => void; editingUnit: OrgUnitResponse | null;
  initialParentId: string; orderedUnits: OrgUnitResponse[];
}) {
  const { t } = useT();
  const unitErrs = useFieldErrors<'name' | 'parent_id' | 'notes'>();
  const [name, setName] = useState('');
  const [parentId, setParentId] = useState('');
  const [kind, setKind] = useState<'company' | 'department'>('company');
  const [notes, setNotes] = useState('');
  const hydratedKeyRef = useRef<string | null>(null);

  useEffect(() => {
    if (!open) { hydratedKeyRef.current = null; return; }
    const key = editingUnit ? `edit:${editingUnit.id}` : `new:${initialParentId}`;
    if (hydratedKeyRef.current === key) return;
    hydratedKeyRef.current = key;
    unitErrs.clearAll();
    setName(editingUnit?.name ?? '');
    setParentId(editingUnit ? editingUnit.parent_id : initialParentId);
    setKind(editingUnit ? (editingUnit.kind === 'department' ? 'department' : 'company') : initialParentId ? 'department' : 'company');
    setNotes(editingUnit?.notes ?? '');
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, editingUnit?.id, initialParentId]);

  const saveUnitMutation = useToastMutation({
    mutationFn: () =>
      editingUnit
        ? updateOrgUnit(editingUnit.id, { name: name.trim(), notes: notes.trim() })
        : createOrgUnit({ name: name.trim(), parent_id: parentId, kind, code: '', industry: '', notes: notes.trim() }),
    successMessage: t('common.saved'),
    invalidate: [['org-units'], ['people'], ['rosters']],
    onSuccess: () => { unitErrs.clearAll(); onOpenChange(false); },
    onError: err => unitErrs.setFromError(err),
  });

  const parentOptions = useMemo(
    () => toOrgOptions(orderedUnits, u => ({ badge: u.kind === 'company' ? t('audience.org.company') : t('audience.org.department') })),
    [orderedUnits, t],
  );

  const isDirty = editingUnit
    ? name !== editingUnit.name || notes !== (editingUnit.notes ?? '')
    : Boolean(name.trim() || parentId !== initialParentId || notes.trim());

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || document.querySelectorAll('[role="dialog"]').length > 1) return;
      if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === 's') {
        e.preventDefault();
        if (name.trim() && !saveUnitMutation.isPending) saveUnitMutation.mutate();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, name, saveUnitMutation]);

  return (
    <Modal
      open={open} dirty={isDirty && !saveUnitMutation.isPending} onOpenChange={onOpenChange}
      title={editingUnit ? t('audience.org.editTitle') : t('audience.org.newUnit')}
      footer={
        <ModalFooter
          left={isDirty ? <Badge size="sm" tone="warning">{t('common.unsavedChanges')}</Badge> : undefined}
          confirmLabel={t('common.save')} confirmLoading={saveUnitMutation.isPending} confirmDisabled={!name.trim()} onConfirm={() => saveUnitMutation.mutate()}
        />
      }
    >
      <div className="space-y-4">
        <Field label={t('common.name')} required error={unitErrs.errors.name}>
          <Input
            value={name} autoFocus hasError={Boolean(unitErrs.errors.name)}
            onChange={e => { setName(e.target.value); unitErrs.clearField('name'); }}
            onKeyDown={e => { if (e.key === 'Enter' && name.trim() && !saveUnitMutation.isPending) { e.preventDefault(); saveUnitMutation.mutate(); } }}
            placeholder={t('audience.org.namePlaceholder')}
          />
        </Field>
        {!editingUnit && (
          <Field label={t('audience.org.parentLabel')} error={unitErrs.errors.parent_id}>
            <Combobox
              value={parentId} onValueChange={v => { setParentId(v); setKind(v ? 'department' : 'company'); unitErrs.clearField('parent_id'); }}
              allowEmpty emptyLabel={t('audience.org.topCompany')} searchPlaceholder={t('audience.org.searchParent')} options={parentOptions}
            />
          </Field>
        )}
        <Field label={t('common.remark')} error={unitErrs.errors.notes}>
          <Textarea value={notes} hasError={Boolean(unitErrs.errors.notes)} onChange={e => { setNotes(e.target.value); unitErrs.clearField('notes'); }} />
        </Field>
      </div>
    </Modal>
  );
}

export function MoveOrgUnitModal({
  movingUnit, onClose, orderedUnits,
}: { movingUnit: OrgUnitResponse | null; onClose: () => void; orderedUnits: OrgUnitResponse[] }) {
  const { t } = useT();
  const moveErrs = useFieldErrors<'parent_id'>();
  const [targetParentId, setTargetParentId] = useState('');

  useEffect(() => {
    if (movingUnit) { setTargetParentId(movingUnit.parent_id || ''); moveErrs.clearAll(); }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [movingUnit]);

  const moveUnitMutation = useToastMutation({
    mutationFn: () => moveOrgUnit(movingUnit!.id, targetParentId),
    successMessage: t('audience.org.movedToast'),
    invalidate: [['org-units'], ['people']],
    onSuccess: () => { moveErrs.clearAll(); onClose(); },
    onError: err => moveErrs.setFromError(err),
  });

  const moveOptions = useMemo(
    () => toOrgOptions(orderedUnits.filter(u => !movingUnit || (u.id !== movingUnit.id && !(movingUnit.path && u.path?.startsWith(`${movingUnit.path}/`))))),
    [orderedUnits, movingUnit],
  );

  const allowRootMove = movingUnit?.kind === 'company';

  return (
    <Modal
      open={movingUnit !== null} dirty={Boolean(movingUnit && targetParentId !== (movingUnit.parent_id || '')) && !moveUnitMutation.isPending}
      onOpenChange={open => { if (!open) onClose(); }}
      title={t('audience.org.moveTitle')} description={movingUnit ? t('audience.org.moveDesc', { name: movingUnit.name }) : undefined}
      footer={<ModalFooter confirmLoading={moveUnitMutation.isPending} confirmDisabled={!movingUnit || targetParentId === (movingUnit.parent_id || '') || (!allowRootMove && !targetParentId)} onConfirm={() => moveUnitMutation.mutate()} />}
    >
      <Field label={t('audience.org.moveParentLabel')} error={moveErrs.errors.parent_id}>
        <Combobox
          value={targetParentId} onValueChange={v => { setTargetParentId(v); moveErrs.clearField('parent_id'); }}
          allowEmpty={allowRootMove} emptyLabel={t('audience.org.moveToRoot')} searchPlaceholder={t('audience.people.searchOrg')} options={moveOptions}
        />
      </Field>
    </Modal>
  );
}
