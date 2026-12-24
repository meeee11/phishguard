import { useEffect, useId, useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { MailCheck, Send, ShieldCheck } from 'lucide-react';
import { toast } from 'sonner';
import { testSendCampaign } from '@/api/campaigns';
import { getErrorMessage } from '@/api/client';
import type { Campaign, CampaignTestSendResponse } from '@/api/generated';
import { Alert, Badge, Button, Field, Input, Modal } from '@/design-system';
import { useT } from '@/i18n';
import { useFieldErrors } from '@/lib/useFieldErrors';

export function CampaignTestSendModal({ campaign, open, onOpenChange }: { campaign: Campaign; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useT();
  const formId = useId();
  const [email, setEmail] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [result, setResult] = useState<CampaignTestSendResponse | null>(null);
  const fieldErrs = useFieldErrors<'email' | 'display_name'>();
  const prereqsReady = Boolean((campaign.smtp_account_id || campaign.smtp_pool_id) && campaign.email_template_id);

  useEffect(() => {
    if (open) { setResult(null); fieldErrs.clearAll(); }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, campaign.id]);

  const sendMutation = useMutation({
    mutationFn: () => testSendCampaign(campaign.id, { email: email.trim(), display_name: displayName.trim() || undefined }),
    onMutate: () => { setResult(null); },
    onSuccess: res => {
      fieldErrs.clearAll(); setResult(res);
      if (res.success) toast.success(res.message); else toast.error(res.message);
    },
    onError: err => { fieldErrs.setFromError(err); toast.error(getErrorMessage(err, t('common.opFailed'))); },
  });

  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      title={t('campaign.testSend.title')}
      description={t('campaign.testSend.desc')}
      size="md"
      footer={
        <>
          <Button variant="secondary" size="sm" onClick={() => onOpenChange(false)}>{t('common.close')}</Button>
          <Button type="submit" form={formId} variant="primary" size="sm" disabled={!prereqsReady || !email.trim()} loading={sendMutation.isPending}>
            {!sendMutation.isPending && <Send className="h-3.5 w-3.5" />}
            {t('campaign.testSend.submit')}
          </Button>
        </>
      }
    >
      <form id={formId} onSubmit={e => { e.preventDefault(); if (prereqsReady && email.trim() && !sendMutation.isPending) sendMutation.mutate(); }} className="space-y-4">
        {!prereqsReady && <Alert tone="warning">{t('campaign.testSend.missingPrereq')}</Alert>}
        <Field label={t('campaign.testSend.emailLabel')} required error={fieldErrs.errors.email}>
          <Input type="email" required value={email} hasError={Boolean(fieldErrs.errors.email)} onChange={e => { setEmail(e.target.value); fieldErrs.clearField('email'); }} placeholder={t('campaign.testSend.emailPlaceholder')} className="font-mono text-xs" autoFocus />
        </Field>
        <Field label={t('campaign.testSend.nameLabel')} error={fieldErrs.errors.display_name}>
          <Input value={displayName} hasError={Boolean(fieldErrs.errors.display_name)} onChange={e => { setDisplayName(e.target.value); fieldErrs.clearField('display_name'); }} placeholder={t('campaign.testSend.namePlaceholder')} />
        </Field>
        {result && (
          <Alert tone={result.success ? 'success' : 'danger'}>
            <div className="space-y-2">
              <div className="flex items-center gap-1.5 font-medium">{result.success && <MailCheck className="h-4 w-4 shrink-0" />}<span>{result.message}</span></div>
              <div className="flex flex-wrap items-center gap-1.5">
                {result.smtp_account_name && <Badge tone="neutral" size="sm">{t('campaign.testSend.smtpBadge', { name: result.smtp_account_name })}</Badge>}
                <Badge tone={result.dkim_signed ? 'success' : 'neutral'} size="sm">
                  {result.dkim_signed && <ShieldCheck className="h-3 w-3" />}
                  {t(result.dkim_signed ? 'campaign.testSend.dkimSigned' : 'campaign.testSend.dkimUnsigned')}
                </Badge>
                {result.headers_applied > 0 && <Badge tone="info" size="sm">{t('campaign.testSend.headersBadge', { count: result.headers_applied })}</Badge>}
                {result.inline_qr_count > 0 && <Badge tone="info" size="sm">{t('campaign.testSend.qrBadge', { count: result.inline_qr_count })}</Badge>}
                {result.attachment_count > 0 && <Badge tone="neutral" size="sm">{t('campaign.testSend.attachmentsBadge', { count: result.attachment_count })}</Badge>}
              </div>
              {result.skipped_target_build && <p className="text-[11px] opacity-90">{t('campaign.testSend.targetBuildSkippedNote')}</p>}
            </div>
          </Alert>
        )}
      </form>
    </Modal>
  );
}
