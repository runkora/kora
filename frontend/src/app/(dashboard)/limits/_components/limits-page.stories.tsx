import type { Meta, StoryObj } from '@storybook/react';
import { dashboardPage } from '@runkora/storybook/dashboard-frame';
import { LimitsPage } from './limits-page';
import { MOCK_USAGE } from './limits-mock-data';

const meta: Meta<typeof LimitsPage> = {
  title: 'App/Organisms/Limits/LimitsPage',
  component: LimitsPage,
  decorators: [dashboardPage()],
  parameters: { layout: 'fullscreen' },
  args: { usage: MOCK_USAGE, error: null },
};
export default meta;

type Story = StoryObj<typeof LimitsPage>;

/** One limit at each level: below 50%, 50%, 80% and at the limit. */
export const Default: Story = {};

/** A tenant that sets no limit has an empty map. */
export const NoLimits: Story = { args: { usage: {} } };

export const LoadError: Story = {
  args: { usage: null, error: 'Could not load the tenant limits. Try again.' },
};

export const NoAccess: Story = {
  args: { usage: null, error: 'You do not have access to the tenant limits.' },
};
