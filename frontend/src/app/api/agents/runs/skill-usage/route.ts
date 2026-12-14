import 'server-only';
import { NextResponse } from 'next/server';
import { withAuth } from '@runkora/server/route-helpers';
import { fetchSkillUsage } from '@runkora/server/agents-client';
import { skillUsageFields } from '@runkora/shared/skill-usage';

export const GET = withAuth(async (req, session) => {
  const params = new URLSearchParams();
  for (const field of skillUsageFields) {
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
