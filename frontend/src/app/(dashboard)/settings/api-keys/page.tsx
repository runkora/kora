import { Text } from '@runkora/hades';
import { getSession, isSessionValid } from '@runkora/server/session';
import { listPATsFromIdentity } from '@runkora/server/services/identity-server';
import { fetchEffectiveScopes } from '../../policy/_services/policy-server';
import { scopeOptionsFor } from '@runkora/components/scope-option';
import { hasScopeCovering } from '@runkora/lib/permissions';
import { loadIntegrationDirectory } from '../../integrations/_services/integrations-server';
import { KeysTab } from './_components/keys-tab';

export default async function ApiKeysPage() {
  const session = await getSession();
  if (!isSessionValid(session)) {
    return <Text color="status-error">Session expired. Sign in again.</Text>;
  }
  const { accessToken, user } = session;
  const [tokens, permissions] = await Promise.all([
    listPATsFromIdentity(accessToken),
    fetchEffectiveScopes(accessToken),
  ]);
  // The caller's own entries include descriptions without requiring access to the tenant vocabulary.
  const scopes = permissions.ok ? (permissions.data.scopes ?? []) : null;
  const entries = permissions.ok ? (permissions.data.entries ?? []) : [];

  // Integration names are optional. A caller without list access can still compose a key.
  const integrations =
    scopes &&
    hasScopeCovering(scopes, 'platform:integrations:read') &&
    scopes.some((scope) => /^(connection|mcp):/.test(scope))
      ? await loadIntegrationDirectory(accessToken).catch(() => undefined)
      : undefined;

  return (
    <KeysTab
      integrations={integrations?.map(
        ({ name, provider, display_name, connection, mcp_server }) => ({
          name,
          provider,
          display_name,
          connection,
          mcp_server,
        }),
      )}
      email={user.email}
      tokens={tokens}
      effectiveScopes={scopes}
      scopeOptions={scopeOptionsFor(scopes ?? [], entries)}
    />
  );
}
