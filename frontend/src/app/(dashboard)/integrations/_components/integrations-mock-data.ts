import type { MockRequest, MockRoutes } from '@runkora/storybook/mock-api';
import type {
  Integration,
  IntegrationFault,
  IntegrationLinkCounts,
  IntegrationMember,
  IntegrationMembersResponse,
  IntegrationProvider,
} from '@runkora/shared/api';
import { MEMBERS_PAGE_SIZE } from '../_types';
import type { IntegrationsList } from '../_types';

const HOUR = 60 * 60_000;
const DAY = 24 * HOUR;

/** The tenant's members. */
const PEOPLE = [
  'Dev Operator',
  'Dana Lee',
  'Sam Carter',
  'Alex Morgan',
  'Jamie Fox',
  'Chris Young',
  'Pat Kelly',
  'Robin Hill',
  'Kim Wells',
  'Jo Baker',
  'Max Reed',
  'Ali Shaw',
];

/** How many triggers and agents use an integration of each provider in the mock tenant. */
const USED_BY: Record<IntegrationProvider, { triggers: number; agents: number }> = {
  github: { triggers: 5, agents: 5 },
  slack: { triggers: 2, agents: 2 },
  plane: { triggers: 3, agents: 2 },
  gitlab: { triggers: 4, agents: 3 },
  atlassian: { triggers: 3, agents: 3 },
};

function faultOf(kind: IntegrationFault['kind'], name: string): IntegrationFault {
  switch (kind) {
    case 'needs_setup':
      return {
        kind,
        reason: 'Trigger source has no signing secret',
        message: `Trigger source ${name} is waiting for a signing secret: Secret ${name} has no key signingSecret.`,
      };
    case 'invalid_manifest':
      return {
        kind,
        reason: 'spec.github.installationId must be greater than 0',
        message:
          'The declared resource was refused: spec.github.installationId must be greater than 0. The last accepted version still runs.',
      };
    case 'out_of_sync':
      return {
        kind,
        reason: 'Connection not updated',
        message: `Connection ${name} was not updated: a Connection with that name exists and does not belong to this integration.`,
      };
    case 'failing':
      return {
        kind,
        reason: 'MCP server is unreachable',
        message: `MCP server ${name} is unreachable: its tools were last listed 2 hours ago.`,
      };
  }
}

export interface IntegrationParams {
  name: string;
  provider: IntegrationProvider;
  /** The outside account in the provider's noun. */
  account?: string;
  fault?: IntegrationFault['kind'];
  /** How many of the tenant's members have an account linked. */
  linked?: number;
  /** How many of the linked were matched by email. */
  byEmail?: number;
  /** False leaves the integration with no trigger using it. */
  triggers?: boolean;
}

/** An integration as the API returns it, with the tenant's members and their link to it. */
export interface MockIntegration {
  integration: Integration;
  people: { members: IntegrationMember[]; linked: number };
}

/** One integration and its people, from the few things the stories vary. */
export function buildIntegration({
  name,
  provider,
  account = provider === 'github' ? 'example-org' : 'Engineering',
  fault,
  linked = provider === 'github' ? 8 : 10,
  byEmail = 0,
  triggers = true,
}: IntegrationParams): MockIntegration {
  const members = PEOPLE.map((person, i): IntegrationMember => {
    const handle = person.toLowerCase().replace(' ', '.');
    const member = { id: `usr_${handle}`, email: `${handle}@example.org`, display_name: person };
    if (i >= linked) return { ...member, method: null };
    return {
      ...member,
      // GitHub shows a login. Slack shows the display name, never the user id.
      external_display_name: provider === 'github' ? handle.replace('.', '-') : person,
      method: i >= linked - byEmail ? 'email' : 'link',
      linked_at: new Date(Date.now() - (i * 5 + 2) * DAY - i * 3 * HOUR).toISOString(),
    };
  });
  return {
    integration: {
      name,
      provider,
      display_name: account,
      repository: 'github.com/example-org/platform-config',
      trigger_source: name,
      connection: provider === 'github' ? name : '',
      mcp_server: provider === 'github' ? name : '',
      webhook_path: '/api/v1/webhooks/0b6c1a52-7f0e-4c0b-9a55-0c0a4f1f2a11',
      account_linking: { enabled: true, email_matching: byEmail > 0 },
      triggers: triggers ? USED_BY[provider].triggers : 0,
      agents: USED_BY[provider].agents,
      ...(fault !== undefined && { fault: faultOf(fault, name) }),
    },
    people: { members, linked: Math.min(linked, PEOPLE.length) },
  };
}

export const GITHUB = buildIntegration({ name: 'github-example-org', provider: 'github' });

export const SLACK = buildIntegration({ name: 'slack-engineering', provider: 'slack', byEmail: 3 });

export const SLACK_NEEDS_SETUP = buildIntegration({
  name: 'slack-support',
  provider: 'slack',
  account: 'Support',
  fault: 'needs_setup',
  triggers: false,
  linked: 0,
});

export const DEFAULT_INTEGRATIONS: MockIntegration[] = [GITHUB, SLACK, SLACK_NEEDS_SETUP];

function many(
  name: string,
  account: string,
  linked: number,
  fault?: IntegrationFault['kind'],
): MockIntegration {
  const provider = name.startsWith('github') ? 'github' : 'slack';
  return buildIntegration({ name, provider, account, linked, fault });
}

/** Twelve integrations with long names and every fault. */
export const MANY_INTEGRATIONS: MockIntegration[] = [
  GITHUB,
  many('github-example-org-open-source-and-community-repositories', 'example-org-oss', 6),
  many('github-sandbox', 'example-org-sandbox', 9),
  SLACK,
  SLACK_NEEDS_SETUP,
  many('slack-customer-success-shared-channels-emea-and-apac', 'Customer Success', 11),
  many('github-data-platform', 'example-org-data', 5, 'failing'),
  many('slack-incidents', 'Incidents', 8),
  many('github-mobile', 'example-org-mobile', 3, 'invalid_manifest'),
  many('slack-leadership', 'Leadership', 0),
  many('github-infrastructure-live', 'example-org-infra', 10, 'out_of_sync'),
  many('slack-partners', 'Partners', 4),
];

/** The list the BFF returns for these integrations. `people: false` is a reader who cannot see the tenant's people. */
export function listOf(rows: MockIntegration[], people = true): IntegrationsList {
  const linkCounts: IntegrationLinkCounts = {
    members: PEOPLE.length,
    linked: Object.fromEntries(rows.map((row) => [row.integration.name, row.people.linked])),
  };
  return {
    integrations: rows.map((row) => row.integration),
    linkCounts: people ? linkCounts : null,
  };
}

/** A BFF failure with the status a story needs. */
export function failure(status: number): Response {
  return new Response(JSON.stringify({ code: 'error', message: 'error' }), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

/** One page of members as identity answers it: searched, filtered, in name order. */
export function membersPage(
  { people }: MockIntegration,
  query: URLSearchParams,
): IntegrationMembersResponse {
  const search = (query.get('search') ?? '').toLowerCase();
  const state = query.get('state');
  const page = Number(query.get('page') ?? '1');
  const matches = people.members
    .filter((m) => `${m.display_name} ${m.email}`.toLowerCase().includes(search))
    .filter((m) => !state || (state === 'linked') === (m.method !== null))
    .sort((a, b) => a.display_name.localeCompare(b.display_name));
  return {
    members: matches.slice((page - 1) * MEMBERS_PAGE_SIZE, page * MEMBERS_PAGE_SIZE),
    total: matches.length,
    linked: people.linked,
    page,
    limit: MEMBERS_PAGE_SIZE,
  };
}

/** The BFF routes of one integration's page. */
export function detailRoutes(mock: MockIntegration): MockRoutes {
  return {
    'GET /api/integrations/:name': { data: mock.integration },
    'GET /api/integrations/:name/members': ({ url }: MockRequest) => ({
      data: membersPage(mock, url.searchParams),
    }),
  };
}
