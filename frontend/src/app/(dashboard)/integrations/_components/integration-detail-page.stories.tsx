import type { Meta, StoryObj } from '@storybook/react';
import { IntegrationDetailPage } from './integration-detail-page';
import { integrationsPage } from './integrations-story-frame';
import { GITHUB, SLACK, SLACK_NEEDS_SETUP, buildIntegration } from './integrations-mock-data';
import type { Integration } from '../_types';

/** The address and args of a story about one integration. */
function of(integration: Integration): Pick<Story, 'parameters' | 'args'> {
  return {
    parameters: {
      nextjs: {
        appDirectory: true,
        navigation: { pathname: `/integrations/${integration.name}` },
      },
    },
    args: { name: integration.name, integration },
  };
}

/**
 * One integration: the account it connects, how many triggers and agents use
 * it, and the people who have linked an account. A fault shows as one alert
 * under the header.
 */
const meta: Meta<typeof IntegrationDetailPage> = {
  title: 'Pages/Integrations/Detail (proposed)',
  component: IntegrationDetailPage,
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: `/integrations/${GITHUB.name}` } },
  },
  args: { name: GITHUB.name, integration: GITHUB, error: null },
  decorators: [integrationsPage()],
};

export default meta;
type Story = StoryObj<typeof IntegrationDetailPage>;

export const GitHub: Story = {};

/** Slack, with three people matched by email. */
export const Slack: Story = of(SLACK);

/** Nobody has linked an account. */
export const NobodyLinked: Story = of(
  buildIntegration({ name: 'github-example-org', provider: 'github', linked: 0 }),
);

/** The signing secret is missing. */
export const NeedsSetup: Story = of(SLACK_NEEDS_SETUP);

/** The declared resource was refused. */
export const InvalidManifest: Story = of(
  buildIntegration({ name: 'github-example-org', provider: 'github', fault: 'invalid_manifest' }),
);

/** The MCP server is unreachable. */
export const Failing: Story = of(
  buildIntegration({ name: 'github-example-org', provider: 'github', fault: 'failing' }),
);

export const LoadError: Story = {
  args: { integration: null, error: 'Failed to load the integration (503).' },
};
