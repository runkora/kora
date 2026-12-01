/**
 * /api/analytics/started-by: the usage of runs an integration's trigger started, per person the
 * trigger's sender was matched to.
 *
 * GET ?days=7|30|90  200 { data: StartedByUsageResponse }
 *                    401 { code: 'unauthorized', message }
 *                    4xx, 502 { code: 'upstream_error', message }
 *
 * Requires platform:analytics:read, which the inference gateway enforces.
 */
import 'server-only';

import { type NextRequest, NextResponse } from 'next/server';
import { withAuth } from '@runkora/server/route-helpers';
import { fetchStartedByFromGateway } from '../../../(dashboard)/model-gateway/_services/analytics-server';

/** The windows the gateway accepts; anything else asks for 30 days. */
const DAYS = new Set([7, 30, 90]);

export const GET = withAuth(async (req: NextRequest, session) => {
  const asked = Number(req.nextUrl.searchParams.get('days'));
  const result = await fetchStartedByFromGateway(session.accessToken, DAYS.has(asked) ? asked : 30);
  if (!result.ok) {
    return NextResponse.json(
      { code: 'upstream_error', message: result.message },
      { status: result.status >= 500 ? 502 : result.status },
    );
  }
  return NextResponse.json({ data: result.data });
});
