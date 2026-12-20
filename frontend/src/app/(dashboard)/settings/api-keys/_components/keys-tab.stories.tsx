import { agentScopes, permissionExample } from '@runkora/storybook/permission-example';
import type { Meta, StoryObj } from '@storybook/react';
import {
  dashboardPage,
  MOCK_USER,
  sessionRoutes,
  ALL_NAV_SCOPES,
} from '@runkora/storybook/dashboard-frame';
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
  decorators: [dashboardPage(sessionRoutes([...ALL_NAV_SCOPES, 'events:read']))],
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

export const ManyPermissions: Story = {
  args: {
    tokens: {
      ok: true,
      tokens: [
        {
          ...PATS[0],
          name: 'run-observer',
          revoked_at: null,
          expires_at: '2099-12-31T00:00:00Z',
          scopes: agentScopes.filter((s) => s.endsWith(':read')),
        },
        ...PATS.slice(1),
      ],
    },
    integrations: permissionExample.integrations,
    scopeOptions: permissionExample.scopeOptions,
    effectiveScopes: permissionExample.availableScopes,
  },
};
