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

const teams = ['release', 'billing', 'security', 'platform', 'support', 'data'];
const jobs = [
  'auditor',
  'build-monitor',
  'change-reviewer',
  'coordinator',
  'dependency-check',
  'incident-triage',
  'notes-writer',
  'pipeline-watch',
  'qa-assistant',
  'risk-analyst',
  'rollout-monitor',
  'test-runner',
];
const agentScopes = teams.flatMap((team) =>
  jobs.flatMap((job) => {
    const slug = team + '-' + job;
    return [
      'agents:types:' + slug + ':read',
      'agents:runs:' + slug + ':read',
      'agents:runs:' + slug + ':write',
    ];
  }),
);
const metadata = 'connection:github:metadata:read';
const github = ['issues:read', 'pulls:read', 'pulls:write', 'ci:read'].map(
  (s) => 'connection:github:' + s,
);
const tool = 'mcp:github:review_pull_request:use';
const scopes = [
  ...agentScopes,
  metadata,
  ...github,
  tool,
  'mcp:github:list_issues:use',
  'connection:github:read',
  'connection:slack:channels:read',
  'connection:slack:messages:write',
  'mcp:slack:send_message:use',
  'connection:billing:invoices:read',
  'mcp:search:find_documents:use',
  'egress:internal:connect',
  'trigger:fire',
  'triggers:read',
  'platform:integrations:read',
  ...EFFECTIVE_SCOPES.filter((s) => !/^(connection|mcp|egress):/.test(s)),
];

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
    integrations: [
      {
        name: 'github',
        provider: 'github',
        display_name: 'runkora',
        connection: 'github',
        mcp_server: 'github',
      },
      {
        name: 'slack',
        provider: 'slack',
        display_name: 'Engineering',
        connection: 'slack',
        mcp_server: 'slack',
      },
    ],
    effectiveScopes: scopes,
    scopeOptions: scopes.map((scope) => ({
      scope,
      requires:
        scope === tool
          ? ['connection:github:pulls:write']
          : scope === 'mcp:github:list_issues:use'
            ? ['connection:github:issues:read']
            : github.includes(scope)
              ? [metadata]
              : undefined,
    })),
  },
};
