/**
 * @tier 3 · triggers-scoped. How each source provider is shown, and which
 * providers the wizard creates a source for. GitHub, Slack, Plane, GitLab and
 * Atlassian sources come from a declared Integration.
 */

import type { IconName } from '@runkora/hades';
import type { SourceCategory } from '../_types';
import { GENERIC_PROVIDER } from './generic-source';

const SLACK_PROVIDER = 'slack';

/** Each provider's display name. A provider the wizard creates sources for also has its card's description and icon. */
export const PROVIDERS: { id: string; name: string; description?: string; icon?: IconName }[] = [
  {
    id: 'github',
    name: 'GitHub',
    description: 'Repository and organisation webhooks, verified by HMAC signature.',
    icon: 'code-2',
  },
  {
    id: 'alertmanager',
    name: 'Prometheus Alertmanager',
    description: 'Alert notifications, verified by bearer token.',
    icon: 'bell',
  },
  {
    id: GENERIC_PROVIDER,
    name: 'Generic webhook',
    description:
      'Any system that signs webhooks with a bearer token, HMAC-SHA256 or Standard Webhooks.',
    icon: 'webhook',
  },
  {
    id: SLACK_PROVIDER,
    name: 'Slack',
    description: 'Mentions and direct messages to a Slack app, verified by its signing secret.',
    icon: 'send',
  },
  {
    id: 'plane',
    name: 'Plane',
  },
  {
    id: 'gitlab',
    name: 'GitLab',
  },
  {
    id: 'atlassian',
    name: 'Atlassian',
  },
];

/** The providers the wizard creates a source for. */
export const NEW_SOURCE_PROVIDERS = PROVIDERS.filter(
  (p) => p.id === 'alertmanager' || p.id === GENERIC_PROVIDER,
);

/** An example of sender ids, per source category, for the sender restriction field. */
export const SENDER_ID_EXAMPLE: Record<SourceCategory, string> = {
  webhook: 'octocat, hubot',
  chat: 'U012AB3CD, U045EF6GH',
};

/** A provider's display name; an unknown provider shows its id. */
export function providerName(id: string): string {
  return PROVIDERS.find((p) => p.id === id)?.name ?? id;
}
