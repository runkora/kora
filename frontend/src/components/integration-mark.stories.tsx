import type { Meta, StoryObj } from '@storybook/react';
import { IntegrationMark } from './integration-mark';

/** The provider's logo and a small link to the Integration that owns an item. */
const meta: Meta<typeof IntegrationMark> = {
  title: 'App/Atoms/IntegrationMark',
  component: IntegrationMark,
  tags: ['autodocs'],
  parameters: { layout: 'padded' },
  args: { integration: 'github-example-org', provider: 'github' },
};
export default meta;
type Story = StoryObj<typeof IntegrationMark>;

export const GitHub: Story = {};

export const Slack: Story = { args: { integration: 'slack-ops', provider: 'slack' } };

/** Before the integrations list loads, or for a reader who may not list them. */
export const NoProvider: Story = { args: { provider: undefined } };

export const OwnLabel: Story = { args: { label: 'Open integration' } };
