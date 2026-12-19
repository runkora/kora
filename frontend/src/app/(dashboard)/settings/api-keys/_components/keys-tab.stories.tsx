import type { Meta, StoryObj } from '@storybook/react';
import { dashboardPage, MOCK_USER } from '@runkora/storybook/dashboard-frame';
import { APP_ROUTES } from '@runkora/lib/routing';
import { EFFECTIVE_SCOPES, PATS } from '../../../model-gateway/_components/gateway-mock-data';
import { KeysTab } from './keys-tab';

const meta: Meta<typeof KeysTab> = {
  title: 'Pages/Settings/API keys',
  component: KeysTab,
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: APP_ROUTES.apiKeys } },
  },
  decorators: [dashboardPage({})],
  args: {
    email: MOCK_USER.email,
    tokens: { ok: true, tokens: PATS },
    effectiveScopes: EFFECTIVE_SCOPES,
    scopeOptions: [],
  },
};
export default meta;
type Story = StoryObj<typeof KeysTab>;

export const Default: Story = {};
export const FirstKey: Story = { args: { tokens: { ok: true, tokens: [] } } };
export const Unavailable: Story = {
  args: { tokens: { ok: false, status: 503, message: 'Unavailable' } },
};
export const PermissionsUnavailable: Story = { args: { effectiveScopes: null } };
