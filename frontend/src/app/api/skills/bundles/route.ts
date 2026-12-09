/**
 * /api/skills/bundles: BFF proxy for the tenant's skill bundles.
 *
 * GET   200 { data: BundleRow[] }  each bundle with the number of agents it is assigned to
 * POST  201 { data: SkillBundle }  body: CreateBundleRequest; needs skills:bundles:write
 *       4xx { code, message }       skills-service's refusal, passed through
 */
import 'server-only';

import { type NextRequest, NextResponse } from 'next/server';
import { withAuth } from '@runkora/server/route-helpers';
import { createBundle } from '@runkora/server/skills-client';
import type { CreateBundleRequest } from '@runkora/shared/api';
import { loadBundles } from '../../../(dashboard)/skills/_services/skills-server';
import { bundleRefs } from '../../../(dashboard)/skills/_types';

/** A write whose body is not JSON. */
const invalidBody = () =>
  NextResponse.json(
    { code: 'invalid_request', message: 'The request body must be JSON.' },
    { status: 400 },
  );

export const GET = withAuth(async (_req: NextRequest, session) => {
  const result = await loadBundles(session.accessToken);
  if (!result.ok) {
    return NextResponse.json(
      { code: 'upstream_error', message: result.message },
      { status: result.status },
    );
  }
  return NextResponse.json({ data: result.data });
});

export const POST = withAuth(async (req: NextRequest, session) => {
  const body = (await req.json().catch(() => null)) as CreateBundleRequest | null;
  if (!body) return invalidBody();
  const created = await createBundle(session.accessToken, {
    slug: body.slug,
    name: body.name,
    description: body.description ?? '',
    skills: bundleRefs(body.skills ?? []),
  });
  return NextResponse.json({ data: created }, { status: 201 });
});
