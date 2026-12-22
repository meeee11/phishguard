import { useEffect, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, Copy, Flame, Gauge, KeyRound, ShieldCheck, Trash2, Undo2 } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import type { SMTPAccountResponse } from '@/api/generated';
import { getSmtpAccount } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, Field, Input, Modal, ModalClose, NumberInput, Segmented, Select, Skeleton, Switch, Textarea } from '@/design-system';
import { useT } from '@/i18n';
import { copyToClipboard } from '@/lib/clipboard';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { CustomHeadersEditor } from './CustomHeadersEditor';
import { ToggleSectionCard } from './smtpUi';
import { accountFormSig, domainFromEmail, initAccountForm, parsePort, submitAccountForm, type AccountForm, type AcctErrKey } from './smtpUtils';

type StringFormKey = { [K in keyof AccountForm]: AccountForm[K] extends string ? K : never }[keyof AccountForm];

export function SmtpAccountModal({
  open, onOpenChange, editingAccount, cloneSource = null,
}: {
  open: boolean; onOpenChange: (open: boolean) => void; editingAccount: SMTPAccountResponse | null; cloneSource?: SMTPAccountResponse | null;
}) {
  const { t } = useT();
  const qc = useQueryClient();
  const acctErrs = useFieldErrors<AcctErrKey>();
  const [form, setForm] = useState<AccountForm>(() => initAccountForm(null, null));
  const [initialSig, setInitialSig] = useState('');
  const [copiedField, setCopiedField] = useState<'host' | 'txt' | null>(null);
  const copyTimerRef = useRef<number | null>(null);

  const detailQuery = useQuery({
    queryKey: queryKeys.smtp.account(editingAccount?.id),
    queryFn: () => getSmtpAccount(editingAccount!.id),
    enabled: open && Boolean(editingAccount?.id),
  });

  useEffect(() => () => { if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current); }, []);
  useEffect(() => {
    if (!open) return;
    const next = initAccountForm(editingAccount, cloneSource);
    setForm(next); setInitialSig(accountFormSig(next)); setCopiedField(null);
    if (copyTimerRef.current !== null) { window.clearTimeout(copyTimerRef.current); copyTimerRef.current = null; }
    acctErrs.clearAll();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, editingAccount, cloneSource]);

  const patch = (p: Partial<AccountForm>, errKey?: AcctErrKey) => {
    setForm(f => ({ ...f, ...p }));
    if (errKey) acctErrs.clearField(errKey);
  };

  const handleToggleDkim = (checked: boolean) => {
    const inferred = checked && !form.dkimDomain.trim() ? domainFromEmail(form.fromAddr) : '';
    patch({ dkimEnabled: checked, ...(inferred ? { dkimDomain: inferred } : {}) });
  };

  const handleTlsModeChange = (tlsMode: string) => {
    const p = parsePort(form.portInput);
    const portInput = p === 587 || p === 465 || p === 25 ? (tlsMode === 'tls' ? '465' : tlsMode === 'none' ? '25' : '587') : form.portInput;
    patch({ tlsMode, portInput });
  };

  const handleCopy = async (text: string, field: 'host' | 'txt') => {
    if (!text) return;
    if (!(await copyToClipboard(text))) { toast.error(t('common.copyFailed')); return; }
    toast.success(t('common.copied'));
    setCopiedField(field);
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    copyTimerRef.current = window.setTimeout(() => setCopiedField(c => (c === field ? null : c)), 1800);
  };

  const saveMutation = useMutation({
    mutationFn: () => submitAccountForm(editingAccount, form),
    onSuccess: saved => {
      acctErrs.clearAll();
      if (saved?.dkim_dns_record && form.dkimPrivateKey.trim()) {
        const record = saved.dkim_dns_record;
        toast.success(t('smtp.dkim.savedWithDnsToast'), {
          duration: 10_000,
          action: { label: t('smtp.dkim.copyTxtShort'), onClick: () => { void copyToClipboard(record).then(ok => (ok ? toast.success(t('common.copied')) : toast.error(t('common.copyFailed')))); } },
        });
      } else toast.success(t('common.saved'));
      onOpenChange(false);
      void qc.invalidateQueries({ queryKey: queryKeys.smtp.all });
    },
    onError: err => { acctErrs.setFromError(err); toast.error(getErrorMessage(err)); },
  });

  const hasSavedKey = detailQuery.data?.dkim_key_set ?? editingAccount?.dkim_key_set ?? false;
  const dnsRecord = detailQuery.data?.dkim_dns_record ?? editingAccount?.dkim_dns_record ?? '';
  const effDomain = form.dkimDomain.trim() || domainFromEmail(form.fromAddr);
  const dnsHost = form.dkimSelector.trim() && effDomain ? `${form.dkimSelector.trim()}._domainkey.${effDomain}` : '';
  const showDkimFields = form.dkimEnabled || hasSavedKey || Boolean(form.dkimDomain.trim() || form.dkimSelector.trim() || form.dkimPrivateKey.trim() || acctErrs.errors.dkim_domain || acctErrs.errors.dkim_selector || acctErrs.errors.dkim_private_key);

  const textField = (
    key: StringFormKey, errKey: AcctErrKey, label: string,
    opts?: { required?: boolean; placeholder?: string; hint?: string; className?: string; mono?: boolean; type?: string; inputMode?: 'numeric'; transform?: (v: string) => string },
  ) => (
    <Field label={label} required={opts?.required} hint={opts?.hint} className={opts?.className} error={acctErrs.errors[errKey]}>
      <Input
        type={opts?.type} inputMode={opts?.inputMode} value={form[key]} hasError={Boolean(acctErrs.errors[errKey])}
        onChange={e => patch({ [key]: opts?.transform ? opts.transform(e.target.value) : e.target.value }, errKey)}
        placeholder={opts?.placeholder} className={opts?.mono ? 'font-mono' : undefined}
      />
    </Field>
  );

  const copyBtn = (kind: 'host' | 'txt', text: string, label: string, variant: 'secondary' | 'ghost') => (
    <Button type="button" size="xs" variant={variant} onClick={() => { void handleCopy(text, kind); }}>
      {copiedField === kind ? <Check className="h-3 w-3 text-success" /> : <Copy className="h-3 w-3" />}{label}
    </Button>
  );

  const isDirty = open && initialSig !== '' && accountFormSig(form) !== initialSig;
  const canSave = Boolean(form.name.trim() && form.fromAddr.trim());

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault();
        if (canSave && !saveMutation.isPending) saveMutation.mutate();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, canSave, saveMutation]);

  return (
    <Modal
      open={open} onOpenChange={onOpenChange} dirty={isDirty && !saveMutation.isPending}
      title={t(editingAccount ? 'smtp.acctModal.editTitle' : 'smtp.acctModal.createTitle')} size="lg"
      footer={
        <>
          {isDirty && <Badge size="sm" tone="warning" className="mr-auto">{t('common.unsavedChanges')}</Badge>}
          <ModalClose asChild><Button variant="secondary" size="sm">{t('common.cancel')}</Button></ModalClose>
          <Button variant="primary" size="sm" disabled={!canSave} loading={saveMutation.isPending} onClick={() => saveMutation.mutate()}>{t('common.save')}</Button>
        </>
      }
    >
      <div className="space-y-4">
        <div className="grid gap-3 sm:grid-cols-2">
          {textField('name', 'name', t('smtp.col.name'), { required: true, placeholder: t('smtp.acctModal.namePlaceholder') })}
          <Field label={t('smtp.acctModal.deliveryMode')}>
            <Segmented<string>
              value={form.mode} onChange={v => patch({ mode: v === 'direct_mx' ? 'direct_mx' : 'relay' })}
              className="h-9 w-full [&>button]:flex-1 [&>button]:justify-center"
              options={[{ value: 'relay', label: t('smtp.mode.relay') }, { value: 'direct_mx', label: t('smtp.mode.directMx') }]}
            />
          </Field>
        </div>

        <div className="grid gap-3 sm:grid-cols-2">
          {textField('fromName', 'from_name', t('smtp.acctModal.fromName'), { placeholder: t('smtp.acctModal.fromNamePlaceholder') })}
          {textField('fromAddr', 'from_address', t('smtp.acctModal.fromAddr'), { type: 'email', required: true, placeholder: 'notice@company.com', mono: true })}
        </div>

        {form.mode === 'relay' && (
          <>
            <div className="grid gap-3 sm:grid-cols-12">
              {textField('host', 'host', t('smtp.acctModal.host'), { required: true, className: 'sm:col-span-6', placeholder: 'smtp.example.com', mono: true })}
              {textField('portInput', 'port', t('smtp.acctModal.port'), { type: 'text', inputMode: 'numeric', className: 'sm:col-span-2', placeholder: '587', mono: true, transform: v => v.replace(/\D/g, '').slice(0, 5) })}
              <Field label={t('smtp.acctModal.tlsMode')} className="sm:col-span-4">
                <Select value={form.tlsMode} onValueChange={handleTlsModeChange} options={[{ value: 'starttls', label: 'STARTTLS (587)' }, { value: 'tls', label: 'SMTPS / TLS (465)' }, { value: 'none', label: t('smtp.acctModal.tlsNone') }]} />
              </Field>
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              {textField('username', 'username', t('smtp.acctModal.username'), { mono: true })}
              {textField('password', 'password', t(editingAccount ? 'smtp.acctModal.passwordKeep' : 'smtp.acctModal.password'), { type: 'password' })}
            </div>
          </>
        )}

        {textField('ehlo', 'ehlo_name', t('smtp.acctModal.ehloLabel'), { hint: t('smtp.acctModal.ehloHint'), placeholder: 'mail.company.com', mono: true })}

        <ToggleSectionCard
          icon={<ShieldCheck className="h-3.5 w-3.5 shrink-0 text-brand" />} title={t('smtp.dkim.title')} desc={t('smtp.dkim.desc')}
          badges={hasSavedKey && <Badge size="sm" tone={form.clearDkimKey ? 'warning' : 'success'}>{t(form.clearDkimKey ? 'smtp.dkim.keyPendingClearBadge' : 'smtp.dkim.keySetBadge')}</Badge>}
          checked={form.dkimEnabled} onCheckedChange={handleToggleDkim} switchLabel={t('smtp.dkim.enable')} expanded={showDkimFields}
        >
          <div className="grid gap-3 sm:grid-cols-2">
            {textField('dkimDomain', 'dkim_domain', t('smtp.dkim.domain'), { required: form.dkimEnabled, placeholder: t('smtp.dkim.domainPlaceholder'), mono: true })}
            {textField('dkimSelector', 'dkim_selector', t('smtp.dkim.selector'), { required: form.dkimEnabled, placeholder: t('smtp.dkim.selectorPlaceholder'), mono: true })}
          </div>
          <div className="space-y-1.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <label htmlFor="smtp-dkim-private-key" className="block text-xs font-medium text-ink">
                {t(hasSavedKey ? 'smtp.dkim.privateKeyKeep' : 'smtp.dkim.privateKey')}
                {form.dkimEnabled && (!hasSavedKey || form.clearDkimKey) && <span className="ml-0.5 text-danger">*</span>}
              </label>
              {hasSavedKey && (
                <Button type="button" size="xs" variant="ghost" onClick={() => patch(form.clearDkimKey ? { clearDkimKey: false } : { clearDkimKey: true, dkimPrivateKey: '' }, 'dkim_private_key')}>
                  {form.clearDkimKey ? <><Undo2 className="h-3 w-3" />{t('smtp.dkim.undoClearKey')}</> : <><Trash2 className="h-3 w-3 text-danger" /><span className="text-danger-ink">{t('smtp.dkim.clearKey')}</span></>}
                </Button>
              )}
            </div>
            <Textarea
              id="smtp-dkim-private-key" rows={4} value={form.dkimPrivateKey} disabled={form.clearDkimKey}
              hasError={Boolean(acctErrs.errors.dkim_private_key)} onChange={e => patch({ dkimPrivateKey: e.target.value }, 'dkim_private_key')}
              placeholder={t(hasSavedKey ? 'smtp.dkim.keyKeepPlaceholder' : 'smtp.dkim.keyPlaceholder')} className="min-h-[84px] font-mono text-xs"
            />
            {acctErrs.errors.dkim_private_key ? <p className="text-xs text-danger-ink" role="alert">{acctErrs.errors.dkim_private_key}</p> : <p className="text-xs text-ink-muted">{t('smtp.dkim.keyHint')}</p>}
          </div>

          {hasSavedKey && !form.clearDkimKey ? (
            detailQuery.isLoading && !dnsRecord ? <Skeleton className="h-24 rounded-lg" /> : dnsRecord ? (
              <div className="space-y-2.5 rounded-lg border border-border bg-surface p-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-1.5">
                    <KeyRound className="h-3.5 w-3.5 text-brand" />
                    <span className="text-xs font-semibold text-ink">{t('smtp.dkim.dnsTitle')}</span>
                    <Badge size="sm" tone="neutral">TXT</Badge>
                  </div>
                  {copyBtn('txt', dnsRecord, t('smtp.dkim.copyTxt'), 'secondary')}
                </div>
                <p className="text-[11px] text-ink-muted">{t('smtp.dkim.dnsHint')}</p>
                <div className="space-y-1">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[11px] font-medium text-ink-muted">{t('smtp.dkim.dnsHost')}</span>
                    {dnsHost && copyBtn('host', dnsHost, t('smtp.dkim.copyHost'), 'ghost')}
                  </div>
                  <div className="rounded-md border border-border bg-surface-muted/60 px-2.5 py-1.5 font-mono text-[11px] break-all text-ink select-all">{dnsHost || '<selector>._domainkey.<domain>'}</div>
                </div>
                <div className="space-y-1">
                  <span className="block text-[11px] font-medium text-ink-muted">{t('smtp.dkim.dnsValue')}</span>
                  <div data-testid="dkim-dns-txt-value" className="max-h-24 overflow-y-auto overscroll-contain rounded-md border border-border bg-surface-muted/60 px-2.5 py-1.5 font-mono text-[11px] leading-relaxed break-all text-ink select-all">{dnsRecord}</div>
                </div>
              </div>
            ) : null
          ) : (
            <p className="text-[11px] text-ink-muted">{t('smtp.dkim.dnsAfterSaveHint')}</p>
          )}
        </ToggleSectionCard>

        <div className="space-y-3 rounded-lg border border-border bg-surface-muted/30 p-3.5">
          <div className="space-y-0.5">
            <div className="flex items-center gap-1.5">
              <Gauge className="h-3.5 w-3.5 shrink-0 text-brand" />
              <span className="text-xs font-semibold text-ink">{t('smtp.rateLimit.title')}</span>
            </div>
            <p className="text-[11px] leading-relaxed text-ink-muted">{t('smtp.rateLimit.desc')}</p>
          </div>
          <div className="grid gap-3 sm:grid-cols-3">
            <Field label={t('smtp.rateLimit.minInterval')} hint={t('smtp.rateLimit.minIntervalHint')} error={acctErrs.errors.min_interval_sec}>
              <NumberInput min={0} max={86400} fallback={0} value={form.minIntervalSec} onValueChange={minIntervalSec => patch({ minIntervalSec }, 'min_interval_sec')} className="font-mono" />
            </Field>
            <Field label={t('smtp.rateLimit.dailyCap')} hint={t('smtp.rateLimit.dailyCapHint')} error={acctErrs.errors.daily_cap}>
              <NumberInput min={0} max={1000000} fallback={0} value={form.dailyCap} onValueChange={dailyCap => patch({ dailyCap }, 'daily_cap')} className="font-mono" />
            </Field>
            <Field label={t('smtp.rateLimit.hourlyCap')} hint={t('smtp.rateLimit.hourlyCapHint')} error={acctErrs.errors.hourly_cap}>
              <NumberInput min={0} max={1000000} fallback={0} value={form.hourlyCap} onValueChange={hourlyCap => patch({ hourlyCap }, 'hourly_cap')} className="font-mono" />
            </Field>
          </div>
        </div>

        <ToggleSectionCard
          icon={<Flame className="h-3.5 w-3.5 shrink-0 text-warning" />} title={t('smtp.warmup.title')} desc={t('smtp.warmup.desc')}
          badges={editingAccount?.warmup_enabled && editingAccount.effective_daily_cap > 0 && <Badge size="sm" tone="info">{t('smtp.warmup.effectiveCap', { cap: editingAccount.effective_daily_cap })}</Badge>}
          checked={form.warmupEnabled} onCheckedChange={warmupEnabled => patch({ warmupEnabled })} switchLabel={t('smtp.warmup.enabled')} expanded={form.warmupEnabled}
        >
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t('smtp.warmup.startCap')}><NumberInput min={1} fallback={1} value={form.warmupStartCap} onValueChange={warmupStartCap => patch({ warmupStartCap })} className="font-mono" /></Field>
            <Field label={t('smtp.warmup.dailyStep')}><NumberInput min={0} fallback={0} value={form.warmupDailyStep} onValueChange={warmupDailyStep => patch({ warmupDailyStep })} className="font-mono" /></Field>
          </div>
          {editingAccount?.warmup_enabled && <Switch checked={form.resetWarmup} onCheckedChange={resetWarmup => patch({ resetWarmup })} label={<span className="text-xs text-ink-secondary">{t('smtp.warmup.reset')}</span>} />}
        </ToggleSectionCard>

        <CustomHeadersEditor rows={form.headerRows} onChange={headerRows => patch({ headerRows }, 'custom_headers')} description={t('smtp.headers.desc')} error={acctErrs.errors.custom_headers} />

        {editingAccount && (
          <div className="space-y-1 rounded-lg border border-border bg-surface-muted/25 px-3.5 py-2.5">
            <Switch checked={form.status === 'active'} onCheckedChange={c => patch({ status: c ? 'active' : 'disabled' })} label={t('smtp.acctModal.enabledLabel')} />
            <p className="text-[11px] text-ink-muted">{t('smtp.acctModal.enabledHint')}</p>
          </div>
        )}
      </div>
    </Modal>
  );
}
