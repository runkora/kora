// RSC: loads the person, their permissions and their API keys. Linked accounts load in the browser.

import { Text } from '@runkora/hades';
import { PROFILE_LINK } from '@runkora/lib/routing';
import { getSession, isSessionValid } from '@runkora/server/session';
import { listPATsFromIdentity } from '@runkora/server/services/identity-server';
import { fetchScopesExplain } from '@runkora/server/services/policy-gateway-server';
import { fetchUserProfile } from './_services/profile-server';
import { ProfilePage } from './_components/profile-page';
import type { LinkNotice } from './_types';

interface ProfileRouteProps {
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}

/** The result of a link sign-in, as the callback route wrote it into the address. */
function linkNotice(params: Record<string, string | string[] | undefined>): LinkNotice | null {
  const linked = params[PROFILE_LINK.linked];
  const error = params[PROFILE_LINK.error];
  if (typeof error === 'string') return { error };
  if (typeof linked === 'string') return { linked };
  return null;
}

export default async function ProfileRoute({ searchParams }: ProfileRouteProps) {
  const session = await getSession();

  if (!isSessionValid(session)) {
    return <Text color="status-error">Session expired. Sign in again.</Text>;
  }

  const [profile, explain, tokens] = await Promise.all([
    fetchUserProfile(session.accessToken, session.user.sub),
    fetchScopesExplain(session.accessToken),
    listPATsFromIdentity(session.accessToken),
  ]);

  return (
    <ProfilePage
      // The session stands in for the person when identity is unavailable.
      name={profile.ok ? profile.data.display_name : session.user.name}
      email={profile.ok ? profile.data.email : session.user.email}
      principalId={session.user.sub}
      tenantId={session.tenantId}
      explain={explain}
      tokens={tokens}
      notice={linkNotice(await searchParams)}
    />
  );
}
