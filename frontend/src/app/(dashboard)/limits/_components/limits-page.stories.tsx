import type { Meta, StoryObj } from '@storybook/react';
import { dashboardPage } from '@runkora/storybook/dashboard-frame';
import { LimitsPage } from './limits-page';
import { MOCK_CONFIGURED, MOCK_USAGE } from './limits-mock-data';

const meta: Meta<typeof LimitsPage> = {
  title: 'App/Organisms/Limits/LimitsPage',
  component: LimitsPage,
  decorators: [dashboardPage()],
  parameters: { layout: 'fullscreen' },
  args: { usage: MOCK_USAGE, configured: MOCK_CONFIGURED, error: null },
};
export default meta;

type Story = StoryObj<typeof LimitsPage>;

/** One limit at each level: below 50%, 50%, 80% and at the limit, then the configured request rate and sandbox size cap. */
export const Default: Story = {};

/** A tenant that sets no limit has an empty map and no configured values. */
export const NoLimits: Story = { args: { usage: {}, configured: {} } };

/** A tenant that sets only the request rate and the size cap has no counted limit. */
export const ConfiguredOnly: Story = { args: { usage: {}, configured: MOCK_CONFIGURED } };

export const LoadError: Story = {
  args: { usage: null, configured: {}, error: 'Could not load the tenant limits. Try again.' },
};

export const NoAccess: Story = {
  args: { usage: null, configured: {}, error: 'You do not have access to the tenant limits.' },
};

/** A refresh failed after counts loaded: the last counts stay and a note says so. */
export const RefreshFailed: Story = {
  args: { refreshError: 'Could not load the tenant limits. Try again.' },
};
