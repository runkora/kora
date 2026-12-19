import { useState } from 'react';
import type { Meta, StoryObj } from '@storybook/react';
import { expect, userEvent, waitFor, within } from 'storybook/test';
import { Select, type SelectProps } from './select';
import { FormField } from '../form-field';
import { Stack } from '../layout';
import { Text } from '../typography';

const regions = [
  { value: '', label: 'Use default' },
  { value: 'dub', label: 'Dublin', group: 'Europe' },
  { value: 'fra', label: 'Frankfurt', group: 'Europe', disabled: true },
  { value: 'mel', label: 'Melbourne', group: 'Australia' },
  { value: 'syd', label: 'Sydney', group: 'Australia' },
];

/** Use a borderless value beside a persistent label and soft fill for a standalone field.
 * Both use the same panel. The check marks the saved value. The tint follows keyboard or pointer navigation.
 */
const meta: Meta<typeof Select> = {
  title: 'Hades/Molecules/Select',
  component: Select,
  tags: ['autodocs'],
  parameters: { layout: 'centered' },
  args: {
    value: 'system',
    'aria-label': 'Appearance',
    options: [
      { value: 'system', label: 'Use system setting', icon: 'monitor' },
      { value: 'light', label: 'Light', icon: 'sun' },
      { value: 'dark', label: 'Dark', icon: 'moon' },
    ],
  },
  render: (args) => <Example {...args} />,
};
export default meta;
type Story = StoryObj<typeof Select>;
function Example(props: SelectProps) {
  const [value, setValue] = useState(props.value);
  return (
    <Stack gap="cozy" minWidth="compact">
      <Text size="supporting" weight="emphasis">
        {props['aria-label']}
      </Text>
      <Select {...props} value={value} onValueChange={setValue} />
    </Stack>
  );
}

export const SoftFill: Story = {};
export const Borderless: Story = {
  args: { variant: 'borderless' },
  render: (args) => <Row {...args} />,
  play: async ({ canvasElement }) => {
    const page = within(canvasElement.ownerDocument.body);
    const trigger = within(canvasElement).getByLabelText('Appearance');
    await userEvent.click(trigger);
    await waitFor(() =>
      expect(page.getByRole('option', { name: 'Use system setting' })).toHaveFocus(),
    );
    await userEvent.keyboard('{ArrowDown}');
    await expect(page.getByRole('option', { name: 'Light' })).toHaveFocus();
    await expect(page.getByRole('option', { name: 'Use system setting' })).toHaveAttribute(
      'aria-selected',
      'true',
    );
  },
};
function Row(props: SelectProps) {
  const [value, setValue] = useState(props.value);
  return (
    <Stack direction="horizontal" align="center" gap="comfortable" wrap>
      <Text size="supporting" weight="emphasis">
        Appearance
      </Text>
      <Select {...props} value={value} onValueChange={setValue} />
    </Stack>
  );
}
export const Search: Story = {
  args: {
    options: regions,
    value: 'syd',
    'aria-label': 'Region',
    searchPlaceholder: 'Search regions',
  },
  play: async ({ canvasElement }) => {
    const page = within(canvasElement.ownerDocument.body);
    const trigger = within(canvasElement).getByLabelText('Region');
    await userEvent.click(trigger);
    await userEvent.type(await page.findByRole('combobox'), 'Melb');
    await userEvent.keyboard('{Enter}');
    await waitFor(() => expect(trigger).toHaveTextContent('Melbourne'));
    await userEvent.click(trigger);
    await expect(await page.findByRole('option', { name: /Melbourne/ })).toHaveAttribute(
      'aria-selected',
      'true',
    );
  },
};
export const States: Story = {
  render: (args) => (
    <Stack gap="comfortable" minWidth="compact">
      <FormField label="Region" error="Choose an available region.">
        <Select options={regions} value="" onValueChange={args.onValueChange} />
      </FormField>
      <Select {...args} disabled />
    </Stack>
  ),
};
