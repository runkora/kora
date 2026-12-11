// RSC: loads the tenant's usage of each limit so the page renders with real data. The page only
// reads; limits are set on the KoraTenant by the install operator.

import { loadErrorMessage } from '@runkora/lib/load-error';
import { getSession, isSessionValid } from '@runkora/server/session';
import { loadTenantUsage } from './_services/limits-server';
import { LimitsView } from './_components/limits-view';

/** Failures a later refresh can clear: a server fault, a timeout or a rate limit. */
function isTransient(status: number): boolean {
  return status >= 500 || status === 408 || status === 429;
}

export default async function LimitsRoute() {
  const session = await getSession();
  const result = isSessionValid(session)
    ? await loadTenantUsage(session.accessToken)
    : ({ ok: false, status: 401, message: loadErrorMessage(401, 'the tenant limits') } as const);

  return (
    <LimitsView
      usage={result.ok ? result.data.usage : null}
      configured={result.ok ? result.data.configured : {}}
      error={result.ok ? null : result.message}
      transient={!result.ok && isTransient(result.status)}
    />
  );
}
