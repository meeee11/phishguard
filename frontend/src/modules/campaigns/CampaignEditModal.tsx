import { useEffect, useRef, useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { updateCampaign } from '@/api/campaigns';
import { getErrorMessage } from '@/api/client';
import type { Campaign } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, Field, Input, Modal, Switch, Textarea, useConfirm } from '@/design-system';
import { useT } from '@/i18n';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { CustomHeadersEditor } from '@/modules/smtp/CustomHeadersEditor';
import { headersMapToRows, rowsToHeadersMap, type CustomHeaderRow } from '@/modules/smtp/customHeaders';
import { confirmDiscard, type SenderKind } from './campaignHelpers';
import { ResourceComboField, SenderPickerBox } from './campaignUi';
import { useCampaignResources } from './useCampaignResources';

export function CampaignEditModal({ campaign, open, onOpenChange }: { campaign: Campaign | null; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const hydratedIdRef = useRef<string | null>(null);
  const fieldErrs = useFieldErrors<
    'name' | 'notes' | 'email_template_id' | 'site_service_id' | 'smtp_account_id' | 'smtp_pool_id' | 'org_unit_id' | 'custom_headers'
  >();

  const [form, setForm] = useState({ name: '', notes: '', templateId: '', siteId: '', senderKind: 'account' as SenderKind, smtpAccountId: '', smtpPoolId: '', orgUnitId: '', redactPasswords: false });
  const [headerRows, setHeaderRows] = useState<CustomHeaderRow[]>([]);
  const patch = <K extends keyof typeof form>(k: K, v: (typeof form)[K]) => setForm(prev => ({ ...prev, [k]: v }));

  useEffect(() => {
    if (!open || !campaign) { hydratedIdRef.current = null; return; }
    if (hydratedIdRef.current === campaign.id) return;
    hydratedIdRef.current = campaign.id;
    fieldErrs.clearAll();
    setForm({
      name: campaign.name, notes: campaign.notes ?? '', templateId: campaign.email_template_id ?? '', siteId: campaign.site_service_id ?? '',
      senderKind: campaign.smtp_pool_id ? 'pool' : 'account', smtpAccountId: campaign.smtp_account_id ?? '', smtpPoolId: campaign.smtp_pool_id ?? '', orgUnitId: campaign.org_unit_id ?? '',
      redactPasswords: campaign.redact_passwords === 1,
    });
    setHeaderRows(headersMapToRows(campaign.custom_headers));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, campaign?.id]);

  const res = useCampaignResources(open, 'all');

  const saveMutation = useMutation({
    mutationFn: () =>
      updateCampaign(campaign!.id, {
        expected_revision: campaign!.updated_at ?? undefined,
        name: form.name.trim(), notes: form.notes.trim(), email_template_id: form.templateId, site_service_id: form.siteId,
        smtp_account_id: form.senderKind === 'account' ? form.smtpAccountId : '',
        smtp_pool_id: form.senderKind === 'pool' ? form.smtpPoolId : '',
        org_unit_id: form.orgUnitId, redact_passwords: form.redactPasswords ? 1 : 0, custom_headers: rowsToHeadersMap(headerRows),
      }),
    onSuccess: () => {
      fieldErrs.clearAll();
      toast.success(t('campaign.edit.updatedToast'));
      onOpenChange(false);
      void qc.invalidateQueries({ queryKey: queryKeys.campaigns.detail(campaign?.id) });
      void qc.invalidateQueries({ queryKey: queryKeys.campaigns.all });
    },
    onError: err => { fieldErrs.setFromError(err); toast.error(getErrorMessage(err)); },
  });

  const isDirty = Boolean(
    campaign && (
      form.name !== campaign.name || form.notes !== (campaign.notes ?? '') || form.templateId !== (campaign.email_template_id ?? '') ||
      form.siteId !== (campaign.site_service_id ?? '') ||
      (form.senderKind === 'account' ? form.smtpAccountId : '') !== (campaign.smtp_account_id ?? '') ||
      (form.senderKind === 'pool' ? form.smtpPoolId : '') !== (campaign.smtp_pool_id ?? '') ||
      form.orgUnitId !== (campaign.org_unit_id ?? '') ||
      form.redactPasswords !== (campaign.redact_passwords === 1) ||
      JSON.stringify(rowsToHeadersMap(headerRows)) !== JSON.stringify(campaign.custom_headers ?? {})
    ),
  );
  const handleCancel = () => (isDirty && !saveMutation.isPending ? confirmDiscard(confirm, t, () => onOpenChange(false)) : onOpenChange(false));

  useEffect(() => {
    if (!open || !isDirty || !form.name.trim() || !campaign || saveMutation.isPending) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault();
        saveMutation.mutate();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, isDirty, form.name, campaign, saveMutation]);

  return (
    <Modal
      open={open}
      dirty={isDirty && !saveMutation.isPending}
      onOpenChange={onOpenChange}
      title={t('campaign.edit.title')}
      description={t('campaign.edit.desc')}
      size="lg"
      footer={
        <div className="flex w-full items-center justify-between gap-2">
          <div>{isDirty && <Badge size="sm" tone="warning">{t('common.unsavedChanges')}</Badge>}</div>
          <div className="flex items-center gap-2">
            <Button variant="secondary" size="sm" onClick={handleCancel}>{t('common.cancel')}</Button>
            <Button variant="primary" size="sm" disabled={!form.name.trim() || !campaign} loading={saveMutation.isPending} onClick={() => saveMutation.mutate()}>{t('common.save')}</Button>
          </div>
        </div>
      }
    >
      <div className="space-y-4">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('common.name')} required error={fieldErrs.errors.name}>
            <Input value={form.name} hasError={Boolean(fieldErrs.errors.name)} onChange={e => { patch('name', e.target.value); fieldErrs.clearField('name'); }} />
          </Field>
          <ResourceComboField label={t('campaign.wizard.orgLabel')} error={fieldErrs.errors.org_unit_id} value={form.orgUnitId} onChange={v => { patch('orgUnitId', v); fieldErrs.clearField('org_unit_id'); }} emptyLabel={t('common.none')} searchPlaceholder={t('audience.people.searchOrg')} options={res.orgOptions} />
        </div>
        <div className="grid gap-4 sm:grid-cols-2">
          <ResourceComboField label={t('campaign.wizard.emailTemplate')} error={fieldErrs.errors.email_template_id} value={form.templateId} onChange={v => { patch('templateId', v); fieldErrs.clearField('email_template_id'); }} emptyLabel={t('common.none')} searchPlaceholder={t('campaign.wizard.searchTemplate')} options={res.templateOptions} />
          <ResourceComboField label={t('campaign.wizard.landingSite')} error={fieldErrs.errors.site_service_id} value={form.siteId} onChange={v => { patch('siteId', v); fieldErrs.clearField('site_service_id'); }} emptyLabel={t('common.none')} searchPlaceholder={t('campaign.wizard.searchSite')} options={res.siteOptions} />
        </div>
        <SenderPickerBox
          senderKind={form.senderKind} onSenderKindChange={v => patch('senderKind', v)}
          smtpAccountId={form.smtpAccountId} onSmtpAccountChange={v => { patch('smtpAccountId', v); fieldErrs.clearField('smtp_account_id'); }}
          smtpPoolId={form.smtpPoolId} onSmtpPoolChange={v => { patch('smtpPoolId', v); fieldErrs.clearField('smtp_pool_id'); }}
          smtpOptions={res.smtpOptions} poolOptions={res.poolOptions} emptyLabel={t('common.none')}
          accountError={fieldErrs.errors.smtp_account_id} poolError={fieldErrs.errors.smtp_pool_id}
        />
        <div className="flex items-start justify-between gap-4 rounded-xl border border-border bg-surface-muted/35 p-3.5">
          <div className="space-y-1">
            <div className="text-sm font-medium text-ink">{t('campaign.privacy.redactPasswords')}</div>
            <p className="text-xs leading-relaxed text-ink-muted">{t('campaign.privacy.redactPasswordsHint')}</p>
          </div>
          <Switch checked={form.redactPasswords} aria-label={t('campaign.privacy.redactPasswords')} onCheckedChange={v => patch('redactPasswords', v)} />
        </div>
        <CustomHeadersEditor rows={headerRows} onChange={next => { setHeaderRows(next); fieldErrs.clearField('custom_headers'); }} description={t('campaign.headers.desc')} error={fieldErrs.errors.custom_headers} />
        <Field label={t('common.remark')} error={fieldErrs.errors.notes}>
          <Textarea rows={3} value={form.notes} hasError={Boolean(fieldErrs.errors.notes)} onChange={e => { patch('notes', e.target.value); fieldErrs.clearField('notes'); }} />
        </Field>
      </div>
    </Modal>
  );
}
