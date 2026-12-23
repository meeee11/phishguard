import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import {
  Copy, Download, Globe, Monitor, PackagePlus, PanelRightClose, Play, Smartphone, Trash2, Workflow,
} from 'lucide-react';
import { getScenario } from '@/api/content';
import type { ScenarioListItem, ScenarioPage } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { ActionMenu, Badge, Button, Checkbox, Skeleton } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatShortDate } from '@/lib/format';
import { composeKitScenarioPagePreview } from '@/modules/kits/kitMeta';
import { ScaledPreviewCanvas } from '@/modules/templates/ScaledPreviewCanvas';
import { TemplatePreviewFrame } from '@/modules/templates/TemplatePreviewFrame';
import { STATUS_KEY, labelOf, statusTone } from './scenarioFlowUtils';

function pickEntryPage(pages: ScenarioPage[], entryPageId?: string): ScenarioPage | null {
  if (pages.length === 0) return null;
  if (entryPageId) {
    const matched = pages.find(p => p.id === entryPageId);
    if (matched) return matched;
  }
  return pages[0] ?? null;
}

interface ScenarioSidePreviewProps {
  scenario: ScenarioListItem;
  viewport: 'desktop' | 'mobile';
  onViewportChange: (next: 'desktop' | 'mobile') => void;
  onOpenCanvas: (id: string) => void;
  onOpenSandbox?: (item: ScenarioListItem) => void;
  onCollapse: () => void;
}

export function ScenarioSidePreview({
  scenario,
  viewport,
  onViewportChange,
  onOpenCanvas,
  onOpenSandbox,
  onCollapse,
}: ScenarioSidePreviewProps) {
  const { t } = useT();
  const [selectedPageId, setSelectedPageId] = useState<string | null>(null);

  useEffect(() => {
    setSelectedPageId(null);
  }, [scenario.id]);

  const detailQuery = useQuery({
    queryKey: queryKeys.scenarios.detail(scenario.id),
    queryFn: () => getScenario(scenario.id),
    staleTime: 60_000,
  });

  const detail = detailQuery.data;
  const pages = useMemo(() => detail?.pages ?? [], [detail?.pages]);
  const entryPageId = detail?.scenario.entry_page_id || scenario.entry_page_id;

  const activePage = useMemo(() => {
    if (pages.length === 0) return null;
    if (selectedPageId) {
      const found = pages.find(p => p.id === selectedPageId);
      if (found) return found;
    }
    return pickEntryPage(pages, entryPageId);
  }, [pages, selectedPageId, entryPageId]);

  const srcDoc = useMemo(() => {
    if (!activePage) return '';
    return composeKitScenarioPagePreview(
      activePage.html_content,
      detail?.scenario.theme_css ?? scenario.theme_css ?? '',
      detail?.scenario.layout_html ?? scenario.layout_html ?? '',
      '',
      '',
    );
  }, [activePage, detail?.scenario.theme_css, detail?.scenario.layout_html, scenario.theme_css, scenario.layout_html]);

  const cfg = scenario.config;
  const pubVer = cfg?.published_version ?? 0;

  return (
    <aside
      aria-label={t('scenarios.livePreviewTitle')}
      className="flex flex-col overflow-hidden rounded-xl border border-border bg-surface shadow-card @5xl/page:sticky @5xl/page:top-4"
    >
      {/* Header */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-surface-muted/30 px-4 py-3">
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-1.5">
            <span className="truncate text-sm font-semibold text-ink">
              {t('scenarios.livePreviewActive', { name: scenario.name })}
            </span>
            {pubVer > 0 && <Badge size="sm" tone="info">v{pubVer}</Badge>}
          </div>
          <div className="mt-0.5 flex items-center gap-2 text-xs text-ink-muted">
            <span className="truncate">
              {t('scenarios.col.pagesTransitionsVal', { pages: scenario.page_count, transitions: scenario.transition_count })}
            </span>
            {scenario.entry_path && (
              <code className="rounded bg-surface-muted px-1 py-0.5 font-mono text-[10px] text-ink-secondary">
                {scenario.entry_path}
              </code>
            )}
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <Button
            size="iconSm"
            variant="ghost"
            onClick={() => onViewportChange(viewport === 'desktop' ? 'mobile' : 'desktop')}
            title={viewport === 'desktop' ? t('scenarios.editor.previewMobile') : t('scenarios.editor.previewDesktop')}
            aria-label={t('templates.previewSize')}
          >
            {viewport === 'desktop' ? <Smartphone className="size-3.5" /> : <Monitor className="size-3.5" />}
          </Button>
          {onOpenSandbox && scenario.page_count > 0 && (
            <Button size="xs" variant="soft" onClick={() => onOpenSandbox(scenario)}>
              <Play className="size-3 fill-current" />{t('scenarios.sandbox.openFromList')}
            </Button>
          )}
          <Button size="xs" variant="secondary" onClick={() => onOpenCanvas(scenario.id)}>
            <Workflow className="size-3" />{t('scenarios.previewOpenEditor')}
          </Button>
          <Button
            size="iconSm"
            variant="ghost"
            onClick={onCollapse}
            title={t('scenarios.collapsePreview')}
            aria-label={t('scenarios.collapsePreview')}
          >
            <PanelRightClose className="size-3.5" />
          </Button>
        </div>
      </div>

      {/* Multi-page switcher strip */}
      {pages.length > 0 && (
        <div className="flex items-center gap-1.5 overflow-x-auto border-b border-border/70 bg-surface px-3 py-2">
          {pages.map(pg => {
            const isSelected = activePage?.id === pg.id;
            const isEntry = pg.id === entryPageId;
            return (
              <button
                key={pg.id}
                type="button"
                aria-pressed={isSelected}
                onClick={() => setSelectedPageId(pg.id)}
                className={cn(
                  'inline-flex shrink-0 items-center gap-1 rounded-md border px-2 py-1 font-mono text-[11px] transition-colors',
                  isSelected
                    ? 'border-brand bg-brand-soft font-medium text-brand-ink'
                    : 'border-border bg-surface-muted/40 text-ink-secondary hover:border-border-strong hover:text-ink',
                )}
              >
                {isEntry && <span className="size-1.5 rounded-full bg-brand" aria-hidden />}
                <span>{pg.path}</span>
              </button>
            );
          })}
        </div>
      )}

      {/* Body */}
      <div className="flex justify-center bg-surface-muted/40 p-3">
        {detailQuery.isLoading ? (
          <Skeleton className="h-[420px] w-full rounded-lg" />
        ) : !activePage ? (
          <div className="flex h-[320px] w-full flex-col items-center justify-center gap-3 rounded-lg border border-dashed border-border bg-surface/60 px-4 text-center">
            <Workflow className="size-6 text-ink-muted" aria-hidden />
            <p className="text-xs text-ink-muted">{t('scenarios.previewNoPages')}</p>
            <Button size="xs" variant="secondary" onClick={() => onOpenCanvas(scenario.id)}>
              {t('scenarios.previewOpenEditor')}
            </Button>
          </div>
        ) : (
          <div className={cn('flex w-full flex-col gap-2 transition-[max-width] duration-200', viewport === 'mobile' && 'max-w-[390px]')}>
            <div className="flex items-center gap-1.5 rounded-md border border-border/80 bg-surface px-2.5 py-1 text-[11px] text-ink-muted">
              <Globe className="size-3 shrink-0" aria-hidden />
              <span className="truncate font-mono text-ink-secondary">{activePage.path}</span>
              {activePage.title && <span className="truncate text-ink-muted">· {activePage.title}</span>}
            </div>
            <TemplatePreviewFrame
              srcDoc={srcDoc}
              className="h-[min(60vh,520px)] min-h-[360px] w-full rounded-lg border border-border-strong bg-white shadow-xs"
            />
          </div>
        )}
      </div>
    </aside>
  );
}

interface ScenarioGalleryCardProps {
  item: ScenarioListItem;
  selected: boolean;
  onToggleSelect: (id: string, checked: boolean) => void;
  onOpenCanvas: (id: string) => void;
  onOpenSandbox?: (item: ScenarioListItem) => void;
  onPrefetch: (id: string) => void;
  onDuplicate: (id: string) => void;
  onSaveKit: (item: ScenarioListItem) => void;
  onExport: (id: string, name: string) => void;
  onDelete: (item: ScenarioListItem) => void;
}

const ScenarioGalleryCard = memo(function ScenarioGalleryCard({
  item,
  selected,
  onToggleSelect,
  onOpenCanvas,
  onOpenSandbox,
  onPrefetch,
  onDuplicate,
  onSaveKit,
  onExport,
  onDelete,
}: ScenarioGalleryCardProps) {
  const { t } = useT();
  const cardRef = useRef<HTMLElement | null>(null);
  const [inView, setInView] = useState(() => typeof IntersectionObserver === 'undefined');

  useEffect(() => {
    if (inView) return;
    const node = cardRef.current;
    if (!node || typeof IntersectionObserver === 'undefined') {
      setInView(true);
      return;
    }
    const io = new IntersectionObserver(
      entries => {
        if (entries.some(e => e.isIntersecting)) {
          setInView(true);
          io.disconnect();
        }
      },
      { rootMargin: '160px' },
    );
    io.observe(node);
    return () => io.disconnect();
  }, [inView]);

  const hasInlinePreview = item.entry_html !== undefined;
  const detailQuery = useQuery({
    queryKey: queryKeys.scenarios.detail(item.id),
    queryFn: () => getScenario(item.id),
    enabled: inView && item.page_count > 0 && !hasInlinePreview,
    staleTime: 60_000,
  });

  const entryPage = useMemo(() => {
    if (hasInlinePreview) return null;
    const detail = detailQuery.data;
    if (!detail) return null;
    return pickEntryPage(detail.pages ?? [], detail.scenario.entry_page_id || item.entry_page_id);
  }, [hasInlinePreview, detailQuery.data, item.entry_page_id]);

  const srcDoc = useMemo(() => {
    const html = hasInlinePreview ? (item.entry_html ?? '') : (entryPage?.html_content ?? '');
    if (!html) return '';
    return composeKitScenarioPagePreview(
      html,
      detailQuery.data?.scenario.theme_css ?? item.theme_css ?? '',
      detailQuery.data?.scenario.layout_html ?? item.layout_html ?? '',
      '',
      '',
    );
  }, [hasInlinePreview, item.entry_html, entryPage, detailQuery.data?.scenario.theme_css, detailQuery.data?.scenario.layout_html, item.theme_css, item.layout_html]);

  const cfg = item.config;
  const pubVer = cfg?.published_version ?? 0;

  return (
    <article
      ref={cardRef}
      onMouseEnter={() => onPrefetch(item.id)}
      className={cn(
        'group flex flex-col overflow-hidden rounded-xl border bg-surface shadow-card transition-[border-color,box-shadow] duration-150 hover:border-border-strong hover:shadow-card-hover',
        selected ? 'border-brand ring-1 ring-brand/30' : 'border-border',
      )}
    >
      {/* Top 16:10 browser stage */}
      <div
        role="button"
        tabIndex={0}
        onClick={() => onOpenCanvas(item.id)}
        onKeyDown={e => {
          if (e.target !== e.currentTarget) return;
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            onOpenCanvas(item.id);
          }
        }}
        className="relative cursor-pointer text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand focus-visible:ring-inset"
      >
        <ScaledPreviewCanvas
          srcDoc={srcDoc}
          variant="browser"
          chromeLabel={item.entry_path || entryPage?.path || '/'}
          title={`${item.name} · ${t('scenarios.livePreviewTitle')}`}
          emptyLabel={detailQuery.isLoading ? t('common.loading') : t('scenarios.previewNoPages')}
        />

        {/* Top-left status + published version pills */}
        <div className="pointer-events-none absolute top-2.5 left-2.5 flex items-center gap-1.5">
          <Badge size="sm" tone={statusTone(item.status)} dot className="bg-surface/92 shadow-xs backdrop-blur-xs">
            {labelOf(t, STATUS_KEY, item.status)}
          </Badge>
          {pubVer > 0 && (
            <Badge size="sm" tone="info" className="bg-surface/92 shadow-xs backdrop-blur-xs">
              v{pubVer}
            </Badge>
          )}
        </div>

        {/* Top-right selection checkbox */}
        <div
          onClick={e => e.stopPropagation()}
          className={cn(
            'absolute top-2.5 right-2.5 rounded-md bg-surface/90 p-1 shadow-xs backdrop-blur-xs transition-opacity duration-150',
            selected ? 'opacity-100' : 'opacity-0 focus-within:opacity-100 group-hover:opacity-100',
          )}
        >
          <Checkbox
            checked={selected}
            aria-label={t('scenarios.galleryCardSelect', { name: item.name })}
            onCheckedChange={checked => onToggleSelect(item.id, checked)}
          />
        </div>

        {/* Bottom-right pages/transitions pill */}
        <span className="pointer-events-none absolute right-2.5 bottom-2 rounded-md border border-border/70 bg-surface/92 px-1.5 py-0.5 font-mono text-[10px] font-medium text-ink-secondary shadow-xs backdrop-blur-xs tnum">
          {t('scenarios.col.pagesTransitionsVal', { pages: item.page_count, transitions: item.transition_count })}
        </span>
      </div>

      {/* Bottom clean 2-line footer */}
      <div className="flex flex-col gap-1.5 border-t border-border/80 px-4 py-3">
        <div className="flex items-center justify-between gap-2">
          <button
            type="button"
            onClick={() => onOpenCanvas(item.id)}
            className="min-w-0 flex-1 truncate text-left text-sm font-semibold text-ink transition-colors group-hover:text-brand-ink"
            title={item.name}
          >
            {item.name}
          </button>
          <div className="shrink-0" onClick={e => e.stopPropagation()}>
            <ActionMenu
              items={[
                { label: t('scenarios.action.openCanvas'), icon: <Workflow className="size-3.5" />, onSelect: () => onOpenCanvas(item.id) },
                ...(onOpenSandbox && item.page_count > 0
                  ? [{ label: t('scenarios.sandbox.openFromList'), icon: <Play className="size-3.5" />, onSelect: () => onOpenSandbox(item) }]
                  : []),
                { label: t('scenarios.action.duplicate'), icon: <Copy className="size-3.5" />, onSelect: () => onDuplicate(item.id) },
                { label: t('kits.saveToHub'), icon: <PackagePlus className="size-3.5" />, onSelect: () => onSaveKit(item) },
                { label: t('scenarios.action.exportJson'), icon: <Download className="size-3.5" />, onSelect: () => onExport(item.id, item.name) },
                { label: t('common.delete'), icon: <Trash2 className="size-3.5" />, tone: 'danger', separatorBefore: true, onSelect: () => onDelete(item) },
              ]}
            />
          </div>
        </div>

        <div className="flex items-center justify-between gap-2 text-xs text-ink-muted">
          <span className="min-w-0 truncate" title={item.description || undefined}>
            {item.description || '—'}
          </span>
          <span className="shrink-0 font-mono text-[11px] whitespace-nowrap tnum">
            {t('scenarios.updatedShort', { date: formatShortDate(item.updated_at) })}
          </span>
        </div>
      </div>
    </article>
  );
});

interface ScenarioGalleryGridProps {
  items: ScenarioListItem[];
  selectedIds: string[];
  onSelectionChange: (next: string[]) => void;
  onOpenCanvas: (id: string) => void;
  onOpenSandbox?: (item: ScenarioListItem) => void;
  onPrefetch: (id: string) => void;
  onDuplicate: (id: string) => void;
  onSaveKit: (item: ScenarioListItem) => void;
  onExport: (id: string, name: string) => void;
  onDelete: (item: ScenarioListItem) => void;
}

export function ScenarioGalleryGrid({
  items,
  selectedIds,
  onSelectionChange,
  onOpenCanvas,
  onOpenSandbox,
  onPrefetch,
  onDuplicate,
  onSaveKit,
  onExport,
  onDelete,
}: ScenarioGalleryGridProps) {
  const selectedSet = useMemo(() => new Set(selectedIds), [selectedIds]);
  const selectedIdsRef = useRef(selectedIds);
  useEffect(() => { selectedIdsRef.current = selectedIds; }, [selectedIds]);
  const handleToggleSelect = useCallback((id: string, checked: boolean) => {
    const cur = selectedIdsRef.current;
    onSelectionChange(checked ? Array.from(new Set([...cur, id])) : cur.filter(x => x !== id));
  }, [onSelectionChange]);

  return (
    <div className="grid gap-4 p-4 @xl/page:grid-cols-2 @5xl/page:grid-cols-3">
      {items.map(item => (
        <ScenarioGalleryCard
          key={item.id}
          item={item}
          selected={selectedSet.has(item.id)}
          onToggleSelect={handleToggleSelect}
          onOpenCanvas={onOpenCanvas}
          onOpenSandbox={onOpenSandbox}
          onPrefetch={onPrefetch}
          onDuplicate={onDuplicate}
          onSaveKit={onSaveKit}
          onExport={onExport}
          onDelete={onDelete}
        />
      ))}
    </div>
  );
}
