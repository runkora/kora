/**
 * /api/identity/user-names: the display names of people by id, for a page that holds only their
 * ids, such as an event's started_by_user_id. It needs no directory scope. Identity fills an
 * unnamed profile with the email or the subject, and such a person is left out, so no email
 * reaches the browser.
 *
 * GET ?ids=a,b  200 { data: Record<id, display name> }
 *               401 { code: 'unauthorized', message }
 */
import 'server-only';

import { type NextRequest, NextResponse } from 'next/server';
import { withAuth } from '@runkora/server/route-helpers';
import { resolveUserDisplayNames } from '@runkora/server/services/identity-server';

/** At most this many ids in one request; the identity lookup takes batches of a hundred. */
const MAX_IDS = 100;

export const GET = withAuth(async (req: NextRequest, session) => {
  const ids = (req.nextUrl.searchParams.get('ids') ?? '')
    .split(',')
    .map((id) => id.trim())
    .filter(Boolean)
    .slice(0, MAX_IDS);
  const names = await resolveUserDisplayNames(session.accessToken, ids);
  const shown = [...names].filter(([id, name]) => name !== id && !name.includes('@'));
  return NextResponse.json({ data: Object.fromEntries(shown) });
});
