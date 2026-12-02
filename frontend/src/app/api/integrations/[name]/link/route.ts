/**
 * /api/integrations/{name}/link: the signed-in person's link to one integration.
 *
 * DELETE 204
 *        401 { code: 'unauthorized', message }
 *        404 { code, message }  the person has no link
 */
import 'server-only';

import { NextResponse } from 'next/server';
import { withAuth } from '@runkora/server/route-helpers';
import { removeIntegrationLink } from '../../../../(dashboard)/profile/_services/integration-links-server';

export const DELETE = withAuth<{ name: string }>(async (_req, session, context) => {
  const { name } = await (context?.params ?? Promise.resolve({ name: '' }));
  await removeIntegrationLink(session.accessToken, name);
  return new NextResponse(null, { status: 204 });
});
