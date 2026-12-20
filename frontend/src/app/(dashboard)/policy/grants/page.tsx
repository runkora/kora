import { loadErrorMessage } from '@runkora/lib/load-error';
import { permissionDirectory } from '../_services/permission-directory';
import { getSession, isSessionValid } from '@runkora/server/session';
import {
  fetchAllGrants,
  fetchPermissionVocabulary,
  fetchEffectiveScopes,
} from '../_services/policy-server';
import { toScopeOption } from '@runkora/components/scope-option';
import { hasScopeCovering } from '@runkora/lib/permissions';
import { fetchPATAttribution, fetchUsersByIDs } from '@runkora/server/services/tokens-server';
import { resolveUserDisplayNames } from '@runkora/server/services/identity-server';
import type { PATGrantAttribution } from '@runkora/server/services/tokens-server';
import { listSources } from '@runkora/server/triggers-client';
import { GrantsTab } from '../_components/grants-tab';
import type { Grant } from '../_types';
import { SOURCE_PRINCIPAL_PREFIX } from '../_utils/grant-identity';
import type { GrantSource } from '../_utils/grant-identity';

import { ASSIGNMENTS_PER_PAGE } from '../_utils/collection-page-size';

async function grantRecipients(token: string, ids: string[], viewerScopes: string[]) {
  if (hasScopeCovering(viewerScopes, 'identity:users:read')) {
    const profiles = await fetchUsersByIDs(token, ids);
    if (profiles.ok) {
      const wanted = new Set(ids);
      return Object.fromEntries(
        profiles.users
          .filter((u) => wanted.has(u.id))
          .map((u) => [u.id, { id: u.id, display_name: u.display_name, email: u.email }]),
      );
    }
  }
  // Readers without directory access may still resolve the names of known IDs.
  const names = await resolveUserDisplayNames(token, ids);
  return Object.fromEntries(
    [...names].map(([id, display_name]) => [id, { id, display_name, email: '' }]),
  );
}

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

export default async function GrantsPage() {
  const session = await getSession();
  if (!isSessionValid(session)) {
    return (
      <GrantsTab
        initialGrants={[]}
        availableScopes={[]}
        patAttribution={{}}
        userAttribution={{}}
        initialError="Not authenticated"
        limit={ASSIGNMENTS_PER_PAGE}
      />
    );
  }

  const [grantsResult, vocabResult, viewer] = await Promise.all([
    fetchAllGrants(session.accessToken, session.tenantId),
    fetchPermissionVocabulary(session.accessToken),
    fetchEffectiveScopes(session.accessToken),
  ]);

  const grants = grantsResult.ok ? grantsResult.data : [];
  const vocabulary = vocabResult.ok ? (vocabResult.data.scopes ?? []) : [];
  const viewerScopes = viewer.ok ? (viewer.data.scopes ?? []) : undefined;
  const scopes = vocabulary.map((s) => s.scope);
  const scopeOptions = vocabulary.map(toScopeOption);
  const error = grantsResult.ok ? null : loadErrorMessage(grantsResult.status, 'direct grants');

  const patIds = grants.filter((g) => g.principal_type === 'PAT').map((g) => g.principal_id);
  const humanIds = grants.filter((g) => g.principal_type === 'HUMAN').map((g) => g.principal_id);

  const [attributionResult, userAttribution, sourceAttribution, integrations] = await Promise.all([
    fetchPATAttribution(session.accessToken, patIds),
    grantRecipients(session.accessToken, humanIds, viewerScopes ?? []),
    loadSourceAttribution(session.accessToken, grants),
    permissionDirectory(session.accessToken, scopes, viewerScopes ?? []),
  ]);

  const patAttribution: Record<string, PATGrantAttribution> = attributionResult.ok
    ? attributionResult.attribution
    : {};

  return (
    <GrantsTab
      initialGrants={grants}
      availableScopes={scopes}
      integrations={integrations}
      scopesError={
        vocabResult.ok ? null : loadErrorMessage(vocabResult.status, 'the scope vocabulary')
      }
      viewerScopes={viewerScopes}
      scopeOptions={scopeOptions}
      patAttribution={patAttribution}
      userAttribution={userAttribution}
      sourceAttribution={sourceAttribution}
      initialError={error}
      limit={ASSIGNMENTS_PER_PAGE}
    />
  );
}
