import type { Meta, StoryObj } from '@storybook/react';
import { Stack } from '@runkora/hades';
import { ProviderLogo } from './provider-logo';

/** The mark of the outside system an integration connects, in a tile. */
const meta: Meta<typeof ProviderLogo> = {
  title: 'App/Atoms/ProviderLogo',
  component: ProviderLogo,
  tags: ['autodocs'],
  parameters: { layout: 'padded' },
  args: { provider: 'github' },
};
export default meta;
type Story = StoryObj<typeof ProviderLogo>;

export const GitHub: Story = {};

export const Slack: Story = { args: { provider: 'slack' } };

export const Plane: Story = { args: { provider: 'plane' } };

export const GitLab: Story = { args: { provider: 'gitlab' } };

export const Atlassian: Story = { args: { provider: 'atlassian' } };

export const Sizes: Story = {
  render: () => (
    <Stack direction="horizontal" align="center" gap="snug">
      <ProviderLogo provider="slack" size="sm" />
      <ProviderLogo provider="slack" size="md" />
      <ProviderLogo provider="slack" size="lg" />
    </Stack>
  ),
};
