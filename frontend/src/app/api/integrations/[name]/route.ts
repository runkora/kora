/**
 * /api/integrations/{name}: BFF proxy for one integration.
 *
 * GET 200 { data: Integration }
 *     401 { code: 'unauthorized', message }
 *     404 { code: 'not_found', message }
 *     4xx, 5xx { code, message }  the upstream refusal or failure
 */
import 'server-only';

import { NextResponse } from 'next/server';
import { withAuth } from '@runkora/server/route-helpers';
import { loadIntegration } from '../../../(dashboard)/integrations/_services/integrations-server';

export const GET = withAuth<{ name: string }>(async (_req, session, context) => {
  const { name } = await (context?.params ?? Promise.resolve({ name: '' }));
  return NextResponse.json({ data: await loadIntegration(session.accessToken, name) });
});
