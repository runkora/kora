/**
 * /api/analytics/started-by: the usage of runs an integration's trigger started, per person the
 * trigger's sender was matched to.
 *
 * GET ?days=7|30|90  200 { data: StartedByUsageResponse }
 *                    401 { code: 'unauthorized', message }
 *                    4xx, 502 { code: 'upstream_error', message }
 *
 * Requires platform:analytics:read and checks days, both in the inference gateway.
 */
import 'server-only';

import { type NextRequest, NextResponse } from 'next/server';
import { withAuth } from '@runkora/server/route-helpers';
import { fetchStartedByFromGateway } from '../../../(dashboard)/model-gateway/_services/analytics-server';

export const GET = withAuth(async (req: NextRequest, session) => {
  const result = await fetchStartedByFromGateway(
    session.accessToken,
    req.nextUrl.searchParams.get('days'),
  );
  if (!result.ok) {
    return NextResponse.json(
      { code: 'upstream_error', message: result.message },
      { status: result.status >= 500 ? 502 : result.status },
    );
  }
  return NextResponse.json({ data: result.data });
});
