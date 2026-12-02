/**
 * /api/integrations/{name}/members: BFF proxy for one page of the People table.
 *
 * GET ?search=&state=linked|not_linked&page=
 *     200 { data: IntegrationMembersResponse }
 *     401 { code: 'unauthorized', message }
 *     403 { code, message }  the caller lacks identity:users:read
 *     4xx, 5xx { code, message }  any other upstream refusal or failure
 */
import 'server-only';

import { type NextRequest, NextResponse } from 'next/server';
import { withAuth } from '@runkora/server/route-helpers';
import { loadIntegrationMembers } from '../../../../(dashboard)/integrations/_services/integrations-server';

export const GET = withAuth<{ name: string }>(async (req: NextRequest, session, context) => {
  const { name } = await (context?.params ?? Promise.resolve({ name: '' }));
  const params = req.nextUrl.searchParams;
  const state = params.get('state');
  const data = await loadIntegrationMembers(session.accessToken, name, {
    search: params.get('search') ?? '',
    state: state === 'linked' || state === 'not_linked' ? state : '',
    page: Math.max(1, Number.parseInt(params.get('page') ?? '', 10) || 1),
  });
  return NextResponse.json({ data });
});
