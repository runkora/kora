import type { Meta, StoryObj } from '@storybook/react';
import { agentScopes, permissionExample } from '@runkora/storybook/permission-example';
import { policyParameters, withPolicy } from './policy-story-setup';
import { ROLES } from './policy-mock-data';
import { RolesTab } from './roles-tab';

const sampleRoles = [
  ...ROLES,
  {
    ...ROLES[1],
    id: 'observer',
    role: 'run-observer',
    scopes: agentScopes.filter((s) => s.endsWith(':read')),
  },
];

const meta: Meta<typeof RolesTab> = {
  title: 'Pages/Policy/Roles',
  component: RolesTab,
  parameters: { ...policyParameters('/policy/roles') },
  decorators: withPolicy(),
  args: {
    ...permissionExample,
    initialRoles: sampleRoles,
    initialError: null,
  },
};
export default meta;
type Story = StoryObj<typeof RolesTab>;
export const Default: Story = {};

const descriptions: Record<string, string> = {
  'ml-engineer': 'For the team that builds and tests ML agents.',
  'security-reviewer': 'Used during quarterly access reviews.',
  'run-observer': 'For the on-call team during incident triage.',
};
export const Descriptions: Story = {
  args: {
    initialRoles: sampleRoles.map((role) => ({ ...role, description: descriptions[role.role] })),
  },
};
export const Empty: Story = { args: { initialRoles: [] } };
export const LongName: Story = {
  args: {
    initialRoles: [
      { ...ROLES[1], role: 'security-reviewer-production-organisation-europe-access', scopes: [] },
    ],
  },
};
export const Error: Story = {
  args: { initialRoles: [], initialError: 'Could not load roles. Try again.' },
};
