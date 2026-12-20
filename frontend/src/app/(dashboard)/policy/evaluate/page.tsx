import Link from 'next/link';
import { APP_ROUTES } from '@runkora/lib/routing';
import { Anchor, Text } from '@runkora/hades';
import { toScopeOption } from '@runkora/components/scope-option';
import { loadErrorMessage } from '@runkora/lib/load-error';
import { getSession, isSessionValid } from '@runkora/server/session';
import { resolveUserDisplayNames } from '@runkora/server/services/identity-server';
import { listSources, listTriggers } from '@runkora/server/triggers-client';
import { agentNameFromPrincipalId } from '@runkora/utils';
import {
  fetchGrants,
  fetchScopesExplain,
  fetchVocabulary,
  fetchRoles,
} from '../_services/policy-server';
import { EvaluateTab } from '../_components/evaluate-tab';
import { SOURCE_PRINCIPAL_PREFIX } from '../_utils/grant-identity';
import type { Grant } from '../_types';

interface Props {
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}

// Keep the list bounded. A grant link or manual ID can still address any principal.
async function namedPrincipals(
  token: string,
  grants: Pick<Grant, 'principal_type' | 'principal_id'>[],
) {
  const people = grants.filter((g) => g.principal_type === 'HUMAN').map((g) => g.principal_id);
  const services = grants.filter((g) => g.principal_type === 'SERVICE').map((g) => g.principal_id);
  // Trigger endpoints independently enforce triggers:read for the caller.
  const [names, sources, rules] = await Promise.all([
    resolveUserDisplayNames(token, people),
    services.some((id) => id.startsWith(SOURCE_PRINCIPAL_PREFIX))
      ? listSources(token).catch(() => [])
      : [],
    services.some((id) => id.startsWith('trigger:'))
      ? listTriggers(token)
          .then((res) => res.triggers)
          .catch(() => [])
      : [],
  ]);
  const serviceNames = new Map<string, string>();
  for (const source of sources) serviceNames.set(SOURCE_PRINCIPAL_PREFIX + source.id, source.name);
  for (const rule of rules) serviceNames.set('trigger:' + rule.id, rule.name);

  return grants.flatMap(({ principal_type: type, principal_id: id }) => {
    // The explanation endpoint accepts humans, agents and services only.
    if (type === 'PAT') return [];
    const label =
      type === 'HUMAN'
        ? names.get(id)
        : type === 'SERVICE'
          ? serviceNames.get(id)
          : agentNameFromPrincipalId(id);
    return [{ type, id, label: label || id }];
  });
}

export default async function EvaluatePage({ searchParams }: Props) {
  const session = await getSession();
  if (!isSessionValid(session)) {
    return <Text color="status-error">Session expired. Sign in again.</Text>;
  }
  const { accessToken, tenantId, user } = session;
  const { principal_type: type, principal_id: id, scope } = await searchParams;
  const target =
    (type === 'HUMAN' || type === 'AGENT' || type === 'SERVICE') &&
    typeof id === 'string' &&
    id.trim()
      ? ({ type, id: id.trim() } as const)
      : undefined;
  if ((type !== undefined || id !== undefined) && !target) {
    return (
      <Text color="status-error">
        Invalid principal. Open{' '}
        <Anchor asChild>
          <Link href={APP_ROUTES.policy.evaluate}>Check access</Link>
        </Anchor>{' '}
        and choose a person, agent or trigger.
      </Text>
    );
  }

  const [explain, vocabulary, roles, grants] = await Promise.all([
    fetchScopesExplain(accessToken, target?.type, target?.id),
    fetchVocabulary(accessToken, tenantId),
    fetchRoles(accessToken, tenantId),
    fetchGrants(accessToken, tenantId, 1, 100),
  ]);
  const list = grants.ok ? (grants.data.grants ?? []) : [];
  const principals = await namedPrincipals(
    accessToken,
    target && explain.ok
      ? [...list, { principal_type: target.type, principal_id: target.id }]
      : list,
  );
  const options = vocabulary.ok ? (vocabulary.data.scopes ?? []).map(toScopeOption) : [];
  const initialScope = typeof scope === 'string' ? scope : '';
  return (
    <EvaluateTab
      key={JSON.stringify([tenantId, user.sub, target, initialScope])}
      target={target ?? { type: 'HUMAN', id: user.sub }}
      callerId={user.sub}
      principals={principals}
      principalHint={
        !grants.ok
          ? grants.status === 403
            ? undefined
            : 'Could not load direct grants. Enter a principal ID instead.'
          : grants.data.total > list.length
            ? `Showing the first ${list.length} direct grants. Enter an ID for anyone missing.`
            : undefined
      }
      initialExplain={explain.ok ? explain.data : null}
      initialScope={initialScope}
      availableScopes={options}
      availableRoles={roles.ok ? (roles.data.roles ?? []).map((r) => r.role) : []}
      initialError={
        explain.ok ? null : loadErrorMessage(explain.status, 'this principal’s permissions')
      }
      scopesError={
        vocabulary.ok ? undefined : loadErrorMessage(vocabulary.status, 'the scope reference')
      }
      rolesError={roles.ok ? undefined : loadErrorMessage(roles.status, 'roles')}
    />
  );
}
