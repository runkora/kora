import { Text } from '@runkora/hades';
import { APP_ROUTES, PROFILE_LINK } from '@runkora/lib/routing';
import { getSession, isSessionValid } from '@runkora/server/session';
import { redirect } from 'next/navigation';
import { tenantOptions } from '@runkora/server/auth-config';
import { fetchUserProfile } from './_services/profile-server';
import { ProfilePage } from './_components/profile-page';

interface ProfileRouteProps {
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}

export default async function ProfileRoute({ searchParams }: ProfileRouteProps) {
  const session = await getSession();

  if (!isSessionValid(session)) {
    return <Text color="status-error">Session expired. Sign in again.</Text>;
  }

  // A provider sign-in started before the move can still return to Profile.
  const params = await searchParams;
  for (const key of [PROFILE_LINK.error, PROFILE_LINK.linked]) {
    const value = params[key];
    if (typeof value === 'string') {
      redirect(APP_ROUTES.connectedAccounts + '?' + new URLSearchParams({ [key]: value }));
    }
  }
  const profile = await fetchUserProfile(session.accessToken, session.user.sub);

  return (
    <ProfilePage
      // The session stands in for the person when identity is unavailable.
      name={profile.ok ? profile.data.display_name : session.user.name}
      email={profile.ok ? profile.data.email : session.user.email}
      principalId={session.user.sub}
      tenantId={session.tenantId}
      tenants={tenantOptions(session)}
    />
  );
}
