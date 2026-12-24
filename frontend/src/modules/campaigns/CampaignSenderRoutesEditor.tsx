import { useEffect, useMemo, useRef, useState } from 'react';
import * as Collapsible from '@radix-ui/react-collapsible';
import { ArrowRight, ChevronDown, GitBranch, Plus, X } from 'lucide-react';
import { Badge, Button, Combobox, IconButton, type ComboboxOption } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { nextRouteRowKey, type SenderRouteRow } from './campaignHelpers';

export function CampaignSenderRoutesEditor({
  rows,
  onChange,
  orgOptions,
  smtpOptions,
  defaultOpen,
  error,
  disabled,
  className,
}: {
  rows: SenderRouteRow[];
  onChange: (next: SenderRouteRow[]) => void;
  orgOptions: ComboboxOption[];
  smtpOptions: ComboboxOption[];
  defaultOpen?: boolean;
  error?: string;
  disabled?: boolean;
  className?: string;
}) {
  const { t } = useT();
  const [open, setOpen] = useState(() => defaultOpen ?? rows.length > 0);
  const autoOpenedRef = useRef(rows.length > 0);

  useEffect(() => {
    if (error) setOpen(true);
  }, [error]);

  useEffect(() => {
    if (!autoOpenedRef.current && rows.length > 0) {
      autoOpenedRef.current = true;
      setOpen(true);
    }
  }, [rows.length]);

  const usedOrgIds = useMemo(() => new Set(rows.map(r => r.org_unit_id).filter(Boolean)), [rows]);
  const validCount = useMemo(() => rows.filter(r => r.org_unit_id && r.smtp_account_id).length, [rows]);
  const canAdd = !disabled && orgOptions.length > 0 && smtpOptions.length > 0 && rows.length < orgOptions.length;

  const handleAdd = () => {
    const nextOrg = orgOptions.find(o => !usedOrgIds.has(o.value))?.value ?? '';
    const nextAcct = smtpOptions[0]?.value ?? '';
    if (!nextOrg || !nextAcct) return;
    setOpen(true);
    onChange([...rows, { _key: nextRouteRowKey(), org_unit_id: nextOrg, smtp_account_id: nextAcct }]);
  };

  const patchRow = (key: number, patch: Partial<SenderRouteRow>) =>
    onChange(rows.map(r => (r._key === key ? { ...r, ...patch } : r)));

  return (
    <Collapsible.Root
      open={open}
      onOpenChange={setOpen}
      className={cn('rounded-xl border border-border bg-surface-muted/25', error && 'border-danger-border', className)}
    >
      <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5">
        <Collapsible.Trigger asChild>
          <button
            type="button"
            className="flex min-w-0 flex-1 items-center gap-2 text-left text-xs font-semibold text-ink transition-colors hover:text-brand"
          >
            <GitBranch className="h-3.5 w-3.5 shrink-0 text-brand" />
            <span className="truncate">{t('campaign.senderRoutes.title')}</span>
            {validCount > 0 && (
              <Badge size="sm" tone="brand" className="shrink-0">
                {t('campaign.senderRoutes.countBadge', { count: validCount })}
              </Badge>
            )}
            <ChevronDown className={cn('ml-auto h-3.5 w-3.5 shrink-0 text-ink-muted transition-transform', open && 'rotate-180')} />
          </button>
        </Collapsible.Trigger>
        {open && !disabled && (
          <Button size="xs" variant="secondary" disabled={!canAdd} onClick={handleAdd}>
            <Plus className="h-3 w-3" />
            {t('campaign.senderRoutes.addRule')}
          </Button>
        )}
      </div>

      <Collapsible.Content className="space-y-2.5 border-t border-border/70 px-3.5 py-3">
        <p className="text-[11px] leading-relaxed text-ink-muted">{t('campaign.senderRoutes.strictHint')}</p>
        {error && (
          <p className="text-xs text-danger-ink" role="alert">
            {error}
          </p>
        )}

        {rows.length === 0 ? (
          <div className="flex flex-col items-center justify-center gap-2 rounded-lg border border-dashed border-border px-3 py-3.5 text-center text-xs text-ink-muted">
            <span>
              {orgOptions.length === 0 || smtpOptions.length === 0
                ? t('campaign.senderRoutes.noOrgOrSmtpHint')
                : t('campaign.senderRoutes.emptyHint')}
            </span>
            {!disabled && canAdd && (
              <Button size="xs" variant="secondary" onClick={handleAdd}>
                <Plus className="h-3 w-3" />
                {t('campaign.senderRoutes.addRule')}
              </Button>
            )}
          </div>
        ) : (
          <div className="space-y-2">
            <div className="hidden grid-cols-[minmax(0,1fr)_16px_minmax(0,1fr)_28px] items-center gap-2 px-0.5 text-[11px] font-medium text-ink-muted sm:grid">
              <span>{t('campaign.senderRoutes.colOrg')}</span>
              <span />
              <span>{t('campaign.senderRoutes.colAccount')}</span>
              <span />
            </div>
            {rows.map(row => (
              <div
                key={row._key}
                className="grid grid-cols-1 items-center gap-2 rounded-lg border border-border/70 bg-surface p-2 sm:grid-cols-[minmax(0,1fr)_16px_minmax(0,1fr)_28px] sm:border-0 sm:bg-transparent sm:p-0"
              >
                <Combobox
                  size="sm"
                  disabled={disabled}
                  value={row.org_unit_id}
                  searchPlaceholder={t('campaign.senderRoutes.searchOrg')}
                  onValueChange={org_unit_id => patchRow(row._key, { org_unit_id })}
                  options={orgOptions.filter(o => o.value === row.org_unit_id || !usedOrgIds.has(o.value))}
                />
                <ArrowRight className="hidden h-3.5 w-3.5 text-ink-muted sm:block" aria-hidden />
                <Combobox
                  size="sm"
                  disabled={disabled}
                  value={row.smtp_account_id}
                  searchPlaceholder={t('campaign.senderRoutes.searchAccount')}
                  onValueChange={smtp_account_id => patchRow(row._key, { smtp_account_id })}
                  options={smtpOptions}
                />
                <IconButton
                  size="icon"
                  disabled={disabled}
                  className="justify-self-end"
                  label={t('common.delete')}
                  onClick={() => onChange(rows.filter(r => r._key !== row._key))}
                >
                  <X className="h-3.5 w-3.5" />
                </IconButton>
              </div>
            ))}
          </div>
        )}
      </Collapsible.Content>
    </Collapsible.Root>
  );
}
