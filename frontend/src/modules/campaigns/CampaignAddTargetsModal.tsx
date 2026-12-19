import { useEffect } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { addCampaignTargets } from '@/api/campaigns';
import { ApiError, getErrorMessage } from '@/api/client';
import { queryKeys } from '@/api/queryKeys';
import { Button, Modal, useConfirm } from '@/design-system';
import { useT } from '@/i18n';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { confirmDiscard, useTargetSourceState } from './campaignHelpers';
import { TargetSourceSection } from './TargetSourceSection';

export function CampaignAddTargetsModal({ campaignId, open, onOpenChange }: { campaignId: string; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const addErrs = useFieldErrors<'addresses' | 'org_unit_id' | 'roster_version_id'>();
  const ts = useTargetSourceState();

  const resetForm = () => { ts.reset(); addErrs.clearAll(); };

  useEffect(() => {
    if (!open) { resetForm(); return; }
    addErrs.clearAll();
    ts.setRowErrors([]);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const addTargetsMutation = useMutation({
    mutationFn: () =>
      addCampaignTargets(campaignId, {
        addresses: ts.source === 'emails' ? ts.parsedEmails : [],
        person_ids: ts.source === 'people' ? ts.pickedPeople.map(p => p.id) : [],
        roster_version_id: ts.source === 'roster' ? ts.rosterVerId : '',
        org_unit_id: ts.source === 'org' ? ts.orgUnitId : '',
        include_descendants: ts.source === 'org' ? ts.includeDesc : false,
      }),
    onSuccess: res => {
      toast.success(t('campaign.detail.addedTargetsToast', { count: res.added }));
      resetForm();
      onOpenChange(false);
      void qc.invalidateQueries({ queryKey: queryKeys.campaigns.detail(campaignId) });
    },
    onError: err => {
      addErrs.setFromError(err);
      ts.setRowErrors(err instanceof ApiError && err.rowErrors?.length ? err.rowErrors : []);
      toast.error(getErrorMessage(err, t('common.opFailed')));
    },
  });

  const closeClean = () => { resetForm(); onOpenChange(false); };
  const handleCancel = () => (ts.isDirty && !addTargetsMutation.isPending ? confirmDiscard(confirm, t, closeClean) : closeClean());
  const submitDisabled =
    (ts.source === 'emails' && ts.parsedEmails.length === 0) ||
    (ts.source === 'org' && !ts.orgUnitId) ||
    (ts.source === 'roster' && !ts.rosterVerId) ||
    (ts.source === 'people' && ts.pickedPeople.length === 0);

  return (
    <Modal
      open={open}
      dirty={ts.isDirty && !addTargetsMutation.isPending}
      onOpenChange={v => { if (!v) resetForm(); onOpenChange(v); }}
      title={t('campaign.detail.addModal.title')}
      description={t('campaign.detail.addModal.desc')}
      footer={
        <>
          <Button variant="secondary" size="sm" onClick={handleCancel}>{t('common.cancel')}</Button>
          <Button variant="primary" size="sm" loading={addTargetsMutation.isPending} disabled={submitDisabled} onClick={() => addTargetsMutation.mutate()}>
            {t('common.add')}
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        <TargetSourceSection
          open={open}
          state={ts}
          emailsLabel={t('campaign.detail.addModal.emailsLabel')}
          errors={{ emails: addErrs.errors.addresses, org: addErrs.errors.org_unit_id, rosterVersion: addErrs.errors.roster_version_id }}
          onClearError={f => {
            if (f === 'all') addErrs.clearAll();
            else addErrs.clearField(f === 'emails' ? 'addresses' : f === 'org' ? 'org_unit_id' : 'roster_version_id');
          }}
        />
      </div>
    </Modal>
  );
}
