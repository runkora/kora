/**
 * /api/integrations/{name}/members: BFF proxy for the People table.
 *
 * GET 200 { data: IntegrationPeople }
 *     401 { code: 'unauthorized', message }
 *     403 { code, message }  the caller lacks identity:users:read
 *     4xx, 5xx { code, message }  any other upstream refusal or failure
 */
import 'server-only';

import { NextResponse } from 'next/server';
import { withAuth } from '@runkora/server/route-helpers';
import { loadIntegrationPeople } from '../../../../(dashboard)/integrations/_services/integrations-server';

export const GET = withAuth<{ name: string }>(async (_req, session, context) => {
  const { name } = await (context?.params ?? Promise.resolve({ name: '' }));
  return NextResponse.json({ data: await loadIntegrationPeople(session.accessToken, name) });
});
