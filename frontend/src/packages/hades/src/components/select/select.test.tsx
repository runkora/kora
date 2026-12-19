import { describe, it, expect, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Select } from './select';
import { FormField } from '../form-field';

const options = [
  { value: '', label: 'All' },
  { value: 'a', label: 'Alpha', disabled: true },
  { value: 'b', label: 'Beta' },
  { value: 'c', label: 'Gamma' },
];
function setup(props: Partial<React.ComponentProps<typeof Select>> = {}) {
  const change = vi.fn();
  render(
    <Select aria-label="Choice" options={options} value="b" onValueChange={change} {...props} />,
  );
  return { change, user: userEvent.setup(), trigger: screen.getByLabelText('Choice') };
}
describe('Select', () => {
  it('keeps the current value while navigating and returns focus on Escape', async () => {
    const { change, user, trigger } = setup();
    await user.click(trigger);
    const beta = screen.getByRole('option', { name: 'Beta' });
    expect(beta).toHaveFocus();
    await user.keyboard('{ArrowUp}');
    expect(screen.getByRole('option', { name: 'All' })).toHaveFocus();
    expect(beta).toHaveAttribute('aria-selected', 'true');
    await user.keyboard('{Escape}');
    expect(trigger).toHaveFocus();
    expect(change).not.toHaveBeenCalled();
  });
  it('supports empty filter values, typeahead and disabled items', async () => {
    const { user, change, trigger } = setup();
    trigger.focus();
    await user.keyboard('{ArrowDown}g');
    expect(screen.getByRole('option', { name: 'Gamma' })).toHaveFocus();
    await user.click(screen.getByRole('option', { name: 'Alpha' }));
    expect(change).not.toHaveBeenCalled();
    await user.keyboard('{Home}{Enter}');
    expect(change).toHaveBeenCalledWith('');
  });
  it('searches across groups and keywords and does not commit an empty result', async () => {
    const { user, change, trigger } = setup({
      options: [...options, { value: 'model-1', group: 'Local', label: 'Tiny', keywords: ['llm'] }],
      searchPlaceholder: 'Find',
    });
    await user.click(trigger);
    const search = screen.getByRole('combobox');
    await user.type(search, 'missing{Enter}');
    expect(screen.getByRole('status')).toHaveTextContent('No matches');
    expect(change).not.toHaveBeenCalled();
    await user.clear(search);
    await user.type(search, 'LOCAL');
    expect(screen.getByRole('option')).toHaveTextContent('Tiny');
    await user.clear(search);
    await user.type(search, 'llm{Enter}');
    expect(change).toHaveBeenCalledWith('model-1');
    expect(trigger).toHaveFocus();
  });
  it('wires labels and validation to the trigger and respects disabled state', async () => {
    render(
      <FormField label="Mode" error="Pick a mode">
        <Select disabled options={options} value="" onValueChange={vi.fn()} />
      </FormField>,
    );
    const trigger = screen.getByLabelText('Mode');
    expect(trigger).toBeDisabled();
    expect(trigger).toHaveAttribute('aria-invalid', 'true');
    expect(trigger).toHaveAccessibleDescription(/Pick a mode/);
  });
});
