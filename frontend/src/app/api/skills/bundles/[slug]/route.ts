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
import { invalidBody, readBundleBody } from '../bundle-body';
import { bundleRefs } from '../../../../(dashboard)/skills/_types';

type Params = { slug: string };

export const PATCH = withAuth(
  async (req: NextRequest, session, context?: { params: Promise<Params> }) => {
    const { slug } = await (context?.params ?? Promise.resolve({ slug: '' }));
    const body = await readBundleBody(req);
    if (!body || (body.skills && (body.add_skills || body.remove_skills))) return invalidBody();
    const updated = await updateBundle(session.accessToken, slug, {
      name: body.name,
      description: body.description,
      skills: body.skills && bundleRefs(body.skills),
      add_skills: body.add_skills && bundleRefs(body.add_skills),
      remove_skills: body.remove_skills && bundleRefs(body.remove_skills),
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
