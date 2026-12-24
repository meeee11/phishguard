import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Flame, Gauge, KeyRound, Send, ShieldCheck, Sparkles, Trash2, Undo2 } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import type { SMTPAccountResponse } from '@/api/generated';
import { getSmtpAccount } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, CopyButton, Field, Input, Modal, ModalClose, NumberInput, PasswordInput, Segmented, Select, Skeleton, Switch, Textarea } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { copyWithToast } from '@/lib/clipboard';
import { cn } from '@/lib/cn';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { useSaveShortcut } from '@/lib/useSaveShortcut';
import { CustomHeadersEditor } from './CustomHeadersEditor';
import { ToggleSectionCard } from './smtpUi';
import { accountFormSig, domainFromEmail, initAccountForm, parsePort, submitAccountForm, type AccountForm, type AcctErrKey } from './smtpUtils';

type StringFormKey = { [K in keyof AccountForm]: AccountForm[K] extends string ? K : never }[keyof AccountForm];

interface SmtpProviderPreset {
  id: string;
  labelKey: TranslationKey;
  host: string;
  port: string;
  tlsMode: 'tls' | 'starttls';
  securityTag: string;
  domains: readonly string[];
  dailyQuotaKey?: TranslationKey;
}

const SMTP_PROVIDER_PRESETS: readonly SmtpProviderPreset[] = [
  { id: 'qq', labelKey: 'smtp.preset.qq', host: 'smtp.qq.com', port: '465', tlsMode: 'tls', securityTag: 'SSL', domains: ['qq.com', 'foxmail.com'], dailyQuotaKey: 'smtp.preset.quotaQq' },
  { id: '163', labelKey: 'smtp.preset.163', host: 'smtp.163.com', port: '465', tlsMode: 'tls', securityTag: 'SSL', domains: ['163.com', '126.com', 'yeah.net'], dailyQuotaKey: 'smtp.preset.quota163' },
  { id: 'exmail', labelKey: 'smtp.preset.exmail', host: 'smtp.exmail.qq.com', port: '465', tlsMode: 'tls', securityTag: 'SSL', domains: ['exmail.qq.com'] },
  { id: 'aliyun', labelKey: 'smtp.preset.aliyun', host: 'smtp.qiye.aliyun.com', port: '465', tlsMode: 'tls', securityTag: 'SSL', domains: ['aliyun.com'] },
  { id: 'gmail', labelKey: 'smtp.preset.gmail', host: 'smtp.gmail.com', port: '465', tlsMode: 'tls', securityTag: 'SSL', domains: ['gmail.com', 'googlemail.com'] },
  { id: 'outlook', labelKey: 'smtp.preset.outlook', host: 'smtp.office365.com', port: '587', tlsMode: 'starttls', securityTag: 'STARTTLS', domains: ['outlook.com', 'hotmail.com', 'live.com', 'office365.com'] },
];

const QUOTA_REFERENCE_PRESETS = SMTP_PROVIDER_PRESETS.filter(
  (p): p is SmtpProviderPreset & { dailyQuotaKey: TranslationKey } => Boolean(p.dailyQuotaKey),
);

export function SmtpAccountModal({
  open, onOpenChange, editingAccount, cloneSource = null, onSavedAndTest,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  editingAccount: SMTPAccountResponse | null;
  cloneSource?: SMTPAccountResponse | null;
  onSavedAndTest?: (saved: SMTPAccountResponse) => void;
}) {
  const { t } = useT();
  const qc = useQueryClient();
  const acctErrs = useFieldErrors<AcctErrKey>();
  const [form, setForm] = useState<AccountForm>(() => initAccountForm(null, null));
  const [initialSig, setInitialSig] = useState('');

  const detailQuery = useQuery({
    queryKey: queryKeys.smtp.account(editingAccount?.id),
    queryFn: () => getSmtpAccount(editingAccount!.id),
    enabled: open && Boolean(editingAccount?.id),
  });

  useEffect(() => {
    if (!open) return;
    const next = initAccountForm(editingAccount, cloneSource);
    setForm(next); setInitialSig(accountFormSig(next));
    acctErrs.clearAll();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, editingAccount, cloneSource]);

  const patch = (p: Partial<AccountForm>, errKey?: AcctErrKey) => {
    setForm(f => ({ ...f, ...p }));
    if (errKey) acctErrs.clearField(errKey);
  };

  const applyPreset = (preset: SmtpProviderPreset) => {
    setForm(f => ({
      ...f,
      host: preset.host,
      portInput: preset.port,
      tlsMode: preset.tlsMode,
      ...(!f.username.trim() && f.fromAddr.trim() ? { username: f.fromAddr.trim() } : {}),
    }));
    acctErrs.clearField('host');
    acctErrs.clearField('port');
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

  const saveMutation = useMutation({
    mutationFn: async (andTest: boolean) => ({ saved: await submitAccountForm(editingAccount, form), andTest }),
    onSuccess: ({ saved, andTest }) => {
      acctErrs.clearAll();
      if (saved?.dkim_dns_record && form.dkimPrivateKey.trim()) {
        const record = saved.dkim_dns_record;
        toast.success(t('smtp.dkim.savedWithDnsToast'), {
          duration: 10_000,
          action: { label: t('smtp.dkim.copyTxtShort'), onClick: () => { void copyWithToast(record, t('common.copied'), t('common.copyFailed')); } },
        });
      } else toast.success(t('common.saved'));
      void qc.invalidateQueries({ queryKey: queryKeys.smtp.all });
      if (andTest && saved && onSavedAndTest) {
        onSavedAndTest(saved);
      } else {
        onOpenChange(false);
      }
    },
    onError: err => { acctErrs.setFromError(err); toast.error(getErrorMessage(err)); },
  });

  const hasSavedKey = detailQuery.data?.dkim_key_set ?? editingAccount?.dkim_key_set ?? false;
  const dnsRecord = detailQuery.data?.dkim_dns_record ?? editingAccount?.dkim_dns_record ?? '';
  const effDomain = form.dkimDomain.trim() || domainFromEmail(form.fromAddr);
  const dnsHost = form.dkimSelector.trim() && effDomain ? `${form.dkimSelector.trim()}._domainkey.${effDomain}` : '';
  const showDkimFields = form.dkimEnabled || hasSavedKey || Boolean(form.dkimDomain.trim() || form.dkimSelector.trim() || form.dkimPrivateKey.trim() || acctErrs.errors.dkim_domain || acctErrs.errors.dkim_selector || acctErrs.errors.dkim_private_key);

  const normalizedHost = form.host.trim().toLowerCase();
  const activePresetId = SMTP_PROVIDER_PRESETS.find(p => p.host === normalizedHost)?.id ?? null;
  const fromDomain = domainFromEmail(form.fromAddr);
  const suggestedPreset = !normalizedHost && fromDomain
    ? SMTP_PROVIDER_PRESETS.find(p => p.domains.includes(fromDomain)) ?? null
    : null;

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

  const isDirty = open && initialSig !== '' && accountFormSig(form) !== initialSig;
  const canSave = Boolean(form.name.trim() && form.fromAddr.trim() && (form.mode === 'direct_mx' || form.host.trim()));
  useSaveShortcut(Boolean(open && canSave && !saveMutation.isPending), () => saveMutation.mutate(false), { active: open });

  return (
    <Modal
      open={open} onOpenChange={onOpenChange} dirty={isDirty && !saveMutation.isPending}
      title={t(editingAccount ? 'smtp.acctModal.editTitle' : 'smtp.acctModal.createTitle')} size="lg"
      footer={
        <>
          {isDirty && <Badge size="sm" tone="warning" className="mr-auto">{t('common.unsavedChanges')}</Badge>}
          <ModalClose asChild><Button variant="secondary" size="sm">{t('common.cancel')}</Button></ModalClose>
          {onSavedAndTest && (
            <Button
              variant="secondary"
              size="sm"
              disabled={!canSave || saveMutation.isPending}
              loading={saveMutation.isPending && saveMutation.variables === true}
              onClick={() => saveMutation.mutate(true)}
            >
              <Send className="h-3.5 w-3.5" />
              {t('smtp.acctModal.saveAndTest')}
            </Button>
          )}
          <Button
            variant="primary"
            size="sm"
            disabled={!canSave || saveMutation.isPending}
            loading={saveMutation.isPending && saveMutation.variables !== true}
            onClick={() => saveMutation.mutate(false)}
          >
            {t('common.save')}
          </Button>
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
            <div className="space-y-2 rounded-xl border border-border bg-surface-muted/30 p-3">
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="mr-0.5 text-[11px] font-medium text-ink-muted">{t('smtp.preset.label')}</span>
                {SMTP_PROVIDER_PRESETS.map(p => {
                  const isActive = activePresetId === p.id;
                  return (
                    <button
                      key={p.id}
                      type="button"
                      aria-pressed={isActive}
                      onClick={() => applyPreset(p)}
                      className={cn(
                        'rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors focus-visible:outline-2 focus-visible:outline-brand',
                        isActive
                          ? 'border-brand bg-brand-soft text-brand-ink'
                          : 'border-border bg-surface text-ink-secondary hover:border-border-strong hover:text-ink',
                      )}
                    >
                      {t(p.labelKey)}
                    </button>
                  );
                })}
                {suggestedPreset && (
                  <button
                    type="button"
                    onClick={() => applyPreset(suggestedPreset)}
                    className="ml-auto inline-flex items-center gap-1 rounded-full border border-brand-border bg-brand-soft/75 px-2.5 py-0.5 text-[11px] font-medium text-brand-ink transition-colors hover:bg-brand-soft"
                  >
                    <Sparkles className="h-3 w-3 shrink-0" aria-hidden />
                    {t('smtp.preset.autoFillHint', { provider: t(suggestedPreset.labelKey) })}
                  </button>
                )}
              </div>

              <div className="grid gap-1.5 rounded-lg border border-border/80 bg-surface-muted/45 px-2.5 py-2 sm:grid-cols-2 sm:gap-2">
                {QUOTA_REFERENCE_PRESETS.map(p => {
                  const isActive = activePresetId === p.id;
                  return (
                    <button
                      key={p.id}
                      type="button"
                      onClick={() => applyPreset(p)}
                      title={t('smtp.preset.clickToFill', { provider: t(p.labelKey) })}
                      className={cn(
                        'group flex min-w-0 items-center justify-between gap-2 rounded-md border px-2.5 py-1.5 text-left text-[11px] transition-colors focus-visible:outline-2 focus-visible:outline-brand',
                        isActive
                          ? 'border-brand-border bg-brand-soft/50 text-ink'
                          : 'border-transparent bg-surface/85 text-ink-secondary hover:border-border-strong hover:bg-surface',
                      )}
                    >
                      <span className="flex min-w-0 items-center gap-1.5 truncate">
                        <span className={cn('shrink-0 font-medium', isActive ? 'text-brand-ink' : 'text-ink')}>{t(p.labelKey)}</span>
                        <span className="text-ink-placeholder" aria-hidden>·</span>
                        <code className="truncate font-mono text-[10.5px] text-ink-muted group-hover:text-ink-secondary">
                          {p.host}:{p.port}
                        </code>
                        <span className="shrink-0 rounded bg-surface-muted px-1 py-px font-mono text-[9.5px] text-ink-muted">
                          {p.securityTag}
                        </span>
                      </span>
                      <span className="shrink-0 rounded-full bg-surface-muted px-2 py-0.5 text-[10.5px] font-medium text-ink-secondary tnum">
                        {t(p.dailyQuotaKey)}
                      </span>
                    </button>
                  );
                })}
              </div>
            </div>

            <div className="grid gap-3 sm:grid-cols-12">
              {textField('host', 'host', t('smtp.acctModal.host'), { required: true, className: 'sm:col-span-6', placeholder: 'smtp.example.com', mono: true })}
              {textField('portInput', 'port', t('smtp.acctModal.port'), { type: 'text', inputMode: 'numeric', className: 'sm:col-span-2', placeholder: '587', mono: true, transform: v => v.replace(/\D/g, '').slice(0, 5) })}
              <Field label={t('smtp.acctModal.tlsMode')} className="sm:col-span-4">
                <Select value={form.tlsMode} onValueChange={handleTlsModeChange} options={[{ value: 'starttls', label: 'STARTTLS (587)' }, { value: 'tls', label: 'SMTPS / TLS (465)' }, { value: 'none', label: t('smtp.acctModal.tlsNone') }]} />
              </Field>
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              {textField('username', 'username', t('smtp.acctModal.username'), { mono: true })}
              <Field label={t(editingAccount ? 'smtp.acctModal.passwordKeep' : 'smtp.acctModal.password')} error={acctErrs.errors.password}>
                <PasswordInput
                  value={form.password}
                  hasError={Boolean(acctErrs.errors.password)}
                  autoComplete="new-password"
                  onChange={e => patch({ password: e.target.value }, 'password')}
                />
              </Field>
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
                  <CopyButton text={dnsRecord} label={t('smtp.dkim.copyTxt')} variant="secondary" size="xs" />
                </div>
                <p className="text-[11px] text-ink-muted">{t('smtp.dkim.dnsHint')}</p>
                <div className="space-y-1">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[11px] font-medium text-ink-muted">{t('smtp.dkim.dnsHost')}</span>
                    {dnsHost && <CopyButton text={dnsHost} label={t('smtp.dkim.copyHost')} variant="ghost" size="xs" />}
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
