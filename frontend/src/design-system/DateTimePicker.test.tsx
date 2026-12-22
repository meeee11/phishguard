import { useState } from 'react';
import { fireEvent, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/renderWithProviders';
import { DatePicker, DateTimePicker } from './DateTimePicker';

function ControlledDateTimeHarness({ initial }: { initial: string }) {
  const [val, setVal] = useState(initial);
  return (
    <div>
      <DateTimePicker value={val} onChange={setVal} ariaLabel="演练时间" />
      <output data-testid="dt-value">{val}</output>
    </div>
  );
}

function ControlledDateHarness({ initial }: { initial: string }) {
  const [val, setVal] = useState(initial);
  return (
    <div>
      <DatePicker value={val} onChange={setVal} ariaLabel="开始日期" />
      <output data-testid="date-value">{val}</output>
    </div>
  );
}

describe('DateTimePicker TimeDigitInput', () => {
  it('preserves two-digit hour typing while focused without clobbering on the first digit', async () => {
    renderWithProviders(<ControlledDateTimeHarness initial="2026-12-20T09:00" />);

    fireEvent.click(screen.getByRole('button', { name: '演练时间' }));
    const hourInput = await screen.findByLabelText<HTMLInputElement>('小时');

    fireEvent.focus(hourInput);
    fireEvent.change(hourInput, { target: { value: '2' } });
    expect(hourInput.value).toBe('2');

    fireEvent.change(hourInput, { target: { value: '23' } });
    expect(hourInput.value).toBe('23');
    expect(screen.getByTestId('dt-value')).toHaveTextContent('2026-12-20T23:00');

    fireEvent.blur(hourInput);
    expect(hourInput.value).toBe('23');
  });

  it('positions DatePicker clear button inside an absolute overlay wrapper and clears cleanly', () => {
    renderWithProviders(<ControlledDateHarness initial="2026-12-21" />);
    const clearBtn = screen.getByRole('button', { name: '清除日期' });
    expect(clearBtn.parentElement).toHaveClass('absolute', 'right-2');
    expect(clearBtn).not.toHaveClass('absolute');

    fireEvent.click(clearBtn);
    expect(screen.getByTestId('date-value')).toHaveTextContent('');
  });
});
