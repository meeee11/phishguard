import { useState } from 'react';
import { act, fireEvent, renderHook, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/renderWithProviders';
import { usePageSize } from '@/lib/usePageSize';
import { DataTable, Pagination, SelectionBar } from './DataTable';
import { Modal } from './ModalSheet';

describe('DataTable', () => {
  it('preserves cell DOM identity when parent re-renders with inline column definitions', async () => {
    const user = userEvent.setup();
    const rows = [{ id: 'r-1', name: 'Alpha Row' }];
    function Host() {
      const [tick, setTick] = useState(1);
      return (
        <div>
          <button type="button" onClick={() => setTick(n => n + 1)}>bump</button>
          <DataTable
            data={rows} rowKey={r => r.id}
            columns={[{ accessorKey: 'name', header: 'Name', cell: ({ row }) => <span data-testid="cell-name" data-tick={tick}>{row.original.name}</span> }]}
          />
        </div>
      );
    }
    renderWithProviders(<Host />);
    const before = screen.getByTestId('cell-name');
    expect(before).toHaveAttribute('data-tick', '1');
    await user.click(screen.getByRole('button', { name: 'bump' }));
    const after = screen.getByTestId('cell-name');
    expect(after).toBe(before);
    expect(after).toHaveAttribute('data-tick', '2');
  });

  it('supports Shift+Click range selection, fetching busy state, and row hover prefetch', () => {
    const rows = [1, 2, 3, 4].map(n => ({ id: `r-${n}`, name: `Row ${n}` }));
    const hovered: string[] = [];
    function Host() {
      const [selected, setSelected] = useState<string[]>([]);
      return (
        <div>
          <span data-testid="selected-list">{selected.join(',')}</span>
          <DataTable selectable fetching selectedIds={selected} onSelectionChange={setSelected} onRowMouseEnter={r => hovered.push(r.id)} data={rows} rowKey={r => r.id} columns={[{ accessorKey: 'name', header: 'Name' }]} />
        </div>
      );
    }
    const { container } = renderWithProviders(<Host />);
    expect(container.querySelector('[aria-busy="true"]')).toBeInTheDocument();
    const checkboxes = screen.getAllByRole('checkbox');
    fireEvent.click(checkboxes[1]!);
    expect(screen.getByTestId('selected-list')).toHaveTextContent('r-1');
    fireEvent.mouseDown(checkboxes[3]!.closest('td')!, { shiftKey: true });
    fireEvent.click(checkboxes[3]!, { shiftKey: true });
    expect(screen.getByTestId('selected-list')).toHaveTextContent('r-1,r-2,r-3');
    fireEvent.mouseEnter(screen.getByText('Row 2').closest('tr')!);
    expect(hovered).toEqual(['r-2']);
  });

  it('windows large datasets and mounts bottom rows on scroll', () => {
    const rows = Array.from({ length: 500 }, (_, i) => ({ id: `r-${i}`, name: `Row ${i}` }));
    const { container } = renderWithProviders(<DataTable data={rows} rowKey={r => r.id} estimateRowHeight={50} columns={[{ accessorKey: 'name', header: 'Name' }]} />);
    const initial = container.querySelectorAll('tbody tr[data-row-id]');
    expect(initial.length).toBeGreaterThan(0);
    expect(initial.length).toBeLessThan(60);
    expect(screen.getByText('Row 0')).toBeInTheDocument();
    expect(screen.queryByText('Row 499')).not.toBeInTheDocument();
    fireEvent.scroll(container.querySelector('.overflow-y-auto') as HTMLDivElement, { target: { scrollTop: 500 * 50 } });
    expect(screen.getByText('Row 499')).toBeInTheDocument();
    expect(screen.queryByText('Row 0')).not.toBeInTheDocument();
  });

  it('supports ArrowDown/ArrowUp row navigation and Enter activation', async () => {
    const user = userEvent.setup();
    const clicked: string[] = [];
    const rows = [1, 2, 3].map(n => ({ id: `r-${n}`, name: `Row ${n}` }));
    renderWithProviders(<DataTable data={rows} rowKey={r => r.id} onRowClick={r => clicked.push(r.id)} columns={[{ accessorKey: 'name', header: 'Name' }]} />);
    const firstRow = screen.getByText('Row 1').closest('tr')!;
    const secondRow = screen.getByText('Row 2').closest('tr')!;
    firstRow.focus();
    await user.keyboard('{ArrowDown}{Enter}');
    expect(secondRow).toHaveFocus();
    expect(clicked).toEqual(['r-2']);
    await user.keyboard('{ArrowUp}');
    expect(firstRow).toHaveFocus();
  });

  it('restores keyboard focus to the opener button when a Modal closes by default', async () => {
    const user = userEvent.setup();
    function Host() {
      const [open, setOpen] = useState(false);
      return (
        <div>
          <button type="button" onClick={() => setOpen(true)}>Open Dialog</button>
          <Modal open={open} onOpenChange={setOpen} title="Details"><p>Body</p></Modal>
        </div>
      );
    }
    renderWithProviders(<Host />);
    const trigger = screen.getByRole('button', { name: 'Open Dialog' });
    await user.click(trigger);
    expect(await screen.findByRole('dialog')).toBeInTheDocument();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
  });
});

describe('Pagination, SelectionBar & usePageSize', () => {
  beforeEach(() => { window.localStorage.clear(); });

  it('supports page size choices, page jump, and empty hide', async () => {
    const user = userEvent.setup();
    const onPageChange = vi.fn(), onPageSizeChange = vi.fn();
    const { rerender, container } = renderWithProviders(
      <Pagination page={3} pageSize={20} total={200} onPageChange={onPageChange} onPageSizeChange={onPageSizeChange} />,
    );
    const trigger = screen.getByRole('combobox', { name: '每页条数' });
    expect(trigger).toHaveTextContent('20 条/页');
    await user.click(trigger);
    await user.click(screen.getByRole('option', { name: '50 条/页' }));
    expect(onPageSizeChange).toHaveBeenCalledWith(50);
    expect(onPageChange).toHaveBeenCalledWith(1);

    onPageChange.mockClear();
    const input = screen.getByRole('textbox', { name: '跳至' });
    await user.clear(input);
    await user.type(input, '4{Enter}');
    expect(onPageChange).toHaveBeenCalledWith(4);
    onPageChange.mockClear();
    await user.clear(input);
    await user.type(input, '99{Enter}');
    expect(onPageChange).not.toHaveBeenCalled();
    expect(input).toHaveValue('3');

    rerender(<Pagination page={1} pageSize={20} total={0} onPageChange={onPageChange} />);
    expect(container).toBeEmptyDOMElement();
  });

  it('toggles SelectionBar visibility and persists usePageSize in localStorage', async () => {
    const user = userEvent.setup();
    const onClear = vi.fn();
    const { rerender } = renderWithProviders(<SelectionBar count={0} onClear={onClear}><button type="button">Batch</button></SelectionBar>);
    expect(screen.queryByText('Batch')).not.toBeInTheDocument();
    rerender(<SelectionBar count={3} onClear={onClear}><button type="button">Batch</button></SelectionBar>);
    expect(screen.getByText('已选 3 项')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '清空选择' }));
    expect(onClear).toHaveBeenCalledTimes(1);

    const first = renderHook(() => usePageSize('campaigns', 20));
    expect(first.result.current[0]).toBe(20);
    act(() => { first.result.current[1](100); });
    first.unmount();
    expect(renderHook(() => usePageSize('campaigns', 20)).result.current[0]).toBe(100);
  });
});
