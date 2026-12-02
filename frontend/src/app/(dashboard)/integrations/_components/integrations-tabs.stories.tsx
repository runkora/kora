import type { Meta, StoryObj } from '@storybook/react';
import { expect, userEvent, within } from 'storybook/test';
import { ALL_NAV_SCOPES, dashboardPage, sessionRoutes } from '@runkora/storybook/dashboard-frame';
import type { MockHandler } from '@runkora/storybook/mock-api';
import { MOCK_CONNECTIONS } from '../../connections/_components/connections-mock-data';
import { MOCK_SERVERS } from '../../mcp-gateway/_components/mcp-mock-data';
import { IntegrationsTabs, type IntegrationsTabsProps } from './integrations-tabs';
import { DEFAULT_INTEGRATIONS, MANY_INTEGRATIONS, failure, listOf } from './integrations-mock-data';

const DATA: IntegrationsTabsProps = {
  connections: Promise.resolve({ rows: MOCK_CONNECTIONS, error: null, usedByError: null }),
  mcpServers: Promise.resolve({ servers: MOCK_SERVERS, error: null }),
};

/** The dashboard around the page, with the BFF answering the integrations list with `answer`. */
const withList = (
  answer: MockHandler = { data: listOf(DEFAULT_INTEGRATIONS) },
  scopes?: string[],
) =>
  dashboardPage({
    ...(scopes ? sessionRoutes(scopes) : {}),
    'GET /api/integrations': answer,
  });

/** The page opened on one tab, as a link with `?tab=` does. */
const onTab = (tab: string) => ({
  nextjs: { appDirectory: true, navigation: { pathname: '/integrations', query: { tab } } },
});

/** The integrations, connections and MCP servers lists as tabs of one page. */
const meta: Meta<typeof IntegrationsTabs> = {
  title: 'Pages/Integrations',
  component: IntegrationsTabs,
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/integrations' } },
  },
  args: DATA,
};

export default meta;
type Story = StoryObj<typeof IntegrationsTabs>;

/** Two working integrations and a Slack integration waiting for its signing secret. */
export const Default: Story = { decorators: [withList()] };

export const IntegrationsEmpty: Story = { decorators: [withList({ data: listOf([]) })] };

/** Twelve integrations with long names and every fault. */
export const IntegrationsMany: Story = {
  decorators: [withList({ data: listOf(MANY_INTEGRATIONS) })],
};

/** A reader without `identity:users:read`: the people column is left out. */
export const NoPermissionToSeePeople: Story = {
  decorators: [withList({ data: listOf(DEFAULT_INTEGRATIONS, false) })],
};

export const IntegrationsLoadError: Story = { decorators: [withList(() => failure(503))] };

export const Connections: Story = { decorators: [withList()], parameters: onTab('connections') };

export const ConnectionsEmpty: Story = {
  decorators: [withList()],
  parameters: onTab('connections'),
  args: { connections: Promise.resolve({ rows: [], error: null, usedByError: null }) },
};

export const ConnectionsLoadError: Story = {
  decorators: [withList()],
  parameters: onTab('connections'),
  args: {
    connections: Promise.resolve({
      rows: [],
      error: 'Failed to load connections: egress gateway unreachable (503).',
      usedByError: null,
    }),
  },
};

/** The detail modal for the busiest connection, listing every grantable action. */
export const ConnectionDetailOpen: Story = {
  decorators: [withList()],
  parameters: onTab('connections'),
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement);
    await userEvent.click(await canvas.findByLabelText('View details for github-example-org'));
    await expect(await within(document.body).findByRole('dialog')).toBeTruthy();
  },
};

/** The GitHub Integration's connection opened from a link on the Integration's page. */
export const ConnectionLinkedFromIntegration: Story = {
  decorators: [withList()],
  parameters: {
    nextjs: {
      appDirectory: true,
      navigation: {
        pathname: '/integrations',
        query: { tab: 'connections', connection: 'github-example-org' },
      },
    },
  },
};

/** The GitHub Integration's server carries its logo and a link to the Integration. */
export const McpServers: Story = { decorators: [withList()], parameters: onTab('mcp-servers') };

/** The table view, where the Integration's server is marked beside its name. */
export const McpServersTable: Story = {
  decorators: [withList()],
  parameters: onTab('mcp-servers'),
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement);
    await userEvent.click(await canvas.findByRole('button', { name: 'List view' }));
  },
};

export const McpServersEmpty: Story = {
  decorators: [withList()],
  parameters: onTab('mcp-servers'),
  args: { mcpServers: Promise.resolve({ servers: [], error: null }) },
};

export const McpServersLoadError: Story = {
  decorators: [withList()],
  parameters: onTab('mcp-servers'),
  args: { mcpServers: Promise.resolve({ servers: [], error: 'Failed to load MCP servers' }) },
};

/** Two servers ticked and the Build config wizard open on its first step. */
export const BuildConfigOpen: Story = {
  decorators: [withList()],
  parameters: onTab('mcp-servers'),
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement);
    await userEvent.click(await canvas.findByLabelText('Select GitHub example-org'));
    await userEvent.click(await canvas.findByLabelText('Select Slack'));
    await userEvent.click(await canvas.findByRole('button', { name: /Build config/ }));
    await expect(await within(document.body).findByText('Selected servers')).toBeTruthy();
  },
};

/** A reader without `platform:connections:read`: the Connections tab is not shown. */
export const WithoutConnectionsScope: Story = {
  decorators: [
    withList(undefined, [
      ...ALL_NAV_SCOPES.filter((scope) => scope !== 'platform:read'),
      'platform:integrations:read',
    ]),
  ],
};
