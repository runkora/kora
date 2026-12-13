/**
 * Mock data for the profile page stories: the signed-in operator, their linked
 * accounts, their permissions by role and grant, and active and expired API keys.
 */

import type { ListPATsResult } from '@runkora/server/services/identity-server';
import type { IntegrationLink, PAT, ScopesExplainResponse } from '@runkora/shared/api';

const DAY = 24 * 60 * 60 * 1000;
const iso = (offsetMs: number): string => new Date(Date.now() + offsetMs).toISOString();

export const PRINCIPAL_ID = 'usr_42b7e9c1';
export const TENANT_ID = 'ten_8f3a21';

/** The person as identity returns them. */
export const PERSON = {
  name: 'Dev Operator',
  email: 'dev@kora.example',
  principalId: PRINCIPAL_ID,
  tenantId: TENANT_ID,
};

/** GitHub linked, Slack not. */
export const LINKS: IntegrationLink[] = [
  {
    integration: 'github-example-org',
    provider: 'github',
    display_name: 'example-org',
    state: 'linked',
    external_display_name: 'dev-operator',
    linked_at: iso(-2 * DAY),
  },
  {
    integration: 'slack-engineering',
    provider: 'slack',
    display_name: 'Engineering',
    state: 'none',
  },
];

/** Slack matches the person by email until they link. */
export const LINKS_MATCHED_BY_EMAIL: IntegrationLink[] = LINKS.map((link) =>
  link.provider === 'slack'
    ? { ...link, state: 'email', external_display_name: 'Dev Operator' }
    : link,
);

export const LINKS_NONE: IntegrationLink[] = LINKS.map(
  ({ integration, provider, display_name }) => ({
    integration,
    provider,
    display_name,
    state: 'none',
  }),
);

const ADMIN_SCOPES = [
  'platform:agents:read',
  'platform:agents:write',
  'platform:runs:read',
  'platform:runs:write',
  'platform:grants:read',
  'platform:roles:read',
  'platform:vocabulary:read',
];

const OPERATOR_SCOPES = ['platform:agents:read', 'platform:runs:read', 'inference:invoke'];

const GRANT_SCOPES = ['platform:triggers:read', 'platform:triggers:write', 'platform:budgets:read'];

export const EXPLAIN: ScopesExplainResponse = {
  principal_type: 'user',
  principal_id: PRINCIPAL_ID,
  tenant_id: TENANT_ID,
  from_roles: [
    { role: 'platform-admin', scopes: ADMIN_SCOPES },
    { role: 'agent-operator', scopes: OPERATOR_SCOPES },
  ],
  from_grants: [{ grant_id: 'grt_7c20e5a4', scopes: GRANT_SCOPES }],
  effective_scopes: [...new Set([...ADMIN_SCOPES, ...OPERATOR_SCOPES, ...GRANT_SCOPES])],
  evaluated_at: iso(0),
};

/** No roles or grants: the permissions table is empty. */
export const EXPLAIN_EMPTY: ScopesExplainResponse = {
  ...EXPLAIN,
  from_roles: [],
  from_grants: [],
  effective_scopes: [],
};

export const EXPLAIN_FAILED = {
  ok: false as const,
  status: 502,
  message: 'Failed to reach policy authorization API',
};

const pat = (
  id: string,
  name: string,
  scopes: string[],
  createdAgo: number,
  expiresIn: number,
): PAT => ({
  id,
  name,
  scopes,
  created_at: iso(-createdAgo),
  expires_at: iso(expiresIn),
  revoked_at: null,
});

export const TOKENS: PAT[] = [
  pat(
    'pat_91d2a7',
    'ci-release-bot',
    ['platform:agents:read', 'platform:runs:write'],
    40 * DAY,
    50 * DAY,
  ),
  pat('pat_4be803', 'laptop-cli', ['inference:invoke', 'platform:agents:read'], 12 * DAY, 78 * DAY),
  pat('pat_c6f1d0', 'grafana-exporter', ['platform:runs:read'], 120 * DAY, -30 * DAY),
  pat('pat_0a77be', 'local-dev', [], 3 * DAY, 87 * DAY),
];

export const TOKENS_OK: ListPATsResult = { ok: true, tokens: TOKENS };
export const TOKENS_EMPTY: ListPATsResult = { ok: true, tokens: [] };
export const TOKENS_FAILED: ListPATsResult = {
  ok: false,
  status: 503,
  message: 'identity service unavailable',
};
