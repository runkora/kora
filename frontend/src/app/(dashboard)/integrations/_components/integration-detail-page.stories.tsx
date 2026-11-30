import type { Meta, StoryObj } from '@storybook/react';
import { dashboardPage } from '@runkora/storybook/dashboard-frame';
import type { MockRoutes } from '@runkora/storybook/mock-api';
import { IntegrationDetailPage } from './integration-detail-page';
import {
  GITHUB,
  SLACK,
  SLACK_NEEDS_SETUP,
  buildIntegration,
  detailRoutes,
  failure,
} from './integrations-mock-data';

/** A story at one integration's address, with the BFF answering from `routes`. */
function at(name: string, routes: MockRoutes): Story {
  return {
    parameters: {
      nextjs: { appDirectory: true, navigation: { pathname: `/integrations/${name}` } },
    },
    args: { name },
    decorators: [dashboardPage(routes)],
  };
}

/**
 * One integration: the account it connects, how many triggers and agents use
 * it, and the people who have linked an account. A fault shows as one alert
 * under the header.
 */
const meta: Meta<typeof IntegrationDetailPage> = {
  title: 'Pages/Integrations/Detail',
  component: IntegrationDetailPage,
  parameters: { layout: 'fullscreen' },
};

export default meta;
type Story = StoryObj<typeof IntegrationDetailPage>;

const GITHUB_NAME = GITHUB.integration.name;

export const GitHub: Story = at(GITHUB_NAME, detailRoutes(GITHUB));

/** Slack, with three people matched by email. */
export const Slack: Story = at(SLACK.integration.name, detailRoutes(SLACK));

/** Nobody has linked an account. */
export const NobodyLinked: Story = at(
  GITHUB_NAME,
  detailRoutes(buildIntegration({ name: GITHUB_NAME, provider: 'github', linked: 0 })),
);

/** The signing secret is missing. */
export const NeedsSetup: Story = at(
  SLACK_NEEDS_SETUP.integration.name,
  detailRoutes(SLACK_NEEDS_SETUP),
);

/** The declared resource was refused. */
export const InvalidManifest: Story = at(
  GITHUB_NAME,
  detailRoutes(
    buildIntegration({ name: GITHUB_NAME, provider: 'github', fault: 'invalid_manifest' }),
  ),
);

/** The MCP server is unreachable. */
export const Failing: Story = at(
  GITHUB_NAME,
  detailRoutes(buildIntegration({ name: GITHUB_NAME, provider: 'github', fault: 'failing' })),
);

/** A reader without `identity:users:read`: the header, and a note in place of the table. */
export const NoPermissionToSeePeople: Story = at(GITHUB_NAME, {
  ...detailRoutes(GITHUB),
  'GET /api/integrations/:name/members': () => failure(403),
});

export const LoadError: Story = at(GITHUB_NAME, {
  'GET /api/integrations/:name': () => failure(503),
});
