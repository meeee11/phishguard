import { useEffect, useMemo, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowDown, ArrowRight, ArrowUp, GitBranch, LayoutTemplate, Plus, SlidersHorizontal, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import {
  createScenarioPage, createScenarioTransition, deleteScenarioTransition, updateScenario, updateScenarioTransition,
} from '@/api/content';
import { listPagePresets, type PagePreset } from '@/api/kits';
import {
  SCENARIO_ACTION_TYPES, SCENARIO_FEEDBACK_MODES, SCENARIO_PAGE_TYPES, SCENARIO_TRIGGER_TYPES,
  type Scenario, type ScenarioPage,
} from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, Checkbox, DisclosurePanel, EmptyState, Field, Input, Modal, ModalFooter, NumberInput, Select, Textarea, useConfirm } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { splitTokenList } from '@/lib/format';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { useSaveShortcut } from '@/lib/useSaveShortcut';
import { PREVIEW_CSP_POLICY } from '@/modules/templates/TemplatePreviewFrame';
import { ConditionBuilder } from './ConditionBuilder';
import {
  ACTION_KEY, FEEDBACK_MODE_KEY, PAGE_TYPE_KEY, PIPELINE_STEP_KEY, PIPELINE_STEP_TYPES, TRIGGER_KEY,
  buildPageConfigJson, composeScenarioPreviewHtml, countTransitionAdvanced, emptyPageDraft,
  emptyPipelineStep, escapeHtmlText, extractPageInteractiveTargets, hasActiveConditions, isPageTargetAction,
  labelOf, parseJsonObj, selectOpts, serializeTransitionDraft, str, supportsHtmlPageType,
  type PipelineStepDraft, type TransitionDraft,
} from './scenarioFlowUtils';
import {
  PageDelayFields, PageRouteTargetFields, PageSubmitPolicyFields, ViewportSegmented,
} from './scenarioUi';

export function AddPageModal({
  open, onOpenChange, scenarioId, hasEntryPage, pageCount,
}: { open: boolean; onOpenChange: (open: boolean) => void; scenarioId: string; hasEntryPage: boolean; pageCount: number }) {
  const { t, locale } = useT();
  const qc = useQueryClient();
  const errs = useFieldErrors<'title' | 'path' | 'page_type' | 'config_json'>();
  const [selectedPresetId, setSelectedPresetId] = useState('');
  const [presetHtml, setPresetHtml] = useState('');
  const [form, setForm] = useState(() => emptyPageDraft('/verify'));
  const wasOpenRef = useRef(false);

  const patch = (p: Partial<typeof form>, clearErr?: 'title' | 'path' | 'page_type' | 'config_json') => {
    setForm(prev => ({ ...prev, ...p }));
    if (clearErr) errs.clearField(clearErr);
  };

  const presetsQuery = useQuery({
    queryKey: queryKeys.kits.pagePresets(locale),
    queryFn: async () => { try { return await listPagePresets(locale); } catch { return { presets: [] as PagePreset[] }; } },
    enabled: open, retry: false,
  });
  const presets = presetsQuery.data?.presets ?? [];

  useEffect(() => {
    const justOpened = open && !wasOpenRef.current;
    wasOpenRef.current = open;
    if (!justOpened) return;
    errs.clearAll(); setSelectedPresetId(''); setPresetHtml('');
    setForm(emptyPageDraft(pageCount === 0 ? '/verify' : `/step-${pageCount + 1}`));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, pageCount]);

  const applyPreset = (preset: PagePreset | null) => {
    if (!preset) { setSelectedPresetId(''); setPresetHtml(''); return; }
    const cfg = parseJsonObj(preset.config_json);
    setSelectedPresetId(preset.id); setPresetHtml(preset.html_content);
    setForm(prev => ({
      ...prev, title: preset.name, path: preset.default_path || `/step-${pageCount + 1}`, pageType: preset.page_type,
      ...(preset.page_type === 'form' ? { submitPolicy: str(cfg.submit_policy, 'once'), ...(typeof cfg.max_submits === 'number' ? { maxSubmits: String(cfg.max_submits) } : {}) } : {}),
      ...(preset.page_type === 'delay' ? { ...(typeof cfg.delay_seconds === 'number' ? { configDelaySeconds: String(cfg.delay_seconds) } : {}), ...(typeof cfg.message === 'string' ? { configDelayMessage: cfg.message } : {}) } : {}),
    }));
  };

  const createMutation = useMutation({
    mutationFn: () => {
      const safeTitle = escapeHtmlText(form.title.trim());
      const defaultBody = form.pageType === 'form'
        ? `<p class="lead">${escapeHtmlText(t('scenarios.editor.defaultFormLead'))}</p>
      <form method="POST">
        <div class="field">
          <label for="f-email">${escapeHtmlText(t('scenarios.editor.defaultEmailLabel'))}</label>
          <input id="f-email" name="email" type="email" value="{{.target.Email}}" placeholder="${escapeHtmlText(t('scenarios.editor.defaultInputPlaceholder'))}" required />
        </div>
        <div class="field">
          <label for="f-code">${escapeHtmlText(t('scenarios.editor.defaultCodeLabel'))}</label>
          <input id="f-code" name="confirm_code" type="text" placeholder="${escapeHtmlText(t('scenarios.editor.defaultCodePlaceholder'))}" required />
        </div>
        <div data-flow-error class="err" role="alert"></div>
        <button type="submit" class="btn">${escapeHtmlText(t('scenarios.editor.defaultSubmitLabel'))}</button>
      </form>`
        : form.pageType === 'delay'
          ? `<div style="text-align:center;padding:8px 0">
        <div class="spinner"></div>
        <p class="lead" style="margin:0">${t('scenarios.editor.defaultDelayLead')}</p>
      </div>`
          : `<p class="lead">${escapeHtmlText(t('scenarios.editor.defaultStaticLead'))}</p>
      <button type="button" class="btn" data-flow-action="confirm">${escapeHtmlText(t('scenarios.editor.defaultConfirmLabel'))}</button>`;
      const defaultHtml = `<!DOCTYPE html>
<html lang="${locale === 'en-US' ? 'en' : 'zh-CN'}">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>${safeTitle}</title>
  <style>
    *{box-sizing:border-box}
    body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:28px 16px;background:linear-gradient(180deg,#f8fafc 0%,#eef2f7 100%);font-family:-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif;color:#0f172a}
    .card{width:100%;max-width:440px;background:#fff;border:1px solid #e2e8f0;border-top:3px solid #2563eb;border-radius:16px;padding:28px;box-shadow:0 12px 32px -12px rgba(15,23,42,.12)}
    .badge{display:inline-flex;padding:3px 10px;border-radius:999px;background:rgba(37,99,235,.1);color:#2563eb;font-size:11px;font-weight:600;margin-bottom:14px}
    h1{margin:0 0 8px;font-size:20px;line-height:1.35}
    .lead{margin:0 0 18px;font-size:13.5px;line-height:1.65;color:#475569}
    .field{margin:13px 0}
    .field label{display:block;font-size:13px;font-weight:600;margin-bottom:6px;color:#1e293b}
    .field input{width:100%;padding:10px 12px;border:1px solid #cbd5e1;border-radius:10px;font:inherit;font-size:14px;transition:border-color .15s,box-shadow .15s}
    .field input:focus-visible{outline:none;border-color:#2563eb;box-shadow:0 0 0 3px rgba(37,99,235,.12)}
    .err{display:none;margin:12px 0;padding:10px 12px;border-radius:10px;background:#fef2f2;border:1px solid #fecaca;color:#b91c1c;font-size:13px}
    .btn{width:100%;padding:11px 16px;border:0;border-radius:10px;background:#2563eb;color:#fff;font:inherit;font-weight:600;font-size:14px;cursor:pointer;transition:background-color .15s}
    .btn:hover{background:#1d4ed8}
    .spinner{width:38px;height:38px;margin:0 auto 14px;border:3px solid #e2e8f0;border-top-color:#2563eb;border-radius:50%;animation:pgSpin .85s linear infinite}
    @keyframes pgSpin{to{transform:rotate(360deg)}}
  </style>
</head>
<body>
  <main class="card">
    <div class="badge">{{.campaign.OrgName}}</div>
    <h1>${safeTitle}</h1>
    ${defaultBody}
  </main>
</body>
</html>`;
      return createScenarioPage(scenarioId, {
        title: form.title.trim(), path: form.path.trim() || '/verify', page_type: form.pageType,
        config_json: buildPageConfigJson(form, { omitDefaultOnce: true }),
        html_content: supportsHtmlPageType(form.pageType) ? (presetHtml || defaultHtml) : '',
        require_token: 1, sort_order: pageCount,
      });
    },
    onSuccess: created => {
      errs.clearAll(); toast.success(t('scenarios.editor.pageAddedToast')); onOpenChange(false);
      void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all });
      if (!hasEntryPage) void updateScenario(scenarioId, { entry_page_id: created.id }).then(() => qc.invalidateQueries({ queryKey: queryKeys.scenarios.all }));
    },
    onError: err => { errs.setFromError(err); toast.error(getErrorMessage(err)); },
  });

  const chipCls = (active: boolean) => cn('inline-flex items-center gap-1 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors', active ? 'border-brand bg-brand-soft text-brand-ink' : 'border-border bg-surface text-ink-secondary hover:border-border-strong hover:text-ink');

  return (
    <Modal
      open={open}
      dirty={Boolean(form.title.trim()) && !createMutation.isPending}
      onOpenChange={onOpenChange}
      title={t('scenarios.editor.addPageTitle')}
      footer={<ModalFooter onConfirm={() => createMutation.mutate()} confirmLabel={t('common.create')} confirmDisabled={!form.title.trim() || !form.path.trim()} confirmLoading={createMutation.isPending} />}
    >
      <div className="space-y-4">
        {presets.length > 0 && (
          <Field label={t('kits.presets.title')}>
            <div className="flex flex-wrap gap-1.5">
              <button type="button" aria-pressed={selectedPresetId === ''} onClick={() => applyPreset(null)} className={chipCls(selectedPresetId === '')}>{t('kits.presets.blank')}</button>
              {presets.map(p => <button key={p.id} type="button" aria-pressed={selectedPresetId === p.id} onClick={() => applyPreset(p)} title={p.description} className={chipCls(selectedPresetId === p.id)}><LayoutTemplate className="h-3 w-3 opacity-75" /><span>{p.name}</span></button>)}
            </div>
          </Field>
        )}
        <Field label={t('scenarios.pageEditor.pageTitle')} required error={errs.errors.title}>
          <Input
            value={form.title}
            hasError={Boolean(errs.errors.title)}
            onChange={e => patch({ title: e.target.value }, 'title')}
            onKeyDown={e => { if (e.key === 'Enter' && form.title.trim() && form.path.trim() && !createMutation.isPending) { e.preventDefault(); createMutation.mutate(); } }}
            placeholder={t('scenarios.editor.pageTitlePlaceholder')}
          />
        </Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t('scenarios.editor.urlPathLabel')} required hint={t('scenarios.editor.urlPathHint')} error={errs.errors.path}>
            <Input
              value={form.path}
              hasError={Boolean(errs.errors.path)}
              onChange={e => patch({ path: e.target.value }, 'path')}
              onKeyDown={e => { if (e.key === 'Enter' && form.title.trim() && form.path.trim() && !createMutation.isPending) { e.preventDefault(); createMutation.mutate(); } }}
              placeholder="/verify"
              className="font-mono"
            />
          </Field>
          <Field label={t('scenarios.pageEditor.pageType')} error={errs.errors.page_type}>
            <Select value={form.pageType} onValueChange={v => patch({ pageType: v }, 'page_type')} options={selectOpts(t, SCENARIO_PAGE_TYPES, PAGE_TYPE_KEY)} />
          </Field>
        </div>
        {form.pageType === 'form' && <PageSubmitPolicyFields submitPolicy={form.submitPolicy} maxSubmits={form.maxSubmits} redactPasswords={form.redactPasswords} onRedactPasswordsChange={v => patch({ redactPasswords: v })} onPolicyChange={v => patch({ submitPolicy: v })} onMaxSubmitsChange={v => patch({ maxSubmits: v })} />}
        {(form.pageType === 'redirect' || form.pageType === 'external' || form.pageType === 'proxy') && (
          <PageRouteTargetFields pageType={form.pageType} configUrl={form.configUrl} configSandbox={form.configSandbox} error={errs.errors.config_json} onUrlChange={v => patch({ configUrl: v }, 'config_json')} onSandboxChange={v => patch({ configSandbox: v })} />
        )}
        {form.pageType === 'delay' && <PageDelayFields seconds={form.configDelaySeconds} message={form.configDelayMessage} onSecondsChange={v => patch({ configDelaySeconds: v })} onMessageChange={v => patch({ configDelayMessage: v })} />}
      </div>
    </Modal>
  );
}

export function TransitionEditorModal({
  scenarioId, pages, draft, onDraftChange, onClose,
}: {
  scenarioId: string; pages: ScenarioPage[]; draft: TransitionDraft | null;
  onDraftChange: (updater: (prev: TransitionDraft | null) => TransitionDraft | null) => void; onClose: () => void;
}) {
  const { t } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const errs = useFieldErrors<'trigger_type' | 'action_type' | 'priority' | 'trigger_config' | 'action_config' | 'conditions_json'>();
  const [conditionsOpen, setConditionsOpen] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [initialDraftSig, setInitialDraftSig] = useState('');

  const patchDraft = (p: Partial<TransitionDraft>, clearErr?: 'trigger_type' | 'action_type' | 'priority' | 'trigger_config' | 'action_config' | 'conditions_json') => {
    onDraftChange(d => (d ? { ...d, ...p } : d));
    if (clearErr) errs.clearField(clearErr);
  };

  const hasConditions = hasActiveConditions(draft?.conditions_json);
  const advancedCount = useMemo(() => countTransitionAdvanced(draft), [draft]);

  useEffect(() => {
    if (!draft) { setInitialDraftSig(''); return; }
    errs.clearAll();
    setConditionsOpen(hasActiveConditions(draft.conditions_json));
    setAdvancedOpen(countTransitionAdvanced(draft) > 0);
    setInitialDraftSig(JSON.stringify(draft));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [draft?.id, draft?.from_page_id]);

  const sourcePage = useMemo(() => (draft ? pages.find(p => p.id === draft.from_page_id) : undefined), [draft, pages]);
  const detected = useMemo(() => extractPageInteractiveTargets(sourcePage?.html_content), [sourcePage?.html_content]);
  const targetPageOptions = useMemo(() => pages.filter(p => p.id !== draft?.from_page_id).map(p => ({ value: p.path, label: `${p.title} (${p.path})` })), [pages, draft?.from_page_id]);

  const updateStep = (idx: number, p: Partial<PipelineStepDraft>) =>
    onDraftChange(d => { if (!d) return d; const steps = [...d.pipeline_steps]; steps[idx] = { ...steps[idx]!, ...p }; return { ...d, pipeline_steps: steps }; });
  const moveStep = (idx: number, dir: -1 | 1) =>
    onDraftChange(d => { if (!d || idx + dir < 0 || idx + dir >= d.pipeline_steps.length) return d; const steps = [...d.pipeline_steps]; [steps[idx], steps[idx + dir]] = [steps[idx + dir]!, steps[idx]!]; return { ...d, pipeline_steps: steps }; });

  const saveMutation = useMutation({
    mutationFn: () => {
      if (!draft) throw new Error('no draft');
      const payload = serializeTransitionDraft(draft);
      return draft.id ? updateScenarioTransition(scenarioId, draft.from_page_id, draft.id, payload) : createScenarioTransition(scenarioId, draft.from_page_id, payload);
    },
    onSuccess: () => { errs.clearAll(); toast.success(t('scenarios.editor.transSavedToast')); onClose(); void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all }); },
    onError: err => {
      const m = errs.setFromError(err);
      if (m.conditions_json) setConditionsOpen(true);
      if (m.priority || m.trigger_config) setAdvancedOpen(true);
      toast.error(getErrorMessage(err));
    },
  });

  const deleteMutation = useMutation({
    mutationFn: (tr: { from_page_id: string; id: string }) => deleteScenarioTransition(scenarioId, tr.from_page_id, tr.id),
    onSuccess: () => { toast.success(t('scenarios.editor.transDeletedToast')); onClose(); void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all }); },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const summaryTarget = useMemo(() => {
    if (!draft) return '';
    if (isPageTargetAction(draft.action_type)) {
      if (!draft.target_path) return t('scenarios.editor.noTargetPage');
      const m = pages.find(p => p.path === draft.target_path);
      return m ? `${m.title} (${m.path})` : draft.target_path;
    }
    if (draft.action_type === 'redirect' || draft.action_type === 'webhook') return draft.url.trim() || '—';
    if (draft.action_type === 'feedback') return draft.message.trim().slice(0, 32) || labelOf(t, ACTION_KEY, draft.action_type);
    if (draft.action_type === 'pipeline') return `${labelOf(t, ACTION_KEY, 'pipeline')} (${draft.pipeline_steps.length})`;
    return labelOf(t, ACTION_KEY, draft.action_type);
  }, [draft, pages, t]);

  const feedbackExtraFields: ReadonlyArray<readonly ['clear_fields' | 'focus_field' | 'error_selector' | 'custom_event', string, string]> = [
    ['clear_fields', t('scenarios.feedback.clearFields'), detected.fields.slice(0, 2).join(', ') || 'confirm_code'],
    ['focus_field', t('scenarios.feedback.focusField'), detected.fields[0] || 'confirm_code'],
    ['error_selector', t('scenarios.feedback.errorSelector'), '[data-flow-error]'],
    ['custom_event', t('scenarios.feedback.customEvent'), 'pg:flow'],
  ];

  const isDraftDirty = Boolean(draft && initialDraftSig && JSON.stringify(draft) !== initialDraftSig);
  useSaveShortcut(Boolean(draft && isDraftDirty && !saveMutation.isPending), () => saveMutation.mutate(), { active: Boolean(draft) });

  const toggleClearField = (fieldName: string) => {
    if (!draft) return;
    const current = splitTokenList(draft.clear_fields, /[,，]/);
    const exists = current.includes(fieldName);
    const next = exists ? current.filter(f => f !== fieldName) : [...current, fieldName];
    patchDraft({ clear_fields: next.join(', ') });
  };

  const appendFieldCondition = (fieldName: string) => {
    if (!draft) return;
    const fieldVar = `$input.${fieldName}`;
    try {
      const parsed = JSON.parse(draft.conditions_json || '{}') as { logic?: string; rules?: Array<Record<string, unknown>>; field?: string; op?: string };
      if (parsed && typeof parsed === 'object' && parsed.logic && Array.isArray(parsed.rules) && parsed.rules.length > 0) {
        patchDraft({ conditions_json: JSON.stringify({ ...parsed, rules: [...parsed.rules, { field: fieldVar, op: 'eq', value: '' }] }) }, 'conditions_json');
        return;
      }
      if (parsed && typeof parsed === 'object' && parsed.field && parsed.op) {
        patchDraft({ conditions_json: JSON.stringify({ logic: 'and', rules: [parsed, { field: fieldVar, op: 'eq', value: '' }] }) }, 'conditions_json');
        return;
      }
    } catch { /* fall through */ }
    patchDraft({ conditions_json: JSON.stringify({ logic: 'and', rules: [{ field: fieldVar, op: 'is_not_empty' }] }) }, 'conditions_json');
  };

  const quickChipCls = (active: boolean) => cn(
    'rounded-md border px-2 py-0.5 font-mono text-[11px] transition-colors',
    active ? 'border-brand bg-brand-soft text-brand-ink' : 'border-border bg-surface-muted/60 text-ink-secondary hover:border-brand hover:text-brand-ink',
  );

  return (
    <Modal
      open={draft !== null}
      dirty={isDraftDirty && !saveMutation.isPending}
      onOpenChange={open => { if (!open) onClose(); }}
      title={t(draft?.id ? 'scenarios.editor.editTransTitle' : 'scenarios.editor.addTransTitle')}
      size="lg"
      footer={
        draft && (
          <div className="flex w-full items-center justify-between gap-2">
            <div>
              {draft.id && (
                <Button variant="dangerOutline" size="sm" loading={deleteMutation.isPending} onClick={() => void confirm({ title: t('scenarios.editor.deleteRule'), description: t('scenarios.editor.deleteRuleConfirm'), confirmLabel: t('common.delete'), danger: true }).then(ok => { if (ok && draft.id) deleteMutation.mutate({ from_page_id: draft.from_page_id, id: draft.id }); })}>
                  <Trash2 className="h-3.5 w-3.5" />{t('scenarios.editor.deleteRule')}
                </Button>
              )}
            </div>
            <div className="flex items-center gap-2"><ModalFooter onConfirm={() => saveMutation.mutate()} confirmLabel={t('common.save')} confirmLoading={saveMutation.isPending} /></div>
          </div>
        )
      }
    >
      {draft && (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center gap-2 rounded-xl border border-brand-border/55 bg-brand-soft/35 px-3.5 py-2.5 text-xs">
            <span className="rounded-md bg-surface px-2 py-0.5 font-mono text-[11px] font-medium text-ink shadow-xs">{sourcePage ? `${sourcePage.title} (${sourcePage.path})` : draft.from_page_id}</span>
            <span className="font-semibold text-ink-muted">{t('scenarios.trans.summaryWhen')}</span>
            <Badge size="sm" tone="brand">{labelOf(t, TRIGGER_KEY, draft.trigger_type)}</Badge>
            <ArrowRight className="h-3.5 w-3.5 shrink-0 text-ink-muted" aria-hidden />
            <span className="font-semibold text-ink-muted">{t('scenarios.trans.summaryThen')}</span>
            <Badge size="sm" tone="info">{labelOf(t, ACTION_KEY, draft.action_type)}</Badge>
            {summaryTarget && <span className="max-w-[240px] truncate font-medium text-ink" title={summaryTarget}>{summaryTarget}</span>}
          </div>

          <div className="space-y-3.5 rounded-xl border border-border bg-surface p-4 shadow-xs">
            <div className="text-xs font-semibold text-ink">{t('scenarios.trans.coreSectionTitle')}</div>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t('scenarios.editor.triggerLabel')} error={errs.errors.trigger_type}>
                <Select value={draft.trigger_type} onValueChange={v => patchDraft({ trigger_type: v }, 'trigger_type')} options={selectOpts(t, SCENARIO_TRIGGER_TYPES, TRIGGER_KEY)} />
              </Field>
              <Field label={t('scenarios.editor.actionLabel')} error={errs.errors.action_type}>
                <Select
                  value={draft.action_type}
                  onValueChange={v => {
                    onDraftChange(d => d ? { ...d, action_type: v, feedback_mode: v === 'feedback' && !d.feedback_mode ? 'inline' : d.feedback_mode, pipeline_steps: v === 'pipeline' && !d.pipeline_steps.length ? [emptyPipelineStep('set_var'), emptyPipelineStep('navigate')] : d.pipeline_steps } : d);
                    errs.clearField('action_type');
                  }}
                  options={selectOpts(t, SCENARIO_ACTION_TYPES, ACTION_KEY)}
                />
              </Field>
            </div>
            {draft.trigger_type === 'auto_timer' && (
              <Field label={t('scenarios.editor.timerSeconds')} error={errs.errors.trigger_config} className="max-w-xs">
                <NumberInput min={1} max={3600} fallback={1} value={draft.seconds} hasError={Boolean(errs.errors.trigger_config)} onValueChange={seconds => patchDraft({ seconds }, 'trigger_config')} />
              </Field>
            )}
            {isPageTargetAction(draft.action_type) && (
              <Field label={t('scenarios.editor.targetPageLabel')} required={draft.action_type !== 'end_flow'} hint={draft.action_type === 'end_flow' ? t('scenarios.editor.endFlowTargetHint') : undefined} error={errs.errors.action_config}>
                <Select value={draft.target_path} allowEmpty={draft.action_type === 'end_flow'} emptyLabel={t('scenarios.editor.noTargetPage')} onValueChange={v => patchDraft({ target_path: v, target_page_id: pages.find(p => p.path === v)?.id ?? '' }, 'action_config')} options={targetPageOptions} />
              </Field>
            )}
            {(draft.action_type === 'redirect' || draft.action_type === 'webhook') && (
              <Field label={t('scenarios.editor.targetUrlLabel')} required error={errs.errors.action_config}>
                <Input value={draft.url} hasError={Boolean(errs.errors.action_config)} onChange={e => patchDraft({ url: e.target.value }, 'action_config')} placeholder={draft.action_type === 'webhook' ? 'https://hooks.example.com/events' : 'https://example.com'} className="font-mono" />
              </Field>
            )}
            {draft.action_type === 'feedback' && (
              <Field label={t('scenarios.editor.alertMsgLabel')} error={errs.errors.action_config}>
                <Textarea rows={2} value={draft.message} hasError={Boolean(errs.errors.action_config)} onChange={e => patchDraft({ message: e.target.value }, 'action_config')} placeholder={t('scenarios.editor.alertMsgPlaceholder')} />
              </Field>
            )}
            {draft.action_type === 'pipeline' && (
              <div className="space-y-3 rounded-lg border border-border bg-surface-muted/25 p-3">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-semibold text-ink">{t('scenarios.pipeline.title')}</span>
                  <Button type="button" size="xs" variant="secondary" onClick={() => onDraftChange(d => d ? { ...d, pipeline_steps: [...d.pipeline_steps, emptyPipelineStep('set_var')] } : d)}><Plus className="h-3 w-3" />{t('scenarios.pipeline.addStep')}</Button>
                </div>
                {draft.pipeline_steps.length === 0 ? <p className="text-xs text-ink-muted">{t('scenarios.pipeline.empty')}</p> : (
                  <div className="space-y-2.5">
                    {draft.pipeline_steps.map((step, idx) => (
                      <div key={idx} className="space-y-2.5 rounded-lg border border-border bg-surface p-2.5">
                        <div className="flex items-center gap-2">
                          <span className="font-mono text-[11px] font-semibold text-ink-muted">#{idx + 1}</span>
                          <Select size="sm" className="flex-1" value={step.type} onValueChange={v => updateStep(idx, { type: v })} options={selectOpts(t, PIPELINE_STEP_TYPES, PIPELINE_STEP_KEY)} />
                          <Button type="button" size="iconSm" variant="ghost" disabled={idx === 0} title={t('common.moveUp')} aria-label={t('common.moveUp')} onClick={() => moveStep(idx, -1)}><ArrowUp className="h-3 w-3" /></Button>
                          <Button type="button" size="iconSm" variant="ghost" disabled={idx === draft.pipeline_steps.length - 1} title={t('common.moveDown')} aria-label={t('common.moveDown')} onClick={() => moveStep(idx, 1)}><ArrowDown className="h-3 w-3" /></Button>
                          <Button type="button" size="iconSm" variant="ghost" className="text-danger-ink" title={t('common.delete')} aria-label={t('common.delete')} onClick={() => onDraftChange(d => d ? { ...d, pipeline_steps: d.pipeline_steps.filter((_, i) => i !== idx) } : d)}><Trash2 className="h-3 w-3" /></Button>
                        </div>
                        {step.type === 'set_var' && (
                          <div className="grid gap-2 sm:grid-cols-2">
                            <Input value={step.key} onChange={e => updateStep(idx, { key: e.target.value })} placeholder={t('scenarios.pipeline.varKey')} className="h-8 font-mono text-xs" />
                            <Input value={step.value} onChange={e => updateStep(idx, { value: e.target.value })} placeholder={t('scenarios.pipeline.varValue')} className="h-8 font-mono text-xs" />
                          </div>
                        )}
                        {(step.type === 'webhook' || step.type === 'redirect') && <Input value={step.url} onChange={e => updateStep(idx, { url: e.target.value })} placeholder="https://example.com" className="h-8 font-mono text-xs" />}
                        {step.type === 'decision_http' && (
                          <div className="space-y-2">
                            <div className="grid gap-2 sm:grid-cols-4">
                              <Select size="sm" value={step.method || 'POST'} onValueChange={v => updateStep(idx, { method: v })} options={[{ value: 'POST', label: 'POST' }, { value: 'GET', label: 'GET' }]} />
                              <Input value={step.url} onChange={e => updateStep(idx, { url: e.target.value })} placeholder="https://decision.internal/check" className="h-8 font-mono text-xs sm:col-span-2" />
                              <NumberInput min={100} max={3000} fallback={2000} value={step.timeout_ms} onValueChange={timeout_ms => updateStep(idx, { timeout_ms })} className="h-8 font-mono text-xs" />
                            </div>
                            <Input value={step.field_map_json} onChange={e => updateStep(idx, { field_map_json: e.target.value })} placeholder={t('scenarios.pipeline.fieldMap')} className="h-8 font-mono text-xs" />
                            <Input value={step.extract_json} onChange={e => updateStep(idx, { extract_json: e.target.value })} placeholder={t('scenarios.pipeline.extractMap')} className="h-8 font-mono text-xs" />
                            <p className="text-[11px] text-ink-muted">{t('scenarios.pipeline.decisionHint')}</p>
                          </div>
                        )}
                        {isPageTargetAction(step.type) && <Select size="sm" value={step.path} onValueChange={v => updateStep(idx, { path: v, target_page_id: pages.find(p => p.path === v)?.id ?? '' })} options={targetPageOptions} />}
                        {step.type === 'feedback' && (
                          <div className="grid gap-2 sm:grid-cols-2">
                            <Input value={step.message} onChange={e => updateStep(idx, { message: e.target.value })} placeholder={t('scenarios.editor.alertMsgPlaceholder')} className="h-8 text-xs sm:col-span-2" />
                            <Select size="sm" value={step.feedback_mode || 'inline'} onValueChange={v => updateStep(idx, { feedback_mode: v })} options={selectOpts(t, SCENARIO_FEEDBACK_MODES, FEEDBACK_MODE_KEY)} />
                            <Input value={step.clear_fields} onChange={e => updateStep(idx, { clear_fields: e.target.value })} placeholder={t('scenarios.feedback.clearFields')} className="h-8 font-mono text-xs" />
                          </div>
                        )}
                        <details className="text-xs">
                          <summary className="cursor-pointer text-ink-muted hover:text-ink">{t('scenarios.pipeline.whenToggle')}</summary>
                          <div className="mt-2"><ConditionBuilder json={step.when_json || '{}'} detectedFields={detected.fields} onChange={when_json => updateStep(idx, { when_json })} /></div>
                        </details>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )}
          </div>

          <DisclosurePanel open={conditionsOpen} onOpenChange={setConditionsOpen} icon={<GitBranch className="h-4 w-4 shrink-0 text-brand" aria-hidden />} title={t('scenarios.trans.conditionsTitle')} badge={hasConditions ? <Badge size="sm" tone="brand">{t('scenarios.trans.conditionsActiveBadge')}</Badge> : undefined} summary={detected.fields.length ? t('scenarios.editor.detectedFieldsHint', { fields: detected.fields.join(', ') }) : t('scenarios.trans.conditionsHint')} bodyClassName="space-y-3.5 bg-surface p-4">
            {detected.fields.length > 0 && (
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-[11px] text-ink-muted">{t('scenarios.editor.detectedQuickFill')}</span>
                {detected.fields.map(f => (
                  <button key={f} type="button" onClick={() => appendFieldCondition(f)} className={quickChipCls(false)}>+$input.{f}</button>
                ))}
              </div>
            )}
            <Field error={errs.errors.conditions_json}>
              <ConditionBuilder json={draft.conditions_json || '{}'} detectedFields={detected.fields} onChange={conditions_json => patchDraft({ conditions_json }, 'conditions_json')} />
            </Field>
          </DisclosurePanel>

          <DisclosurePanel open={advancedOpen} onOpenChange={setAdvancedOpen} icon={<SlidersHorizontal className="h-4 w-4 shrink-0 text-ink-muted" aria-hidden />} title={t('scenarios.trans.advancedTitle')} badge={advancedCount > 0 ? <Badge size="sm" tone="info">{t('scenarios.trans.advancedCountBadge', { count: advancedCount })}</Badge> : undefined} summary={t('scenarios.trans.advancedHint')} bodyClassName="space-y-3.5 bg-surface p-4">
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t('scenarios.editor.priorityLabel')} hint={t('scenarios.editor.priorityHint')} error={errs.errors.priority}>
                <NumberInput fallback={0} value={draft.priority} hasError={Boolean(errs.errors.priority)} onValueChange={priority => patchDraft({ priority }, 'priority')} />
              </Field>
              {(isPageTargetAction(draft.action_type) || draft.action_type === 'redirect' || draft.action_type === 'feedback') && (
                <Field label={t('scenarios.feedback.delayMs')}>
                  <NumberInput min={0} max={5000} fallback={0} value={draft.delay_ms} onValueChange={delay_ms => patchDraft({ delay_ms })} />
                </Field>
              )}
            </div>
            {draft.trigger_type === 'form_submit' && (
              <Field label={t('scenarios.trigger.formId')} hint={t('scenarios.trigger.formIdHint')} error={errs.errors.trigger_config}>
                <Input value={draft.form_id} onChange={e => patchDraft({ form_id: e.target.value })} placeholder="verify-form" className="font-mono" />
                {detected.formIds.length > 0 && (
                  <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                    <span className="text-[11px] text-ink-muted">{t('scenarios.editor.detectedQuickFill')}</span>
                    {detected.formIds.map(fid => (
                      <button key={fid} type="button" onClick={() => patchDraft({ form_id: draft.form_id === fid ? '' : fid }, 'trigger_config')} className={quickChipCls(draft.form_id === fid)}>{fid}</button>
                    ))}
                  </div>
                )}
              </Field>
            )}
            {draft.trigger_type === 'button_click' && (
              <Field label={t('scenarios.trigger.buttonAction')} hint={t('scenarios.trigger.buttonActionHint')} error={errs.errors.trigger_config}>
                <Input value={draft.button_action} onChange={e => patchDraft({ button_action: e.target.value })} placeholder="ack" className="font-mono" />
                {detected.actions.length > 0 && (
                  <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                    <span className="text-[11px] text-ink-muted">{t('scenarios.editor.detectedQuickFill')}</span>
                    {detected.actions.map(act => (
                      <button key={act} type="button" onClick={() => patchDraft({ button_action: draft.button_action === act ? '' : act }, 'trigger_config')} className={quickChipCls(draft.button_action === act)}>{act}</button>
                    ))}
                  </div>
                )}
              </Field>
            )}
            {draft.trigger_type === 'auto_timer' && <Checkbox checked={draft.silent} onCheckedChange={v => patchDraft({ silent: Boolean(v) })} label={t('scenarios.trigger.timerSilent')} />}
            {draft.action_type === 'webhook' && (
              <Field label={t('scenarios.webhook.fallbackLabel')} hint={t('scenarios.webhook.fallbackHint')}>
                <Select value={draft.fallback} onValueChange={v => patchDraft({ fallback: v })} allowEmpty emptyLabel={t('scenarios.webhook.noFallback')} options={targetPageOptions} />
              </Field>
            )}
            {draft.action_type === 'feedback' && (
              <div className="space-y-3 border-t border-border/70 pt-3">
                <Field label={t('scenarios.feedback.modeLabel')}>
                  <Select value={draft.feedback_mode || 'inline'} onValueChange={v => patchDraft({ feedback_mode: v })} options={selectOpts(t, SCENARIO_FEEDBACK_MODES, FEEDBACK_MODE_KEY)} />
                </Field>
                <div className="grid gap-3 sm:grid-cols-2">
                  {feedbackExtraFields.map(([key, label, placeholder]) => {
                    const selectedClearFields = key === 'clear_fields' ? new Set(splitTokenList(draft.clear_fields, /[,，]/)) : null;
                    return (
                      <Field key={key} label={label}>
                        <Input value={draft[key]} onChange={e => patchDraft({ [key]: e.target.value })} placeholder={placeholder} className="font-mono text-xs" />
                        {(key === 'clear_fields' || key === 'focus_field') && detected.fields.length > 0 && (
                          <div className="mt-1 flex flex-wrap items-center gap-1">
                            {detected.fields.map(f => (
                              <button
                                key={f}
                                type="button"
                                onClick={() => key === 'clear_fields' ? toggleClearField(f) : patchDraft({ focus_field: draft.focus_field === f ? '' : f })}
                                className={quickChipCls(key === 'clear_fields' ? Boolean(selectedClearFields?.has(f)) : draft.focus_field === f)}
                              >
                                {f}
                              </button>
                            ))}
                          </div>
                        )}
                      </Field>
                    );
                  })}
                </div>
              </div>
            )}
          </DisclosurePanel>
        </div>
      )}
    </Modal>
  );
}

export function ScenarioPreviewModal({
  open, onOpenChange, scenario, pages, entryPath, activePageId, onActivePageIdChange,
}: {
  open: boolean; onOpenChange: (open: boolean) => void; scenario: Scenario; pages: ScenarioPage[];
  entryPath: string; activePageId: string; onActivePageIdChange: (pageId: string) => void;
}) {
  const { t } = useT();
  const [viewport, setViewport] = useState<'desktop' | 'mobile'>('desktop');
  const { pagesById, pagesByPath, pageOptions } = useMemo(() => {
    const byId = new Map<string, ScenarioPage>();
    const byPath = new Map<string, ScenarioPage>();
    for (const p of pages) { byId.set(p.id, p); byPath.set(p.path, p); byPath.set(p.path.replace(/^\//, ''), p); }
    return { pagesById: byId, pagesByPath: byPath, pageOptions: pages.map(p => ({ value: p.id, label: `${p.title} (${p.path})` })) };
  }, [pages]);

  const activePage = pagesById.get(activePageId) ?? pages[0] ?? null;
  const activeTransitions = activePage?.transitions ?? [];
  const previewDoc = useMemo(() => (activePage ? composeScenarioPreviewHtml(scenario, activePage, true) : ''), [scenario, activePage]);

  return (
    <Modal open={open} onOpenChange={onOpenChange} title={t('scenarios.editor.previewTitle')} description={t('scenarios.editor.previewDesc', { entry: entryPath })} size="2xl" expandable footer={<ModalFooter closeOnly />}>
      <div className="space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Select size="sm" className="w-64" value={activePage?.id ?? ''} onValueChange={onActivePageIdChange} options={pageOptions} />
          <ViewportSegmented value={viewport} onChange={setViewport} showLabels />
        </div>
        <div className="flex justify-center overflow-auto overscroll-contain rounded-lg border border-border bg-surface-muted/40 p-3">
          {previewDoc ? (
            <iframe title={t('scenarios.editor.previewFrameTitle')} sandbox="" referrerPolicy="no-referrer" srcDoc={PREVIEW_CSP_POLICY + previewDoc} className={cn('h-[520px] rounded-lg border border-border bg-surface shadow-sm', viewport === 'mobile' ? 'w-[375px]' : 'w-full')} />
          ) : (
            <div className="py-16"><EmptyState title={t('scenarios.editor.previewEmptyHtml')} /></div>
          )}
        </div>
        <div className="space-y-2 rounded-lg border border-border bg-surface-muted/25 p-3">
          <div className="text-xs font-medium text-ink-secondary">{t('scenarios.editor.previewTransitions')}</div>
          {activeTransitions.length === 0 ? <p className="text-xs text-ink-muted">{t('scenarios.editor.previewNoTransitions')}</p> : (
            <div className="flex flex-wrap gap-2">
              {activeTransitions.map(tr => {
                const tp = str(parseJsonObj(tr.action_config).path);
                const targetPage = tp ? pagesByPath.get(tp) ?? pagesByPath.get(tp.replace(/^\//, '')) : undefined;
                return (
                  <Button key={tr.id} size="xs" variant="secondary" disabled={!targetPage} onClick={() => { if (targetPage) onActivePageIdChange(targetPage.id); }}>
                    <span>{labelOf(t, TRIGGER_KEY, tr.trigger_type)} → {labelOf(t, ACTION_KEY, tr.action_type)}</span>
                    {targetPage && <><ArrowRight className="h-3 w-3" /><span className="font-mono">{targetPage.path}</span></>}
                  </Button>
                );
              })}
            </div>
          )}
        </div>
      </div>
    </Modal>
  );
}
