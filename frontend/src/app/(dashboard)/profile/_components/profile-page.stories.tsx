import type { Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from 'storybook/test';
import { MOCK_USER, dashboardPage } from '@runkora/storybook/dashboard-frame';
import type { MockRoutes } from '@runkora/storybook/mock-api';
import type { IntegrationLink } from '@runkora/shared/api';
import { ProfilePage } from './profile-page';
import {
  EXPLAIN,
  EXPLAIN_EMPTY,
  EXPLAIN_FAILED,
  LINKS,
  LINKS_MATCHED_BY_EMAIL,
  LINKS_NONE,
  PERSON,
  TOKENS_EMPTY,
  TOKENS_FAILED,
  TOKENS_OK,
} from './profile-mock-data';

/** The linked accounts routes of the BFF, answering the list with `links`. */
function linkRoutes(links: IntegrationLink[]): MockRoutes {
  return {
    'GET /api/integration-links': { data: links },
    // The sign-in is the outside system's page; the story comes back as the callback does.
    'POST /api/integrations/:name/link/start': () => ({
      data: {
        authorize_url: `${window.location.origin}${window.location.pathname}?id=pages-profile--just-linked&viewMode=story`,
      },
    }),
    'DELETE /api/integrations/:name/link': () => new Response(null, { status: 204 }),
  };
}

const withLinks = (links: IntegrationLink[], routes: MockRoutes = {}) => ({
  decorators: [dashboardPage({ ...linkRoutes(links), ...routes })],
});

/** The signed-in person, their linked accounts, their permissions and their API keys. */
const meta: Meta<typeof ProfilePage> = {
  title: 'Pages/Profile',
  component: ProfilePage,
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/profile' } },
  },
  args: { ...PERSON, explain: { ok: true, data: EXPLAIN }, tokens: TOKENS_OK },
};

export default meta;
type Story = StoryObj<typeof ProfilePage>;

/** One account linked, one not. */
export const Default: Story = withLinks(LINKS);

/** The Slack sign-in is being opened. */
export const Linking: Story = {
  ...withLinks(LINKS, { 'POST /api/integrations/:name/link/start': () => new Promise(() => {}) }),
  play: async ({ canvasElement }) => {
    await userEvent.click(
      await within(canvasElement).findByRole('button', { name: 'Link Slack account' }),
    );
  },
};

/** Slack matches the person by email until they link. */
export const MatchedByEmail: Story = withLinks(LINKS_MATCHED_BY_EMAIL);

/** A new person: nothing linked, no permissions, no API keys. */
export const Empty: Story = {
  ...withLinks(LINKS_NONE),
  args: { explain: { ok: true, data: EXPLAIN_EMPTY }, tokens: TOKENS_EMPTY },
};

/** No integration in the tenant supports linking. */
export const NoIntegrations: Story = withLinks([]);

/** The person has just come back from a sign-in that linked their account. */
export const JustLinked: Story = {
  ...withLinks(LINKS),
  args: { notice: { linked: 'github-example-org' } },
};

/** The sign-in came back with an account another person has linked. */
export const LinkFailed: Story = {
  ...withLinks(LINKS),
  args: { notice: { error: 'account_already_linked' } },
};

/** The confirmation before a link is removed. */
export const UnlinkConfirm: Story = {
  ...withLinks(LINKS),
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Unlink' }));
  },
};

/** The linked accounts could not be read. */
export const LinkedAccountsUnavailable: Story = {
  decorators: [
    dashboardPage({ 'GET /api/integration-links': () => new Response(null, { status: 503 }) }),
  ],
};

/** Identity is unavailable: the header shows the name and email the session holds. */
export const IdentityUnavailable: Story = {
  ...withLinks(LINKS),
  args: { name: MOCK_USER.name, email: MOCK_USER.email },
};

/** The roles and grants could not be read: the session's own scopes are listed. */
export const PermissionsUnavailable: Story = {
  ...withLinks(LINKS),
  args: { explain: EXPLAIN_FAILED },
};

/** The API keys could not be read: the table shows the failure. */
export const ApiKeysUnavailable: Story = {
  ...withLinks(LINKS),
  args: { tokens: TOKENS_FAILED },
};
