// RSC: loads the tenant's usage of each limit so the page renders with real data. The page only
// reads; limits are set on the KoraTenant by the install operator.

import { getSession, isSessionValid } from '@runkora/server/session';
import { loadTenantUsage } from './_services/limits-server';
import { LimitsPage } from './_components/limits-page';
import { UsageRefresher } from './_components/usage-refresher';

export default async function LimitsRoute() {
  const session = await getSession();
  const result = isSessionValid(session)
    ? await loadTenantUsage(session.accessToken)
    : ({ ok: false, status: 401, message: 'Session expired. Sign in again.' } as const);

  return (
    <>
      <UsageRefresher />
      <LimitsPage
        usage={result.ok ? result.data.usage : null}
        configured={result.ok ? result.data.configured : {}}
        error={result.ok ? null : result.message}
      />
    </>
  );
}
