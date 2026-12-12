/**
 * /api/skills/bundles/[slug]: BFF proxy for one skill bundle. Both need skills:bundles:write, and a
 * bundle declared in git answers 409.
 *
 * PATCH   200 { data: SkillBundle }  body: UpdateBundleRequest
 * DELETE  204
 */
import 'server-only';

import { type NextRequest, NextResponse } from 'next/server';
import { withAuth } from '@runkora/server/route-helpers';
import { deleteBundle, updateBundle } from '@runkora/server/skills-client';
import type { UpdateBundleRequest } from '@runkora/shared/api';
import { bundleRefs } from '../../../../(dashboard)/skills/_types';

type Params = { slug: string };

/** A write whose body is not JSON. */
const invalidBody = () =>
  NextResponse.json(
    { code: 'invalid_request', message: 'The request body must be JSON.' },
    { status: 400 },
  );

export const PATCH = withAuth(
  async (req: NextRequest, session, context?: { params: Promise<Params> }) => {
    const { slug } = await (context?.params ?? Promise.resolve({ slug: '' }));
    const body = (await req.json().catch(() => null)) as UpdateBundleRequest | null;
    if (!body) return invalidBody();
    const updated = await updateBundle(session.accessToken, slug, {
      name: body.name,
      description: body.description,
      skills: body.skills && bundleRefs(body.skills),
    });
    return NextResponse.json({ data: updated });
  },
);

export const DELETE = withAuth(
  async (_req: NextRequest, session, context?: { params: Promise<Params> }) => {
    const { slug } = await (context?.params ?? Promise.resolve({ slug: '' }));
    await deleteBundle(session.accessToken, slug);
    return new NextResponse(null, { status: 204 });
  },
);
