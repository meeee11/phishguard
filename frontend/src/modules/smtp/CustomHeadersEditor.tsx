import { Plus, Shield, X } from 'lucide-react';
import { Badge, Button, Input } from '@/design-system';
import { useT } from '@/i18n';
import { nextHeaderRowKey, type CustomHeaderRow } from './customHeaders';
import { IconBtn } from './smtpUi';

const MAX_CUSTOM_HEADERS = 16;
const PRESET_HEADER = 'X-PHISH-DRILL';

interface CustomHeadersEditorProps {
  rows: CustomHeaderRow[];
  onChange: (next: CustomHeaderRow[]) => void;
  error?: string;
  description?: string;
  disabled?: boolean;
}

export function CustomHeadersEditor({ rows, onChange, error, description, disabled = false }: CustomHeadersEditorProps) {
  const { t } = useT();
  const hasPreset = rows.some(r => r.name.trim().toLowerCase() === PRESET_HEADER.toLowerCase());
  const canAdd = !disabled && rows.length < MAX_CUSTOM_HEADERS;
  const filledCount = rows.filter(r => r.name.trim() || r.value.trim()).length;
  const addRow = (name = '') => { if (canAdd) onChange([...rows, { _key: nextHeaderRowKey(), name, value: '' }]); };

  return (
    <div className="space-y-3 rounded-lg border border-border bg-surface-muted/30 p-3.5">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 space-y-0.5">
          <div className="flex items-center gap-1.5">
            <Shield className="h-3.5 w-3.5 shrink-0 text-brand" />
            <span className="text-xs font-semibold text-ink">{t('headers.title')}</span>
            <Badge size="sm" tone="neutral">{t('headers.count', { count: filledCount, max: MAX_CUSTOM_HEADERS })}</Badge>
          </div>
          <p className="text-[11px] leading-relaxed text-ink-muted">{description ?? t('headers.hint')}</p>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          {!hasPreset && (
            <Button type="button" size="xs" variant="soft" disabled={!canAdd} onClick={() => addRow(PRESET_HEADER)}>
              {t('headers.addPreset')}
            </Button>
          )}
          <Button type="button" size="xs" variant="secondary" disabled={!canAdd} onClick={() => addRow()}>
            <Plus className="h-3 w-3" />{t('headers.add')}
          </Button>
        </div>
      </div>

      {rows.length === 0 ? (
        <div className="rounded-md border border-dashed border-border bg-surface/60 px-3 py-2.5 text-xs text-ink-muted">{t('headers.empty')}</div>
      ) : (
        <div className="space-y-2">
          {rows.map(row => (
            <div key={row._key} className="grid grid-cols-[minmax(0,2fr)_minmax(0,3fr)_auto] items-center gap-2">
              {(['name', 'value'] as const).map(f => {
                const ph = t(f === 'name' ? 'headers.namePlaceholder' : 'headers.valuePlaceholder');
                return (
                  <Input
                    key={f} value={row[f]} disabled={disabled} hasError={Boolean(error)} aria-label={ph} placeholder={ph}
                    className="h-8 font-mono text-xs"
                    onChange={e => onChange(rows.map(r => (r._key === row._key ? { ...r, [f]: e.target.value } : r)))}
                  />
                );
              })}
              <IconBtn label={t('headers.removeRow')} disabled={disabled} onClick={() => onChange(rows.filter(r => r._key !== row._key))} icon={<X className="h-3.5 w-3.5 text-ink-muted" />} />
            </div>
          ))}
        </div>
      )}

      {error ? <p className="text-xs text-danger-ink" role="alert">{error}</p> : rows.length > 0 && <p className="text-[11px] text-ink-muted">{t('headers.hint')}</p>}
    </div>
  );
}
