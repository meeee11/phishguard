import { lazy, Suspense, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Copy, Download, Eye, Layers, Mail, Package, Pencil, Plus, Trash2, Upload, Workflow } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage, triggerBlobDownload } from '@/api/client';
import { cloneDrillKit, deleteDrillKit, exportDrillKit, importDrillKit, listDrillKits, type DrillKit } from '@/api/kits';
import { queryKeys } from '@/api/queryKeys';
import {
  Alert, Badge, Button, EmptyState, PageContainer, PageHeader, SearchInput,
  Segmented, Skeleton, StatCard, useConfirm,
} from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { useUrlSearchParam } from '@/lib/useUrlSearchState';
import {
  KIT_CHANNELS, kitCategoryLabelKey, kitChannelLabelKey,
  kitDifficultyLabelKey, kitKindLabelKey, kitKindTone,
} from './kitMeta';

const KitEditorModal = lazy(() => import('./KitEditorModal').then(m => ({ default: m.KitEditorModal })));
const KitPreviewModal = lazy(() => import('./KitPreviewModal').then(m => ({ default: m.KitPreviewModal })));

const EMPTY_COUNTS = { total: 0, builtin: 0, custom: 0, bundle: 0, email: 0, scenario: 0 };

export function KitsPage() {
  const { t, locale } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const importInputRef = useRef<HTMLInputElement>(null);

  const [source, setSource] = useUrlSearchParam('source', '');
  const [kind, setKind] = useUrlSearchParam('kind', '');
  const [channel, setChannel] = useUrlSearchParam('channel', '');
  const [search, setSearch] = useState('');
  const debouncedSearch = useDebouncedValue(search, 250);
  const [previewKit, setPreviewKit] = useState<DrillKit | null>(null);
  const [editorOpen, setEditorOpen] = useState(false);
  const [editingKit, setEditingKit] = useState<DrillKit | null>(null);

  const openEditor = (kit: DrillKit | null) => { setEditingKit(kit); setEditorOpen(true); };
  const invalidateKits = () => void qc.invalidateQueries({ queryKey: queryKeys.kits.all });
  const onOpError = (err: unknown) => toast.error(getErrorMessage(err, t('common.opFailed')));

  const kitsQuery = useQuery({
    queryKey: queryKeys.kits.list(locale, source, kind, channel, debouncedSearch),
    queryFn: () => listDrillKits({ source, kind, channel, q: debouncedSearch, locale }),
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
    mutationFn: async (file: File) => importDrillKit(JSON.parse(await file.text()) as Record<string, unknown>),
    onSuccess: created => { toast.success(t('kits.importedToast', { name: created.name })); invalidateKits(); },
    onError: err => toast.error(getErrorMessage(err, t('kits.importFailed'))),
  });

  const handleExport = async (k: DrillKit) => {
    try {
      const doc = await exportDrillKit(k.id, locale);
      triggerBlobDownload(new Blob([JSON.stringify(doc, null, 2)], { type: 'application/json' }), `${k.name.replace(/[^\w\u4e00-\u9fa5-]+/g, '_')}.kit.json`);
      toast.success(t('kits.exportedToast'));
    } catch (err) {
      onOpError(err);
    }
  };

  const handleDelete = async (k: DrillKit) => {
    if (await confirm({ title: t('common.confirmDeleteTitle'), description: t('kits.deleteConfirm', { name: k.name }), confirmLabel: t('common.delete'), danger: true })) {
      deleteMutation.mutate(k.id);
    }
  };

  const counts = kitsQuery.data?.counts ?? EMPTY_COUNTS;
  const items = kitsQuery.data?.items ?? [];
  const hasFilter = Boolean(source || kind || channel || search.trim());
  const toggleKind = (k: string) => setKind(kind === k ? '' : k);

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

      <div className="mb-5 space-y-3 rounded-xl border border-border bg-surface p-3.5 shadow-card">
        <div className="flex flex-wrap items-center gap-2.5">
          <SearchInput value={search} onChange={setSearch} placeholder={t('kits.searchPlaceholder')} className="w-full sm:w-64 lg:w-72" />
          <Segmented<string> size="sm" value={source} onChange={setSource} options={[{ value: '', label: t('kits.source.all') }, { value: 'builtin', label: t('kits.source.builtin') }, { value: 'custom', label: t('kits.source.custom') }]} />
          <Segmented<string> size="sm" value={kind} onChange={setKind} options={[{ value: '', label: t('kits.kind.all') }, { value: 'bundle', label: t('kits.kind.bundle') }, { value: 'email', label: t('kits.kind.email') }, { value: 'scenario', label: t('kits.kind.scenario') }]} />
        </div>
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
            <EmptyState title={t('common.noResults')} action={<Button size="sm" variant="secondary" onClick={() => { setSource(''); setKind(''); setChannel(''); setSearch(''); }}>{t('common.resetFilters')}</Button>} />
          ) : (
            <EmptyState title={t('kits.emptyTitle')} description={t('kits.emptyDesc')} action={<Button size="sm" variant="primary" onClick={() => openEditor(null)}><Plus className="h-3.5 w-3.5" />{t('kits.newBtn')}</Button>} />
          )}
        </div>
      ) : (
        <div className="grid gap-4 @2xl/page:grid-cols-2 @5xl/page:grid-cols-3">
          {items.map(item => (
            <div key={item.id} className="group flex flex-col justify-between overflow-hidden rounded-xl border border-border bg-surface shadow-card transition-[border-color,box-shadow] duration-150 hover:border-border-strong hover:shadow-card-hover">
              <div className="h-1 w-full" style={{ backgroundColor: item.accent_color }} />
              <div className="flex flex-1 flex-col gap-3 p-4">
                <div className="flex items-start justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge size="sm" tone={kitKindTone(item.kind)}>{t(kitKindLabelKey(item.kind))}</Badge>
                    <Badge size="sm" tone={item.source === 'builtin' ? 'neutral' : 'success'}>
                      {item.source === 'builtin' ? t('kits.source.builtin') : t('kits.source.custom')}
                    </Badge>
                  </div>
                  {item.difficulty && <span className="text-[11px] font-medium text-ink-muted">{t(kitDifficultyLabelKey(item.difficulty))}</span>}
                </div>
                <div>
                  <button type="button" onClick={() => setPreviewKit(item)} className="text-left text-sm font-semibold text-ink transition-colors group-hover:text-brand-ink">{item.name}</button>
                  <p className="mt-1 line-clamp-2 text-xs leading-relaxed text-ink-muted">{item.description || '—'}</p>
                </div>
                <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                  {item.has_email && (
                    <span className="inline-flex items-center gap-1 rounded-md border border-border bg-surface-muted/45 px-2 py-0.5 text-ink-secondary">
                      <Mail className="h-3 w-3 text-info" />{t('kits.card.hasEmail')}
                    </span>
                  )}
                  {item.has_scenario && (
                    <span className="inline-flex items-center gap-1 rounded-md border border-border bg-surface-muted/45 px-2 py-0.5 text-ink-secondary">
                      <Workflow className="h-3 w-3 text-warning" />{t('kits.card.hasScenario', { count: item.page_count })}
                    </span>
                  )}
                  <span className="inline-flex items-center rounded-md border border-border bg-surface px-2 py-0.5 text-ink-muted">
                    {t(kitCategoryLabelKey(item.category))}
                  </span>
                </div>
                {item.highlights.length > 0 && (
                  <div className="flex flex-wrap gap-1 pt-0.5">
                    {item.highlights.slice(0, 4).map(h => (
                      <span key={h} className="rounded border border-border bg-surface-muted/55 px-1.5 py-0.5 font-mono text-[10px] text-ink-secondary">{h}</span>
                    ))}
                  </div>
                )}
              </div>
              <div className="flex items-center justify-between gap-2 border-t border-border bg-surface-muted/15 px-4 py-2.5">
                <Button size="xs" variant="soft" onClick={() => setPreviewKit(item)}>
                  <Eye className="h-3 w-3" />{t('kits.card.previewUse')}
                </Button>
                <div className="flex items-center gap-1">
                  <Button size="iconSm" variant="ghost" onClick={() => cloneMutation.mutate(item)} title={t('kits.card.cloneCustom')} aria-label={t('kits.card.cloneCustom')}><Copy className="h-3.5 w-3.5" /></Button>
                  <Button size="iconSm" variant="ghost" onClick={() => void handleExport(item)} title={t('kits.card.exportJson')} aria-label={t('kits.card.exportJson')}><Download className="h-3.5 w-3.5" /></Button>
                  {item.source === 'custom' && (
                    <>
                      <Button size="iconSm" variant="ghost" onClick={() => openEditor(item)} title={t('common.edit')} aria-label={t('common.edit')}><Pencil className="h-3.5 w-3.5" /></Button>
                      <Button size="iconSm" variant="ghost" onClick={() => void handleDelete(item)} title={t('common.delete')} aria-label={t('common.delete')}><Trash2 className="h-3.5 w-3.5 text-danger" /></Button>
                    </>
                  )}
                </div>
              </div>
            </div>
          ))}
        </div>
      )}

      <Suspense fallback={null}>
        {previewKit !== null && (
          <KitPreviewModal
            kit={previewKit}
            open
            onOpenChange={open => { if (!open) setPreviewKit(null); }}
            onClone={k => cloneMutation.mutate(k)}
            onExport={k => void handleExport(k)}
            onEdit={openEditor}
            onDelete={k => void handleDelete(k)}
          />
        )}
        {editorOpen && <KitEditorModal open={editorOpen} onOpenChange={setEditorOpen} editing={editingKit} />}
      </Suspense>
    </PageContainer>
  );
}
