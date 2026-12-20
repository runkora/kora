import { permissionDirectory } from '../_services/permission-directory';
import { getSession, isSessionValid } from '@runkora/server/session';
import {
  fetchGrants,
  fetchPermissionVocabulary,
  fetchEffectiveScopes,
} from '../_services/policy-server';
import { toScopeOption } from '@runkora/components/scope-option';
import { fetchPATAttribution } from '@runkora/server/services/tokens-server';
import { resolveUserDisplayNames } from '@runkora/server/services/identity-server';
import type {
  PATAttributionEntry,
  PATGrantAttribution,
} from '@runkora/server/services/tokens-server';
import { listSources } from '@runkora/server/triggers-client';
import { GrantsTab } from '../_components/grants-tab';
import type { Grant } from '../_types';
import { SOURCE_PRINCIPAL_PREFIX } from '../_utils/grant-identity';
import type { GrantSource } from '../_utils/grant-identity';

const PAGE_LIMIT = 50;

/**
 * The trigger source behind each `trigger-source:<id>` principal on the page. Reading sources
 * needs triggers:read; without it, or on a failure, those grants show their principal id.
 */
async function loadSourceAttribution(
  accessToken: string,
  grants: Grant[],
): Promise<Record<string, GrantSource>> {
  const wanted = grants.some(
    (g) => g.principal_type === 'SERVICE' && g.principal_id.startsWith(SOURCE_PRINCIPAL_PREFIX),
  );
  if (!wanted) return {};
  try {
    const sources = await listSources(accessToken);
    return Object.fromEntries(
      sources.map((s) => [
        `${SOURCE_PRINCIPAL_PREFIX}${s.id}`,
        { name: s.name, ...(s.integration && { integration: s.integration }) },
      ]),
    );
  } catch {
    return {};
  }
}

interface Props {
  searchParams: Promise<{ page?: string }>;
}

export default async function GrantsPage({ searchParams }: Props) {
  const session = await getSession();
  if (!isSessionValid(session)) {
    return (
      <GrantsTab
        initialGrants={[]}
        availableScopes={[]}
        patAttribution={{}}
        userAttribution={{}}
        initialError="Not authenticated"
        page={1}
        limit={PAGE_LIMIT}
        total={0}
      />
    );
  }

  const { page: pageParam } = await searchParams;
  const page = Math.max(1, parseInt(pageParam ?? '1', 10) || 1);

  const [grantsResult, vocabResult, viewer] = await Promise.all([
    fetchGrants(session.accessToken, session.tenantId, page, PAGE_LIMIT),
    fetchPermissionVocabulary(session.accessToken),
    fetchEffectiveScopes(session.accessToken),
  ]);

  const grants = grantsResult.ok ? (grantsResult.data.grants ?? []) : [];
  const total = grantsResult.ok ? (grantsResult.data.total ?? 0) : 0;
  const vocabulary = vocabResult.ok ? (vocabResult.data.scopes ?? []) : [];
  const viewerScopes = viewer.ok ? (viewer.data.scopes ?? []) : undefined;
  const scopes = vocabulary.map((s) => s.scope);
  const scopeOptions = vocabulary.map(toScopeOption);
  const error = !grantsResult.ok
    ? grantsResult.message
    : !vocabResult.ok
      ? 'Failed to load available scopes. Grant creation may be unavailable.'
      : null;

  // Resolve PAT and HUMAN principal IDs to user profiles in parallel.
  // With PAGE_LIMIT=50, IDs are safely under the backend's 100-ID cap.
  const patIds = grants.filter((g) => g.principal_type === 'PAT').map((g) => g.principal_id);
  const humanIds = grants.filter((g) => g.principal_type === 'HUMAN').map((g) => g.principal_id);

  // Names come from the by-id lookup, which needs no directory scope (identity:users:read).
  const [attributionResult, userNames, sourceAttribution, integrations] = await Promise.all([
    fetchPATAttribution(session.accessToken, patIds),
    resolveUserDisplayNames(session.accessToken, humanIds),
    loadSourceAttribution(session.accessToken, grants),
    permissionDirectory(session.accessToken, scopes, viewerScopes ?? []),
  ]);

  const patAttribution: Record<string, PATGrantAttribution> = attributionResult.ok
    ? attributionResult.attribution
    : {};

  const userAttribution: Record<string, PATAttributionEntry> = {};
  for (const [id, displayName] of userNames) {
    userAttribution[id] = { id, email: '', display_name: displayName };
  }

  return (
    <GrantsTab
      initialGrants={grants}
      availableScopes={scopes}
      integrations={integrations}
      scopesError={vocabResult.ok ? null : 'Could not load the scope vocabulary.'}
      viewerScopes={viewerScopes}
      scopeOptions={scopeOptions}
      patAttribution={patAttribution}
      userAttribution={userAttribution}
      sourceAttribution={sourceAttribution}
      initialError={error}
      page={page}
      limit={PAGE_LIMIT}
      total={total}
    />
  );
}
