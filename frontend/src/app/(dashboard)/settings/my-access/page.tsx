import { Text } from '@runkora/hades';
import { getSession, isSessionValid } from '@runkora/server/session';
import { fetchScopesExplain } from '@runkora/server/services/policy-authz-server';
import { fetchEffectiveScopes } from '../../policy/_services/policy-server';
import { MyAccess } from '../../profile/_components/my-access';

export default async function MyAccessPage() {
  const session = await getSession();
  if (!isSessionValid(session))
    return <Text color="status-error">Session expired. Sign in again.</Text>;
  const [explain, effective] = await Promise.all([
    fetchScopesExplain(session.accessToken),
    fetchEffectiveScopes(session.accessToken),
  ]);
  return (
    <MyAccess
      explain={explain}
      entries={effective.ok ? effective.data.entries : undefined}
      fallback={effective.ok ? effective.data.scopes : undefined}
    />
  );
}
