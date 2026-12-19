import type { Meta, StoryObj } from '@storybook/react';
import { GrantWizard } from './create-grant-wizard';
import { AVAILABLE_SCOPES } from './policy-mock-data';

/**
 * The human-only create wizard: user, scopes, review, then a confirmation. It
 * offers no other principal type.
 */
const meta: Meta<typeof GrantWizard> = {
  title: 'Pages/Policy/Create grant wizard',
  component: GrantWizard,
  parameters: { layout: 'fullscreen' },
  args: { availableScopes: AVAILABLE_SCOPES, onClose: () => undefined, onSaved: () => undefined },
};

export default meta;
type Story = StoryObj<typeof GrantWizard>;

export const Default: Story = {};
