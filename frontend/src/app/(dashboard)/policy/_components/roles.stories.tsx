import type { Meta, StoryObj } from '@storybook/react';
import { agentScopes, permissionExample } from '@runkora/storybook/permission-example';
import { policyParameters, withPolicy } from './policy-story-setup';
import { ROLES } from './policy-mock-data';
import { RolesTab } from './roles-tab';

const meta: Meta<typeof RolesTab> = {
  title: 'Pages/Policy/Roles',
  component: RolesTab,
  parameters: policyParameters('/policy/roles'),
  decorators: withPolicy(),
  args: {
    ...permissionExample,
    initialRoles: [
      ...ROLES,
      {
        ...ROLES[1],
        id: 'observer',
        role: 'run-observer',
        scopes: agentScopes.filter((s) => s.endsWith(':read')),
      },
    ],
    initialError: null,
  },
};
export default meta;
type Story = StoryObj<typeof RolesTab>;
export const Default: Story = {};
