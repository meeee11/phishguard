import { memo, useCallback, useEffect, useMemo, useRef } from 'react';
import { Copy, Eye, EyeOff, FileJson, Link2, PackagePlus, Paperclip, Pencil, QrCode, Tag, Trash2 } from 'lucide-react';
import type { EmailTemplate } from '@/api/generated';
import { ActionMenu, Badge, Button, Checkbox, Switch } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatShortDate } from '@/lib/format';
import { ScaledPreviewCanvas } from './ScaledPreviewCanvas';
import { extractTemplateFeatures, renderTemplatePreviewHtml, substituteTemplatePreviewText, useSampleQrDataUrl } from './templatePreviewUtils';

interface TemplateGalleryCardProps {
  tpl: EmailTemplate;
  selected: boolean;
  hideSubjects: boolean;
  statusText: string;
  toggling: boolean;
  onToggleSelect: (id: string, checked: boolean) => void;
  onToggleStatus: (tpl: EmailTemplate) => void;
  onPreview: (tpl: EmailTemplate) => void;
  onEdit: (tpl: EmailTemplate) => void;
  onClone: (id: string) => void;
  onSaveKit: (tpl: EmailTemplate) => void;
  onExportJson: (tpl: EmailTemplate) => void;
  onDelete: (tpl: EmailTemplate) => void;
}

const TemplateGalleryCard = memo(function TemplateGalleryCard({
  tpl,
  selected,
  hideSubjects,
  statusText,
  toggling,
  onToggleSelect,
  onToggleStatus,
  onPreview,
  onEdit,
  onClone,
  onSaveKit,
  onExportJson,
  onDelete,
}: TemplateGalleryCardProps) {
  const { t } = useT();
  const emptyLabel = t('templates.previewEmpty');
  const feats = useMemo(() => extractTemplateFeatures(tpl), [tpl]);
  const sampleQrDataUrl = useSampleQrDataUrl(feats.hasQr);

  const srcDoc = useMemo(
    () => renderTemplatePreviewHtml(tpl.html_body ?? '', true, tpl.text_body ?? '', emptyLabel, { sampleQrDataUrl, fallbackCampaign: tpl.name }),
    [tpl.html_body, tpl.text_body, tpl.name, emptyLabel, sampleQrDataUrl],
  );
  const subjectPreview = useMemo(
    () => (hideSubjects ? '' : substituteTemplatePreviewText(tpl.subject || '', true, tpl.name)),
    [hideSubjects, tpl.subject, tpl.name],
  );
  const statusTone = tpl.status === 'active' ? 'success' : tpl.status === 'archived' ? 'neutral' : 'warning';
  const usageCount = tpl.usage_count ?? 0;

  return (
    <article
      className={cn(
        'group flex flex-col justify-between overflow-hidden rounded-xl border bg-surface shadow-card transition-[border-color,box-shadow] duration-150 hover:border-brand/45 hover:shadow-card-hover',
        selected ? 'border-brand ring-1 ring-brand/30' : 'border-border-strong/75',
      )}
    >
      {/* Dedicated header strip above the preview canvas — zero occlusion of email subject */}
      <div className="flex items-center justify-between gap-2 border-b border-border/75 bg-surface px-3.5 py-2">
        <div className="flex min-w-0 items-center gap-2" onClick={e => e.stopPropagation()}>
          <Checkbox
            checked={selected}
            aria-label={t('templates.galleryCardSelect', { name: tpl.name })}
            onCheckedChange={checked => onToggleSelect(tpl.id, checked)}
          />
          <Badge size="sm" tone={statusTone} dot className="shrink-0">
            {statusText}
          </Badge>
          {usageCount > 0 && (
            <Badge size="sm" tone="brand" className="shrink-0 tnum">
              {t('templates.usageCount', { count: usageCount })}
            </Badge>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-1.5" onClick={e => e.stopPropagation()}>
          <Switch
            checked={tpl.status === 'active'}
            disabled={toggling}
            aria-label={`${tpl.name} · ${t('templates.col.status')}`}
            onCheckedChange={() => onToggleStatus(tpl)}
          />
          <ActionMenu
            items={[
              { label: t('common.preview'), icon: <Eye className="size-3.5" />, onSelect: () => onPreview(tpl) },
              { label: t('common.edit'), icon: <Pencil className="size-3.5" />, onSelect: () => onEdit(tpl) },
              { label: t('templates.clone'), icon: <Copy className="size-3.5" />, onSelect: () => onClone(tpl.id) },
              { label: t('kits.saveToHub'), icon: <PackagePlus className="size-3.5" />, onSelect: () => onSaveKit(tpl) },
              { label: t('templates.exportJson'), icon: <FileJson className="size-3.5" />, onSelect: () => onExportJson(tpl) },
              { label: t('common.delete'), icon: <Trash2 className="size-3.5" />, tone: 'danger', separatorBefore: true, onSelect: () => onDelete(tpl) },
            ]}
          />
        </div>
      </div>

      {/* Pure unobstructed 16:10 visual email preview stage */}
      <div
        role="button"
        tabIndex={0}
        onClick={() => onPreview(tpl)}
        onKeyDown={e => {
          if (e.target !== e.currentTarget) return;
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            onPreview(tpl);
          }
        }}
        className="relative cursor-pointer text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand focus-visible:ring-inset"
      >
        <ScaledPreviewCanvas
          srcDoc={srcDoc}
          variant="email"
          viewportWidth={560}
          chromeLabel={hideSubjects ? undefined : subjectPreview}
          title={`${tpl.name} · ${t('templates.previewFrameTitle')}`}
          emptyLabel={emptyLabel}
        />

        {/* Bottom hover quick actions bar */}
        <div
          onClick={e => e.stopPropagation()}
          className="pointer-events-none absolute inset-x-0 bottom-2 flex justify-center gap-1.5 opacity-0 transition-opacity duration-150 group-focus-within:opacity-100 group-hover:opacity-100"
        >
          <Button
            size="xs"
            variant="secondary"
            className="pointer-events-auto bg-surface/95 shadow-sm backdrop-blur-xs"
            onClick={() => onPreview(tpl)}
          >
            <Eye className="size-3" />{t('templates.expandPreview')}
          </Button>
          <Button
            size="xs"
            variant="primary"
            className="pointer-events-auto shadow-sm"
            onClick={() => onEdit(tpl)}
          >
            <Pencil className="size-3" />{t('common.edit')}
          </Button>
        </div>
      </div>

      {/* Structured info footer */}
      <div className="flex flex-1 flex-col justify-between gap-2.5 border-t border-border/80 px-4 py-3">
        <div className="space-y-1">
          <button
            type="button"
            onClick={() => onEdit(tpl)}
            className="block w-full truncate text-left text-sm font-semibold text-ink transition-colors group-hover:text-brand-ink"
            title={tpl.name}
          >
            {tpl.name}
          </button>
          {hideSubjects ? (
            <div className="flex items-center gap-1 text-xs text-ink-muted">
              <EyeOff className="size-3 shrink-0" aria-hidden />
              <span className="truncate">{t('templates.subjectHidden')}</span>
            </div>
          ) : (
            <div className="truncate text-xs text-ink-secondary" title={tpl.subject}>
              {tpl.subject || '—'}
            </div>
          )}
        </div>

        <div className="flex items-center justify-between gap-2 border-t border-border/60 pt-2">
          <div className="flex min-w-0 flex-wrap items-center gap-1">
            {feats.hasQr && (
              <Badge size="sm" tone="brand" className="gap-0.5"><QrCode className="size-2.5" aria-hidden />{t('templates.feat.qr')}</Badge>
            )}
            {feats.hasLink && (
              <Badge size="sm" tone="info" className="gap-0.5"><Link2 className="size-2.5" aria-hidden />{t('templates.feat.link')}</Badge>
            )}
            {feats.labelCount > 0 && (
              <Badge size="sm" tone="neutral" className="gap-0.5"><Tag className="size-2.5" aria-hidden />{t('templates.feat.multiLink', { count: feats.labelCount })}</Badge>
            )}
            {feats.attachCount > 0 && (
              <Badge size="sm" tone="warning" className="gap-0.5"><Paperclip className="size-2.5" aria-hidden />{t('templates.feat.attachments', { count: feats.attachCount })}</Badge>
            )}
          </div>
          <span className="shrink-0 font-mono text-[11px] whitespace-nowrap text-ink-muted tnum">
            {t('templates.updatedShort', { date: formatShortDate(tpl.updated_at) })}
          </span>
        </div>
      </div>
    </article>
  );
});

interface TemplateGalleryGridProps {
  items: EmailTemplate[];
  selectedIds: string[];
  hideSubjects: boolean;
  togglingId?: string;
  statusLabel: (raw?: string) => string;
  onSelectionChange: (next: string[]) => void;
  onToggleStatus: (tpl: EmailTemplate) => void;
  onPreview: (tpl: EmailTemplate) => void;
  onEdit: (tpl: EmailTemplate) => void;
  onClone: (id: string) => void;
  onSaveKit: (tpl: EmailTemplate) => void;
  onExportJson: (tpl: EmailTemplate) => void;
  onDelete: (tpl: EmailTemplate) => void;
}

export function TemplateGalleryGrid({
  items,
  selectedIds,
  hideSubjects,
  togglingId,
  statusLabel,
  onSelectionChange,
  onToggleStatus,
  onPreview,
  onEdit,
  onClone,
  onSaveKit,
  onExportJson,
  onDelete,
}: TemplateGalleryGridProps) {
  const selectedSet = useMemo(() => new Set(selectedIds), [selectedIds]);
  const selectedIdsRef = useRef(selectedIds);
  useEffect(() => { selectedIdsRef.current = selectedIds; }, [selectedIds]);
  const handleToggleSelect = useCallback((id: string, checked: boolean) => {
    const cur = selectedIdsRef.current;
    onSelectionChange(checked ? Array.from(new Set([...cur, id])) : cur.filter(x => x !== id));
  }, [onSelectionChange]);

  return (
    <div className="grid gap-4 p-4 @xl/page:grid-cols-2 @5xl/page:grid-cols-3">
      {items.map(tpl => (
        <TemplateGalleryCard
          key={tpl.id}
          tpl={tpl}
          selected={selectedSet.has(tpl.id)}
          hideSubjects={hideSubjects}
          statusText={statusLabel(tpl.status)}
          toggling={togglingId === tpl.id}
          onToggleSelect={handleToggleSelect}
          onToggleStatus={onToggleStatus}
          onPreview={onPreview}
          onEdit={onEdit}
          onClone={onClone}
          onSaveKit={onSaveKit}
          onExportJson={onExportJson}
          onDelete={onDelete}
        />
      ))}
    </div>
  );
}
