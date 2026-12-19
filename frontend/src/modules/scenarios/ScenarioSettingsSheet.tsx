import { useEffect, useMemo, useRef, useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { updateScenario } from '@/api/content';
import { SCENARIO_ACCESS_POLICIES, SCENARIO_REENTRY_POLICIES, type Scenario, type ScenarioPage, type ScenarioReentryPolicy } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, CodeEditor, Field, Input, Segmented, Select, Sheet, Textarea } from '@/design-system';
import { useT } from '@/i18n';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { ACCESS_POLICY_KEY, REENTRY_POLICY_KEY, STATUS_KEY, selectOpts } from './scenarioFlowUtils';
import { ModalFooter } from './scenarioUi';

const EMPTY_FORM = {
  name: '', desc: '', status: 'draft', entryPageId: '', policy: 'visited_or_current',
  reentryPolicy: '', decisionHostsText: '', completionPath: '', layoutHtml: '', themeCss: '',
};

export function ScenarioSettingsSheet({
  open, onOpenChange, scenario, pages, lockedByRunningSite,
}: { open: boolean; onOpenChange: (open: boolean) => void; scenario: Scenario; pages: ScenarioPage[]; lockedByRunningSite: boolean }) {
  const { t } = useT();
  const qc = useQueryClient();
  const errs = useFieldErrors<'name' | 'completion_path' | 'description'>();
  const [form, setForm] = useState(EMPTY_FORM);
  const [initialSig, setInitialSig] = useState('');
  const [section, setSection] = useState<'general' | 'theme'>('general');
  const hydratedKeyRef = useRef<string | null>(null);

  const patch = (p: Partial<typeof EMPTY_FORM>, clearErr?: 'name' | 'completion_path' | 'description') => {
    setForm(prev => ({ ...prev, ...p }));
    if (clearErr) errs.clearField(clearErr);
  };

  useEffect(() => {
    if (!open) { hydratedKeyRef.current = null; setInitialSig(''); return; }
    if (hydratedKeyRef.current === scenario.id) return;
    hydratedKeyRef.current = scenario.id;
    setSection('general');
    errs.clearAll();
    const init = {
      name: scenario.name, desc: scenario.description, status: scenario.status, entryPageId: scenario.entry_page_id,
      policy: scenario.access_policy || 'visited_or_current', reentryPolicy: scenario.config?.reentry_policy ?? '',
      decisionHostsText: (scenario.config?.decision_hosts ?? []).join('\n'),
      completionPath: scenario.completion_path, layoutHtml: scenario.layout_html, themeCss: scenario.theme_css,
    };
    setForm(init);
    setInitialSig(JSON.stringify(init));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, scenario]);

  const saveMutation = useMutation({
    mutationFn: () =>
      updateScenario(scenario.id, {
        name: form.name.trim(), description: form.desc.trim(), status: form.status, entry_page_id: form.entryPageId,
        access_policy: form.policy, completion_path: form.completionPath.trim(), layout_html: form.layoutHtml, theme_css: form.themeCss,
        config: {
          ...scenario.config,
          reentry_policy: form.reentryPolicy ? (form.reentryPolicy as ScenarioReentryPolicy) : undefined,
          decision_hosts: form.decisionHostsText.split(/\r?\n/).map(s => s.trim()).filter(Boolean),
        },
      }),
    onSuccess: () => {
      errs.clearAll(); toast.success(t('common.saved')); onOpenChange(false);
      void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all });
    },
    onError: err => { errs.setFromError(err); toast.error(getErrorMessage(err)); },
  });

  const isDirty = useMemo(() => Boolean(open && initialSig && JSON.stringify(form) !== initialSig), [open, initialSig, form]);
  const saveActionRef = useRef({ canRun: false, mutate: saveMutation.mutate });
  useEffect(() => {
    saveActionRef.current = {
      canRun: Boolean(isDirty && form.name.trim() && !lockedByRunningSite && !saveMutation.isPending),
      mutate: saveMutation.mutate,
    };
  });

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's' && saveActionRef.current.canRun) {
        e.preventDefault();
        saveActionRef.current.mutate();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open]);

  return (
    <Sheet
      open={open}
      dirty={isDirty && !saveMutation.isPending}
      onOpenChange={onOpenChange}
      title={t('scenarios.editor.settingsTitle')}
      description={t('scenarios.editor.settingsDesc')}
      width="xl"
      expandable
      footer={
        <div className="flex w-full items-center justify-between gap-2">
          <div>{isDirty && <Badge size="sm" tone="warning">{t('common.unsavedChanges')}</Badge>}</div>
          <div className="flex items-center gap-2">
            <ModalFooter onCancel={() => onOpenChange(false)} onConfirm={() => saveMutation.mutate()} confirmDisabled={!form.name.trim() || lockedByRunningSite} confirmLoading={saveMutation.isPending} />
          </div>
        </div>
      }
    >
      <div className="space-y-4">
        {lockedByRunningSite && <Alert tone="warning" title={t('scenarios.editor.boundRunningTitle')} />}
        <Segmented<'general' | 'theme'>
          size="sm"
          value={section}
          onChange={setSection}
          className="w-full [&>button]:flex-1 [&>button]:justify-center"
          options={[{ value: 'general', label: t('scenarios.settings.tabGeneral') }, { value: 'theme', label: t('scenarios.settings.tabTheme') }]}
        />
        {section === 'general' ? (
          <div className="space-y-4">
            <Field label={t('scenarios.col.name')} required error={errs.errors.name}>
              <Input value={form.name} disabled={lockedByRunningSite} hasError={Boolean(errs.errors.name)} onChange={e => patch({ name: e.target.value }, 'name')} />
            </Field>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t('scenarios.editor.statusLabel')}>
                <Select value={form.status} disabled={lockedByRunningSite} onValueChange={v => patch({ status: v })} options={selectOpts(t, ['draft', 'active', 'archived'], STATUS_KEY)} />
              </Field>
              <Field label={t('scenarios.entryPage')}>
                <Select value={form.entryPageId} disabled={lockedByRunningSite} onValueChange={v => patch({ entryPageId: v })} allowEmpty emptyLabel={t('scenarios.editor.unsetEntry')} options={pages.map(p => ({ value: p.id, label: `${p.title} (${p.path})` }))} />
              </Field>
            </div>
            <Field label={t('common.description')} error={errs.errors.description}>
              <Textarea rows={2} value={form.desc} disabled={lockedByRunningSite} hasError={Boolean(errs.errors.description)} onChange={e => patch({ desc: e.target.value }, 'description')} />
            </Field>
            <div className="space-y-3 rounded-xl border border-border bg-surface-muted/25 p-3.5">
              <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('scenarios.createModal.policyLabel')}>
                  <Select value={form.policy} disabled={lockedByRunningSite} onValueChange={v => patch({ policy: v })} options={selectOpts(t, SCENARIO_ACCESS_POLICIES, ACCESS_POLICY_KEY)} />
                </Field>
                <Field label={t('scenarios.editor.completionPath')} error={errs.errors.completion_path}>
                  <Input value={form.completionPath} disabled={lockedByRunningSite} hasError={Boolean(errs.errors.completion_path)} onChange={e => patch({ completionPath: e.target.value }, 'completion_path')} placeholder="/done" className="font-mono" />
                </Field>
              </div>
              <Field label={t('scenarios.reentry.label')} hint={t('scenarios.reentry.hint')}>
                <Select value={form.reentryPolicy} disabled={lockedByRunningSite} onValueChange={v => patch({ reentryPolicy: v })} allowEmpty emptyLabel={t('scenarios.reentry.default')} options={selectOpts(t, SCENARIO_REENTRY_POLICIES, REENTRY_POLICY_KEY)} />
              </Field>
              <Field label={t('scenarios.publish.decisionHosts')} hint={t('scenarios.publish.decisionHostsHint')}>
                <Textarea rows={2} value={form.decisionHostsText} disabled={lockedByRunningSite} onChange={e => patch({ decisionHostsText: e.target.value })} placeholder="decision.internal.example:8443" className="font-mono text-xs" />
              </Field>
            </div>
          </div>
        ) : (
          <div className="space-y-4">
            <Field label={t('scenarios.editor.layoutHtml')}><CodeEditor value={form.layoutHtml} onChange={v => patch({ layoutHtml: v })} language="html" readOnly={lockedByRunningSite} height="240px" /></Field>
            <Field label={t('scenarios.editor.themeCss')}><CodeEditor value={form.themeCss} onChange={v => patch({ themeCss: v })} language="plain" readOnly={lockedByRunningSite} height="220px" /></Field>
          </div>
        )}
      </div>
    </Sheet>
  );
}
