import type { ReactNode } from 'react';
import { Plus } from 'lucide-react';
import { Badge, Button, Modal, Skeleton } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { INJECT_POINTS, REQUIRED_PLACEHOLDERS } from './exetoolsUtils';

export function DirtyBadge({ dirty }: { dirty: boolean }) {
  const { t } = useT();
  return <Badge size="sm" tone={dirty ? 'warning' : 'neutral'} dot={dirty}>{dirty ? t('exetools.dirtyStateDirty') : t('exetools.dirtyStateSaved')}</Badge>;
}

export interface SelectorItem {
  id: string; label: string; active: boolean; title?: string; trailing?: ReactNode; onSelect: () => void;
}

export function SelectorRibbon({
  loading, errorText, skeletonWidths, draftLabel, icon, items, createLabel, createAriaLabel,
  createDisabled, onCreate, right, className = 'px-3.5',
}: {
  loading: boolean; errorText?: string; skeletonWidths: string[]; draftLabel?: string;
  icon: (active: boolean) => ReactNode; items: SelectorItem[]; createLabel: string;
  createAriaLabel?: string; createDisabled?: boolean; onCreate: () => void; right?: ReactNode; className?: string;
}) {
  return (
    <div className={`flex flex-wrap items-center gap-2 border-b border-border bg-surface-muted/35 py-2 ${className}`}>
      <div className="flex min-w-0 flex-1 items-center gap-1.5 overflow-x-auto overscroll-x-contain py-0.5">
        {loading ? (
          <div className="flex items-center gap-2">{skeletonWidths.map((w, i) => <Skeleton key={i} className={`h-7 ${w} rounded-lg`} />)}</div>
        ) : errorText ? (
          <span className="text-xs text-danger-ink">{errorText}</span>
        ) : (
          <>
            {draftLabel && (
              <div className="inline-flex shrink-0 items-center gap-1.5 rounded-lg border border-brand/45 bg-brand-soft px-2.5 py-1 text-xs font-medium text-brand-ink shadow-xs">
                {icon(true)}<span className="max-w-[160px] truncate">{draftLabel}</span>
              </div>
            )}
            {items.map(item => (
              <button
                key={item.id} type="button" aria-pressed={item.active} title={item.title} onClick={item.onSelect}
                className={`inline-flex shrink-0 items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs transition-[border-color,background-color,color,box-shadow] ${
                  item.active
                    ? 'border-brand/40 bg-surface font-semibold text-brand-ink shadow-xs ring-1 ring-brand/15'
                    : 'border-transparent text-ink-secondary hover:border-border hover:bg-surface/80 hover:text-ink'
                }`}
              >
                {icon(item.active)}<span className="max-w-[180px] truncate">{item.label}</span>{item.trailing}
              </button>
            ))}
            <Button variant="ghost" size="xs" aria-label={createAriaLabel} disabled={createDisabled} onClick={onCreate} className="shrink-0 border border-dashed border-border hover:border-brand/50">
              <Plus className="h-3.5 w-3.5" />{createLabel}
            </Button>
          </>
        )}
      </div>
      {right}
    </div>
  );
}

export function CppReferenceModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useT();
  const renderTable = (rows: ReadonlyArray<readonly [string, TranslationKey]>) => (
    <div className="overflow-hidden rounded-lg border border-border">
      <table className="w-full text-xs">
        <thead className="bg-surface-muted text-ink-muted">
          <tr>
            <th className="px-3 py-2 text-left font-medium">{t('exetools.guide.colPlaceholder')}</th>
            <th className="px-3 py-2 text-left font-medium">{t('exetools.guide.colUsage')}</th>
          </tr>
        </thead>
        <tbody>
          {rows.map(([token, key]) => (
            <tr key={token} className="border-t border-border">
              <td className="px-3 py-2 font-mono text-ink">{token}</td>
              <td className="px-3 py-2 text-ink-secondary">{t(key)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
  return (
    <Modal open={open} onOpenChange={next => (next ? undefined : onClose())} title={t('exetools.guide.title')} size="lg">
      <div className="space-y-5 text-sm">
        <p className="text-ink-secondary">{t('exetools.guide.lead')}</p>
        <section>
          <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-ink-muted">{t('exetools.guide.h1')}</h3>
          {renderTable(REQUIRED_PLACEHOLDERS)}
          <p className="mt-2 text-xs text-ink-muted">{t('exetools.guide.note')}</p>
        </section>
        <section>
          <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-ink-muted">{t('exetools.guide.h2')}</h3>
          {renderTable(INJECT_POINTS)}
        </section>
        <section>
          <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-ink-muted">{t('exetools.guide.h3')}</h3>
          <p className="text-xs leading-relaxed text-ink-secondary">{t('exetools.guide.protocol')}</p>
          <div className="mt-2 flex flex-wrap items-center gap-1.5">
            {REQUIRED_PLACEHOLDERS.map(([token]) => <Badge key={token} size="sm" tone="brand">{token}</Badge>)}
          </div>
        </section>
      </div>
    </Modal>
  );
}
