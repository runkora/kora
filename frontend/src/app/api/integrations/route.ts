/**
 * /api/integrations: BFF proxy for the Integrations list.
 *
 * GET 200 { data: IntegrationsList }
 *     401 { code: 'unauthorized', message }
 *     4xx, 5xx { code, message }  the upstream refusal or failure
 */
import 'server-only';

import { NextResponse } from 'next/server';
import { withAuth } from '@runkora/server/route-helpers';
import { loadIntegrations } from '../../(dashboard)/integrations/_services/integrations-server';

export const GET = withAuth(async (_req, session) =>
  NextResponse.json({ data: await loadIntegrations(session.accessToken) }),
);
