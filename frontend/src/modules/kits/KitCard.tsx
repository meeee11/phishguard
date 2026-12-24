import { memo, useMemo, useState } from 'react';
import { Copy, Download, ExternalLink, Eye, Link2, Mail, Paperclip, Pencil, QrCode, Trash2, Workflow } from 'lucide-react';
import type { DrillKit } from '@/api/kits';
import { ActionMenu, Badge, Button, type ActionMenuItem } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { ScaledPreviewCanvas } from '@/modules/templates/ScaledPreviewCanvas';
import { renderTemplatePreviewHtml, substituteTemplatePreviewText, useSampleQrDataUrl } from '@/modules/templates/templatePreviewUtils';
import {
  applyPreviewAccent, composeKitScenarioPagePreview, DEFAULT_KIT_ACCENT,
  kitCategoryLabelKey, kitChannelLabelKey, kitDifficultyLabelKey, kitKindLabelKey, kitKindTone,
  pickScenarioPreviewPage,
} from './kitMeta';

interface KitCardProps {
  item: DrillKit;
  onPreview: (kit: DrillKit) => void;
  onClone: (kit: DrillKit) => void;
  onExport: (kit: DrillKit) => void;
  onEdit: (kit: DrillKit) => void;
  onDelete: (kit: DrillKit) => void;
}

function ChannelIcon({ channel }: { channel?: string }) {
  if (channel === 'qr') return <QrCode className="size-3 shrink-0 text-brand" aria-hidden />;
  if (channel === 'multi_link') return <ExternalLink className="size-3 shrink-0 text-info" aria-hidden />;
  if (channel === 'attachment') return <Paperclip className="size-3 shrink-0 text-warning" aria-hidden />;
  return <Link2 className="size-3 shrink-0 text-ink-muted" aria-hidden />;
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

  const scenarioPick = useMemo(() => pickScenarioPreviewPage(item.scenario), [item.scenario]);
  const previewPage = scenarioPick.page;

  const hasScenarioPreview = Boolean(item.has_scenario && previewPage);
  const hasEmailPreview = Boolean(item.has_email && item.email);
  const canSwitch = hasScenarioPreview && hasEmailPreview;
  const [previewKind, setPreviewKind] = useState<'scenario' | 'email'>(() => (hasScenarioPreview ? 'scenario' : 'email'));
  const effectiveKind: 'scenario' | 'email' =
    previewKind === 'scenario' && hasScenarioPreview ? 'scenario'
    : previewKind === 'email' && hasEmailPreview ? 'email'
    : hasScenarioPreview ? 'scenario' : 'email';

  const needsSampleQr = effectiveKind === 'email' && Boolean(item.email?.html_body?.includes('{{.QRCode'));
  const sampleQrDataUrl = useSampleQrDataUrl(needsSampleQr);
  const emptyLabel = t('kits.card.noPreview');

  const previewDoc = useMemo(() => {
    if (effectiveKind === 'scenario' && item.scenario && previewPage) {
      return composeKitScenarioPagePreview(
        previewPage.html_content,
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
        { sampleQrDataUrl, fallbackCampaign: item.name },
      );
    }
    return '';
  }, [effectiveKind, item.scenario, item.email, item.name, previewPage, accent, emptyLabel, sampleQrDataUrl]);

  const chromeLabel = useMemo(() => {
    if (effectiveKind === 'scenario') return previewPage?.path || '/';
    return substituteTemplatePreviewText(item.email?.subject || '', true, item.name);
  }, [effectiveKind, previewPage?.path, item.email?.subject, item.name]);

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
    <article className="group flex flex-col justify-between overflow-hidden rounded-xl border border-border-strong/75 bg-surface shadow-card transition-[border-color,box-shadow] duration-150 hover:border-brand/50 hover:shadow-card-hover">
      {/* Dedicated header strip above the preview canvas — zero occlusion of browser URL or email subject */}
      <div className="flex items-center justify-between gap-2 border-b border-border/75 bg-surface px-3.5 py-2">
        <div className="flex min-w-0 items-center gap-1.5">
          <Badge size="sm" tone={kitKindTone(item.kind)} className="shrink-0">
            {t(kitKindLabelKey(item.kind))}
          </Badge>
          {item.channel && (
            <span className="inline-flex min-w-0 items-center gap-1 rounded-md border border-border/80 bg-surface-muted/55 px-1.5 py-0.5 text-[11px] font-medium text-ink-secondary">
              <ChannelIcon channel={item.channel} />
              <span className="truncate">{t(kitChannelLabelKey(item.channel))}</span>
            </span>
          )}
        </div>

        {canSwitch ? (
          <div
            role="group"
            aria-label={item.name}
            onClick={e => e.stopPropagation()}
            className="flex shrink-0 items-center rounded-md border border-border/80 bg-surface-muted/60 p-0.5"
          >
            <button
              type="button"
              aria-pressed={effectiveKind === 'scenario'}
              onClick={() => setPreviewKind('scenario')}
              className={cn(
                'inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] font-medium transition-colors',
                effectiveKind === 'scenario' ? 'bg-brand text-white shadow-2xs' : 'text-ink-secondary hover:text-ink',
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
                effectiveKind === 'email' ? 'bg-brand text-white shadow-2xs' : 'text-ink-secondary hover:text-ink',
              )}
            >
              <Mail className="size-2.5" aria-hidden />{t('kits.card.tabEmail')}
            </button>
          </div>
        ) : effectiveKind === 'scenario' && item.page_count > 0 ? (
          <span className="shrink-0 font-mono text-[11px] font-medium text-ink-muted tnum">
            {t('kits.card.pageCountPill', { count: item.page_count })}
          </span>
        ) : item.source === 'custom' ? (
          <Badge size="sm" tone="success" className="shrink-0">{t('kits.source.custom')}</Badge>
        ) : null}
      </div>

      {/* Pure unobstructed 16:10 visual preview stage */}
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
          viewportWidth={effectiveKind === 'scenario' ? 740 : 560}
          title={`${item.name} · ${effectiveKind === 'scenario' ? t('kits.card.tabScenario') : t('kits.card.tabEmail')}`}
          emptyLabel={emptyLabel}
        />

        {/* Subtle bottom-right page count badge for multi-page scenarios */}
        {effectiveKind === 'scenario' && item.page_count > 0 && (
          <span className="pointer-events-none absolute right-2.5 bottom-2 rounded-md border border-border/80 bg-surface/94 px-1.5 py-0.5 font-mono text-[10px] font-medium text-ink-secondary shadow-xs backdrop-blur-xs tnum">
            {scenarioPick.skippedStub
              ? t('kits.card.pageCountWithRouter', { count: item.page_count })
              : t('kits.card.pageCountPill', { count: item.page_count })}
          </span>
        )}
      </div>

      {/* Structured info footer */}
      <div className="flex flex-1 flex-col justify-between gap-3 border-t border-border/80 px-4 py-3.5">
        <div>
          <div className="flex items-start justify-between gap-2">
            <button
              type="button"
              onClick={() => onPreview(item)}
              className="min-w-0 flex-1 truncate text-left text-sm font-semibold text-ink transition-colors group-hover:text-brand-ink"
              title={item.name}
            >
              {item.name}
            </button>
            <div className="-mt-0.5 -mr-1 shrink-0" onClick={e => e.stopPropagation()}>
              <ActionMenu items={menuItems} />
            </div>
          </div>
          <p className="mt-1 line-clamp-2 min-h-[2.25rem] text-xs leading-relaxed text-ink-secondary" title={item.description || undefined}>
            {item.description || '—'}
          </p>
        </div>

        <div className="flex items-center justify-between gap-2 border-t border-border/60 pt-2.5">
          <span className="min-w-0 truncate text-[11px] font-medium text-ink-muted">
            {metaParts.join(' · ')}
          </span>
          <Button
            size="xs"
            variant="secondary"
            className="shrink-0 transition-colors group-hover:border-brand group-hover:bg-brand group-hover:text-on-brand"
            onClick={() => onPreview(item)}
          >
            <Eye className="size-3" />{t('kits.card.previewUse')}
          </Button>
        </div>
      </div>
    </article>
  );
});
