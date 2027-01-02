import { useEffect, useMemo, useRef, useState } from 'react';
import { createOrgUnit, updateOrgUnit } from '@/api/audience';
import type { OrgUnitResponse } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Combobox, Field, Input, Modal, ModalFooter, Textarea } from '@/design-system';
import { useT } from '@/i18n';
import { useAppMutation } from '@/lib/useAppMutation';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { useSaveShortcut } from '@/lib/useSaveShortcut';
import { toOrgOptions } from './audienceUtils';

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

  const saveUnitMutation = useAppMutation({
    mutationFn: () =>
      editingUnit
        ? updateOrgUnit(editingUnit.id, { name: name.trim(), notes: notes.trim() })
        : createOrgUnit({ name: name.trim(), parent_id: parentId, kind, code: '', industry: '', notes: notes.trim() }),
    successToast: t('common.saved'),
    invalidate: [queryKeys.orgUnits.all, queryKeys.people.all, queryKeys.rosters.all],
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

  useSaveShortcut(Boolean(open && name.trim() && !saveUnitMutation.isPending), () => saveUnitMutation.mutate(), { active: open });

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
