import { memo, useMemo } from 'react';
import { Copy, Eye, EyeOff, FileJson, PackagePlus, Paperclip, Pencil, Trash2 } from 'lucide-react';
import type { EmailTemplate } from '@/api/generated';
import { ActionMenu, Badge, Button, Checkbox, Switch } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatDateTime } from '@/lib/format';
import { ScaledPreviewCanvas } from './ScaledPreviewCanvas';
import { renderTemplatePreviewHtml, substituteTemplatePreviewText } from './templatePreviewUtils';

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

function shortDate(ts?: number | string | null): string {
  const full = formatDateTime(ts);
  if (full.length >= 10 && (full[4] === '/' || full[4] === '-') && (full[7] === '/' || full[7] === '-')) {
    return `${full.slice(5, 7)}.${full.slice(8, 10)}`;
  }
  return full;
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
  const srcDoc = useMemo(
    () => renderTemplatePreviewHtml(tpl.html_body ?? '', true, tpl.text_body ?? '', emptyLabel, { fallbackCampaign: tpl.name }),
    [tpl.html_body, tpl.text_body, tpl.name, emptyLabel],
  );
  const subjectPreview = useMemo(
    () => (hideSubjects ? '' : substituteTemplatePreviewText(tpl.subject || '', true, tpl.name)),
    [hideSubjects, tpl.subject, tpl.name],
  );
  const statusTone = tpl.status === 'active' ? 'success' : tpl.status === 'archived' ? 'neutral' : 'warning';
  const attachCount = (tpl.attachment_ids ?? []).length;

  return (
    <article
      className={cn(
        'group flex flex-col overflow-hidden rounded-xl border bg-surface shadow-card transition-[border-color,box-shadow] duration-150 hover:border-border-strong hover:shadow-card-hover',
        selected ? 'border-brand ring-1 ring-brand/30' : 'border-border',
      )}
    >
      {/* Top 16:10 visual email preview stage */}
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
          chromeLabel={hideSubjects ? undefined : subjectPreview}
          title={`${tpl.name} · ${t('templates.previewFrameTitle')}`}
          emptyLabel={emptyLabel}
        />

        {/* Top-left subtle status pill */}
        <div className="pointer-events-none absolute top-2.5 left-2.5 flex items-center gap-1.5">
          <Badge size="sm" tone={statusTone} dot className="bg-surface/90 shadow-xs backdrop-blur-xs">
            {statusText}
          </Badge>
        </div>

        {/* Top-right selection checkbox (visible on hover or when checked) */}
        <div
          onClick={e => e.stopPropagation()}
          className={cn(
            'absolute top-2.5 right-2.5 rounded-md bg-surface/90 p-1 shadow-xs backdrop-blur-xs transition-opacity duration-150',
            selected ? 'opacity-100' : 'opacity-0 focus-within:opacity-100 group-hover:opacity-100',
          )}
        >
          <Checkbox
            checked={selected}
            aria-label={t('templates.galleryCardSelect', { name: tpl.name })}
            onCheckedChange={checked => onToggleSelect(tpl.id, checked)}
          />
        </div>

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

      {/* Bottom clean 2-line footer */}
      <div className="flex flex-col gap-1.5 border-t border-border/80 px-4 py-3">
        <div className="flex items-center justify-between gap-2">
          <button
            type="button"
            onClick={() => onEdit(tpl)}
            className="min-w-0 flex-1 truncate text-left text-sm font-semibold text-ink transition-colors hover:text-brand-ink"
            title={tpl.name}
          >
            {tpl.name}
          </button>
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

        <div className="flex items-center justify-between gap-2 text-xs text-ink-muted">
          {hideSubjects ? (
            <span className="inline-flex min-w-0 items-center gap-1 truncate">
              <EyeOff className="size-3 shrink-0" aria-hidden />
              <span className="truncate">{t('templates.subjectHidden')}</span>
            </span>
          ) : (
            <span className="min-w-0 truncate text-ink-secondary" title={tpl.subject}>
              {tpl.subject || '—'}
            </span>
          )}
          <span className="inline-flex shrink-0 items-center gap-2 font-mono text-[11px] whitespace-nowrap tnum">
            {attachCount > 0 && (
              <span className="inline-flex items-center gap-0.5 text-ink-secondary">
                <Paperclip className="size-3" aria-hidden />{attachCount}
              </span>
            )}
            <span>{t('templates.updatedShort', { date: shortDate(tpl.updated_at) })}</span>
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
  const handleToggleSelect = (id: string, checked: boolean) => {
    onSelectionChange(checked ? Array.from(new Set([...selectedIds, id])) : selectedIds.filter(x => x !== id));
  };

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
