import type { Meta, StoryObj } from '@storybook/react';
import { IntegrationsPage } from './integrations-page';
import { integrationsPage } from './integrations-story-frame';
import { DEFAULT_INTEGRATIONS, MANY_INTEGRATIONS } from './integrations-mock-data';

/** The tenant's integrations with the triggers, agents and people that use each. */
const meta: Meta<typeof IntegrationsPage> = {
  title: 'Pages/Integrations (proposed)',
  component: IntegrationsPage,
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/integrations' } },
  },
  args: { rows: DEFAULT_INTEGRATIONS, error: null },
  decorators: [integrationsPage()],
};

export default meta;
type Story = StoryObj<typeof IntegrationsPage>;

/** Two working integrations and a Slack integration waiting for its signing secret. */
export const Default: Story = {};

export const Empty: Story = { args: { rows: [] } };

/** Twelve integrations with long names and every fault. */
export const Many: Story = { args: { rows: MANY_INTEGRATIONS } };

export const LoadError: Story = {
  args: { rows: [], error: 'Failed to load integrations (503).' },
};
