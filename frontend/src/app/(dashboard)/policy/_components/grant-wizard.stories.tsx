import type { Meta, StoryObj } from '@storybook/react';
import { GrantWizard } from './grant-wizard';
import { AVAILABLE_SCOPES, GRANTS } from './policy-mock-data';

/**
 * Create a direct grant for a person or edit its scopes. Editing keeps
 * the original person and skips user selection.
 */
const meta: Meta<typeof GrantWizard> = {
  title: 'Pages/Policy/Grant wizard',
  component: GrantWizard,
  parameters: { layout: 'fullscreen' },
  args: { availableScopes: AVAILABLE_SCOPES, onClose: () => undefined, onSaved: () => undefined },
};

export default meta;
type Story = StoryObj<typeof GrantWizard>;

export const Create: Story = {};
export const Edit: Story = {
  args: { grant: GRANTS.find((g) => g.principal_type === 'HUMAN')! },
};
