import { useCallback, useMemo, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { CheckCircle2, Pencil, Plus, RefreshCw, SlidersHorizontal, Sparkles, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import type { LLMConfigResponse } from '@/api/generated';
import { createLlmConfig, deleteLlmConfig, fetchLlmModels, getLlmPolicySettings, listLlmConfigs, testLlmConfig, testLlmUnsaved, updateLlmConfig, updateLlmPolicySettings } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, Combobox, DataSurface, DataTable, DisclosurePanel, EmptyState, Field, IconButton, Input, Modal, ModalClose, PasswordInput, Select, Switch, Textarea } from '@/design-system';
import { useT } from '@/i18n';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { useAppMutation } from '@/lib/useAppMutation';
import { useConfirmAction } from '@/lib/useConfirmAction';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { useSavedFeedback } from './settingsHooks';
import { SettingsCard, TextField } from './settingsUi';

interface LlmFormDraft {
  name: string; provider: string; apiFormat: string; apiBase: string; apiKey: string;
  model: string; models: string[]; customModelMode: boolean; status: string; notes: string;
}
const DEFAULT_FORM: LlmFormDraft = {
  name: '', provider: 'openai', apiFormat: 'openai', apiBase: 'https://api.openai.com/v1',
  apiKey: '', model: '', models: [], customModelMode: false, status: 'active', notes: '',
};
const llmFormSig = (f: LlmFormDraft) => JSON.stringify([f.name.trim(), f.provider, f.apiFormat, f.apiBase.trim(), f.apiKey.trim(), f.model.trim(), f.status, f.notes.trim()]);

export function LlmSection() {
  const { t } = useT();
  const askConfirm = useConfirmAction();
  const policySaved = useSavedFeedback();

  const providerPresets = useMemo(() => [
    { value: 'openai', label: t('settings.llm.presetOpenai'), base: 'https://api.openai.com/v1', format: 'openai' },
    { value: 'deepseek', label: 'DeepSeek', base: 'https://api.deepseek.com/v1', format: 'openai' },
    { value: 'anthropic', label: 'Anthropic Claude', base: 'https://api.anthropic.com', format: 'anthropic' },
    { value: 'ollama', label: t('settings.llm.presetOllama'), base: 'http://127.0.0.1:11434/v1', format: 'openai' },
    { value: 'custom', label: t('settings.llm.presetCustom'), base: '', format: 'openai' },
  ], [t]);
  const providerPresetOptions = useMemo(() => providerPresets.map(p => ({ value: p.value, label: p.label })), [providerPresets]);

  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<LLMConfigResponse | null>(null);
  const [form, setForm] = useState<LlmFormDraft>(DEFAULT_FORM);
  const [initialSig, setInitialSig] = useState('');
  const [unsavedTestRes, setUnsavedTestRes] = useState<{ ok: boolean; msg: string } | null>(null);
  const fieldErrs = useFieldErrors<'name' | 'provider' | 'api_base' | 'api_key' | 'model' | 'notes'>();
  const patchForm = (patch: Partial<LlmFormDraft>) => setForm(prev => ({ ...prev, ...patch }));

  const listQuery = useQuery({ queryKey: queryKeys.llmConfigs.all, queryFn: () => fetchAllPages((page, pageSize) => listLlmConfigs(page, pageSize)) });
  const policyQuery = useQuery({ queryKey: queryKeys.settings.llmPolicy, queryFn: getLlmPolicySettings });

  const policyMutation = useAppMutation({
    mutationFn: (allow: boolean) => updateLlmPolicySettings(allow),
    invalidate: [queryKeys.settings.llmPolicy], successToast: t('settings.llm.policyUpdatedToast'),
    onSuccess: () => policySaved.markSaved(),
  });
  const deleteMutation = useAppMutation({ mutationFn: (id: string) => deleteLlmConfig(id), invalidate: [queryKeys.llmConfigs.all], successToast: t('common.deleted') });

  const modalSessionRef = useRef(0);
  const openModal = useCallback((cfg?: LLMConfigResponse) => {
    modalSessionRef.current += 1;
    setEditing(cfg ?? null);
    const next: LlmFormDraft = {
      name: cfg?.name ?? '', provider: cfg?.provider || 'openai', apiFormat: cfg?.api_format || 'openai',
      apiBase: cfg?.api_base || 'https://api.openai.com/v1', apiKey: '', model: cfg?.model ?? '',
      models: cfg?.models ?? [], customModelMode: false, status: cfg?.status || 'active', notes: cfg?.notes ?? '',
    };
    setForm(next);
    setInitialSig(llmFormSig(next));
    setUnsavedTestRes(null);
    fieldErrs.clearAll();
    setModalOpen(true);
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const handleModalOpenChange = (nextOpen: boolean) => {
    if (!nextOpen) modalSessionRef.current += 1;
    setModalOpen(nextOpen);
  };

  const modalDirty = useMemo(() => modalOpen && initialSig !== '' && llmFormSig(form) !== initialSig, [modalOpen, initialSig, form]);

  const fetchModelsMutation = useAppMutation({
    mutationFn: async (session: number) => ({
      session,
      res: await fetchLlmModels({ config_id: editing?.id || undefined, provider: form.provider, api_format: form.apiFormat, api_base: form.apiBase.trim(), api_key: form.apiKey.trim() }),
    }),
    fieldErrors: fieldErrs,
    onSuccess: ({ session, res }) => {
      if (modalSessionRef.current !== session) return;
      const list = res.models ?? [];
      setForm(prev => ({ ...prev, models: list, ...(list.length > 0 && !prev.model ? { model: list[0]! } : {}) }));
      toast.success(t('settings.llm.modelsFetchedToast', { count: list.length }));
    },
  });

  const saveMutation = useAppMutation({
    mutationFn: () => {
      const base = {
        name: form.name.trim(), provider: form.provider, api_format: form.apiFormat, api_base: form.apiBase.trim(),
        model: form.model.trim(), models: form.models.length > 0 ? form.models : form.model.trim() ? [form.model.trim()] : [],
        status: form.status, notes: form.notes.trim(),
      };
      return editing
        ? updateLlmConfig(editing.id, { ...base, api_key: form.apiKey.trim() || undefined })
        : createLlmConfig({ ...base, api_key: form.apiKey.trim() });
    },
    invalidate: [queryKeys.llmConfigs.all], fieldErrors: fieldErrs, successToast: t('common.saved'), onSuccess: () => setModalOpen(false),
  });

  const testMutation = useAppMutation({
    mutationFn: (id: string) => testLlmConfig(id),
    onSuccess: res => { if (res.success) toast.success(res.message || t('settings.llm.testOk')); else toast.error(res.message || t('settings.llm.testFail')); },
  });

  const testUnsavedMutation = useAppMutation({
    mutationFn: async (session: number) => ({
      session,
      res: await testLlmUnsaved({ config_id: editing?.id || undefined, provider: form.provider, api_format: form.apiFormat, api_base: form.apiBase.trim(), api_key: form.apiKey.trim(), model: form.model.trim() }),
    }),
    fieldErrors: fieldErrs, suppressErrorToast: true,
    onSuccess: ({ session, res }) => {
      if (modalSessionRef.current !== session) return;
      setUnsavedTestRes({ ok: res.success, msg: res.message || (res.success ? t('settings.llm.testOk') : t('settings.llm.testFail')) });
    },
    onError: (err, session) => {
      if (modalSessionRef.current !== session) return;
      setUnsavedTestRes({ ok: false, msg: getErrorMessage(err) });
    },
  });

  const firstActiveId = (listQuery.data ?? []).find(c => c.status === 'active')?.id ?? '';
  const allowPrivateLlm = Boolean(policyQuery.data?.allow_private_endpoints);
  const hasAdvancedConfig = form.apiFormat !== 'openai' || form.status !== 'active' || Boolean(form.notes.trim());
  const modelOptions = useMemo(() => form.models.map(m => ({ value: m, label: m })), [form.models]);

  const llmColumns = useMemo<ColumnDef<LLMConfigResponse, unknown>[]>(() => [
    {
      accessorKey: 'name', header: t('settings.llm.colName'),
      cell: ({ row }) => (
        <div className="min-w-0">
          <div className="flex items-center gap-1.5">
            <span className="font-medium text-ink">{row.original.name}</span>
            {row.original.id === firstActiveId && <Badge size="sm" tone="info">{t('settings.llm.activeDefault')}</Badge>}
          </div>
          <div className="max-w-xs truncate font-mono text-[11px] text-ink-muted" title={row.original.api_base}>{row.original.api_base}</div>
        </div>
      ),
    },
    {
      accessorKey: 'model', header: t('settings.llm.colModel'),
      cell: ({ row }) => <div className="flex items-center gap-1.5"><Badge size="sm" tone="brand">{row.original.provider}</Badge><code className="font-mono text-xs text-ink">{row.original.model || '—'}</code></div>,
    },
    {
      accessorKey: 'status', header: t('common.status'),
      cell: ({ row }) => <Badge size="sm" tone={row.original.status === 'active' ? 'success' : 'neutral'} dot>{row.original.status === 'active' ? t('common.enabled') : t('common.disabled')}</Badge>,
    },
    {
      id: 'actions', header: t('common.actions'),
      cell: ({ row }) => (
        <div className="flex items-center justify-end gap-1">
          <Button size="xs" variant="secondary" loading={testMutation.isPending && testMutation.variables === row.original.id} onClick={() => testMutation.mutate(row.original.id)}>
            <CheckCircle2 className="h-3 w-3" />{t('smtp.action.test')}
          </Button>
          <Button size="iconSm" variant="ghost" title={t('common.edit')} aria-label={t('common.edit')} onClick={() => openModal(row.original)}>
            <Pencil className="h-3.5 w-3.5" />
          </Button>
          <IconButton
            label={t('common.delete')}
            onClick={() => askConfirm({ title: t('common.confirmDeleteTitle'), description: t('settings.llm.deleteConfirm', { name: row.original.name }), danger: true }, () => deleteMutation.mutate(row.original.id))}
          >
            <Trash2 className="h-3.5 w-3.5 text-danger" />
          </IconButton>
        </div>
      ),
    },
  // eslint-disable-next-line react-hooks/exhaustive-deps
  ], [t, firstActiveId, openModal, askConfirm, testMutation.isPending, testMutation.variables]);

  return (
    <div className="space-y-6">
      <SettingsCard
        title={t('settings.llm.policyTitle')} description={t('settings.llm.policyDesc')}
        instant saving={policyMutation.isPending} savedAt={policySaved.savedAt} justSaved={policySaved.justSaved}
        badges={!policyQuery.isLoading && !policyQuery.isError ? <Badge size="sm" tone={allowPrivateLlm ? 'success' : 'neutral'}>{allowPrivateLlm ? t('settings.ux.on') : t('settings.ux.off')}</Badge> : undefined}
        actions={
          policyQuery.isError ? (
            <Button size="xs" variant="secondary" onClick={() => void policyQuery.refetch()}>{t('common.retry')}</Button>
          ) : (
            <Switch checked={allowPrivateLlm} onCheckedChange={checked => policyMutation.mutate(checked)} disabled={policyQuery.isLoading || policyQuery.isError || policyMutation.isPending} label={t('settings.llm.policySwitch')} />
          )
        }
      />

      <DataSurface
        toolbar={
          <>
            <div className="flex items-center gap-2 text-xs font-semibold text-ink"><Sparkles className="h-4 w-4 text-brand" /><span>{t('settings.llm.listTitle')}</span></div>
            <Button size="sm" variant="primary" onClick={() => openModal()}><Plus className="h-3.5 w-3.5" />{t('settings.llm.addBtn')}</Button>
          </>
        }
      >
        <DataTable
          data={listQuery.data ?? []} rowKey={c => c.id} loading={listQuery.isLoading} error={listQuery.error} onRetry={() => void listQuery.refetch()}
          emptyState={<EmptyState icon={<Sparkles className="h-5 w-5" />} title={t('settings.llm.emptyTitle')} description={t('settings.llm.emptyDesc')} className="py-10" />}
          columns={llmColumns}
        />
      </DataSurface>

      <Modal
        open={modalOpen} onOpenChange={handleModalOpenChange} dirty={modalDirty} restoreFocus
        title={editing ? t('settings.llm.editTitle') : t('settings.llm.createTitle')} size="lg"
        footer={
          <div className="flex w-full flex-wrap items-center justify-between gap-2">
            <Button variant="secondary" size="sm" disabled={!form.apiBase.trim() || !form.model.trim()} loading={testUnsavedMutation.isPending} onClick={() => testUnsavedMutation.mutate(modalSessionRef.current)}>
              <CheckCircle2 className="h-3.5 w-3.5" />{t('settings.llm.testUnsaved')}
            </Button>
            <div className="flex items-center gap-2">
              <ModalClose asChild><Button variant="secondary" size="sm">{t('common.cancel')}</Button></ModalClose>
              <Button variant="primary" size="sm" disabled={!form.name.trim() || !form.apiBase.trim() || !form.model.trim() || (Boolean(editing) && !modalDirty)} loading={saveMutation.isPending} onClick={() => saveMutation.mutate()}>{t('common.save')}</Button>
            </div>
          </div>
        }
      >
        <div className="space-y-4">
          <div className="space-y-3">
            <div className="text-[11px] font-semibold tracking-wide text-ink-muted">{t('settings.ux.llmBasicTitle')}</div>
            <div className="grid gap-3 sm:grid-cols-2">
              <TextField label={t('settings.llm.colName')} required error={fieldErrs.errors.name} value={form.name} onChange={v => { patchForm({ name: v }); fieldErrs.clearField('name'); }} placeholder={t('settings.llm.namePlaceholder')} />
              <Field label={t('settings.llm.providerPreset')} error={fieldErrs.errors.provider}>
                <Select
                  value={form.provider}
                  onValueChange={v => {
                    const preset = providerPresets.find(p => p.value === v);
                    patchForm({ provider: v, ...(preset?.base ? { apiBase: preset.base } : {}), ...(preset ? { apiFormat: preset.format } : {}) });
                    fieldErrs.clearField('provider');
                  }}
                  options={providerPresetOptions}
                />
              </Field>
            </div>
            <TextField label="API Base URL" required error={fieldErrs.errors.api_base} value={form.apiBase} onChange={v => { patchForm({ apiBase: v }); fieldErrs.clearField('api_base'); }} placeholder="https://api.openai.com/v1" className="font-mono" />
            <Field label={editing ? t('settings.llm.apiKeyKeep') : 'API Key'} error={fieldErrs.errors.api_key}>
              <PasswordInput
                value={form.apiKey}
                hasError={Boolean(fieldErrs.errors.api_key)}
                autoComplete="new-password"
                onChange={e => { patchForm({ apiKey: e.target.value }); fieldErrs.clearField('api_key'); }}
                placeholder="sk-..."
                className="font-mono"
              />
            </Field>
            <div className="grid items-start gap-3 sm:grid-cols-12">
              <Field
                label={
                  <span className="inline-flex items-center gap-2">
                    <span>{t('settings.llm.modelId')}</span>
                    {form.models.length > 0 && (
                      <button type="button" onClick={() => patchForm({ customModelMode: !form.customModelMode })} className="text-[11px] font-medium text-brand-ink hover:underline">
                        {form.customModelMode ? t('settings.llm.pickFromList') : t('settings.llm.manualInput')}
                      </button>
                    )}
                  </span>
                }
                required className="sm:col-span-9" error={fieldErrs.errors.model}
              >
                {form.models.length > 0 && !form.customModelMode ? (
                  <Combobox value={form.model} hasError={Boolean(fieldErrs.errors.model)} searchPlaceholder={t('settings.llm.searchModels')} onValueChange={model => { patchForm({ model }); fieldErrs.clearField('model'); }} options={modelOptions} />
                ) : (
                  <Input value={form.model} hasError={Boolean(fieldErrs.errors.model)} onChange={e => { patchForm({ model: e.target.value }); fieldErrs.clearField('model'); }} placeholder="gpt-4o-mini / deepseek-chat" className="font-mono" />
                )}
              </Field>
              <div className="sm:col-span-3 sm:mt-[22px]">
                <Button size="md" variant="secondary" className="w-full" loading={fetchModelsMutation.isPending} onClick={() => fetchModelsMutation.mutate(modalSessionRef.current)}>
                  <RefreshCw className="h-3.5 w-3.5" />{t('settings.llm.fetchModels')}
                </Button>
              </div>
            </div>
          </div>

          <DisclosurePanel
            key={editing?.id ?? 'new'}
            defaultOpen={hasAdvancedConfig}
            icon={<SlidersHorizontal className="h-3.5 w-3.5" />}
            title={t('settings.ux.llmAdvancedTitle')}
            summary={t('settings.ux.llmAdvancedSummary', {
              format: form.apiFormat === 'anthropic' ? 'Anthropic' : t('settings.llm.formatOpenai'),
              status: form.status === 'active' ? t('common.enabled') : t('common.disabled'),
            })}
            bodyClassName="space-y-3"
          >
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t('settings.llm.apiFormat')}>
                <Select value={form.apiFormat} onValueChange={apiFormat => patchForm({ apiFormat })} options={[{ value: 'openai', label: t('settings.llm.formatOpenai') }, { value: 'anthropic', label: 'Anthropic' }]} />
              </Field>
              <Field label={t('common.status')}>
                <Select value={form.status} onValueChange={status => patchForm({ status })} options={[{ value: 'active', label: t('settings.llm.activeOption') }, { value: 'disabled', label: t('common.disabled') }]} />
              </Field>
            </div>
            <Field label={t('common.remark')}><Textarea rows={2} value={form.notes} onChange={e => patchForm({ notes: e.target.value })} /></Field>
          </DisclosurePanel>

          {unsavedTestRes && (
            <Alert tone={unsavedTestRes.ok ? 'success' : 'danger'}>
              {unsavedTestRes.ok ? t('settings.llm.testUnsavedOk', { msg: unsavedTestRes.msg }) : t('settings.llm.testUnsavedFail', { msg: unsavedTestRes.msg })}
            </Alert>
          )}
        </div>
      </Modal>
    </div>
  );
}
