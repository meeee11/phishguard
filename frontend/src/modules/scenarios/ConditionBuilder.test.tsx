import { useState } from 'react';
import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { Combobox } from '@/design-system';
import { renderWithProviders } from '@/test/renderWithProviders';
import { ConditionBuilder } from './ConditionBuilder';

function ConditionHarness({ initial }: { initial: string }) {
  const [val, setVal] = useState(initial);
  return (
    <div>
      <ConditionBuilder json={val} onChange={setVal} />
      <pre data-testid="cond-json">{val}</pre>
    </div>
  );
}

function ComboboxHarness() {
  const [val, setVal] = useState('');
  return (
    <Combobox
      value={val}
      onValueChange={setVal}
      options={[
        { value: 'alpha', label: 'Alpha Option' },
        { value: 'beta', label: 'Beta Option' },
      ]}
    />
  );
}

describe('ConditionBuilder & Combobox regressions', () => {
  it('preserves commas in in-list inputs and decimal dots in between inputs while typing', async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <ConditionHarness
        initial={JSON.stringify({
          logic: 'and',
          rules: [
            { field: '$input.tag', op: 'in', value: [] },
            { field: '$flow.elapsed_seconds', op: 'between', min: '', max: '' },
          ],
        })}
      />,
    );

    const listInput = screen.getByPlaceholderText('多个值用逗号分隔，如 a, b, c');
    await user.click(listInput);
    await user.type(listInput, 'admin, finance');
    expect(listInput).toHaveValue('admin, finance');
    const parsed1 = JSON.parse(screen.getByTestId('cond-json').textContent || '{}') as { rules: Array<{ value?: unknown; min?: unknown }> };
    expect(parsed1.rules[0]?.value).toEqual(['admin', 'finance']);

    const minInput = screen.getByPlaceholderText('最小值（如 1）');
    await user.click(minInput);
    await user.type(minInput, '1.5');
    expect(minInput).toHaveValue('1.5');
    const parsed2 = JSON.parse(screen.getByTestId('cond-json').textContent || '{}') as { rules: Array<{ value?: unknown; min?: unknown }> };
    expect(parsed2.rules[1]?.min).toBe(1.5);
  });

  it('clears Combobox search query after selecting an option', async () => {
    const user = userEvent.setup();
    renderWithProviders(<ComboboxHarness />);

    await user.click(screen.getByRole('combobox'));
    const search = screen.getByPlaceholderText('搜索选项…');
    await user.type(search, 'Beta');
    await user.click(screen.getByText('Beta Option'));

    await user.click(screen.getByRole('combobox'));
    expect(screen.getByPlaceholderText('搜索选项…')).toHaveValue('');
    expect(screen.getByText('Alpha Option')).toBeInTheDocument();
  });
});
