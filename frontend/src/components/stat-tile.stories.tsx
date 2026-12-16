import type { Meta, StoryObj } from '@storybook/react';
import { Text } from '@runkora/hades';
import { StatTile } from './stat-tile';

const meta: Meta<typeof StatTile> = {
  title: 'App/Molecules/StatTile',
  component: StatTile,
  tags: ['autodocs'],
  parameters: { layout: 'centered' },
  args: {
    label: 'Bundle usage rate',
    value: '84%',
    segments: [
      { label: 'used', value: 42000, text: '42,000' },
      { label: 'no use recorded', value: 8000, text: '8,000' },
    ],
    period: 'Runs with bundle',
    trailing: '50,000',
  },
};
export default meta;
type Story = StoryObj<typeof StatTile>;

export const Breakdown: Story = {};

export const CustomBody: Story = {
  args: {
    label: 'Runs repeating a skill',
    icon: 'zap',
    value: '6,300',
    children: <Text size="supporting">15% of runs using the bundle</Text>,
    period: 'Last 30 days',
    trailing: '42,000 runs',
  },
};
