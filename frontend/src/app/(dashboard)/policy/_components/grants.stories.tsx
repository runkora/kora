import { agentScopes, permissionExample } from '@runkora/storybook/permission-example';
import type { Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from 'storybook/test';
import { GrantsTab } from './grants-tab';
import {
  AVAILABLE_SCOPES,
  GRANTS,
  MANY_GRANTS,
  PAT_ATTRIBUTION,
  SOURCE_ATTRIBUTION,
  USER_ATTRIBUTION,
} from './policy-mock-data';
import { policyParameters, withPolicy } from './policy-story-setup';

/**
 * Only a person's grant can be created or deleted here. Agent, trigger and token grants stay in
 * the list, read-only, with a link to the agent, trigger or token that owns them.
 */
const meta: Meta<typeof GrantsTab> = {
  title: 'Pages/Policy/Grants',
  component: GrantsTab,
  // Storybook needs an object literal here to retain the Next.js app router mocks.
  parameters: { ...policyParameters('/policy/grants') },
  decorators: withPolicy(),
  args: {
    initialGrants: GRANTS,
    availableScopes: AVAILABLE_SCOPES,
    patAttribution: PAT_ATTRIBUTION,
    userAttribution: USER_ATTRIBUTION,
    sourceAttribution: SOURCE_ATTRIBUTION,
    initialError: null,
    limit: 50,
  },
};

export default meta;
type Story = StoryObj<typeof GrantsTab>;

/** Source grants name their source; the GitHub Integration's links to the Integration. */
export const Default: Story = {};

/** The table view, where the source grants show their names and owner links. */
export const TriggerSourcesInTable: Story = {
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement);
    const list = canvas.queryByRole('button', { name: 'List view' });
    if (list) await userEvent.click(list);
    await canvas.findByText('github-example-org');
  },
};

export const Many: Story = {
  args: { initialGrants: MANY_GRANTS, limit: 20 },
};

export const LoadError: Story = {
  args: { initialGrants: [], initialError: 'Could not load direct grants. Try again.' },
};
export const Empty: Story = {
  args: { initialGrants: [] },
};

/** The create wizard opened from the header button. */
export const CreateWizard: Story = {
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement);
    await userEvent.click(await canvas.findByRole('button', { name: /create grant/i }));
  },
};

export const ManyPermissions: Story = {
  args: {
    ...permissionExample,
    initialGrants: GRANTS.map((g) =>
      g.principal_type === 'HUMAN' ? { ...g, scopes: ['agents:types:release-auditor:read'] } : g,
    ),
  },
};

export const Large: Story = {
  args: {
    ...permissionExample,
    initialGrants: GRANTS.map((g) =>
      g.principal_id === 'usr_9d51a3'
        ? { ...g, scopes: agentScopes.filter((s) => s.endsWith(':read')) }
        : g,
    ),
  },
};
