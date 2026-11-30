import type { Meta, StoryObj } from '@storybook/react';
import { dashboardPage } from '@runkora/storybook/dashboard-frame';
import type { MockHandler } from '@runkora/storybook/mock-api';
import { IntegrationsPage } from './integrations-page';
import { DEFAULT_INTEGRATIONS, MANY_INTEGRATIONS, failure, listOf } from './integrations-mock-data';

/** The dashboard around the page, with the BFF answering the list route with `answer`. */
const withList = (answer: MockHandler) => ({
  decorators: [dashboardPage({ 'GET /api/integrations': answer })],
});

/** The tenant's integrations with the triggers, agents and people that use each. */
const meta: Meta<typeof IntegrationsPage> = {
  title: 'Pages/Integrations',
  component: IntegrationsPage,
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/integrations' } },
  },
};

export default meta;
type Story = StoryObj<typeof IntegrationsPage>;

/** Two working integrations and a Slack integration waiting for its signing secret. */
export const Default: Story = withList({ data: listOf(DEFAULT_INTEGRATIONS) });

export const Empty: Story = withList({ data: listOf([]) });

/** Twelve integrations with long names and every fault. */
export const Many: Story = withList({ data: listOf(MANY_INTEGRATIONS) });

/** A reader without `identity:users:read`: the people column is left out. */
export const NoPermissionToSeePeople: Story = withList({
  data: listOf(DEFAULT_INTEGRATIONS, false),
});

export const LoadError: Story = withList(() => failure(503));
