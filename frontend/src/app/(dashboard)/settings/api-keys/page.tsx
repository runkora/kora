import { Text } from '@runkora/hades';
import { getSession, isSessionValid } from '@runkora/server/session';
import { listPATsFromIdentity } from '@runkora/server/services/identity-server';
import { fetchEffectiveScopes } from '../../policy/_services/policy-server';
import { scopeOptionsFor } from '@runkora/components/scope-option';
import { permissionDirectory } from '../../policy/_services/permission-directory';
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

  const integrations = await permissionDirectory(accessToken, scopes ?? [], scopes ?? []);
  return (
    <KeysTab
      integrations={integrations}
      email={user.email}
      tokens={tokens}
      effectiveScopes={scopes}
      scopeOptions={scopeOptionsFor(scopes ?? [], entries)}
    />
  );
}
