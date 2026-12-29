import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, Check, Users } from 'lucide-react';
import { toast } from 'sonner';
import { getRoster } from '@/api/audience';
import { createCampaign } from '@/api/campaigns';
import { ApiError, getErrorMessage } from '@/api/client';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, Field, Input, ModalClose, Sheet, Switch, Textarea } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { CustomHeadersEditor } from '@/modules/smtp/CustomHeadersEditor';
import { rowsToHeadersMap, type CustomHeaderRow } from '@/modules/smtp/customHeaders';
import { routesToApi, useTargetSourceState, type SenderKind, type SenderRouteRow } from './campaignHelpers';
import { CampaignSenderRoutesEditor } from './CampaignSenderRoutesEditor';
import { ResourceComboField, SenderPickerBox } from './campaignUi';
import { TargetSourceSection } from './TargetSourceSection';
import { useCampaignResources } from './useCampaignResources';

const INIT_FORM = { name: '', notes: '', orgUnitId: '', senderKind: 'account' as SenderKind, smtpAccountId: '', smtpPoolId: '', templateId: '', recipeId: '', siteId: '', redactPasswords: false };

export function CampaignWizardModal({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const fieldErrs = useFieldErrors<
    'name' | 'notes' | 'smtp_account_id' | 'smtp_pool_id' | 'email_template_id' | 'build_recipe_id' | 'site_service_id' | 'custom_headers' | 'sender_routes' | 'targets'
  >();

  const [step, setStep] = useState<0 | 1 | 2>(0);
  const [form, setForm] = useState(INIT_FORM);
  const [headerRows, setHeaderRows] = useState<CustomHeaderRow[]>([]);
  const [routeRows, setRouteRows] = useState<SenderRouteRow[]>([]);
  const [didAutoPickDefaultSmtp, setDidAutoPickDefaultSmtp] = useState(false);
  const ts = useTargetSourceState(true);
  const patch = <K extends keyof typeof form>(k: K, v: (typeof form)[K]) => setForm(prev => ({ ...prev, [k]: v }));

  const res = useCampaignResources(open, 'active');
  const selectedRosterQuery = useQuery({
    queryKey: queryKeys.rosters.detail(ts.rosterId),
    queryFn: () => getRoster(ts.rosterId),
    enabled: open && ts.source === 'roster' && Boolean(ts.rosterId),
  });

  useEffect(() => {
    if (!open || didAutoPickDefaultSmtp || form.smtpAccountId) return;
    const def = res.smtpAccounts.find(a => a.is_default);
    if (def) { setForm(prev => ({ ...prev, smtpAccountId: def.id })); setDidAutoPickDefaultSmtp(true); }
  }, [open, didAutoPickDefaultSmtp, form.smtpAccountId, res.smtpAccounts]);

  const reset = () => {
    setStep(0); setForm(INIT_FORM); setHeaderRows([]); setRouteRows([]); setDidAutoPickDefaultSmtp(false); ts.reset(); fieldErrs.clearAll();
  };

  const createMutation = useMutation({
    mutationFn: async () => {
      const customHeaders = rowsToHeadersMap(headerRows);
      const senderRoutes = routesToApi(routeRows);
      return createCampaign({
        name: form.name.trim(), notes: form.notes.trim(), org_unit_id: form.orgUnitId || undefined,
        smtp_account_id: form.senderKind === 'account' ? form.smtpAccountId : '',
        smtp_pool_id: form.senderKind === 'pool' ? form.smtpPoolId : '',
        email_template_id: form.templateId, build_recipe_id: form.recipeId, site_service_id: form.siteId,
        redact_passwords: form.redactPasswords ? 1 : 0,
        targets: ts.source === 'emails' ? ts.parsedEmails : [],
        org_unit_target_id: ts.source === 'org' && ts.orgUnitId ? ts.orgUnitId : undefined,
        include_descendants: ts.source === 'org' ? ts.includeDesc : undefined,
        roster_version_id: ts.source === 'roster' && ts.rosterVerId ? ts.rosterVerId : undefined,
        person_ids: ts.source === 'people' && ts.pickedPeople.length > 0 ? ts.pickedPeople.map(p => p.id) : undefined,
        custom_headers: Object.keys(customHeaders).length > 0 ? customHeaders : undefined,
        sender_routes: senderRoutes.length > 0 ? senderRoutes : undefined,
      });
    },
    onSuccess: created => {
      toast.success(t('common.created'));
      void qc.invalidateQueries({ queryKey: queryKeys.campaigns.all });
      void qc.invalidateQueries({ queryKey: queryKeys.dashboard.all });
      reset(); onOpenChange(false); void navigate(`/campaigns/${created.id}`);
    },
    onError: err => {
      if (err instanceof ApiError && err.rowErrors?.length) { ts.setRowErrors(err.rowErrors); setStep(2); }
      else ts.setRowErrors([]);
      const m = fieldErrs.setFromError(err);
      if (m.name || m.notes) setStep(0);
      else if (m.smtp_account_id || m.smtp_pool_id || m.email_template_id || m.build_recipe_id || m.site_service_id || m.custom_headers || m.sender_routes) setStep(1);
      toast.error(getErrorMessage(err, t('common.opFailed')));
    },
  });

  const steps = [t('campaign.wizard.stepBasic'), t('campaign.wizard.stepResources'), t('campaign.wizard.stepTargets')];
  const canProceed = form.name.trim().length > 0;
  const senderLabel = form.senderKind === 'account' ? res.smtpAccounts.find(a => a.id === form.smtpAccountId)?.name : res.pools.find(p => p.id === form.smtpPoolId)?.name;
  const selectedSite = res.sites.find(s => s.id === form.siteId);
  const selectedSiteStopped = Boolean(selectedSite && selectedSite.status !== 'running');
  const selectedOrgUnit = ts.source === 'org' ? res.orgUnits.find(u => u.id === ts.orgUnitId) : undefined;
  const selectedRosterVer = ts.source === 'roster' ? selectedRosterQuery.data?.versions?.find(v => v.id === ts.rosterVerId) : undefined;
  const targetSummary = (() => {
    if (ts.source === 'emails') {
      return { sourceLabel: t('campaign.wizard.sourceEmails'), count: ts.validEmailCount, detail: ts.validEmailCount > 0 ? t('campaign.wizard.targetSummaryCount', { count: ts.validEmailCount }) : '' };
    }
    if (ts.source === 'org') {
      const count = selectedOrgUnit ? (selectedOrgUnit.member_count ?? 0) : 0;
      const orgName = selectedOrgUnit?.path || selectedOrgUnit?.name || '';
      return { sourceLabel: t('campaign.wizard.sourceOrg'), count: ts.orgUnitId ? Math.max(count, ts.includeDesc ? 1 : count) : 0, detail: orgName ? `${orgName} (${t('campaign.wizard.memberCount', { count })})` : '' };
    }
    if (ts.source === 'roster') {
      const count = selectedRosterVer?.member_count ?? 0;
      const rName = selectedRosterQuery.data?.roster?.name;
      return { sourceLabel: t('campaign.wizard.sourceRoster'), count: ts.rosterVerId ? count : 0, detail: selectedRosterVer ? `${rName ? `${rName} ` : ''}v${selectedRosterVer.version_no} (${t('campaign.wizard.memberCount', { count })})` : '' };
    }
    return { sourceLabel: t('campaign.targets.byPersons'), count: ts.pickedPeople.length, detail: ts.pickedPeople.length > 0 ? t('campaign.wizard.targetSummaryCount', { count: ts.pickedPeople.length }) : '' };
  })();
  const hasNoTargets = targetSummary.count === 0;
  const customHeaderKeys = Object.keys(rowsToHeadersMap(headerRows)).filter(Boolean);
  const validRouteCount = routesToApi(routeRows).length;
  const isDirty = Boolean(form.name.trim() || form.notes.trim() || form.orgUnitId || form.templateId || form.recipeId || form.siteId || form.redactPasswords || headerRows.length > 0 || routeRows.length > 0 || ts.isDirty);

  return (
    <Sheet
      open={open}
      dirty={isDirty && !createMutation.isPending}
      onOpenChange={v => { if (!v) reset(); onOpenChange(v); }}
      title={t('campaign.wizard.title')}
      description={t('campaign.wizard.desc')}
      width="lg"
      footer={
        <div className="flex w-full items-center justify-between">
          {step === 0 ? (
            <ModalClose asChild><Button variant="ghost" size="sm">{t('common.cancel')}</Button></ModalClose>
          ) : (
            <Button variant="ghost" size="sm" onClick={() => setStep((step - 1) as 0 | 1)}>{t('common.prevStep')}</Button>
          )}
          {step < 2 ? (
            <Button variant="primary" size="sm" disabled={step === 0 && !canProceed} onClick={() => setStep((step + 1) as 1 | 2)}>{t('common.nextStep')}</Button>
          ) : (
            <Button variant="primary" size="sm" loading={createMutation.isPending} disabled={!canProceed} onClick={() => createMutation.mutate()}>{t('common.create')}</Button>
          )}
        </div>
      }
    >
      <ol className="mb-6 grid grid-cols-3 gap-2">
        {steps.map((label, idx) => {
          const done = idx < step;
          const active = idx === step;
          return (
            <li key={label}>
              <button
                type="button"
                aria-current={active ? 'step' : undefined}
                disabled={idx > 0 && !canProceed}
                onClick={() => setStep(idx as 0 | 1 | 2)}
                className={cn(
                  'flex w-full items-center gap-2 rounded-lg border px-3 py-2 text-left text-xs font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50',
                  active ? 'border-brand bg-brand-soft text-brand-ink' : done ? 'border-success-border bg-success-soft/50 text-success-ink hover:bg-success-soft/80' : 'border-border bg-surface-muted/40 text-ink-muted hover:border-border-strong hover:text-ink',
                )}
              >
                <span className={cn('flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-[11px] font-semibold', active ? 'bg-brand text-on-brand' : done ? 'bg-success text-on-brand' : 'bg-surface text-ink-muted')}>
                  {done ? <Check className="h-3 w-3" /> : idx + 1}
                </span>
                <span className="truncate">{label}</span>
              </button>
            </li>
          );
        })}
      </ol>

      {step === 0 && (
        <div className="space-y-4">
          <Field label={t('campaign.col.name')} required error={fieldErrs.errors.name}>
            <Input
              autoFocus
              value={form.name}
              hasError={Boolean(fieldErrs.errors.name)}
              onChange={e => { patch('name', e.target.value); fieldErrs.clearField('name'); }}
              onKeyDown={e => { if (e.key === 'Enter' && canProceed) { e.preventDefault(); setStep(1); } }}
              placeholder={t('campaign.wizard.namePlaceholder')}
            />
          </Field>
          <ResourceComboField label={t('campaign.wizard.orgLabel')} hint={t('campaign.wizard.orgHint')} value={form.orgUnitId} onChange={v => patch('orgUnitId', v)} emptyLabel={t('campaign.wizard.orgEmpty')} searchPlaceholder={t('campaign.wizard.orgSearch')} options={res.orgOptions} />
          <Field label={t('common.remark')} error={fieldErrs.errors.notes}>
            <Textarea value={form.notes} hasError={Boolean(fieldErrs.errors.notes)} onChange={e => { patch('notes', e.target.value); fieldErrs.clearField('notes'); }} placeholder={t('campaign.wizard.notesPlaceholder')} />
          </Field>
          <div className="flex items-start justify-between gap-4 rounded-xl border border-border bg-surface-muted/35 p-3.5">
            <div className="space-y-1">
              <div className="text-sm font-medium text-ink">{t('campaign.privacy.redactPasswords')}</div>
              <p className="text-xs leading-relaxed text-ink-muted">{t('campaign.privacy.redactPasswordsHint')}</p>
            </div>
            <Switch checked={form.redactPasswords} aria-label={t('campaign.privacy.redactPasswords')} onCheckedChange={v => patch('redactPasswords', v)} />
          </div>
        </div>
      )}

      {step === 1 && (
        <div className="space-y-4">
          <SenderPickerBox
            senderKind={form.senderKind} onSenderKindChange={v => patch('senderKind', v)}
            smtpAccountId={form.smtpAccountId} onSmtpAccountChange={v => { patch('smtpAccountId', v); fieldErrs.clearField('smtp_account_id'); }}
            smtpPoolId={form.smtpPoolId} onSmtpPoolChange={v => { patch('smtpPoolId', v); fieldErrs.clearField('smtp_pool_id'); }}
            smtpOptions={res.smtpOptions} poolOptions={res.poolOptions} emptyLabel={t('campaign.wizard.configureLater')}
            accountError={fieldErrs.errors.smtp_account_id} poolError={fieldErrs.errors.smtp_pool_id}
          />
          <CampaignSenderRoutesEditor
            rows={routeRows}
            onChange={next => { setRouteRows(next); fieldErrs.clearField('sender_routes'); }}
            orgOptions={res.orgOptions}
            smtpOptions={res.smtpOptions}
            defaultOpen={false}
            error={fieldErrs.errors.sender_routes}
          />
          <ResourceComboField label={t('campaign.wizard.emailTemplate')} error={fieldErrs.errors.email_template_id} value={form.templateId} onChange={v => { patch('templateId', v); fieldErrs.clearField('email_template_id'); }} emptyLabel={t('campaign.wizard.configureLater')} searchPlaceholder={t('campaign.wizard.searchTemplate')} options={res.templateOptions} />
          <ResourceComboField label={t('campaign.wizard.buildRecipe')} error={fieldErrs.errors.build_recipe_id} value={form.recipeId} onChange={v => { patch('recipeId', v); fieldErrs.clearField('build_recipe_id'); }} emptyLabel={t('campaign.wizard.noBuildRecipe')} searchPlaceholder={t('campaign.wizard.searchRecipe')} options={res.recipeOptions} />
          <ResourceComboField label={t('campaign.wizard.landingSite')} error={fieldErrs.errors.site_service_id} value={form.siteId} onChange={v => { patch('siteId', v); fieldErrs.clearField('site_service_id'); }} emptyLabel={t('campaign.wizard.configureLater')} searchPlaceholder={t('campaign.wizard.searchSite')} options={res.siteOptions} />
          <CustomHeadersEditor rows={headerRows} onChange={next => { setHeaderRows(next); fieldErrs.clearField('custom_headers'); }} description={t('campaign.headers.desc')} error={fieldErrs.errors.custom_headers} />
        </div>
      )}

      {step === 2 && (
        <div className="space-y-4">
          <TargetSourceSection
            open={open} state={ts} emailsLabel={t('campaign.wizard.emailsLabel')} titledErrors labelSourceField autoPickRosterVersion
            orgOptions={res.orgOptions} errors={{ emails: fieldErrs.errors.targets }}
            onClearError={f => { if (f === 'emails') fieldErrs.clearField('targets'); }}
          />
          <div className="rounded-xl border border-border bg-surface-muted/30 p-4 text-xs">
            <div className="mb-2.5 flex items-center justify-between gap-2">
              <span className="font-semibold text-ink">{t('campaign.wizard.reviewTitle')}</span>
              <span className="text-[11px] text-ink-muted">{form.name.trim() || '—'}</span>
            </div>
            <div className="grid gap-2 sm:grid-cols-3">
              {[
                { label: t(form.senderKind === 'pool' ? 'campaign.wizard.smtpPool' : 'campaign.wizard.smtpAccount'), value: senderLabel, warn: !senderLabel },
                { label: t('campaign.wizard.emailTemplate'), value: res.templates.find(tpl => tpl.id === form.templateId)?.name, warn: !form.templateId },
                { label: t('campaign.wizard.buildRecipe'), value: res.recipes.find(r => r.id === form.recipeId)?.name, warn: false },
                { label: t('campaign.wizard.landingSite'), value: selectedSite?.name, warn: !selectedSite || selectedSiteStopped, stopped: selectedSiteStopped },
              ].map(item => (
                <button
                  key={item.label}
                  type="button"
                  onClick={() => setStep(1)}
                  className="rounded-lg border border-border bg-surface px-3 py-2 text-left transition-colors hover:border-brand/45 hover:bg-surface-hover/40 focus-visible:outline-2 focus-visible:outline-brand"
                >
                  <div className="flex items-center justify-between gap-1.5 text-[11px] text-ink-muted">
                    <span>{item.label}</span>
                    <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${item.warn ? 'bg-warning' : 'bg-success'}`} aria-hidden />
                  </div>
                  <div className="mt-1 flex items-center gap-1.5">
                    <span className={`truncate font-medium ${item.value ? 'text-ink' : 'text-ink-muted'}`}>{item.value || t('campaign.wizard.configureLater')}</span>
                    {item.stopped && <Badge size="sm" tone="warning" className="shrink-0">{t('sites.stopped')}</Badge>}
                  </div>
                </button>
              ))}
            </div>
            <div className="mt-2.5 flex flex-wrap items-center justify-between gap-2 border-t border-border/70 pt-2.5 text-[11px]">
              <span className="inline-flex items-center gap-1.5 text-ink-muted">
                <Users className="h-3.5 w-3.5 shrink-0" aria-hidden />
                <span>{t('campaign.wizard.targetSource')} · {targetSummary.sourceLabel}</span>
              </span>
              {hasNoTargets ? (
                <Badge size="sm" tone="warning">{t('campaign.wizard.zeroTargetsWarn')}</Badge>
              ) : (
                <span className="font-mono font-medium text-ink tnum">{targetSummary.detail}</span>
              )}
            </div>
            {selectedSiteStopped && selectedSite && (
              <div className="mt-2 flex items-center gap-1.5 rounded-lg border border-warning-border/70 bg-warning-soft/45 px-2.5 py-1.5 text-[11px] text-warning-ink">
                <AlertTriangle className="h-3.5 w-3.5 shrink-0" aria-hidden />
                <span>{t('campaign.wizard.siteStoppedWarn', { name: selectedSite.name })}</span>
              </div>
            )}
            {validRouteCount > 0 && (
              <div className="mt-2.5 flex items-center justify-between border-t border-border/70 pt-2 text-[11px]">
                <span className="text-ink-muted">{t('campaign.senderRoutes.reviewRow')}</span>
                <Badge size="sm" tone="brand">{t('campaign.senderRoutes.countBadge', { count: validRouteCount })}</Badge>
              </div>
            )}
            {customHeaderKeys.length > 0 && (
              <div className="mt-2.5 flex items-center justify-between border-t border-border/70 pt-2 text-[11px]">
                <span className="text-ink-muted">{t('headers.title')}</span>
                <span className="truncate font-mono text-ink-secondary">{t('campaign.wizard.headersCount', { count: customHeaderKeys.length, preview: customHeaderKeys.slice(0, 2).join(', ') })}</span>
              </div>
            )}
          </div>
        </div>
      )}
    </Sheet>
  );
}
