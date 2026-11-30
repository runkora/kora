/**
 * /api/integration-links: the signed-in person's link state for each integration that supports linking.
 *
 * GET 200 { data: IntegrationLink[] }
 *     401 { code: 'unauthorized', message }
 *     4xx, 5xx { code, message }  the upstream refusal or failure
 */
import 'server-only';

import { NextResponse } from 'next/server';
import { withAuth } from '@runkora/server/route-helpers';
import { listIntegrationLinks } from '../../(dashboard)/profile/_services/integration-links-server';

export const GET = withAuth(async (_req, session) =>
  NextResponse.json({ data: await listIntegrationLinks(session.accessToken) }),
);
