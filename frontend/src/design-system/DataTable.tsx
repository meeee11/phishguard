import { memo, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import {
  flexRender, getCoreRowModel, getSortedRowModel, useReactTable,
  type ColumnDef, type Renderable, type Row, type RowData, type SortingState,
} from '@tanstack/react-table';
import { ArrowDown, ArrowUp, ArrowUpDown, ChevronLeft, ChevronRight } from 'lucide-react';
import { getErrorMessage } from '@/api/client';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { PAGE_SIZE_OPTIONS } from '@/lib/usePageSize';
import { useVirtualWindow } from '@/lib/useVirtualWindow';
import { Button } from './Button';
import { Checkbox } from './Checkbox';
import { Alert, EmptyState, Skeleton } from './Feedback';
import { Select } from './Select';

declare module '@tanstack/react-table' {
  // eslint-disable-next-line @typescript-eslint/no-unused-vars
  interface ColumnMeta<TData extends RowData, TValue> {
    align?: 'left' | 'right' | 'center';
    className?: string;
  }
}

function renderColumnTemplate<TProps extends object>(template: Renderable<TProps> | undefined, props: TProps): ReactNode {
  if (!template) return null;
  if (typeof template === 'function') {
    const proto = (template as { prototype?: { isReactComponent?: unknown } }).prototype;
    return proto?.isReactComponent ? flexRender(template, props) : (template as (ctx: TProps) => ReactNode)(props);
  }
  return flexRender(template, props);
}

const colAlign = (id: string, metaAlign?: 'left' | 'right' | 'center') =>
  metaAlign ?? (id === 'actions' || id === 'inspect' ? 'right' : 'left');

interface DataTableRowProps<T> {
  row: Row<T>;
  rowId: string;
  rowIndex?: number;
  columns: ColumnDef<T, unknown>[];
  selectable: boolean;
  isSelected: boolean;
  onRowClick?: (row: T) => void;
  onRowMouseEnter?: (row: T) => void;
  onToggleOne: (id: string, checked: boolean, shiftKey: boolean) => void;
  selectRowLabel: string;
}

function DataTableRowInner<T>({
  row, rowId, rowIndex, selectable, isSelected, onRowClick, onRowMouseEnter, onToggleOne, selectRowLabel,
}: DataTableRowProps<T>) {
  const shiftHeldRef = useRef(false);
  return (
    <tr
      data-row-id={rowId}
      aria-rowindex={rowIndex}
      tabIndex={onRowClick ? 0 : undefined}
      onClick={onRowClick ? e => {
        if (e.target instanceof Element && e.target.closest('button, a, input, select, textarea, [role="button"], [role="menuitem"], [data-row-action]')) return;
        onRowClick(row.original);
      } : undefined}
      onMouseEnter={onRowMouseEnter ? () => onRowMouseEnter(row.original) : undefined}
      onKeyDown={onRowClick ? e => {
        if (e.target !== e.currentTarget) return;
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          onRowClick(row.original);
        } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
          const sibling = e.key === 'ArrowDown' ? e.currentTarget.nextElementSibling : e.currentTarget.previousElementSibling;
          if (sibling instanceof HTMLElement && sibling.hasAttribute('data-row-id')) {
            e.preventDefault();
            sibling.focus();
          }
        }
      } : undefined}
      className={cn(
        'transition-colors hover:bg-surface-hover/55',
        onRowClick && 'cursor-pointer focus-visible:bg-surface-hover/65 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-brand/50',
        isSelected && 'bg-brand-soft/45 hover:bg-brand-soft/65',
      )}
    >
      {selectable && (
        <td
          className="w-10 px-4 py-3"
          onMouseDown={e => { shiftHeldRef.current = e.shiftKey; }}
          onClick={e => { shiftHeldRef.current = e.shiftKey; e.stopPropagation(); }}
        >
          <Checkbox
            checked={isSelected}
            onCheckedChange={checked => {
              const withShift = shiftHeldRef.current;
              shiftHeldRef.current = false;
              onToggleOne(rowId, checked, withShift);
            }}
            aria-label={selectRowLabel}
          />
        </td>
      )}
      {row.getVisibleCells().map(cell => {
        const meta = cell.column.columnDef.meta;
        const align = colAlign(cell.column.id, meta?.align);
        return (
          <td key={cell.id} className={cn('px-4 py-3 align-middle text-ink', align === 'right' && 'text-right', align === 'center' && 'text-center', meta?.className)}>
            {renderColumnTemplate(cell.column.columnDef.cell, cell.getContext())}
          </td>
        );
      })}
    </tr>
  );
}

const DataTableRow = memo(DataTableRowInner) as typeof DataTableRowInner;
const EMPTY_SET: ReadonlySet<string> = new Set();

export interface DataTableProps<T> {
  ariaLabel?: string;
  columns: ColumnDef<T, unknown>[];
  data: T[];
  rowKey: (row: T) => string;
  loading?: boolean;
  fetching?: boolean;
  error?: unknown;
  errorFallback?: ReactNode;
  onRetry?: () => void;
  skeletonRows?: number;
  emptyState?: ReactNode;
  onRowClick?: (row: T) => void;
  onRowMouseEnter?: (row: T) => void;
  selectable?: boolean;
  selectedIds?: string[];
  onSelectionChange?: (ids: string[]) => void;
  manualSorting?: boolean;
  sortable?: boolean;
  sorting?: SortingState;
  onSortingChange?: (next: SortingState) => void;
  virtualizeThreshold?: number;
  estimateRowHeight?: number;
  className?: string;
}

export function DataTable<T>({
  columns, data, rowKey, loading = false, fetching = false, error, errorFallback, onRetry, skeletonRows = 6,
  emptyState, onRowClick, onRowMouseEnter, selectable = false, selectedIds, onSelectionChange,
  manualSorting = false, sortable, sorting: controlledSorting, onSortingChange: onControlledSortingChange,
  virtualizeThreshold = 40, estimateRowHeight = 49, className, ariaLabel,
}: DataTableProps<T>) {
  const { t } = useT();
  const [internalSorting, setInternalSorting] = useState<SortingState>([]);
  const sorting = controlledSorting ?? internalSorting;
  const sortingEnabled = sortable ?? manualSorting;

  const selectedSet = useMemo(() => (selectedIds?.length ? new Set(selectedIds) : EMPTY_SET), [selectedIds]);
  const selectedSetRef = useRef(selectedSet);
  const onSelectionChangeRef = useRef(onSelectionChange);
  const rowKeyRef = useRef(rowKey);
  const onRowClickRef = useRef(onRowClick);
  const onRowMouseEnterRef = useRef(onRowMouseEnter);
  useEffect(() => {
    selectedSetRef.current = selectedSet;
    onSelectionChangeRef.current = onSelectionChange;
    rowKeyRef.current = rowKey;
    onRowClickRef.current = onRowClick;
    onRowMouseEnterRef.current = onRowMouseEnter;
  }, [selectedSet, onSelectionChange, rowKey, onRowClick, onRowMouseEnter]);

  const hasRowClick = Boolean(onRowClick);
  const hasRowMouseEnter = Boolean(onRowMouseEnter);
  const stableRowClick = useCallback((row: T) => { onRowClickRef.current?.(row); }, []);
  const stableRowMouseEnter = useCallback((row: T) => { onRowMouseEnterRef.current?.(row); }, []);
  const stableGetRowId = useCallback((row: T) => rowKeyRef.current(row), []);

  const selectedOnPage = useMemo(() => {
    if (!selectable || selectedSet.size === 0) return 0;
    let count = 0;
    for (let i = 0; i < data.length; i++) if (selectedSet.has(rowKeyRef.current(data[i]!))) count++;
    return count;
  }, [selectable, data, selectedSet]);

  const allSelected = selectable && data.length > 0 && selectedOnPage === data.length;
  const someSelected = selectable && selectedOnPage > 0 && selectedOnPage < data.length;

  const toggleAll = useCallback((checked: boolean) => {
    const cb = onSelectionChangeRef.current;
    if (!cb) return;
    const next = new Set(selectedSetRef.current);
    for (let i = 0; i < data.length; i++) {
      const key = rowKeyRef.current(data[i]!);
      if (checked) next.add(key); else next.delete(key);
    }
    cb(Array.from(next));
  }, [data]);

  const lastClickedRowIdRef = useRef<string | null>(null);
  const orderedRowIdsRef = useRef<string[]>([]);

  const toggleOne = useCallback((id: string, checked: boolean, shiftKey: boolean) => {
    const cb = onSelectionChangeRef.current;
    if (!cb) return;
    const next = new Set(selectedSetRef.current);
    const ordered = orderedRowIdsRef.current;
    const anchor = lastClickedRowIdRef.current;
    if (shiftKey && anchor && anchor !== id) {
      const start = ordered.indexOf(anchor), end = ordered.indexOf(id);
      if (start !== -1 && end !== -1) {
        for (let i = Math.min(start, end); i <= Math.max(start, end); i++) {
          if (checked) next.add(ordered[i]!); else next.delete(ordered[i]!);
        }
        lastClickedRowIdRef.current = id;
        cb(Array.from(next));
        return;
      }
    }
    if (checked) next.add(id); else next.delete(id);
    lastClickedRowIdRef.current = id;
    cb(Array.from(next));
  }, []);

  // eslint-disable-next-line react-hooks/incompatible-library
  const table = useReactTable({
    data, columns, state: { sorting }, manualSorting, enableSorting: sortingEnabled,
    onSortingChange: updater => {
      const next = typeof updater === 'function' ? updater(sorting) : updater;
      if (onControlledSortingChange) onControlledSortingChange(next);
      else setInternalSorting(next);
    },
    getCoreRowModel: getCoreRowModel(),
    getSortedRowModel: manualSorting || !sortingEnabled ? undefined : getSortedRowModel(),
    getRowId: stableGetRowId,
  });

  const rows = table.getRowModel().rows;
  const orderedRowIds = useMemo(() => rows.map(r => r.id), [rows]);
  useEffect(() => { orderedRowIdsRef.current = orderedRowIds; }, [orderedRowIds]);
  const { containerRef, virtualized, startIndex, endIndex, topSpacerHeight, bottomSpacerHeight, onScroll } =
    useVirtualWindow<HTMLDivElement>({ itemCount: rows.length, estimateRowHeight, overscan: 8, threshold: virtualizeThreshold, fallbackViewportHeight: 600 });

  const [scrollEdges, setScrollEdges] = useState({ left: false, right: false, overflowX: false });
  const lastScrollLeftRef = useRef(0);
  const syncScrollEdges = useCallback((el: HTMLDivElement | null) => {
    if (!el) return;
    lastScrollLeftRef.current = el.scrollLeft;
    const maxScroll = el.scrollWidth - el.clientWidth;
    const nextOverflowX = maxScroll > 4;
    const nextLeft = el.scrollLeft > 4;
    const nextRight = nextOverflowX && el.scrollLeft < maxScroll - 4;
    setScrollEdges(prev => (
      prev.left === nextLeft && prev.right === nextRight && prev.overflowX === nextOverflowX
        ? prev
        : { left: nextLeft, right: nextRight, overflowX: nextOverflowX }
    ));
  }, []);

  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    syncScrollEdges(el);
    const ro = new ResizeObserver(() => syncScrollEdges(el));
    ro.observe(el);
    return () => ro.disconnect();
  }, [containerRef, syncScrollEdges, rows.length, columns.length]);

  const handleScroll = useCallback((e: React.UIEvent<HTMLDivElement>) => {
    if (virtualized) onScroll(e);
    if (e.currentTarget.scrollLeft !== lastScrollLeftRef.current) {
      syncScrollEdges(e.currentTarget);
    }
  }, [virtualized, onScroll, syncScrollEdges]);

  const errorBanner = error ? errorFallback ?? (
    <Alert tone="danger" title={t('common.loadFailed')} action={onRetry && <Button size="xs" variant="secondary" onClick={onRetry}>{t('common.retry')}</Button>}>
      {getErrorMessage(error)}
    </Alert>
  ) : null;

  if (loading && data.length === 0) {
    return (
      <div role="status" className="animate-delayed-reveal divide-y divide-border">
        <span className="sr-only">{t('common.loading')}</span>
        <div className="flex items-center gap-4 bg-surface-muted/50 px-4 py-2.5">
          <Skeleton className="h-3.5 w-24" /><Skeleton className="h-3.5 w-20" /><Skeleton className="ml-auto h-3.5 w-16" />
        </div>
        {Array.from({ length: skeletonRows }, (_, i) => (
          <div key={i} className="flex items-center gap-4 px-4 py-3.5">
            <Skeleton className="h-4 w-44" /><Skeleton className="h-4 w-20" /><Skeleton className="ml-auto h-4 w-28" />
          </div>
        ))}
      </div>
    );
  }
  if (errorBanner && data.length === 0) return <div className="p-4">{errorBanner}</div>;
  if (!loading && data.length === 0) return <>{emptyState ?? <EmptyState title={t('common.empty')} />}</>;

  const visibleRows = virtualized ? rows.slice(startIndex, endIndex) : rows;
  const totalColSpan = table.getVisibleLeafColumns().length + (selectable ? 1 : 0);
  const selectRowLabel = t('a11y.selectRow');
  const showRefetchBar = fetching && !loading && data.length > 0;

  return (
    <div aria-busy={showRefetchBar || undefined} className={cn('relative w-full', className)}>
      {showRefetchBar && (
        <div aria-hidden className="pointer-events-none absolute inset-x-0 top-0 z-20 h-0.5 overflow-hidden bg-brand/15">
          <div className="animate-indeterminate-bar h-full w-1/2 rounded-full bg-brand" />
        </div>
      )}
      {scrollEdges.left && (
        <div aria-hidden className="pointer-events-none absolute inset-y-0 left-0 z-10 w-5 bg-gradient-to-r from-surface via-surface/60 to-transparent" />
      )}
      {scrollEdges.right && (
        <div aria-hidden className="pointer-events-none absolute inset-y-0 right-0 z-10 w-6 bg-gradient-to-l from-surface via-surface/70 to-transparent" />
      )}
      <div
        ref={containerRef}
        onScroll={handleScroll}
        className={cn(
          'w-full',
          virtualized
            ? 'max-h-[72vh] overflow-x-auto overflow-y-auto overscroll-contain'
            : scrollEdges.overflowX
              ? 'overflow-x-auto overscroll-x-contain'
              : 'overflow-x-clip',
        )}
      >
      {errorBanner && <div className="border-b border-border px-4 py-2.5">{errorBanner}</div>}
      <table aria-label={ariaLabel} className="w-full border-collapse text-left text-sm" aria-rowcount={virtualized ? rows.length + 1 : undefined}>
        <thead className="sticky top-0 z-10 bg-surface shadow-[inset_0_-1px_0_0_var(--border)]">
          {table.getHeaderGroups().map(group => (
            <tr key={group.id} className="border-b border-border bg-surface-muted/65">
              {selectable && (
                <th className="w-10 px-4 py-2.5">
                  <Checkbox checked={someSelected ? 'indeterminate' : allSelected} onCheckedChange={toggleAll} aria-label={t('a11y.selectAll')} />
                </th>
              )}
              {group.headers.map(header => {
                const canSort = header.column.getCanSort();
                const dir = header.column.getIsSorted();
                const meta = header.column.columnDef.meta;
                const align = colAlign(header.column.id, meta?.align);
                const content = renderColumnTemplate(header.column.columnDef.header, header.getContext());
                return (
                  <th
                    key={header.id}
                    aria-sort={canSort ? (dir === 'asc' ? 'ascending' : dir === 'desc' ? 'descending' : 'none') : undefined}
                    className={cn('px-4 py-2.5 text-xs font-semibold tracking-[0.01em] whitespace-nowrap text-ink-muted', align === 'right' && 'text-right', align === 'center' && 'text-center', meta?.className)}
                  >
                    {header.isPlaceholder ? null : canSort ? (
                      <button
                        type="button"
                        onClick={header.column.getToggleSortingHandler()}
                        className={cn(
                          '-mx-1 inline-flex items-center gap-1 rounded px-1 py-0.5 transition-colors hover:bg-surface-hover/80 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand/40',
                          dir && 'text-ink',
                          align === 'right' && 'ml-auto',
                        )}
                      >
                        {content}
                        {dir === 'asc' ? <ArrowUp className="h-3 w-3 text-brand" /> : dir === 'desc' ? <ArrowDown className="h-3 w-3 text-brand" /> : <ArrowUpDown className="h-3 w-3 opacity-45" />}
                      </button>
                    ) : content}
                  </th>
                );
              })}
            </tr>
          ))}
        </thead>
        <tbody className={cn('divide-y divide-border transition-opacity duration-150', showRefetchBar && 'opacity-65')}>
          {virtualized && topSpacerHeight > 0 && (
            <tr aria-hidden="true" className="border-0"><td colSpan={totalColSpan} style={{ height: topSpacerHeight, padding: 0 }} /></tr>
          )}
          {visibleRows.map((row, idx) => (
            <DataTableRow
              key={row.id} row={row} rowId={row.id} rowIndex={virtualized ? startIndex + idx + 2 : undefined}
              columns={columns} selectable={selectable} isSelected={selectedSet.has(row.id)}
              onRowClick={hasRowClick ? stableRowClick : undefined}
              onRowMouseEnter={hasRowMouseEnter ? stableRowMouseEnter : undefined}
              onToggleOne={toggleOne} selectRowLabel={selectRowLabel}
            />
          ))}
          {virtualized && bottomSpacerHeight > 0 && (
            <tr aria-hidden="true" className="border-0"><td colSpan={totalColSpan} style={{ height: bottomSpacerHeight, padding: 0 }} /></tr>
          )}
        </tbody>
      </table>
      </div>
    </div>
  );
}

export interface PaginationProps {
  page: number; pageSize: number; total: number;
  onPageChange: (page: number) => void; onPageSizeChange?: (pageSize: number) => void;
  pageSizeOptions?: readonly number[];
}

export const Pagination = memo(function Pagination({
  page, pageSize, total, onPageChange, onPageSizeChange, pageSizeOptions = PAGE_SIZE_OPTIONS,
}: PaginationProps) {
  const { t } = useT();
  const safePageSize = Math.max(1, pageSize);
  const totalPages = Math.max(1, Math.ceil(total / safePageSize));
  const currentPage = Math.min(Math.max(1, page), totalPages);
  const from = total === 0 ? 0 : (currentPage - 1) * safePageSize + 1;
  const to = Math.min(total, currentPage * safePageSize);
  const normalizedOptions = useMemo(
    () => Array.from(new Set([...pageSizeOptions, safePageSize].filter(n => n > 0))).sort((a, b) => a - b),
    [pageSizeOptions, safePageSize],
  );
  const [jumpInput, setJumpInput] = useState(String(currentPage));
  useEffect(() => { setJumpInput(String(currentPage)); }, [currentPage]);
  useEffect(() => { if (total > 0 && page > totalPages) onPageChange(totalPages); }, [total, page, totalPages, onPageChange]);

  const submitJump = () => {
    const parsed = Number(jumpInput.trim());
    if (Number.isInteger(parsed) && parsed >= 1 && parsed <= totalPages) {
      if (parsed !== currentPage) onPageChange(parsed);
    } else setJumpInput(String(currentPage));
  };

  if (total === 0) return null;
  return (
    <div className="flex w-full flex-wrap items-center justify-between gap-2 text-xs text-ink-muted tnum">
      <span>{t('common.pageRange', { from, to, total })}</span>
      <div className="flex flex-wrap items-center gap-2">
        {onPageSizeChange && (
          <Select
            ariaLabel={t('common.pageSize')}
            value={String(safePageSize)}
            onValueChange={v => {
              const next = Number(v);
              if (Number.isInteger(next) && next > 0 && next !== safePageSize) {
                onPageSizeChange(next);
                if (page !== 1) onPageChange(1);
              }
            }}
            options={normalizedOptions.map(size => ({ value: String(size), label: t('common.perPage', { size }) }))}
            className="h-7 w-auto min-w-[92px] rounded-md px-2 text-xs"
          />
        )}
        <div className="flex items-center gap-1.5">
          <Button size="xs" variant="secondary" disabled={currentPage <= 1} onClick={() => onPageChange(currentPage - 1)}>
            <ChevronLeft className="h-3.5 w-3.5" />{t('common.prevPage')}
          </Button>
          <span className="px-2 font-medium text-ink">{currentPage} / {totalPages}</span>
          <Button size="xs" variant="secondary" disabled={currentPage >= totalPages} onClick={() => onPageChange(currentPage + 1)}>
            {t('common.nextPage')}<ChevronRight className="h-3.5 w-3.5" />
          </Button>
        </div>
        {totalPages > 1 && (
          <div className="flex items-center gap-1">
            <span>{t('common.jumpToPage')}</span>
            <input
              type="text" inputMode="numeric" aria-label={t('common.jumpToPage')}
              value={jumpInput} onChange={e => setJumpInput(e.target.value)} onBlur={submitJump}
              onKeyDown={e => {
                if (e.key === 'Enter') { e.preventDefault(); submitJump(); }
                else if (e.key === 'Escape') { e.preventDefault(); setJumpInput(String(currentPage)); e.currentTarget.blur(); }
              }}
              className="h-7 w-12 rounded-md border border-border-strong bg-surface px-1.5 text-center text-xs text-ink outline-none focus:border-brand focus:ring-2 focus:ring-brand/15"
            />
          </div>
        )}
      </div>
    </div>
  );
});

export interface SelectionBarProps { count: number; onClear: () => void; children: ReactNode; className?: string }

export const SelectionBar = memo(function SelectionBar({ count, onClear, children, className }: SelectionBarProps) {
  const { t } = useT();
  if (count <= 0) return null;
  return (
    <div className={cn('flex flex-wrap items-center justify-between gap-2 border-b border-brand-border/60 bg-brand-soft/45 px-4 py-2 text-xs', className)}>
      <div className="flex items-center gap-2">
        <span className="font-medium text-brand-ink tnum">{t('common.selectedCount', { count })}</span>
        <button type="button" onClick={onClear} className="text-ink-muted underline-offset-2 transition-colors hover:text-ink hover:underline">
          {t('common.clearSelection')}
        </button>
      </div>
      <div className="flex flex-wrap items-center gap-1.5">{children}</div>
    </div>
  );
});
