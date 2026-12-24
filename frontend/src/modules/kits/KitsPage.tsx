import { lazy, Suspense, useCallback, useMemo, useRef, useState, type DragEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Layers, Mail, Package, Plus, Upload, Workflow } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { cloneDrillKit, deleteDrillKit, exportDrillKit, importDrillKit, listDrillKits, type DrillKit } from '@/api/kits';
import { queryKeys } from '@/api/queryKeys';
import {
  Alert, Button, EmptyState, PageContainer, PageHeader, SearchInput,
  Segmented, Select, Skeleton, StatCard, useConfirm,
} from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { downloadJsonFile, readJsonFile } from '@/lib/jsonFile';
import { useDebouncedUrlSearch, useUrlSearchParam } from '@/lib/useUrlSearchState';
import { KitCard } from './KitCard';
import {
  KIT_CATEGORIES, KIT_CHANNELS, KIT_DIFFICULTIES,
  kitCategoryLabelKey, kitChannelLabelKey, kitDifficultyLabelKey,
} from './kitMeta';

const KitEditorModal = lazy(() => import('./KitEditorModal').then(m => ({ default: m.KitEditorModal })));
const KitPreviewModal = lazy(() => import('./KitPreviewModal').then(m => ({ default: m.KitPreviewModal })));

const EMPTY_COUNTS = { total: 0, builtin: 0, custom: 0, bundle: 0, email: 0, scenario: 0 };

export function KitsPage() {
  const { t, locale } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const importInputRef = useRef<HTMLInputElement>(null);
  const dragDepthRef = useRef(0);

  const [source, setSource] = useUrlSearchParam('source', '');
  const [kind, setKind] = useUrlSearchParam('kind', '');
  const [channel, setChannel] = useUrlSearchParam('channel', '');
  const [category, setCategory] = useUrlSearchParam('category', '');
  const [difficulty, setDifficulty] = useUrlSearchParam('difficulty', '');
  const [sortBy, setSortBy] = useUrlSearchParam('sort', 'default');
  const [search, setSearch, debouncedSearch, commitSearch] = useDebouncedUrlSearch('q', 250);
  const [dragActive, setDragActive] = useState(false);
  const [previewKit, setPreviewKit] = useState<DrillKit | null>(null);
  const [editorOpen, setEditorOpen] = useState(false);
  const [editingKit, setEditingKit] = useState<DrillKit | null>(null);

  const openEditor = useCallback((kit: DrillKit | null) => { setEditingKit(kit); setEditorOpen(true); }, []);
  const invalidateKits = useCallback(() => { void qc.invalidateQueries({ queryKey: queryKeys.kits.all }); }, [qc]);
  const onOpError = useCallback((err: unknown) => { toast.error(getErrorMessage(err, t('common.opFailed'))); }, [t]);

  const kitsQuery = useQuery({
    queryKey: queryKeys.kits.list(locale, source, kind, channel, category, difficulty, debouncedSearch),
    queryFn: () => listDrillKits({ source, kind, channel, category, difficulty, q: debouncedSearch, locale }),
    placeholderData: prev => prev,
  });
  const cloneMutation = useMutation({
    mutationFn: (k: DrillKit) => cloneDrillKit(k.id, { locale }),
    onSuccess: () => { toast.success(t('kits.clonedToast')); invalidateKits(); },
    onError: onOpError,
  });
  const deleteMutation = useMutation({
    mutationFn: (id: string) => deleteDrillKit(id),
    onSuccess: () => { toast.success(t('kits.deletedToast')); setPreviewKit(null); invalidateKits(); },
    onError: onOpError,
  });
  const importMutation = useMutation({
    mutationFn: async (file: File) => importDrillKit(await readJsonFile(file)),
    onSuccess: created => { toast.success(t('kits.importedToast', { name: created.name })); invalidateKits(); },
    onError: err => toast.error(getErrorMessage(err, t('kits.importFailed'))),
  });

  const handleExport = useCallback(async (k: DrillKit) => {
    try {
      const doc = await exportDrillKit(k.id, locale);
      downloadJsonFile(doc, `${k.name.replace(/[^\w\u4e00-\u9fa5-]+/g, '_')}.kit.json`);
      toast.success(t('kits.exportedToast'));
    } catch (err) {
      onOpError(err);
    }
  }, [locale, t, onOpError]);

  const { mutate: cloneKitMutate } = cloneMutation;
  const { mutate: deleteKitMutate } = deleteMutation;

  const handleDelete = useCallback(async (k: DrillKit) => {
    if (await confirm({ title: t('common.confirmDeleteTitle'), description: t('kits.deleteConfirm', { name: k.name }), confirmLabel: t('common.delete'), danger: true })) {
      deleteKitMutate(k.id);
    }
  }, [confirm, t, deleteKitMutate]);

  const handleCloneKit = useCallback((k: DrillKit) => cloneKitMutate(k), [cloneKitMutate]);
  const handleExportKit = useCallback((k: DrillKit) => { void handleExport(k); }, [handleExport]);
  const handleDeleteKit = useCallback((k: DrillKit) => { void handleDelete(k); }, [handleDelete]);

  const counts = kitsQuery.data?.counts ?? EMPTY_COUNTS;
  const rawItems = useMemo(() => kitsQuery.data?.items ?? [], [kitsQuery.data?.items]);
  const items = useMemo(() => {
    if (sortBy === 'newest') {
      return [...rawItems].sort((a, b) => (b.updated_at || b.created_at || 0) - (a.updated_at || a.created_at || 0));
    }
    if (sortBy === 'name_asc') {
      return [...rawItems].sort((a, b) => a.name.localeCompare(b.name, locale));
    }
    if (sortBy === 'pages_desc') {
      return [...rawItems].sort((a, b) => (b.page_count ?? 0) - (a.page_count ?? 0));
    }
    return rawItems;
  }, [rawItems, sortBy, locale]);

  const hasFilter = Boolean(source || kind || channel || category || difficulty || search.trim());
  const toggleKind = (k: string) => setKind(kind === k ? '' : k);

  const dragHandlers = {
    onDragEnter: (e: DragEvent<HTMLDivElement>) => {
      if (!Array.from(e.dataTransfer.types).includes('Files')) return;
      e.preventDefault();
      if (!importMutation.isPending) {
        dragDepthRef.current += 1;
        setDragActive(true);
      }
    },
    onDragOver: (e: DragEvent<HTMLDivElement>) => {
      if (!Array.from(e.dataTransfer.types).includes('Files')) return;
      e.preventDefault();
      if (!importMutation.isPending && !dragActive) setDragActive(true);
    },
    onDragLeave: (e: DragEvent<HTMLDivElement>) => {
      e.preventDefault();
      dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
      if (dragDepthRef.current === 0) setDragActive(false);
    },
    onDrop: (e: DragEvent<HTMLDivElement>) => {
      e.preventDefault();
      dragDepthRef.current = 0;
      setDragActive(false);
      if (importMutation.isPending) return;
      const file = e.dataTransfer.files?.[0];
      if (!file) return;
      if (!file.name.toLowerCase().endsWith('.json') && file.type !== 'application/json') {
        toast.error(t('kits.importFailed'));
        return;
      }
      importMutation.mutate(file);
    },
  };

  const categoryOptions = useMemo(
    () => KIT_CATEGORIES.map(c => ({ value: c, label: t(kitCategoryLabelKey(c)) })),
    [t],
  );
  const difficultyOptions = useMemo(
    () => KIT_DIFFICULTIES.map(d => ({ value: d, label: t(kitDifficultyLabelKey(d)) })),
    [t],
  );
  const sortOptions = useMemo(
    () => [
      { value: 'default', label: t('kits.sort.default') },
      { value: 'newest', label: t('kits.sort.newest') },
      { value: 'name_asc', label: t('kits.sort.nameAsc') },
      { value: 'pages_desc', label: t('kits.sort.pagesDesc') },
    ],
    [t],
  );

  const statCards = [
    { label: t('kits.stat.total'), value: counts.total, sub: t('kits.stat.totalSub', { builtin: counts.builtin, custom: counts.custom }), icon: <Package className="h-4 w-4" />, tone: 'brand' as const, onClick: () => setKind('') },
    { label: t('kits.stat.bundles'), value: counts.bundle, sub: t('kits.stat.bundlesSub'), icon: <Layers className="h-4 w-4" />, tone: 'success' as const, onClick: () => toggleKind('bundle') },
    { label: t('kits.stat.emails'), value: counts.email, sub: t('kits.stat.emailsSub'), icon: <Mail className="h-4 w-4" />, tone: 'info' as const, onClick: () => toggleKind('email') },
    { label: t('kits.stat.scenarios'), value: counts.scenario, sub: t('kits.stat.scenariosSub'), icon: <Workflow className="h-4 w-4" />, tone: 'warning' as const, onClick: () => toggleKind('scenario') },
  ];

  const channelOptions = ['', ...KIT_CHANNELS] as const;

  return (
    <PageContainer>
      <PageHeader
        title={t('kits.title')}
        description={t('kits.subtitle')}
        actions={
          <>
            <input ref={importInputRef} type="file" accept="application/json,.json" className="hidden" onChange={e => { const f = e.target.files?.[0]; if (f) importMutation.mutate(f); e.target.value = ''; }} />
            <Button variant="secondary" size="sm" loading={importMutation.isPending} onClick={() => importInputRef.current?.click()}>
              <Upload className="h-3.5 w-3.5" />{t('kits.importBtn')}
            </Button>
            <Button variant="primary" size="sm" onClick={() => openEditor(null)}>
              <Plus className="h-3.5 w-3.5" />{t('kits.newBtn')}
            </Button>
          </>
        }
      />

      <div className="mb-5 grid gap-4 @xl/page:grid-cols-2 @4xl/page:grid-cols-4">
        {kitsQuery.isLoading
          ? Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-[98px] rounded-xl" />)
          : statCards.map(card => <StatCard key={card.label} {...card} />)}
      </div>

      <div className="relative" {...dragHandlers}>
        <div className="mb-5 space-y-3 rounded-xl border border-border bg-surface p-3.5 shadow-card">
          <div className="flex flex-wrap items-center gap-2.5">
            <SearchInput value={search} onChange={setSearch} placeholder={t('kits.searchPlaceholder')} className="w-full sm:w-64 lg:w-72" />
            <Segmented<string> size="sm" value={source} onChange={setSource} options={[{ value: '', label: t('kits.source.all') }, { value: 'builtin', label: t('kits.source.builtin') }, { value: 'custom', label: t('kits.source.custom') }]} />
            <Segmented<string> size="sm" value={kind} onChange={setKind} options={[{ value: '', label: t('kits.kind.all') }, { value: 'bundle', label: t('kits.kind.bundle') }, { value: 'email', label: t('kits.kind.email') }, { value: 'scenario', label: t('kits.kind.scenario') }]} />
          </div>
          <div className="flex flex-wrap items-center justify-between gap-2.5">
            <div className="flex flex-wrap items-center gap-1.5" role="radiogroup" aria-label={t('kits.editor.channelLabel')}>
              {channelOptions.map((ch, idx) => (
                <button
                  key={ch || 'all'}
                  type="button"
                  role="radio"
                  aria-checked={channel === ch}
                  tabIndex={channel === ch ? 0 : -1}
                  onClick={() => setChannel(ch)}
                  onKeyDown={e => {
                    const nextIdx =
                      e.key === 'ArrowRight' || e.key === 'ArrowDown' ? (idx + 1) % channelOptions.length
                      : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? (idx - 1 + channelOptions.length) % channelOptions.length
                      : e.key === 'Home' ? 0
                      : e.key === 'End' ? channelOptions.length - 1 : null;
                    if (nextIdx === null) return;
                    e.preventDefault();
                    setChannel(channelOptions[nextIdx]!);
                    e.currentTarget.parentElement?.querySelectorAll<HTMLButtonElement>('[role="radio"]')?.[nextIdx]?.focus();
                  }}
                  className={cn(
                    'inline-flex items-center rounded-md border px-2.5 py-1 text-xs font-medium transition-colors',
                    channel === ch ? 'border-brand bg-brand-soft text-brand-ink' : 'border-border bg-surface text-ink-secondary hover:border-border-strong hover:bg-surface-hover hover:text-ink',
                  )}
                >
                  {ch ? t(kitChannelLabelKey(ch)) : t('kits.channel.all')}
                </button>
              ))}
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Select size="sm" value={category} onValueChange={setCategory} allowEmpty emptyLabel={t('kits.category.all')} ariaLabel={t('kits.editor.categoryLabel')} options={categoryOptions} className="w-36" />
              <Select size="sm" value={difficulty} onValueChange={setDifficulty} allowEmpty emptyLabel={t('kits.difficulty.all')} ariaLabel={t('kits.editor.difficultyLabel')} options={difficultyOptions} className="w-32" />
              <Select size="sm" value={sortBy} onValueChange={setSortBy} ariaLabel={t('kits.sort.label')} options={sortOptions} className="w-36" />
            </div>
          </div>
        </div>

        {kitsQuery.isLoading ? (
          <div className="animate-delayed-reveal grid gap-4 @2xl/page:grid-cols-2 @5xl/page:grid-cols-3">
            {Array.from({ length: 6 }, (_, i) => <Skeleton key={i} className="h-56 w-full rounded-xl" />)}
          </div>
        ) : kitsQuery.isError ? (
          <Alert tone="danger" title={t('common.loadFailed')} action={<Button size="xs" variant="secondary" onClick={() => void kitsQuery.refetch()}>{t('common.retry')}</Button>}>
            {getErrorMessage(kitsQuery.error)}
          </Alert>
        ) : items.length === 0 ? (
          <div className="rounded-xl border border-border bg-surface py-12 shadow-card">
            {hasFilter ? (
              <EmptyState title={t('common.noResults')} action={<Button size="sm" variant="secondary" onClick={() => { setSource(''); setKind(''); setChannel(''); setCategory(''); setDifficulty(''); commitSearch(''); }}>{t('common.resetFilters')}</Button>} />
            ) : (
              <EmptyState title={t('kits.emptyTitle')} description={t('kits.emptyDesc')} action={<Button size="sm" variant="primary" onClick={() => openEditor(null)}><Plus className="h-3.5 w-3.5" />{t('kits.newBtn')}</Button>} />
            )}
          </div>
        ) : (
          <div className="grid gap-4 @2xl/page:grid-cols-2 @5xl/page:grid-cols-3">
            {items.map(item => (
              <KitCard
                key={item.id}
                item={item}
                onPreview={setPreviewKit}
                onClone={handleCloneKit}
                onExport={handleExportKit}
                onEdit={openEditor}
                onDelete={handleDeleteKit}
              />
            ))}
          </div>
        )}

        {dragActive && (
          <div className="pointer-events-none absolute inset-0 z-20 flex items-center justify-center rounded-xl border-2 border-dashed border-brand bg-surface/92 backdrop-blur-xs">
            <div className="flex flex-col items-center text-center">
              <div className="mb-3 flex h-11 w-11 items-center justify-center rounded-xl bg-brand text-on-brand shadow-primary"><Upload className="h-5 w-5" /></div>
              <div className="text-sm font-semibold text-ink">{t('kits.dropImportTitle')}</div>
              <div className="mt-1 text-xs text-ink-secondary">{t('kits.dropImportDesc')}</div>
            </div>
          </div>
        )}
      </div>

      <Suspense fallback={null}>
        {previewKit !== null && (
          <KitPreviewModal
            kit={previewKit}
            open
            onOpenChange={open => { if (!open) setPreviewKit(null); }}
            onClone={handleCloneKit}
            onExport={handleExportKit}
            onEdit={openEditor}
            onDelete={handleDeleteKit}
          />
        )}
        {editorOpen && <KitEditorModal open={editorOpen} onOpenChange={setEditorOpen} editing={editingKit} />}
      </Suspense>
    </PageContainer>
  );
}
