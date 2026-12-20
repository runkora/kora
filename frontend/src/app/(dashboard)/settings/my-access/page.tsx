import { permissionDirectory } from '../../policy/_services/permission-directory';
import { Text } from '@runkora/hades';
import { getSession, isSessionValid } from '@runkora/server/session';
import { fetchScopesExplain } from '@runkora/server/services/policy-authz-server';
import { fetchEffectiveScopes } from '../../policy/_services/policy-server';
import { MyAccess } from '../../profile/_components/my-access';

export default async function MyAccessPage({
  searchParams,
}: {
  searchParams: Promise<{ scope?: string | string[] }>;
}) {
  const session = await getSession();
  if (!isSessionValid(session))
    return <Text color="status-error">Session expired. Sign in again.</Text>;
  const [explain, effective, { scope }] = await Promise.all([
    fetchScopesExplain(session.accessToken),
    fetchEffectiveScopes(session.accessToken),
    searchParams,
  ]);
  return (
    <MyAccess
      requestedScope={typeof scope === 'string' && scope.length <= 255 ? scope.trim() : undefined}
      integrations={
        explain.ok && effective.ok
          ? await permissionDirectory(
              session.accessToken,
              explain.data.effective_scopes,
              effective.data.scopes,
            )
          : undefined
      }
      explain={explain}
      entries={effective.ok ? effective.data.entries : undefined}
      fallback={effective.ok ? effective.data.scopes : undefined}
    />
  );
}
