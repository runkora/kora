import type { Integration, IntegrationFault, IntegrationProvider, MemberRow } from '../_types';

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

/** One integration, from the few things the stories vary. */
export function buildIntegration({
  name,
  provider,
  account = provider === 'github' ? 'example-org' : 'Engineering',
  fault,
  linked = provider === 'github' ? 8 : 10,
  byEmail = 0,
  triggers = true,
}: IntegrationParams): Integration {
  const members = PEOPLE.map((person, i): MemberRow => {
    const handle = person.toLowerCase().replace(' ', '.');
    const isLinked = i < linked;
    // GitHub shows a login. Slack shows the display name, never the user id.
    const outsideName = provider === 'github' ? handle.replace('.', '-') : person;
    return {
      name: person,
      email: `${handle}@example.org`,
      account: isLinked ? outsideName : null,
      method: !isLinked ? null : i >= linked - byEmail ? 'email' : 'link',
      linkedAt: isLinked
        ? new Date(Date.now() - (i * 5 + 2) * DAY - i * 3 * HOUR).toISOString()
        : null,
    };
  });
  return {
    name,
    provider,
    account,
    ...(fault !== undefined && { fault: faultOf(fault, name) }),
    triggers: triggers ? USED_BY[provider].triggers : 0,
    agents: USED_BY[provider].agents,
    members,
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

export const DEFAULT_INTEGRATIONS: Integration[] = [GITHUB, SLACK, SLACK_NEEDS_SETUP];

function many(
  name: string,
  account: string,
  linked: number,
  fault?: IntegrationFault['kind'],
): Integration {
  const provider = name.startsWith('github') ? 'github' : 'slack';
  return buildIntegration({ name, provider, account, linked, fault });
}

/** Twelve integrations with long names and every fault. */
export const MANY_INTEGRATIONS: Integration[] = [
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
