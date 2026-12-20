import { memo, useMemo, useState } from 'react';
import { Copy, Download, Eye, Mail, Pencil, Trash2, Workflow } from 'lucide-react';
import type { DrillKit } from '@/api/kits';
import { ActionMenu, Badge, Button, type ActionMenuItem } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { ScaledPreviewCanvas } from '@/modules/templates/ScaledPreviewCanvas';
import { renderTemplatePreviewHtml, substituteTemplatePreviewText } from '@/modules/templates/templatePreviewUtils';
import {
  applyPreviewAccent, composeKitScenarioPagePreview, DEFAULT_KIT_ACCENT,
  kitCategoryLabelKey, kitDifficultyLabelKey, kitKindLabelKey, kitKindTone,
} from './kitMeta';

interface KitCardProps {
  item: DrillKit;
  onPreview: (kit: DrillKit) => void;
  onClone: (kit: DrillKit) => void;
  onExport: (kit: DrillKit) => void;
  onEdit: (kit: DrillKit) => void;
  onDelete: (kit: DrillKit) => void;
}

export const KitCard = memo(function KitCard({
  item,
  onPreview,
  onClone,
  onExport,
  onEdit,
  onDelete,
}: KitCardProps) {
  const { t } = useT();
  const accent = item.accent_color || DEFAULT_KIT_ACCENT;

  const entryPage = useMemo(() => {
    const pages = item.scenario?.pages ?? [];
    if (pages.length === 0) return null;
    const ep = item.scenario?.entry_page_path;
    return (ep ? pages.find(p => p.path === ep) : null) ?? pages[0] ?? null;
  }, [item.scenario]);

  const hasScenarioPreview = Boolean(item.has_scenario && entryPage);
  const hasEmailPreview = Boolean(item.has_email && item.email);
  const canSwitch = hasScenarioPreview && hasEmailPreview;
  const [previewKind, setPreviewKind] = useState<'scenario' | 'email'>(() => (hasScenarioPreview ? 'scenario' : 'email'));
  const effectiveKind: 'scenario' | 'email' =
    previewKind === 'scenario' && hasScenarioPreview ? 'scenario'
    : previewKind === 'email' && hasEmailPreview ? 'email'
    : hasScenarioPreview ? 'scenario' : 'email';

  const emptyLabel = t('kits.card.noPreview');

  const previewDoc = useMemo(() => {
    if (effectiveKind === 'scenario' && item.scenario && entryPage) {
      return composeKitScenarioPagePreview(
        entryPage.html_content,
        item.scenario.theme_css ?? '',
        item.scenario.layout_html ?? '',
        accent,
        accent,
      );
    }
    if (item.email) {
      return renderTemplatePreviewHtml(
        applyPreviewAccent(item.email.html_body, accent, accent),
        true,
        item.email.text_body,
        emptyLabel,
        { fallbackCampaign: item.name },
      );
    }
    return '';
  }, [effectiveKind, item.scenario, item.email, item.name, entryPage, accent, emptyLabel]);

  const chromeLabel = useMemo(() => {
    if (effectiveKind === 'scenario') return entryPage?.path || '/';
    return substituteTemplatePreviewText(item.email?.subject || '', true, item.name);
  }, [effectiveKind, entryPage?.path, item.email?.subject, item.name]);

  const menuItems = useMemo<ActionMenuItem[]>(() => {
    const list: ActionMenuItem[] = [
      { label: t('kits.card.cloneCustom'), icon: <Copy className="size-3.5" />, onSelect: () => onClone(item) },
      { label: t('kits.card.exportJson'), icon: <Download className="size-3.5" />, onSelect: () => onExport(item) },
    ];
    if (item.source === 'custom') {
      list.push(
        { label: t('common.edit'), icon: <Pencil className="size-3.5" />, separatorBefore: true, onSelect: () => onEdit(item) },
        { label: t('common.delete'), icon: <Trash2 className="size-3.5" />, tone: 'danger', onSelect: () => onDelete(item) },
      );
    }
    return list;
  }, [item, onClone, onExport, onEdit, onDelete, t]);

  const metaParts = [
    t(kitCategoryLabelKey(item.category)),
    item.difficulty ? t(kitDifficultyLabelKey(item.difficulty)) : null,
    item.source === 'builtin' ? t('kits.source.builtin') : t('kits.source.custom'),
  ].filter(Boolean);

  return (
    <article className="group flex flex-col justify-between overflow-hidden rounded-xl border border-border bg-surface shadow-card transition-[border-color,box-shadow] duration-150 hover:border-border-strong hover:shadow-card-hover">
      {/* Top 16:10 visual preview stage */}
      <div
        role="button"
        tabIndex={0}
        onClick={() => onPreview(item)}
        onKeyDown={e => {
          if (e.target !== e.currentTarget) return;
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            onPreview(item);
          }
        }}
        className="relative cursor-pointer text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand focus-visible:ring-inset"
      >
        <ScaledPreviewCanvas
          srcDoc={previewDoc}
          variant={effectiveKind === 'scenario' ? 'browser' : 'email'}
          chromeLabel={chromeLabel}
          accentColor={accent}
          title={`${item.name} · ${effectiveKind === 'scenario' ? t('kits.card.tabScenario') : t('kits.card.tabEmail')}`}
          emptyLabel={emptyLabel}
        />

        {/* Top-left kind pill */}
        <div className="pointer-events-none absolute top-2.5 left-2.5 flex items-center gap-1.5">
          <Badge size="sm" tone={kitKindTone(item.kind)} className="bg-surface/92 shadow-xs backdrop-blur-xs">
            {t(kitKindLabelKey(item.kind))}
          </Badge>
        </div>

        {/* Top-right inline Email / Landing switcher for bundle kits */}
        {canSwitch && (
          <div
            role="group"
            aria-label={item.name}
            onClick={e => e.stopPropagation()}
            className="absolute top-2 right-2 flex items-center rounded-md border border-border/80 bg-surface/92 p-0.5 shadow-xs backdrop-blur-xs"
          >
            <button
              type="button"
              aria-pressed={effectiveKind === 'scenario'}
              onClick={() => setPreviewKind('scenario')}
              className={cn(
                'inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] font-medium transition-colors',
                effectiveKind === 'scenario' ? 'bg-brand text-white' : 'text-ink-secondary hover:text-ink',
              )}
            >
              <Workflow className="size-2.5" aria-hidden />{t('kits.card.tabScenario')}
            </button>
            <button
              type="button"
              aria-pressed={effectiveKind === 'email'}
              onClick={() => setPreviewKind('email')}
              className={cn(
                'inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] font-medium transition-colors',
                effectiveKind === 'email' ? 'bg-brand text-white' : 'text-ink-secondary hover:text-ink',
              )}
            >
              <Mail className="size-2.5" aria-hidden />{t('kits.card.tabEmail')}
            </button>
          </div>
        )}

        {/* Bottom-right page count badge when showing scenario */}
        {effectiveKind === 'scenario' && item.page_count > 0 && (
          <span className="pointer-events-none absolute right-2.5 bottom-2 rounded-md border border-border/70 bg-surface/92 px-1.5 py-0.5 font-mono text-[10px] font-medium text-ink-secondary shadow-xs backdrop-blur-xs tnum">
            {t('kits.card.pageCountPill', { count: item.page_count })}
          </span>
        )}
      </div>

      {/* Bottom clean minimal info footer */}
      <div className="flex flex-1 flex-col justify-between gap-2.5 border-t border-border/80 px-4 py-3">
        <div>
          <div className="flex items-center justify-between gap-2">
            <button
              type="button"
              onClick={() => onPreview(item)}
              className="min-w-0 flex-1 truncate text-left text-sm font-semibold text-ink transition-colors group-hover:text-brand-ink"
              title={item.name}
            >
              {item.name}
            </button>
            <div className="shrink-0" onClick={e => e.stopPropagation()}>
              <ActionMenu items={menuItems} />
            </div>
          </div>
          <p className="mt-1 line-clamp-1 text-xs text-ink-muted" title={item.description || undefined}>
            {item.description || '—'}
          </p>
        </div>

        <div className="flex items-center justify-between gap-2 pt-0.5">
          <span className="min-w-0 truncate text-[11px] text-ink-muted">
            {metaParts.join(' · ')}
          </span>
          <Button size="xs" variant="soft" className="shrink-0" onClick={() => onPreview(item)}>
            <Eye className="size-3" />{t('kits.card.previewUse')}
          </Button>
        </div>
      </div>
    </article>
  );
});
