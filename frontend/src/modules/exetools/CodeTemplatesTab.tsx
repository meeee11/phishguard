import { useEffect, useMemo, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  ArrowRight, Copy, Download, FileCode2, HelpCircle, Layers, Plus, Radio,
  RotateCcw, SlidersHorizontal, Sparkles, Trash2, Undo2, X,
} from 'lucide-react';
import { toast } from 'sonner';
import { listListeners } from '@/api/beacon';
import { ApiError, getErrorMessage, triggerBlobDownload } from '@/api/client';
import { queryKeys } from '@/api/queryKeys';
import type { CodeTemplateResponse, CodeTemplateSummary, PaginatedResponse } from '@/api/generated';
import {
  buildCompileFormData, checkConnectivity, createCodeTemplate, deleteCodeTemplate, generateCode,
  generateExe, getCodeTemplate, getDefaultTemplate, listCodeTemplates, listProfiles, stripStepKeys,
  updateCodeTemplate, type StepConfig,
} from '@/api/exetools';
import {
  ActionMenu, Badge, Button, CodeEditor, type CodeEditorHandle, EmptyState, Field, Input, Modal,
  Pagination, SearchInput, Select, useConfirm,
} from '@/design-system';
import { useT } from '@/i18n';
import { copyWithToast } from '@/lib/clipboard';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { formatBytes } from '@/lib/format';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { useLlmConfigOptions } from '@/lib/useLlmConfigOptions';
import { useSaveShortcut } from '@/lib/useSaveShortcut';
import { generateUUID } from '@/lib/uuid';
import { StepChainEditor } from './StepChainEditor';
import { CppReferenceModal, DirtyBadge, SelectorRibbon } from './exetoolsUi';
import {
  REQUIRED_TOKENS, missingPlaceholders, missingStepMarkers,
  parseSteps, stepLabel, useConfirmDiscard, useStepMetas,
} from './exetoolsUtils';

export interface CodeTemplatesTabProps {
  onStateChange: (state: { dirty: boolean; canBuild: boolean; busy: boolean }) => void;
  registerActions: (actions: { save: () => Promise<string | null>; build: () => Promise<void> }) => void;
  onGoProfiles: () => void; onGoLlm: () => void; mingwOk: boolean;
}

const EMPTY_FORM = {
  name: '', description: '', server_ip: '127.0.0.1', server_port: '443',
  output_name: '', target_label: '', post_process_profile_id: '',
};
const DIRTY_KEYS = ['name', 'description', 'server_ip', 'server_port', 'output_name', 'post_process_profile_id'] as const;
const IDLE_COMPILE = { running: false, seconds: 0, error: null as string | null };
const IDLE_UI = {
  stepsOpen: false, showReference: false, logOpen: false, listenerId: '',
  connectivity: null as { ok: boolean; message: string } | null,
  prevCode: null as string | null,
  lastBuild: null as { time: string; filename: string; size: number; blob: Blob } | null,
};
const extraTokens = (code: string) => { const m = code.match(/\{\{STEP_[A-Z_]+\}\}/g); return m ? [...new Set(m)].slice(0, 6) : []; };

export function CodeTemplatesTab({ onStateChange, registerActions, onGoProfiles, onGoLlm, mingwOk }: CodeTemplatesTabProps) {
  const { t, dynamicT } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const [searchParams, setSearchParams] = useSearchParams();
  const editorRef = useRef<CodeEditorHandle>(null);
  const loadedTemplateIdRef = useRef<string | null>(null);
  const compileTimerRef = useRef<number | null>(null);
  useEffect(() => () => { if (compileTimerRef.current !== null) window.clearInterval(compileTimerRef.current); }, []);
  const requestedTemplateId = searchParams.get('template');

  const [page, setPage] = useState(1);
  const pageSize = 20;
  const [listFilter, setListFilter] = useState('');
  const debouncedListFilter = useDebouncedValue(listFilter, 300);
  const [selectedId, setSelectedId] = useState<string | null>(requestedTemplateId);
  const [draftNew, setDraftNew] = useState(false);
  const [form, setForm] = useState({ ...EMPTY_FORM });
  const [code, setCode] = useState('');
  const [baseline, setBaseline] = useState({ ...EMPTY_FORM, code: '', post_process: '' });
  const [inlineSteps, setInlineSteps] = useState<StepConfig[]>([]);
  const [inlineDirty, setInlineDirty] = useState(false);
  const [ui, setUiState] = useState(IDLE_UI);
  const [ai, setAiState] = useState({ open: false, prompt: '', configId: '', model: '', error: null as string | null, needLlm: false });
  const [compile, setCompile] = useState(IDLE_COMPILE);
  const setUi = (patch: Partial<typeof IDLE_UI>) => setUiState(p => ({ ...p, ...patch }));
  const setAi = (patch: Partial<typeof ai>) => setAiState(p => ({ ...p, ...patch }));
  const setTemplateParam = (id: string | null) => {
    const sp = new URLSearchParams(searchParams);
    if (id) sp.set('template', id); else if (!sp.has('template')) return; else sp.delete('template');
    setSearchParams(sp, { replace: true });
  };
  useEffect(() => { setPage(1); }, [debouncedListFilter]);
  const listQuery = useQuery({ queryKey: queryKeys.exetools.codeTemplates(page, pageSize, debouncedListFilter), queryFn: () => listCodeTemplates(page, pageSize, debouncedListFilter), placeholderData: prev => prev });
  const { options: llmConfigOptions } = useLlmConfigOptions(ai.open || Boolean(ai.error) || ui.prevCode !== null);
  const detailQuery = useQuery({ queryKey: queryKeys.exetools.codeTemplate(selectedId ?? undefined), queryFn: () => getCodeTemplate(selectedId!), enabled: !!selectedId && !draftNew });
  const profilesQuery = useQuery({ queryKey: queryKeys.exetools.profileOptions, queryFn: () => fetchAllPages((p, ps) => listProfiles(p, ps), { pageSize: 100, maxPages: 3 }), staleTime: 60_000 });
  const listenersQuery = useQuery({ queryKey: queryKeys.beacon.listenerOptions('exetools-picker'), queryFn: async () => (await listListeners(1, 100, '')).data.filter(l => l.status === 'running'), staleTime: 30_000 });
  const { metas: stepMetas } = useStepMetas();
  const editingExisting = !!selectedId && !draftNew;

  const applyTemplate = (detail: CodeTemplateResponse, keepTargetLabel = false) => {
    const next = {
      name: detail.name, description: detail.description, server_ip: detail.server_ip,
      server_port: String(detail.server_port || ''), output_name: detail.output_name,
      target_label: keepTargetLabel ? form.target_label : '', post_process_profile_id: detail.post_process_profile_id,
    };
    loadedTemplateIdRef.current = detail.id;
    setForm(next); setCode(detail.code);
    setBaseline({ ...next, target_label: '', code: detail.code, post_process: detail.post_process });
    setInlineSteps(parseSteps(detail.post_process)); setInlineDirty(false);
    if (!keepTargetLabel) { setCompile(IDLE_COMPILE); setUi({ connectivity: null, logOpen: false, lastBuild: null, prevCode: null, listenerId: '' }); }
  };

  const activeTemplateSessionRef = useRef(0);
  const resetBlank = (draft: boolean) => {
    activeTemplateSessionRef.current += 1;
    loadedTemplateIdRef.current = null;
    setSelectedId(null); setDraftNew(draft); setForm({ ...EMPTY_FORM }); setCode('');
    setBaseline({ ...EMPTY_FORM, code: '', post_process: '' });
    setInlineSteps([]); setInlineDirty(false); setCompile(IDLE_COMPILE);
    setUi({ lastBuild: null, listenerId: '' }); setTemplateParam(null);
  };

  useEffect(() => {
    if (requestedTemplateId && requestedTemplateId !== selectedId) {
      activeTemplateSessionRef.current += 1;
      loadedTemplateIdRef.current = null; setSelectedId(requestedTemplateId); setDraftNew(false);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [requestedTemplateId]);
  useEffect(() => { if (!selectedId && !draftNew && (listQuery.data?.data ?? []).length > 0) setSelectedId(listQuery.data!.data[0]!.id); }, [selectedId, draftNew, listQuery.data]);
  useEffect(() => {
    const detail = detailQuery.data;
    if (!detail || draftNew || loadedTemplateIdRef.current === detail.id) return;
    applyTemplate(detail);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [detailQuery.data, draftNew]);

  const dirty = draftNew || inlineDirty || code !== baseline.code || DIRTY_KEYS.some(k => form[k] !== baseline[k]);
  const parsedServerPort = Number.parseInt(form.server_port, 10);
  const validServerPort = Number.isInteger(parsedServerPort) && parsedServerPort >= 1 && parsedServerPort <= 65535;

  const saveMutation = useMutation({
    mutationFn: async (): Promise<{ saved: CodeTemplateResponse; id: string }> => {
      const body = {
        name: form.name.trim(), description: form.description.trim(), code,
        server_ip: form.server_ip.trim(), server_port: Number.parseInt(form.server_port, 10) || 0,
        output_name: form.output_name.trim(), post_process_profile_id: form.post_process_profile_id,
        post_process: form.post_process_profile_id ? '[]' : JSON.stringify(stripStepKeys(inlineSteps)),
      };
      if (editingExisting && selectedId) return { saved: await updateCodeTemplate(selectedId, body), id: selectedId };
      const created = await createCodeTemplate(body);
      return { saved: created, id: created.id };
    },
    onSuccess: ({ saved, id }) => {
      applyTemplate(saved, true); setSelectedId(id); setDraftNew(false);
      qc.setQueryData(queryKeys.exetools.codeTemplate(id), saved);
      void qc.invalidateQueries({ queryKey: queryKeys.exetools.codeTemplatesAll });
      void qc.invalidateQueries({ queryKey: queryKeys.exetools.codeTemplateOptions() });
    },
  });

  const busy = compile.running || saveMutation.isPending;
  const canBuild = (editingExisting || draftNew) && code.trim().length > 0 && mingwOk && !busy;
  const handleSave = async (): Promise<string | null> => {
    if (!form.name.trim()) { toast.error(t('exetools.tpl.nameRequired')); return null; }
    try { const { id } = await saveMutation.mutateAsync(); toast.success(t('exetools.tpl.saved')); return id; } catch (err) {
      const fieldMsg = err instanceof ApiError && err.fields ? Object.values(err.fields)[0]?.[0] : undefined;
      toast.error(fieldMsg ?? getErrorMessage(err, t('exetools.tpl.saveFailed')));
      return null;
    }
  };
  const handleCompile = async () => {
    if (compile.running || (!selectedId && !draftNew)) return;
    const compileSession = activeTemplateSessionRef.current;
    const snapshot = { ...form };
    let templateId = selectedId;
    if (dirty) { const savedId = await handleSave(); if (!savedId) return; templateId = savedId; }
    if (activeTemplateSessionRef.current !== compileSession) return;
    setCompile({ running: true, seconds: 0, error: null }); setUi({ logOpen: false });
    if (compileTimerRef.current !== null) window.clearInterval(compileTimerRef.current);
    const timer = window.setInterval(() => setCompile(p => (p.running ? { ...p, seconds: p.seconds + 1 } : p)), 1000);
    compileTimerRef.current = timer;
    try {
      const formData = buildCompileFormData({
        codeTemplateId: templateId!, serverIp: snapshot.server_ip, serverPort: Number.parseInt(snapshot.server_port, 10) || 0,
        outputName: snapshot.output_name.trim(), targetLabel: snapshot.target_label, listenerId: ui.listenerId || undefined,
        profileId: snapshot.post_process_profile_id, inlineSteps: snapshot.post_process_profile_id ? undefined : inlineSteps,
      });
      const result = await generateExe(formData, generateUUID());
      triggerBlobDownload(result.blob, result.filename);
      if (result.warning) toast.warning(result.warning);
      if (activeTemplateSessionRef.current === compileSession) {
        setUi({ lastBuild: { time: new Date().toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' }), filename: result.filename, size: result.blob.size, blob: result.blob } });
      }
      toast.success(t('exetools.tpl.compileDone'));
      void qc.invalidateQueries({ queryKey: queryKeys.exetools.buildAuditsAll });
    } catch (err) {
      if (activeTemplateSessionRef.current === compileSession) {
        setCompile({ running: false, seconds: 0, error: getErrorMessage(err, t('exetools.tpl.compileFailed')) });
        setUi({ logOpen: true });
      }
      return;
    } finally {
      window.clearInterval(timer);
      if (compileTimerRef.current === timer) compileTimerRef.current = null;
      setCompile(p => (p.running ? { ...p, running: false } : p));
    }
    if (activeTemplateSessionRef.current === compileSession) setCompile(IDLE_COMPILE);
  };

  const actionStateRef = useRef({ dirty, busy, save: handleSave, build: handleCompile });
  useEffect(() => { actionStateRef.current = { dirty, busy, save: handleSave, build: handleCompile }; });
  useEffect(() => { onStateChange({ dirty, canBuild, busy }); }, [onStateChange, dirty, canBuild, busy]);
  useEffect(() => { registerActions({ save: () => actionStateRef.current.save(), build: () => actionStateRef.current.build() }); }, [registerActions]);
  useSaveShortcut(true, () => { if (actionStateRef.current.dirty && !actionStateRef.current.busy) void actionStateRef.current.save(); }, { ignoreInDialog: true });

  const connectivityMutation = useMutation({
    mutationFn: () => checkConnectivity(form.server_ip.trim(), Number.parseInt(form.server_port, 10) || 0),
    onSuccess: res => setUi({ connectivity: { ok: res.reachable, message: res.message } }),
    onError: err => setUi({ connectivity: { ok: false, message: getErrorMessage(err) } }),
  });
  const aiMutation = useMutation({
    mutationFn: () => generateCode({ prompt: ai.prompt.trim(), config_id: ai.configId || undefined, model: ai.model.trim() || undefined }),
    onSuccess: res => { setUi({ prevCode: code }); setCode(res.code); setAi({ error: null, needLlm: false }); toast.success(t('exetools.tpl.aiDone')); },
    onError: err => setAi({ needLlm: err instanceof ApiError && err.status === 412, error: getErrorMessage(err, t('exetools.tpl.aiFailed')) }),
  });
  const resetMutation = useMutation({
    mutationFn: getDefaultTemplate,
    onSuccess: res => { setUi({ prevCode: code }); setCode(res.code); toast.success(t('exetools.tpl.resetDone')); },
    onError: err => toast.error(getErrorMessage(err, t('exetools.tpl.resetFailed'))),
  });
  const deleteMutation = useMutation({
    mutationFn: (id: string) => deleteCodeTemplate(id),
    onSuccess: (_res, id) => {
      toast.success(t('exetools.tpl.deleted'));
      qc.setQueriesData<PaginatedResponse<CodeTemplateSummary>>({ queryKey: queryKeys.exetools.codeTemplatesAll }, old =>
        old && Array.isArray(old.data) ? { ...old, data: old.data.filter(item => item.id !== id), total: Math.max(0, (old.total ?? old.data.length) - 1) } : old,
      );
      qc.removeQueries({ queryKey: queryKeys.exetools.codeTemplate(id) });
      resetBlank(false);
      void qc.invalidateQueries({ queryKey: queryKeys.exetools.all });
    },
    onError: err => toast.error(getErrorMessage(err, t('exetools.tpl.deleteFailed'))),
  });

  const guardDiscard = useConfirmDiscard(dirty, 'tpl');
  const selectTemplate = async (id: string | null) => {
    if (compile.running) return;
    if ((id === selectedId && !draftNew) || !(await guardDiscard())) return;
    activeTemplateSessionRef.current += 1;
    loadedTemplateIdRef.current = null; setSelectedId(id); setDraftNew(false); setUi({ listenerId: '' }); setTemplateParam(id);
  };
  const startNew = async () => { if (!compile.running && await guardDiscard()) resetBlank(true); };
  const handleResetDefault = async () => { if (await confirm({ title: t('exetools.tpl.resetTitle'), description: t('exetools.tpl.resetMessage'), danger: true })) resetMutation.mutate(); };
  const handleDelete = async () => {
    if (selectedId && await confirm({ title: t('exetools.tpl.deleteTitle'), description: t('exetools.tpl.deleteMsg', { name: form.name || '—' }), danger: true, confirmLabel: t('common.delete') })) {
      deleteMutation.mutate(selectedId);
    }
  };

  const profiles = useMemo(() => profilesQuery.data ?? [], [profilesQuery.data]);
  const profileOptions = useMemo(
    () => [
      { value: '', label: t('exetools.tpl.profilesUnlinked') },
      ...profiles.map(p => ({ value: p.id, label: t('exetools.tpl.profilesLinked', { name: p.name, count: parseSteps(p.config).length }) })),
    ],
    [profiles, t],
  );
  const selectedProfile = useMemo(() => profiles.find(p => p.id === form.post_process_profile_id) ?? null, [profiles, form.post_process_profile_id]);
  const linkedProfileSteps = useMemo(() => (selectedProfile ? parseSteps(selectedProfile.config) : []), [selectedProfile]);
  const activeSteps = form.post_process_profile_id ? linkedProfileSteps : inlineSteps;
  const missingTokens = useMemo(() => missingPlaceholders(code), [code]);
  const missingMarkers = useMemo(() => missingStepMarkers(activeSteps, stepMetas, code), [activeSteps, stepMetas, code]);
  const availableTokens = useMemo(() => [...new Set([...REQUIRED_TOKENS, ...extraTokens(code)])], [code]);
  const templateList = useMemo(() => listQuery.data?.data ?? [], [listQuery.data]);
  const runningListeners = useMemo(() => listenersQuery.data ?? [], [listenersQuery.data]);
  const listenerOptions = useMemo(
    () => [
      { value: '', label: t('exetools.tpl.listenerFill') },
      ...runningListeners.map(l => ({ value: l.id, label: `${l.name} (${l.bind_addr === '0.0.0.0' ? '*' : l.bind_addr}:${l.port})` })),
    ],
    [runningListeners, t],
  );
  const showAiBar = ai.open || Boolean(ai.error) || ui.prevCode !== null || aiMutation.isPending;

  const textField = (key: 'name' | 'description' | 'output_name' | 'target_label', label: string, ph: string, opts?: { required?: boolean; hint?: string }) => (
    <Field label={label} required={opts?.required} hint={opts?.hint}>
      <Input value={form[key]} onChange={e => setForm(p => ({ ...p, [key]: e.target.value }))} placeholder={ph} className="bg-surface" />
    </Field>
  );

  return (
    <div className="overflow-hidden rounded-xl border border-border bg-surface shadow-xs">
      <SelectorRibbon
        className="px-3" loading={listQuery.isLoading} errorText={listQuery.isError ? t('exetools.tpl.loadFailed') : undefined}
        skeletonWidths={['w-28', 'w-32', 'w-24']} draftLabel={draftNew ? (form.name || t('exetools.tpl.newDraft')) : undefined}
        icon={active => <FileCode2 className={`h-3.5 w-3.5 shrink-0 ${active ? 'text-brand-ink' : 'text-ink-muted'}`} />}
        items={templateList.map((tpl: CodeTemplateSummary) => ({
          id: tpl.id, label: tpl.name, active: selectedId === tpl.id && !draftNew,
          title: `${tpl.name} (${tpl.server_ip}:${tpl.server_port})`, onSelect: () => void selectTemplate(tpl.id),
          trailing: tpl.post_process_profile_id ? <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-success" title={t('exetools.tpl.associated')} /> : undefined,
        }))}
        createLabel={t('common.create')} createAriaLabel={t('exetools.tpl.new')} createDisabled={busy} onCreate={() => void startNew()}
        right={
          <div className="flex shrink-0 items-center gap-1.5">
            {((listQuery.data?.total ?? 0) > 6 || listFilter.length > 0) && (
              <SearchInput value={listFilter} onChange={setListFilter} placeholder={t('exetools.tpl.searchPh')} className="w-40" />
            )}
            <Button variant="ghost" size="xs" onClick={() => void handleResetDefault()}><RotateCcw className="h-3 w-3" /><span className="hidden sm:inline">{t('exetools.tpl.resetBtn')}</span></Button>
            <Button variant="ghost" size="xs" onClick={() => setUi({ showReference: true })}><HelpCircle className="h-3 w-3" /><span className="hidden sm:inline">{t('exetools.tpl.guideBtn')}</span></Button>
            <ActionMenu items={[
              { label: t('exetools.tpl.protocolBtn'), onSelect: () => setUi({ showReference: true }) },
              { label: t('common.delete'), icon: <Trash2 className="h-3.5 w-3.5" />, tone: 'danger', separatorBefore: true, disabled: !editingExisting || busy, onSelect: () => void handleDelete() },
            ]} />
          </div>
        }
      />

      {!listQuery.isLoading && !listQuery.isError && templateList.length === 0 && !draftNew ? (
        <div className="py-12">
          {listFilter.trim() ? (
            <EmptyState
              icon={<FileCode2 className="h-6 w-6" />} title={t('common.noResults')}
              action={<Button variant="secondary" size="sm" onClick={() => setListFilter('')}>{t('common.resetFilters')}</Button>}
            />
          ) : (
            <EmptyState
              icon={<FileCode2 className="h-6 w-6" />} title={t('exetools.tpl.empty')} description={t('exetools.tpl.emptyDesc')}
              action={<Button variant="primary" size="sm" onClick={() => void startNew()}><Plus className="h-3.5 w-3.5" />{t('exetools.tpl.new')}</Button>}
            />
          )}
        </div>
      ) : (
        <div className="grid items-stretch @4xl/page:grid-cols-[minmax(0,1fr)_356px] @4xl/page:divide-x @4xl/page:divide-border">
          <div className="flex min-w-0 flex-col">
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/80 bg-surface-muted/15 px-3.5 py-2">
              <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                <span className="text-[11px] font-medium text-ink-muted">{t('exetools.tpl.insertVars')}</span>
                <div className="flex flex-wrap gap-1">
                  {availableTokens.map(token => (
                    <button
                      key={token} type="button" title={t('exetools.tpl.insertAtCursor')} onClick={() => editorRef.current?.insertAtCursor(token)}
                      className={`rounded-md border px-1.5 py-0.5 font-mono text-[10.5px] transition-colors ${
                        code.includes(token) ? 'border-brand/25 bg-brand-soft text-brand-ink hover:border-brand/50'
                          : token.startsWith('{{STEP_') ? 'border-border bg-surface text-ink-muted hover:text-ink'
                            : 'border-warning/40 bg-warning-soft text-warning-ink'
                      }`}
                    >
                      {token}
                    </button>
                  ))}
                </div>
                {missingTokens.length > 0 && (
                  <span className="rounded-md bg-warning-soft px-1.5 py-0.5 text-[10.5px] font-medium text-warning-ink">
                    {t('exetools.tpl.placeholderMissing')}: {missingTokens.join(' ')}
                  </span>
                )}
              </div>
              <Button variant={showAiBar ? 'soft' : 'ghost'} size="xs" aria-expanded={showAiBar} onClick={() => setAi({ open: !ai.open })} className="shrink-0">
                <Sparkles className="h-3 w-3" />{t('exetools.tpl.aiToggle')}
              </Button>
            </div>

            {showAiBar && (
              <div className="space-y-2 border-b border-border/80 bg-surface-muted/25 px-3.5 py-2.5">
                <div className="flex flex-wrap items-center gap-2">
                  <Sparkles className="h-3.5 w-3.5 shrink-0 text-brand-ink" />
                  <Input
                    value={ai.prompt} onChange={e => setAi({ prompt: e.target.value })} placeholder={t('exetools.tpl.aiPlaceholder')} className="h-8 min-w-[200px] flex-1 bg-surface"
                    onKeyDown={e => { if (e.key === 'Enter' && ai.prompt.trim() && !aiMutation.isPending) aiMutation.mutate(); }}
                  />
                  {llmConfigOptions.length > 0 && (
                    <>
                      <Select
                        size="sm" value={ai.configId} onValueChange={configId => setAi({ configId })} allowEmpty emptyLabel={t('llm.overrideConfigDefault')} className="w-36 bg-surface"
                        options={llmConfigOptions}
                      />
                      <Input value={ai.model} onChange={e => setAi({ model: e.target.value })} placeholder={t('llm.overrideModelPlaceholder')} className="h-8 w-32 bg-surface font-mono text-xs" />
                    </>
                  )}
                  <Button variant="secondary" size="sm" disabled={!ai.prompt.trim()} loading={aiMutation.isPending} onClick={() => aiMutation.mutate()}>{t('exetools.aiGenerate')}</Button>
                </div>
                {ai.error && (
                  <div className="flex items-start gap-2 rounded-lg border border-warning/40 bg-warning-soft px-3 py-2 text-xs text-warning-ink">
                    <Sparkles className="mt-0.5 h-3.5 w-3.5 shrink-0" /><span className="min-w-0 flex-1 break-all">{ai.error}</span>
                    {ai.needLlm && <Button variant="secondary" size="xs" onClick={onGoLlm}>{t('exetools.tpl.aiGoLlm')}</Button>}
                    <button type="button" aria-label={t('common.close')} onClick={() => setAi({ error: null })} className="hit-target rounded p-0.5 transition-colors hover:bg-warning/15"><X className="h-3.5 w-3.5" /></button>
                  </div>
                )}
                {ui.prevCode !== null && (
                  <div className="flex items-center gap-2 rounded-lg border border-border bg-surface px-3 py-1.5 text-xs text-ink-secondary">
                    <Undo2 className="h-3.5 w-3.5 text-ink-muted" />{t('exetools.tpl.aiUndoHint')}
                    <Button variant="ghost" size="xs" onClick={() => { setCode(ui.prevCode!); setUi({ prevCode: null }); }}>{t('exetools.tpl.aiUndo')}</Button>
                    <button type="button" className="hit-target ml-auto rounded p-0.5 transition-colors hover:bg-surface-hover" aria-label={t('common.close')} onClick={() => setUi({ prevCode: null })}><X className="h-3.5 w-3.5" /></button>
                  </div>
                )}
              </div>
            )}

      <div className="flex-1 p-3"><CodeEditor ref={editorRef} value={code} onChange={setCode} language="cpp" height="480px" placeholder={t('exetools.tpl.codePh')} /></div>

            <div className="border-t border-border bg-surface-muted/30">
              {compile.running && <div className="h-0.5 w-full overflow-hidden bg-surface-muted"><div className="h-full w-1/3 animate-pulse bg-brand" /></div>}
              <div className="flex flex-wrap items-center gap-2 px-3.5 py-2 text-xs">
                {compile.running
                  ? <Badge size="sm" tone="brand" dot pulse><span aria-live="polite">{t('exetools.tpl.compiling', { seconds: compile.seconds })}</span></Badge>
                  : <Badge size="sm" tone={compile.error ? 'danger' : 'success'} dot>{compile.error ? t('exetools.tpl.buildFailed') : t('exetools.tpl.ready')}</Badge>}
                {ui.lastBuild && !compile.running && (
                  <span className="font-mono text-[11px] text-ink-muted tnum">
                    {t('exetools.tpl.lastBuildMeta', { time: ui.lastBuild.time, name: ui.lastBuild.filename, size: formatBytes(ui.lastBuild.size) })}
                  </span>
                )}
                <div className="ml-auto flex items-center gap-1.5">
                  <Button variant="ghost" size="xs" aria-expanded={ui.logOpen} disabled={!compile.error} onClick={() => setUi({ logOpen: !ui.logOpen })}>{t('exetools.tpl.viewLog')}</Button>
                  <Button variant="secondary" size="xs" disabled={!ui.lastBuild || compile.running} title={ui.lastBuild?.filename} onClick={() => ui.lastBuild && triggerBlobDownload(ui.lastBuild.blob, ui.lastBuild.filename)}><Download className="h-3 w-3" />{t('exetools.tpl.downloadArtifact')}</Button>
                  <Button variant="primary" size="xs" disabled={!canBuild} loading={compile.running} title={mingwOk ? undefined : t('exetools.tpl.mingwMissing')} onClick={() => void handleCompile()}>{t('exetools.compileDownload')}</Button>
                </div>
              </div>
              {ui.logOpen && (
                <div className="border-t border-border bg-surface-muted/60">
                  {compile.error && (
                    <div className="flex justify-end border-b border-border/60 px-3 py-1">
                      <Button variant="ghost" size="xs" onClick={() => { if (compile.error) void copyWithToast(compile.error, t('common.copied')); }}><Copy className="h-3 w-3" />{t('exetools.tpl.copyLog')}</Button>
                    </div>
                  )}
                  <pre className="max-h-40 overflow-auto overscroll-contain px-3.5 py-2 font-mono text-[11px] whitespace-pre-wrap text-danger-ink">{compile.error || t('exetools.tpl.logEmpty')}</pre>
                </div>
              )}
            </div>
          </div>

          <aside className="flex flex-col border-t border-border bg-surface-muted/15 @4xl/page:border-t-0">
            <div className="flex items-center justify-between gap-2 border-b border-border/80 px-4 py-2.5">
              <span className="flex items-center gap-1.5 text-xs font-semibold text-ink"><SlidersHorizontal className="h-3.5 w-3.5 text-ink-muted" />{t('exetools.tpl.sectionParams')}</span>
              <DirtyBadge dirty={dirty} />
            </div>

            <div className="flex-1 space-y-4 p-4">
              <div className="space-y-2.5">
                {textField('name', t('exetools.tpl.name'), t('exetools.tpl.namePh'), { required: true })}
                {textField('description', t('exetools.tpl.desc'), t('exetools.tpl.descPh'))}
              </div>

              <div className="space-y-2.5 border-t border-border/70 pt-3.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="flex items-center gap-1.5 text-[11px] font-semibold tracking-wide text-ink-secondary"><Radio className="h-3.5 w-3.5 text-brand-ink" />{t('exetools.tpl.sectionConn')}</span>
                  <Button variant="ghost" size="xs" loading={connectivityMutation.isPending} disabled={!form.server_ip.trim() || !validServerPort} onClick={() => connectivityMutation.mutate()}>{t('exetools.tpl.checkConn')}</Button>
                </div>
                {runningListeners.length > 0 && (
                  <Select
                    size="sm" value={ui.listenerId} ariaLabel={t('exetools.listenerSelect')} className="bg-surface"
                    onValueChange={value => {
                      const l = runningListeners.find(item => item.id === value);
                      setUi({ listenerId: value, ...(l ? { connectivity: null } : {}) });
                      if (l) setForm(p => ({ ...p, server_ip: l.bind_addr === '0.0.0.0' ? '127.0.0.1' : l.bind_addr, server_port: String(l.port) }));
                    }}
                    options={listenerOptions}
                  />
                )}
                <div className="grid grid-cols-[minmax(0,1fr)_96px] items-end gap-2">
                  <Field label={t('exetools.tpl.serverIp')} required>
                    <Input value={form.server_ip} placeholder={t('exetools.tpl.serverIpPh')} className="bg-surface font-mono" onChange={e => { setForm(p => ({ ...p, server_ip: e.target.value })); setUi({ connectivity: null }); }} />
                  </Field>
                  <Field label={t('exetools.tpl.tcpPort')} required>
                    <Input
                      type="text" inputMode="numeric" value={form.server_port} hasError={form.server_port.length > 0 && !validServerPort}
                      placeholder="443" className="bg-surface font-mono"
                      onChange={e => { setForm(p => ({ ...p, server_port: e.target.value.replace(/\D/g, '').slice(0, 5) })); setUi({ connectivity: null }); }}
                    />
                  </Field>
                </div>
                {ui.connectivity && <div className={`rounded-md px-2.5 py-1 text-[11px] font-medium ${ui.connectivity.ok ? 'bg-success-soft text-success-ink' : 'bg-danger-soft text-danger-ink'}`}>{ui.connectivity.message}</div>}
                <div className="grid grid-cols-2 gap-2">
                  {textField('output_name', t('exetools.tpl.outputName'), t('exetools.tpl.outputNamePh'), { hint: t('exetools.tpl.outputHint', { name: form.output_name.trim() || 'beacon.exe' }) })}
                  {textField('target_label', t('exetools.tpl.targetLabel'), 'test')}
                </div>
              </div>

              <div className="space-y-2.5 border-t border-border/70 pt-3.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="flex items-center gap-1.5 text-[11px] font-semibold tracking-wide text-ink-secondary"><Layers className="h-3.5 w-3.5 text-brand-ink" />{t('exetools.tpl.sectionPost')}</span>
                  {activeSteps.length > 0 && <Badge size="sm" tone="neutral">{t('exetools.pp.stepCount', { count: activeSteps.length })}</Badge>}
                </div>
                {profiles.length === 0 ? (
                  <div className="flex items-center justify-between gap-2 rounded-lg border border-dashed border-border bg-surface px-2.5 py-2 text-xs text-ink-muted">
                    <span className="truncate">{t('exetools.tpl.profilesNone')}</span>
                    <Button variant="secondary" size="xs" onClick={onGoProfiles}>{t('exetools.tpl.profilesGoCreate')}</Button>
                  </div>
                ) : (
                  <Select
                    value={form.post_process_profile_id} className="bg-surface" onValueChange={v => setForm(p => ({ ...p, post_process_profile_id: v }))}
                    options={profileOptions}
                  />
                )}
                {activeSteps.length > 0 && (
                  <div className="flex flex-wrap items-center gap-1">
                    {activeSteps.map((step, i) => (
                      <span key={step._key ?? i} className="flex items-center gap-1">
                        {i > 0 && <ArrowRight className="h-2.5 w-2.5 text-ink-muted" />}
                        <span className="rounded-md border border-border bg-surface px-1.5 py-0.5 text-[10.5px] font-medium text-ink-secondary">{stepLabel(step.step, stepMetas, dynamicT)}</span>
                      </span>
                    ))}
                  </div>
                )}
                {missingMarkers.length > 0 && <p className="rounded-md bg-warning-soft px-2 py-1 text-[11px] text-warning-ink">{t('exetools.stepEditor.missingMarker', { markers: missingMarkers.join(', ') })}</p>}
                {!form.post_process_profile_id && (
                  <Button variant="secondary" size="xs" className="w-full" onClick={() => setUi({ stepsOpen: true })}>
                    <Layers className="h-3 w-3" />{t('exetools.tpl.inlineStepsToggle', { count: inlineSteps.length })}
                    {inlineDirty && <span className="ml-1 h-1.5 w-1.5 rounded-full bg-warning" />}
                  </Button>
                )}
              </div>
            </div>

            {(listQuery.data?.total ?? 0) > pageSize && (
              <div className="border-t border-border px-3 py-2"><Pagination page={page} pageSize={pageSize} total={listQuery.data?.total ?? 0} onPageChange={setPage} /></div>
            )}
          </aside>
        </div>
      )}

      <Modal open={ui.stepsOpen} onOpenChange={stepsOpen => setUi({ stepsOpen })} title={t('exetools.tpl.editStepsModalTitle')} size="lg" footer={<Button variant="primary" size="sm" onClick={() => setUi({ stepsOpen: false })}>{t('common.confirm')}</Button>}>
        <StepChainEditor steps={inlineSteps} templateCode={code} onChange={next => { setInlineSteps(next); setInlineDirty(true); }} />
      </Modal>
      <CppReferenceModal open={ui.showReference} onClose={() => setUi({ showReference: false })} />
    </div>
  );
}
