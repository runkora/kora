/**
 * /api/integrations/{name}/link/start: starts linking the signed-in person's account.
 *
 * POST 200 { data: { authorize_url } }  the outside system's sign-in page
 *      401 { code: 'unauthorized', message }
 *      404 { code, message }  unknown integration
 *      409 { code: 'linking_not_supported', message }
 */
import 'server-only';

import { NextResponse } from 'next/server';
import { withAuth } from '@runkora/server/route-helpers';
import { startIntegrationLink } from '../../../../../(dashboard)/profile/_services/integration-links-server';

export const POST = withAuth<{ name: string }>(async (_req, session, context) => {
  const { name } = await (context?.params ?? Promise.resolve({ name: '' }));
  const authorize_url = await startIntegrationLink(session.accessToken, name);
  return NextResponse.json({ data: { authorize_url } });
});
