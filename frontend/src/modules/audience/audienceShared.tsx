import type { ReactNode } from 'react';
import type { ColumnDef, SortingState } from '@tanstack/react-table';
import { Download } from 'lucide-react';
import { Alert, Badge, Button, Checkbox, DataSurface, DataTable, Modal, ModalClose, Pagination, SelectionBar } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import type { PurgeTarget, TableState } from './audienceUtils';

export function IconBtn({
  label, onClick, disabled, size = 'iconSm', variant = 'ghost', children,
}: { label: string; onClick: () => void; disabled?: boolean; size?: 'iconSm' | 'icon'; variant?: 'ghost' | 'dangerOutline'; children: ReactNode }) {
  return <Button size={size} variant={variant} disabled={disabled} onClick={onClick} title={label} aria-label={label}>{children}</Button>;
}

export function ModalFooter({
  onCancel, cancelLabel, confirmLabel, confirmVariant = 'primary',
  confirmDisabled, confirmLoading, confirmIcon, onConfirm, left,
}: {
  onCancel?: () => void; cancelLabel?: string; confirmLabel?: string;
  confirmVariant?: 'primary' | 'danger'; confirmDisabled?: boolean;
  confirmLoading?: boolean; confirmIcon?: ReactNode; onConfirm?: () => void; left?: ReactNode;
}) {
  const { t } = useT();
  const cancelText = cancelLabel ?? t('common.cancel');
  const cancelBtn = onCancel
    ? <Button variant="secondary" size="sm" onClick={onCancel}>{cancelText}</Button>
    : <ModalClose asChild><Button variant="secondary" size="sm">{cancelText}</Button></ModalClose>;
  const right = (
    <>
      {cancelBtn}
      {onConfirm && (
        <Button variant={confirmVariant} size="sm" disabled={confirmDisabled} loading={confirmLoading} onClick={onConfirm}>
          {confirmIcon}{confirmLabel ?? t('common.confirm')}
        </Button>
      )}
    </>
  );
  return left ? <div className="flex w-full items-center justify-between gap-2">{left}<div className="flex items-center gap-2">{right}</div></div> : right;
}

export function OrgPurgeDeleteModal({
  target, onClose, checked, onCheckedChange, purging, onConfirm,
}: { target: PurgeTarget | null; onClose: () => void; checked: boolean; onCheckedChange: (v: boolean) => void; purging: boolean; onConfirm: () => void }) {
  const { t } = useT();
  return (
    <Modal
      open={target !== null} onOpenChange={open => { if (!open) onClose(); }} title={t('audience.org.purgeDeleteTitle')}
      footer={<ModalFooter onCancel={onClose} confirmVariant="danger" confirmLabel={t('audience.org.purgeDeleteConfirmBtn')} confirmDisabled={!checked} confirmLoading={purging} onConfirm={onConfirm} />}
    >
      {target && (
        <div className="space-y-4">
          <Alert tone="warning" title={t('audience.org.purgeHistoryAlertTitle')}>
            {t('audience.org.deleteImpactFull', { name: target.unit.name, ended: target.impact.ended_memberships, rosters: target.impact.rosters_scoped, campaigns: target.impact.campaigns_scoped })}
          </Alert>
          <Checkbox checked={checked} onCheckedChange={onCheckedChange} label={t('audience.org.purgeConfirmCheckbox')} />
        </div>
      )}
    </Modal>
  );
}

export function UnitKindBadge({ kind }: { kind: string }) {
  const { t } = useT();
  const isCompany = kind === 'company';
  return <Badge size="sm" tone={isCompany ? 'brand' : 'neutral'}>{isCompany ? t('audience.org.company') : t('audience.org.department')}</Badge>;
}

export function ActiveBadge({ active, activeLabel, inactiveLabel }: { active: boolean; activeLabel?: string; inactiveLabel?: string }) {
  const { t } = useT();
  return <Badge size="sm" tone={active ? 'success' : 'neutral'} dot>{active ? (activeLabel ?? t('audience.people.statusActive')) : (inactiveLabel ?? t('audience.people.statusInactive'))}</Badge>;
}

export function PersonIdentity({
  name, email = '', badge, compact, children,
}: { name?: string; email?: string; badge?: ReactNode; compact?: boolean; children?: ReactNode }) {
  return (
    <div className="min-w-0">
      <div className="flex items-center gap-1.5">
        <span className={cn('truncate font-medium text-ink', compact && 'text-xs')}>{name || email}</span>
        {badge}
      </div>
      {name && <div className={cn('truncate font-mono text-ink-muted', compact ? 'text-[11px]' : 'text-xs')}>{email}</div>}
      {children}
    </div>
  );
}

export function SelectionCsvBar({
  count, onClear, onExport, beforeExport, afterExport,
}: { count: number; onClear: () => void; onExport: () => void; beforeExport?: ReactNode; afterExport?: ReactNode }) {
  const { t } = useT();
  return (
    <SelectionBar count={count} onClear={onClear}>
      {beforeExport}
      <Button size="xs" variant="secondary" onClick={onExport}><Download className="h-3 w-3" />{t('common.exportSelectedCsv')}</Button>
      {afterExport}
    </SelectionBar>
  );
}

interface PagedQueryLike<T> {
  data?: { data: T[]; total: number };
  isLoading: boolean;
  isFetching?: boolean;
  error: unknown;
  refetch: () => Promise<unknown>;
}

export function AudienceTableSurface<T>({
  tbl, query, emptyData, toolbar, selectionBar, className, tableWrapClassName, hideFooter, showFetching = true,
  selectedIds, onSelectionChange, rowKey, emptyState, columns, onRowClick, onRowMouseEnter,
  manualSorting, sorting, onSortingChange, skeletonRows,
}: {
  tbl: TableState; query: PagedQueryLike<T>; emptyData?: T[]; toolbar?: ReactNode; selectionBar?: ReactNode;
  className?: string; tableWrapClassName?: string; hideFooter?: boolean; showFetching?: boolean;
  selectedIds?: string[]; onSelectionChange?: (ids: string[]) => void; rowKey: (row: T) => string;
  emptyState: ReactNode; columns: ColumnDef<T, unknown>[]; onRowClick?: (row: T) => void;
  onRowMouseEnter?: (row: T) => void; manualSorting?: boolean; sorting?: SortingState;
  onSortingChange?: (next: SortingState) => void; skeletonRows?: number;
}) {
  const table = (
    <DataTable
      selectable selectedIds={selectedIds ?? tbl.selectedIds} onSelectionChange={onSelectionChange ?? tbl.setSelectedIds}
      data={query.data?.data ?? emptyData ?? []} rowKey={rowKey} loading={query.isLoading}
      fetching={showFetching ? query.isFetching : undefined} error={query.error} onRetry={() => void query.refetch()}
      emptyState={emptyState} columns={columns} onRowClick={onRowClick} onRowMouseEnter={onRowMouseEnter}
      manualSorting={manualSorting} sorting={sorting} onSortingChange={onSortingChange} skeletonRows={skeletonRows}
    />
  );
  return (
    <DataSurface
      className={className} toolbar={toolbar}
      footer={hideFooter ? undefined : <Pagination page={tbl.page} pageSize={tbl.pageSize} total={query.data?.total ?? 0} onPageChange={tbl.setPage} onPageSizeChange={tbl.setPageSize} />}
    >
      {selectionBar}
      {tableWrapClassName ? <div className={tableWrapClassName}>{table}</div> : table}
    </DataSurface>
  );
}
