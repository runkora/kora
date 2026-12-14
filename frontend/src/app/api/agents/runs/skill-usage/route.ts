import 'server-only';
import { NextResponse } from 'next/server';
import { withAuth } from '@runkora/server/route-helpers';
import { fetchSkillUsage } from '@runkora/server/agents-client';

// kora-agents validates the selector and applies the caller's run visibility before aggregation.
const fields = [
  'bundle',
  'marketplace',
  'path',
  'period',
  'page',
  'q',
  'sort',
  'dir',
  'agent',
  'skill',
  'in_bundle',
  'calls',
];

export const GET = withAuth(async (req, session) => {
  const params = new URLSearchParams();
  for (const field of fields) {
    for (const value of req.nextUrl.searchParams.getAll(field)) params.append(field, value);
  }
  const data = await fetchSkillUsage(session.accessToken, params, req.signal);
  if (!data) {
    return NextResponse.json(
      { code: 'upstream_error', message: 'The usage service returned no data.' },
      { status: 502 },
    );
  }
  return NextResponse.json({ data });
});
