import { useState } from 'react';
import { fireEvent, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/renderWithProviders';
import { NumberInput } from './FormControls';

describe('NumberInput', () => {
  it('parses scientific notation with Number instead of parseInt truncation', () => {
    const onChange = vi.fn();
    renderWithProviders(<NumberInput aria-label="batch-size" min={1} max={10000} value={50} onValueChange={onChange} />);
    const input = screen.getByLabelText('batch-size');
    fireEvent.focus(input);
    fireEvent.change(input, { target: { value: '1e3' } });
    expect(onChange).toHaveBeenLastCalledWith(1000);
  });

  it('commits fallback on Ctrl+S while focused with empty draft before save shortcut runs', () => {
    const onSave = vi.fn();
    function Harness() {
      const [val, setVal] = useState(50);
      return (
        <div onKeyDown={e => { if (e.ctrlKey && e.key.toLowerCase() === 's') { e.preventDefault(); onSave(val); } }}>
          <NumberInput aria-label="limit" min={1} fallback={10} value={val} onValueChange={setVal} />
          <button type="button" onClick={() => setVal(99)}>reset</button>
        </div>
      );
    }
    renderWithProviders(<Harness />);
    const input = screen.getByLabelText('limit');
    fireEvent.focus(input);
    fireEvent.change(input, { target: { value: '' } });
    expect(input).toHaveValue(null);
    fireEvent.keyDown(input, { key: 's', ctrlKey: true });
    expect(input).toHaveValue(10);

    // External value update while focused reconciles cleanly without stale draft.
    fireEvent.focus(input);
    fireEvent.change(input, { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: 'reset' }));
    expect(input).toHaveValue(99);
  });
});
