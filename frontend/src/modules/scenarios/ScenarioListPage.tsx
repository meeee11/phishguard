import { lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { Copy, Download, FileCode2, GitBranch, Layers, LayoutTemplate, Package, PackagePlus, Plus, Sparkles, Trash2, Upload, Workflow } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage, triggerBlobDownload } from '@/api/client';
import {
  batchDeleteScenarios, createScenario, createScenarioFromBlueprint, deleteScenario, duplicateScenario,
  exportScenario, getScenarioStats, importScenario, listScenarioBlueprints, listScenarioCatalog,
} from '@/api/content';
import { SCENARIO_ACCESS_POLICIES, type ScenarioListItem } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { prefetchRoute } from '@/app/routeLoaders';
import {
  ActionMenu, Badge, Button, DataSurface, DataTable, EmptyState, Field, Input, Modal, PageContainer,
  PageHeader, Pagination, SearchInput, Segmented, Select, SelectionBar, Skeleton, StatCard, Textarea, useConfirm,
} from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { downloadCsv } from '@/lib/csv';
import { formatDateTime, formatNumber } from '@/lib/format';
import { useBatchAction } from '@/lib/useBatchAction';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { usePageSize } from '@/lib/usePageSize';
import { useUrlPageParam, useUrlSearchParam } from '@/lib/useUrlSearchState';
import { ACCESS_POLICY_KEY, STATUS_KEY, labelOf, selectOpts, statusTone } from './scenarioFlowUtils';
import { ModalFooter } from './scenarioUi';

const KitEditorModal = lazy(() => import('@/modules/kits/KitEditorModal').then(m => ({ default: m.KitEditorModal })));
const ScenarioAiGenerateModal = lazy(() => import('./ScenarioAiGenerateModal').then(m => ({ default: m.ScenarioAiGenerateModal })));

export function ScenarioListPage() {
  const { t, locale } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const importInputRef = useRef<HTMLInputElement>(null);
  const createErrs = useFieldErrors<'name' | 'description' | 'access_policy'>();

  const [page, setPage] = useUrlPageParam();
  const [pageSize, setPageSize] = usePageSize('scenarios', 20);
  const [urlQ, setUrlQ] = useUrlSearchParam('q', '');
  const [search, setSearch] = useState(urlQ);
  const debouncedSearch = useDebouncedValue(search, 250);
  const [status, setStatus] = useUrlSearchParam('status', '');
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [createOpen, setCreateOpen] = useState(false);
  const [form, setForm] = useState({ name: '', description: '', accessPolicy: 'visited_or_current' });
  const [blueprintOpen, setBlueprintOpen] = useState(false);
  const [aiGenerateOpen, setAiGenerateOpen] = useState(false);
  const [selectedBlueprintId, setSelectedBlueprintId] = useState('');
  const [blueprintName, setBlueprintName] = useState('');
  const [saveKitTarget, setSaveKitTarget] = useState<ScenarioListItem | null>(null);

  const batchDelete = useBatchAction({
    execute: batchDeleteScenarios,
    onDone: () => { setSelectedIds([]); void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all }); },
  });

  useEffect(() => { setSearch(urlQ); }, [urlQ]);
  useEffect(() => { if (debouncedSearch !== urlQ) setUrlQ(debouncedSearch); }, [debouncedSearch, urlQ, setUrlQ]);
  useEffect(() => { setSelectedIds([]); }, [page, pageSize, debouncedSearch, status]);

  const openCreateModal = () => { createErrs.clearAll(); setForm({ name: '', description: '', accessPolicy: 'visited_or_current' }); setCreateOpen(true); };
  const openBlueprintModal = () => { setBlueprintName(''); setBlueprintOpen(true); };
  const hasFilters = Boolean(search.trim() || status);
  const resetFilters = () => { setSearch(''); setUrlQ(''); setStatus(''); };

  const statsQuery = useQuery({ queryKey: queryKeys.scenarios.stats, queryFn: getScenarioStats });
  const catalogQuery = useQuery({
    queryKey: queryKeys.scenarios.catalog(page, pageSize, debouncedSearch, status),
    queryFn: () => listScenarioCatalog(page, pageSize, debouncedSearch, status),
    placeholderData: prev => prev,
  });
  const blueprintsQuery = useQuery({ queryKey: queryKeys.scenarios.blueprints, queryFn: listScenarioBlueprints, enabled: blueprintOpen });
  const blueprints = useMemo(() => blueprintsQuery.data?.blueprints ?? [], [blueprintsQuery.data?.blueprints]);
  useEffect(() => { if (blueprintOpen && !selectedBlueprintId && blueprints.length) setSelectedBlueprintId(blueprints[0]!.id); }, [blueprintOpen, selectedBlueprintId, blueprints]);

  const afterCreate = (id: string, msg: string) => { toast.success(msg); void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all }); void navigate(`/scenarios/${id}`); };
  const createFromBlueprintMutation = useMutation({
    mutationFn: () => createScenarioFromBlueprint(selectedBlueprintId, blueprintName.trim() || undefined),
    onSuccess: created => { setBlueprintOpen(false); setBlueprintName(''); afterCreate(created.id, t('scenarios.blueprints.createdToast')); },
    onError: err => toast.error(getErrorMessage(err)),
  });
  const createMutation = useMutation({
    mutationFn: () => createScenario({ name: form.name.trim(), description: form.description.trim(), access_policy: form.accessPolicy, status: 'draft' }),
    onSuccess: created => { createErrs.clearAll(); setCreateOpen(false); afterCreate(created.id, t('common.created')); },
    onError: err => { createErrs.setFromError(err); toast.error(getErrorMessage(err)); },
  });
  const duplicateMutation = useMutation({
    mutationFn: (id: string) => duplicateScenario(id),
    onSuccess: res => afterCreate(res.scenario.id, t('scenarios.duplicatedToast')),
    onError: err => toast.error(getErrorMessage(err)),
  });
  const importMutation = useMutation({
    mutationFn: async (file: File) => importScenario(JSON.parse(await file.text()) as Record<string, unknown>),
    onSuccess: res => afterCreate(res.scenario.id, t('scenarios.importedToast', { name: res.scenario.name, pages: res.pages })),
    onError: err => toast.error(getErrorMessage(err, t('scenarios.importFailed'))),
  });

  const handleExport = async (id: string, scenarioName: string) => {
    try {
      const data = await exportScenario(id);
      const safe = scenarioName.replace(/[^a-zA-Z0-9_\u4e00-\u9fa5-]+/g, '_') || id;
      triggerBlobDownload(new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' }), `scenario-${safe}.json`);
      toast.success(t('scenarios.exportedToast'));
    } catch (err) { toast.error(getErrorMessage(err)); }
  };

  const handleDeleteOne = async (row: ScenarioListItem) => {
    if (!(await confirm({ title: t('common.confirmDeleteTitle'), description: t('scenarios.deleteConfirm', { name: row.name }), danger: true }))) return;
    try { await deleteScenario(row.id); toast.success(t('common.deleted')); void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all }); }
    catch (err) { toast.error(getErrorMessage(err)); }
  };

  const columns = useMemo<ColumnDef<ScenarioListItem, unknown>[]>(() => [
    {
      accessorKey: 'name', header: t('scenarios.col.name'),
      cell: ({ row }) => (
        <div className="min-w-0">
          <div className="font-medium text-ink">{row.original.name}</div>
          {row.original.description && <div className="max-w-md truncate text-xs text-ink-muted">{row.original.description}</div>}
        </div>
      ),
    },
    {
      accessorKey: 'status', header: t('scenarios.col.status'),
      cell: ({ row }) => {
        const cfg = row.original.config;
        const hasSnap = cfg?.publish_mode === 'snapshot' && (cfg.published_version ?? 0) > 0;
        return (
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge size="sm" tone={statusTone(row.original.status)} dot>{labelOf(t, STATUS_KEY, row.original.status)}</Badge>
            {hasSnap && <Badge size="sm" tone="info">v{cfg.published_version}</Badge>}
            {hasSnap && cfg.draft_dirty && <Badge size="sm" tone="warning">{t('scenarios.publish.dirtyShort')}</Badge>}
          </div>
        );
      },
    },
    {
      accessorKey: 'entry_path', header: t('scenarios.col.entryPath'),
      cell: ({ row }) => <code className="rounded bg-surface-muted px-1.5 py-0.5 font-mono text-xs text-ink-secondary">{row.original.entry_path || t('scenarios.col.unset')}</code>,
    },
    {
      accessorKey: 'page_count', header: t('scenarios.col.pagesTransitions'),
      cell: ({ row }) => <span className="text-xs text-ink-secondary tnum">{t('scenarios.col.pagesTransitionsVal', { pages: row.original.page_count, transitions: row.original.transition_count })}</span>,
    },
    {
      accessorKey: 'updated_at', header: t('common.updatedAt'),
      cell: ({ row }) => <span className="font-mono text-xs text-ink-muted tnum">{formatDateTime(row.original.updated_at)}</span>,
    },
    {
      id: 'actions', header: t('common.actions'), enableSorting: false,
      cell: ({ row }) => (
        <div className="flex justify-end" onClick={e => e.stopPropagation()}>
          <ActionMenu items={[
            { label: t('scenarios.action.openCanvas'), icon: <Workflow className="h-3.5 w-3.5" />, onSelect: () => void navigate(`/scenarios/${row.original.id}`) },
            { label: t('scenarios.action.duplicate'), icon: <Copy className="h-3.5 w-3.5" />, onSelect: () => duplicateMutation.mutate(row.original.id) },
            { label: t('kits.saveToHub'), icon: <PackagePlus className="h-3.5 w-3.5" />, onSelect: () => setSaveKitTarget(row.original) },
            { label: t('scenarios.action.exportJson'), icon: <Download className="h-3.5 w-3.5" />, onSelect: () => void handleExport(row.original.id, row.original.name) },
            { label: t('common.delete'), icon: <Trash2 className="h-3.5 w-3.5" />, tone: 'danger', separatorBefore: true, onSelect: () => void handleDeleteOne(row.original) },
          ]} />
        </div>
      ),
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
  ], [t]);

  const stats = statsQuery.data;
  const catalogRows = catalogQuery.data?.data ?? [];
  const filteredEmpty = hasFilters && !catalogQuery.isLoading && catalogRows.length === 0;

  return (
    <PageContainer>
      <input ref={importInputRef} type="file" accept="application/json,.json" className="hidden" onChange={e => { const f = e.target.files?.[0]; if (f) importMutation.mutate(f); e.target.value = ''; }} />
      <PageHeader
        title={t('scenarios.title')}
        description={t('scenarios.subtitle')}
        actions={
          <>
            <Button variant="secondary" size="sm" loading={importMutation.isPending} onClick={() => importInputRef.current?.click()}><Upload className="h-3.5 w-3.5" />{t('scenarios.import')}</Button>
            <Button variant="secondary" size="sm" onClick={() => void navigate('/kits?kind=scenario')}><Package className="h-3.5 w-3.5" />{t('kits.openHub')}</Button>
            <Button variant="secondary" size="sm" onClick={() => setAiGenerateOpen(true)}><Sparkles className="h-3.5 w-3.5 text-brand" />{t('scenarios.aiModal.triggerBtn')}</Button>
            <Button variant="secondary" size="sm" onClick={openBlueprintModal}><LayoutTemplate className="h-3.5 w-3.5" />{t('scenarios.blueprints.action')}</Button>
            <Button variant="primary" size="sm" onClick={openCreateModal}><Plus className="h-3.5 w-3.5" />{t('scenarios.new')}</Button>
          </>
        }
      />

      {statsQuery.isLoading ? (
        <div className="animate-delayed-reveal mb-6 grid gap-4 @xl/page:grid-cols-2 @4xl/page:grid-cols-4">{Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-[98px] rounded-xl" />)}</div>
      ) : stats ? (
        <div className="mb-6 grid gap-4 @xl/page:grid-cols-2 @4xl/page:grid-cols-4">
          <StatCard label={t('scenarios.stat.total')} value={formatNumber(stats.total)} sub={t('scenarios.stat.totalSub', { active: stats.active, draft: stats.draft })} icon={<Workflow className="h-4 w-4" />} tone="brand" />
          <StatCard label={t('scenarios.stat.pages')} value={formatNumber(stats.pages)} sub={t('scenarios.stat.pagesSub')} icon={<FileCode2 className="h-4 w-4" />} tone="info" />
          <StatCard label={t('scenarios.stat.transitions')} value={formatNumber(stats.transitions)} sub={t('scenarios.stat.transitionsSub')} icon={<GitBranch className="h-4 w-4" />} tone="success" />
          <StatCard label={t('scenarios.stat.updated')} value={stats.last_updated_at ? formatDateTime(stats.last_updated_at).slice(0, 10) : '—'} valueClassName="text-lg leading-8 font-mono" sub={t('scenarios.stat.archivedSub', { count: stats.archived })} icon={<Layers className="h-4 w-4" />} tone="warning" />
        </div>
      ) : null}

      <DataSurface
        toolbar={!catalogQuery.isLoading && !catalogQuery.error && (catalogQuery.data?.total ?? 0) === 0 && !hasFilters ? undefined : (
          <div className="flex w-full min-w-0 flex-wrap items-center gap-2 sm:w-auto">
            <SearchInput value={search} onChange={setSearch} placeholder={t('scenarios.searchPlaceholder')} className="w-full sm:w-60" />
            <Segmented<string> size="sm" value={status} onChange={setStatus} options={[{ value: '', label: t('common.all') }, ...selectOpts(t, ['active', 'draft', 'archived'], STATUS_KEY)]} />
            {hasFilters && !filteredEmpty && <Button size="xs" variant="ghost" onClick={resetFilters}>{t('common.resetFilters')}</Button>}
          </div>
        )}
        footer={<Pagination page={page} pageSize={pageSize} total={catalogQuery.data?.total ?? 0} onPageChange={setPage} onPageSizeChange={setPageSize} />}
      >
        <SelectionBar count={selectedIds.length} onClear={() => setSelectedIds([])}>
          <Button size="xs" variant="secondary" onClick={() => {
            const idSet = new Set(selectedIds);
            const picked = (catalogQuery.data?.data ?? []).filter(s => idSet.has(s.id));
            if (picked.length) downloadCsv('scenarios_selected.csv', [t('common.name'), t('common.status'), t('common.description'), t('common.updatedAt')], picked.map(s => [s.name, labelOf(t, STATUS_KEY, s.status), s.description || '', formatDateTime(s.updated_at)]));
          }}><Download className="h-3 w-3" />{t('common.exportSelectedCsv')}</Button>
          <Button size="xs" variant="dangerOutline" loading={batchDelete.pending} onClick={() => void confirm({ title: t('common.batchDeleteConfirmTitle', { count: selectedIds.length }), description: t('common.batchDeleteConfirmDesc'), confirmLabel: t('common.delete'), danger: true }).then(ok => { if (ok) void batchDelete.run(selectedIds); })}><Trash2 className="h-3 w-3" />{t('common.batchDelete')}</Button>
        </SelectionBar>

        <DataTable
          selectable selectedIds={selectedIds} onSelectionChange={setSelectedIds}
          data={catalogQuery.data?.data ?? []} rowKey={s => s.id}
          loading={catalogQuery.isLoading} fetching={catalogQuery.isFetching} error={catalogQuery.error}
          onRetry={() => void catalogQuery.refetch()} onRowClick={s => void navigate(`/scenarios/${s.id}`)} onRowMouseEnter={s => prefetchRoute(`/scenarios/${s.id}`)}
          emptyState={hasFilters ? (
            <EmptyState icon={<Workflow className="h-5 w-5" />} title={t('scenarios.filteredEmptyTitle')} description={t('scenarios.filteredEmptyDesc')} action={<Button variant="secondary" size="sm" onClick={resetFilters}>{t('common.resetFilters')}</Button>} />
          ) : (
            <EmptyState icon={<Workflow className="h-5 w-5" />} title={t('scenarios.emptyTitle')} description={t('scenarios.emptyDesc')} action={<><Button variant="secondary" size="sm" onClick={() => setAiGenerateOpen(true)}><Sparkles className="h-3.5 w-3.5 text-brand" />{t('scenarios.aiModal.triggerBtn')}</Button><Button variant="secondary" size="sm" onClick={openBlueprintModal}><LayoutTemplate className="h-3.5 w-3.5" />{t('scenarios.blueprints.action')}</Button><Button variant="primary" size="sm" onClick={openCreateModal}><Plus className="h-3.5 w-3.5" />{t('scenarios.new')}</Button></>} />
          )}
          columns={columns}
        />
      </DataSurface>

      <Modal
        open={createOpen}
        dirty={Boolean(form.name.trim() || form.description.trim()) && !createMutation.isPending}
        onOpenChange={setCreateOpen}
        title={t('scenarios.createModal.title')}
        description={t('scenarios.createModal.desc')}
        footer={<ModalFooter onCancel={() => setCreateOpen(false)} onConfirm={() => createMutation.mutate()} confirmLabel={t('common.create')} confirmDisabled={!form.name.trim()} confirmLoading={createMutation.isPending} />}
      >
        <div className="space-y-4">
          <Field label={t('scenarios.col.name')} required error={createErrs.errors.name}>
            <Input
              value={form.name}
              hasError={Boolean(createErrs.errors.name)}
              onChange={e => { setForm(f => ({ ...f, name: e.target.value })); createErrs.clearField('name'); }}
              onKeyDown={e => { if (e.key === 'Enter' && form.name.trim() && !createMutation.isPending) { e.preventDefault(); createMutation.mutate(); } }}
              placeholder={t('scenarios.createModal.namePlaceholder')}
            />
          </Field>
          <Field label={t('scenarios.createModal.policyLabel')} hint={t('scenarios.createModal.policyHint')} error={createErrs.errors.access_policy}>
            <Select value={form.accessPolicy} onValueChange={v => { setForm(f => ({ ...f, accessPolicy: v })); createErrs.clearField('access_policy'); }} options={selectOpts(t, SCENARIO_ACCESS_POLICIES, ACCESS_POLICY_KEY)} />
          </Field>
          <Field label={t('scenarios.createModal.descLabel')} error={createErrs.errors.description}>
            <Textarea rows={3} value={form.description} hasError={Boolean(createErrs.errors.description)} onChange={e => { setForm(f => ({ ...f, description: e.target.value })); createErrs.clearField('description'); }} placeholder={t('scenarios.createModal.descPlaceholder')} />
          </Field>
        </div>
      </Modal>

      <Modal open={blueprintOpen} onOpenChange={setBlueprintOpen} title={t('scenarios.blueprints.title')} description={t('scenarios.blueprints.desc')} size="lg" footer={<ModalFooter onCancel={() => setBlueprintOpen(false)} onConfirm={() => createFromBlueprintMutation.mutate()} confirmLabel={t('scenarios.blueprints.createBtn')} confirmIcon={<LayoutTemplate className="h-3.5 w-3.5" />} confirmDisabled={!selectedBlueprintId} confirmLoading={createFromBlueprintMutation.isPending} />}>
        <div className="space-y-4">
          {blueprintsQuery.isLoading ? (
            <div className="space-y-2.5">{Array.from({ length: 3 }, (_, i) => <Skeleton key={i} className="h-24 rounded-xl" />)}</div>
          ) : (
            <div role="radiogroup" aria-label={t('scenarios.blueprints.title')} className="space-y-2.5">
              {blueprints.map((bp, idx) => {
                const active = bp.id === selectedBlueprintId;
                return (
                  <button
                    key={bp.id}
                    type="button"
                    role="radio"
                    aria-checked={active}
                    tabIndex={active || (!selectedBlueprintId && idx === 0) ? 0 : -1}
                    onClick={() => setSelectedBlueprintId(bp.id)}
                    onKeyDown={e => {
                      const nextIdx =
                        e.key === 'ArrowDown' || e.key === 'ArrowRight' ? (idx + 1) % blueprints.length
                        : e.key === 'ArrowUp' || e.key === 'ArrowLeft' ? (idx - 1 + blueprints.length) % blueprints.length
                        : e.key === 'Home' ? 0
                        : e.key === 'End' ? blueprints.length - 1 : null;
                      if (nextIdx === null) return;
                      e.preventDefault();
                      setSelectedBlueprintId(blueprints[nextIdx]!.id);
                      e.currentTarget.parentElement?.querySelectorAll<HTMLButtonElement>('[role="radio"]')?.[nextIdx]?.focus();
                    }}
                    className={cn('w-full rounded-xl border p-3.5 text-left transition-colors', active ? 'border-brand bg-brand-soft/35 shadow-xs' : 'border-border bg-surface hover:border-border-strong hover:bg-surface-hover')}
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="font-semibold text-ink">{locale === 'en-US' ? bp.name_en || bp.name : bp.name}</span>
                      <Badge size="sm" tone="neutral">{t('scenarios.blueprints.pagesCount', { count: bp.page_count })}</Badge>
                    </div>
                    <p className="mt-1 text-xs text-ink-secondary">{locale === 'en-US' ? bp.description_en || bp.description : bp.description}</p>
                    {bp.highlights.length > 0 && <div className="mt-2 flex flex-wrap gap-1.5">{bp.highlights.map(tag => <Badge key={tag} size="sm" tone={active ? 'brand' : 'neutral'}>{tag}</Badge>)}</div>}
                  </button>
                );
              })}
            </div>
          )}
          <Field label={t('scenarios.blueprints.nameLabel')}>
            <Input
              value={blueprintName}
              onChange={e => setBlueprintName(e.target.value)}
              onKeyDown={e => { if (e.key === 'Enter' && selectedBlueprintId && !createFromBlueprintMutation.isPending) { e.preventDefault(); createFromBlueprintMutation.mutate(); } }}
              placeholder={t('scenarios.blueprints.namePlaceholder')}
            />
          </Field>
        </div>
      </Modal>

      {saveKitTarget && (
        <Suspense fallback={null}>
          <KitEditorModal open onOpenChange={open => { if (!open) setSaveKitTarget(null); }} initialSource={{ kind: 'scenario', name: saveKitTarget.name, description: saveKitTarget.description, fromScenarioId: saveKitTarget.id }} />
        </Suspense>
      )}

      {aiGenerateOpen && (
        <Suspense fallback={null}>
          <ScenarioAiGenerateModal
            open
            onOpenChange={setAiGenerateOpen}
            onCreated={(id, name, pagesCount) => afterCreate(id, t('scenarios.importedToast', { name, pages: pagesCount }))}
          />
        </Suspense>
      )}
    </PageContainer>
  );
}
