import { useEffect, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Plus, Star, Trash2 } from 'lucide-react';
import { createPerson, getPerson, updatePerson } from '@/api/audience';
import { getErrorMessage } from '@/api/client';
import type { AddressRequest, OrgUnitResponse, PersonResponse } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, Combobox, Field, Input, Modal, Select, Spinner, Textarea } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { IconBtn, ModalFooter } from './audienceShared';
import {
  normalizeAddressKind, splitList, toOrgOptions, useToastMutation, type EditableAddressRow,
} from './audienceUtils';

function AddressList({
  rows, showPrimary, placeholder, onUpdate, onSetPrimary, onRemove, onAdd,
}: {
  rows: EditableAddressRow[]; showPrimary?: boolean; placeholder: string;
  onUpdate: (idx: number, patch: Partial<EditableAddressRow>) => void;
  onSetPrimary?: (idx: number) => void; onRemove: (idx: number) => void; onAdd: () => void;
}) {
  const { t } = useT();
  const kindOptions = [
    { value: 'work', label: t('audience.people.addressKind.work') },
    { value: 'personal', label: t('audience.people.addressKind.personal') },
    { value: 'other', label: t('audience.people.addressKind.other') },
  ];
  return (
    <div className="space-y-2">
      {rows.map((row, idx) => (
        <div key={idx} className={cn('flex items-center gap-2', showPrimary && 'flex-wrap')}>
          <Input type="email" value={row.address} onChange={e => onUpdate(idx, { address: e.target.value })} placeholder={placeholder} className="min-w-0 flex-1 font-mono text-xs" />
          <Select size="sm" ariaLabel={t('audience.people.addressKindLabel')} value={row.kind} onValueChange={v => onUpdate(idx, { kind: normalizeAddressKind(v) })} className="w-28" options={kindOptions} />
          {showPrimary && onSetPrimary && (
            <Button size="xs" variant={row.is_primary ? 'soft' : 'ghost'} onClick={() => onSetPrimary(idx)} title={t('audience.people.setPrimaryAddress')}>
              <Star className={cn('h-3 w-3', row.is_primary && 'fill-current text-brand')} />
              {row.is_primary ? t('audience.risk.primaryBadge') : t('audience.people.setPrimaryShort')}
            </Button>
          )}
          <IconBtn label={t('common.delete')} disabled={showPrimary && rows.length <= 1} onClick={() => onRemove(idx)}><Trash2 className="h-3.5 w-3.5 text-danger" /></IconBtn>
        </div>
      ))}
      <Button size="xs" variant="secondary" onClick={onAdd}><Plus className="h-3 w-3" />{t('audience.people.addAddress')}</Button>
    </div>
  );
}

const INITIAL_PERSON = { name: '', email: '', status: 'active' as 'active' | 'disabled', orgUnitId: '', tagsText: '', notes: '' };

export function PersonFormModal({
  open, onOpenChange, editingPerson, orderedUnits,
}: { open: boolean; onOpenChange: (open: boolean) => void; editingPerson: PersonResponse | null; orderedUnits: OrgUnitResponse[] }) {
  const { t } = useT();
  const personErrs = useFieldErrors<'email' | 'addresses' | 'display_name' | 'org_unit_id' | 'notes'>();
  const [form, setForm] = useState(INITIAL_PERSON);
  const [addresses, setAddresses] = useState<EditableAddressRow[]>([]);
  const [initialAddressesSig, setInitialAddressesSig] = useState('[]');
  const [addressesSynced, setAddressesSynced] = useState(false);
  const statusTouchedRef = useRef(false);

  const detailQuery = useQuery({
    queryKey: queryKeys.people.detail(editingPerson?.id),
    queryFn: () => getPerson(editingPerson!.id),
    enabled: open && Boolean(editingPerson?.id),
  });

  useEffect(() => {
    if (!open) return;
    statusTouchedRef.current = false;
    setForm({
      name: editingPerson?.display_name ?? '', email: editingPerson?.primary_address ?? '',
      status: editingPerson?.status === 'disabled' ? 'disabled' : 'active',
      orgUnitId: editingPerson?.org_unit_id ?? '', tagsText: (editingPerson?.tags ?? []).join(', '), notes: editingPerson?.notes ?? '',
    });
    const seeded: EditableAddressRow[] = editingPerson
      ? (editingPerson.addresses ?? []).length > 0
        ? editingPerson.addresses.map(a => ({ address: a.address, kind: normalizeAddressKind(a.kind), is_primary: a.is_primary }))
        : editingPerson.primary_address ? [{ address: editingPerson.primary_address, kind: 'work', is_primary: true }] : []
      : [];
    setAddresses(seeded);
    setInitialAddressesSig(JSON.stringify(seeded));
    setAddressesSynced(!editingPerson);
    personErrs.clearAll();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, editingPerson]);

  useEffect(() => {
    if (!open || !editingPerson || addressesSynced || !detailQuery.data?.person) return;
    const p = detailQuery.data.person;
    if ((p.addresses ?? []).length > 0) {
      const loaded = p.addresses.map(a => ({ address: a.address, kind: normalizeAddressKind(a.kind), is_primary: a.is_primary }));
      setAddresses(loaded); setInitialAddressesSig(JSON.stringify(loaded));
    }
    setForm(s => ({
      ...s,
      status: statusTouchedRef.current ? s.status : p.status === 'disabled' ? 'disabled' : 'active',
      notes: p.notes && s.notes === (editingPerson.notes ?? '') ? p.notes : s.notes,
    }));
    setAddressesSynced(true);
  }, [open, editingPerson, addressesSynced, detailQuery.data]);

  const clearAddrErrs = () => { personErrs.clearField('addresses'); personErrs.clearField('email'); };
  const setPrimaryIndex = (idx: number) => { setAddresses(prev => prev.map((r, i) => ({ ...r, is_primary: i === idx }))); clearAddrErrs(); };
  const updateAddressRow = (idx: number, patch: Partial<EditableAddressRow>) => { setAddresses(prev => prev.map((r, i) => (i === idx ? { ...r, ...patch } : r))); clearAddrErrs(); };
  const addAddressRow = () => setAddresses(prev => [...prev, { address: '', kind: 'work', is_primary: prev.length === 0 }]);
  const removeAddressRow = (idx: number) => setAddresses(prev => {
    const next = prev.filter((_, i) => i !== idx);
    if (next.length > 0 && !next.some(r => r.is_primary)) next[0] = { ...next[0]!, is_primary: true };
    return next;
  });

  const validEditAddresses: AddressRequest[] = (() => {
    const cleaned = addresses.map(a => ({ address: a.address.trim(), kind: a.kind, is_primary: a.is_primary })).filter(a => a.address.length > 0);
    if (cleaned.length > 0 && !cleaned.some(a => a.is_primary)) cleaned[0] = { ...cleaned[0]!, is_primary: true };
    return cleaned;
  })();

  const savePersonMutation = useToastMutation({
    mutationFn: () => {
      if (editingPerson) {
        return updatePerson(editingPerson.id, {
          display_name: form.name.trim(), status: form.status, notes: form.notes.trim(),
          addresses: detailQuery.isError ? undefined : validEditAddresses.length > 0 ? validEditAddresses : undefined,
        });
      }
      const primaryAddr = form.email.trim();
      const extra: AddressRequest[] = addresses
        .map(a => ({ address: a.address.trim(), kind: a.kind, is_primary: false }))
        .filter(a => a.address.length > 0 && a.address.toLowerCase() !== primaryAddr.toLowerCase());
      return createPerson({
        display_name: form.name.trim(), status: 'active', notes: form.notes.trim(),
        addresses: extra.length > 0 ? [{ address: primaryAddr, kind: 'work', is_primary: true }, ...extra] : [],
        email: primaryAddr, org_unit_id: form.orgUnitId, org_path: '', title: '', tags: splitList(form.tagsText, /[,，\s]+/),
      });
    },
    successMessage: t('common.saved'),
    invalidate: [queryKeys.people.all, queryKeys.orgUnits.all],
    onSuccess: () => { personErrs.clearAll(); onOpenChange(false); },
    onError: err => personErrs.setFromError(err),
  });

  const canSave = editingPerson ? !detailQuery.isLoading && (detailQuery.isError || validEditAddresses.length > 0) : Boolean(form.email.trim());
  const isDirty = editingPerson
    ? form.name !== (editingPerson.display_name ?? '') || form.notes !== (editingPerson.notes ?? '') || form.status !== (editingPerson.status === 'disabled' ? 'disabled' : 'active') || JSON.stringify(addresses) !== initialAddressesSig
    : Boolean(form.name.trim() || form.email.trim() || form.orgUnitId || form.tagsText.trim() || form.notes.trim() || addresses.some(a => a.address.trim()));

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault();
        if (canSave && !savePersonMutation.isPending) savePersonMutation.mutate();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, canSave, savePersonMutation]);

  const onEnterSubmit = (e: React.KeyboardEvent) => {
    if (e.key === 'Enter' && canSave && !savePersonMutation.isPending) {
      e.preventDefault();
      savePersonMutation.mutate();
    }
  };

  const nameField = (
    <Field label={t('audience.people.nameLabel')} error={personErrs.errors.display_name}>
      <Input value={form.name} autoFocus={Boolean(editingPerson)} hasError={Boolean(personErrs.errors.display_name)} onChange={e => { setForm(s => ({ ...s, name: e.target.value })); personErrs.clearField('display_name'); }} onKeyDown={onEnterSubmit} placeholder={t('audience.people.namePlaceholder')} />
    </Field>
  );

  return (
    <Modal
      open={open} dirty={isDirty && !savePersonMutation.isPending} onOpenChange={onOpenChange}
      title={editingPerson ? t('audience.people.editTitle') : t('audience.people.new')} size={editingPerson ? 'lg' : 'md'}
      footer={
        <ModalFooter
          left={isDirty ? <Badge size="sm" tone="warning">{t('common.unsavedChanges')}</Badge> : undefined}
          confirmLabel={t('common.save')} confirmLoading={savePersonMutation.isPending} confirmDisabled={!canSave} onConfirm={() => savePersonMutation.mutate()}
        />
      }
    >
      <div className="space-y-4">
        {editingPerson ? (
          <>
            <div className="grid gap-3 sm:grid-cols-2">
              {nameField}
              <Field label={t('common.status')}>
                <Select value={form.status} onValueChange={v => { statusTouchedRef.current = true; setForm(s => ({ ...s, status: v === 'disabled' ? 'disabled' : 'active' })); }} options={[{ value: 'active', label: t('audience.people.statusActive') }, { value: 'disabled', label: t('audience.people.statusInactive') }]} />
              </Field>
            </div>
            <Field label={t('audience.people.addressesLabel')} required hint={t('audience.people.addressesHint')} error={personErrs.errors.addresses || personErrs.errors.email}>
              {detailQuery.isLoading ? <div className="flex items-center gap-2 rounded-lg border border-border bg-surface-muted/30 px-3 py-3 text-xs text-ink-muted"><Spinner size={14} /><span>{t('common.loading')}</span></div>
                : detailQuery.isError ? <Alert tone="warning" title={t('audience.people.addressesLoadError')}>{getErrorMessage(detailQuery.error)}</Alert>
                  : <AddressList rows={addresses} showPrimary placeholder="alice@company.com" onUpdate={updateAddressRow} onSetPrimary={setPrimaryIndex} onRemove={removeAddressRow} onAdd={addAddressRow} />}
            </Field>
          </>
        ) : (
          <>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t('audience.people.emailLabel')} required error={personErrs.errors.email}>
                <Input type="email" autoFocus value={form.email} hasError={Boolean(personErrs.errors.email)} onChange={e => { setForm(s => ({ ...s, email: e.target.value })); personErrs.clearField('email'); }} onKeyDown={onEnterSubmit} placeholder="alice@company.com" />
              </Field>
              {nameField}
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t('audience.people.orgLabel')} error={personErrs.errors.org_unit_id}>
                <Combobox value={form.orgUnitId} onValueChange={orgUnitId => { setForm(s => ({ ...s, orgUnitId })); personErrs.clearField('org_unit_id'); }} allowEmpty emptyLabel={t('audience.people.noOrg')} searchPlaceholder={t('audience.people.searchOrg')} options={toOrgOptions(orderedUnits)} />
              </Field>
              <Field label={t('audience.people.tagsLabel')}>
                <Input value={form.tagsText} onChange={e => setForm(s => ({ ...s, tagsText: e.target.value }))} placeholder={t('audience.people.tagsPlaceholder')} />
              </Field>
            </div>
            <Field label={t('audience.people.secondaryAddressesLabel')} error={personErrs.errors.addresses}>
              <AddressList rows={addresses} placeholder="alias@company.com" onUpdate={updateAddressRow} onRemove={removeAddressRow} onAdd={addAddressRow} />
            </Field>
          </>
        )}
        <Field label={t('common.remark')} error={personErrs.errors.notes}>
          <Textarea value={form.notes} hasError={Boolean(personErrs.errors.notes)} onChange={e => { setForm(s => ({ ...s, notes: e.target.value })); personErrs.clearField('notes'); }} />
        </Field>
      </div>
    </Modal>
  );
}
