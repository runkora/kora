/** @tier 3 — skills-scoped. Sample bundles as skills-service and the BFF return them, for stories and tests. */

import type { Decorator } from '@storybook/react';
import { ALL_NAV_SCOPES, dashboardPage, sessionRoutes } from '@runkora/storybook/dashboard-frame';
import type { MockRequest, MockRoutes } from '@runkora/storybook/mock-api';
import type { UpdateBundleRequest } from '@runkora/shared/api';
import {
  BUNDLES_WRITE_SCOPE,
  skillKey,
  toBundleSkill,
  type BundleAgent,
  type BundleRow,
} from '../_types';
import { MARKETPLACE_FIXTURES, SKILL_FIXTURES } from './skills-story-fixtures';

const DAY = 24 * 60 * 60 * 1000;
const HOUR = 60 * 60 * 1000;

/** Catalog skills by name, as a bundle holds them. A name not in the catalog drops out. */
export const bundleSkills = (names: string[]) =>
  SKILL_FIXTURES.filter((s) => names.includes(s.name)).map((s) =>
    toBundleSkill(s, MARKETPLACE_FIXTURES),
  );

function bundle(
  name: string,
  description: string,
  skills: string[],
  agentCount: number,
  extras: Partial<BundleRow> = {},
): BundleRow {
  const at = new Date(Date.now() - 3 * DAY).toISOString();
  return {
    id: name,
    slug: name.toLowerCase().replace(/ /g, '-'),
    name,
    description,
    skills: bundleSkills(skills),
    source: 'api',
    createdAt: at,
    updatedAt: at,
    agentCount,
    ...extras,
  };
}

export const BUNDLE_FIXTURES: BundleRow[] = [
  bundle(
    'Code review kit',
    'How we review pull requests: read the change, find its callers, test before approving.',
    ['code-review', 'systematic-debugging', 'test-driven-development', 'webapp-testing'],
    2,
  ),
  bundle(
    'Design studio',
    'Brand-aligned visual work.',
    ['canvas-design', 'brand-guidelines', 'theme-factory', 'algorithmic-art'],
    0,
  ),
  bundle(
    'Engineering basics',
    'Shared habits for every engineering agent.',
    ['brainstorming', 'condition-based-waiting', 'triage', 'pdf'],
    1,
  ),
  bundle(
    'Office documents',
    'Read and write PDF, Word and PowerPoint files.',
    ['pdf', 'docx', 'pptx'],
    3,
    {
      source: 'crd',
      repository: 'github.com/example-org/kora-config',
    },
  ),
];

export const bundleFixture = (slug: string) => BUNDLE_FIXTURES.find((b) => b.slug === slug)!;

const ago = (hours: number) => new Date(Date.now() - hours * HOUR).toISOString();

export const BUNDLE_AGENTS: BundleAgent[] = [
  { name: 'Code Reviewer', slug: 'code-reviewer', state: 'active', lastRunAt: ago(0.3) },
  { name: 'Release Bot', slug: 'release-bot', state: 'active', lastRunAt: ago(26) },
  {
    name: 'Contract Summariser',
    slug: 'contract-summariser',
    state: 'provisioning',
    lastRunAt: null,
  },
];

/**
 * The dashboard frame with `routes` and the bundle write routes. The session holds
 * skills:bundles:write unless the story sets `parameters.readOnly`.
 */
export function bundlesPage(routes: MockRoutes): Decorator {
  const frame = (scopes: string[]) =>
    dashboardPage({ ...sessionRoutes(scopes), ...bundleWriteRoutes(), ...routes });
  const writer = frame([...ALL_NAV_SCOPES, BUNDLES_WRITE_SCOPE]);
  const reader = frame(ALL_NAV_SCOPES);
  return (Story, ctx) => (ctx.parameters.readOnly ? reader : writer)(Story, ctx);
}

/** The bundle write routes, answering as skills-service would. */
function bundleWriteRoutes(): MockRoutes {
  return {
    'POST /api/skills/bundles': ({ body }: MockRequest) => ({
      data: { ...BUNDLE_FIXTURES[0], ...(body as object) },
    }),
    'PATCH /api/skills/bundles/:slug': ({ url, body }: MockRequest) => {
      const slug = decodeURIComponent(url.pathname.split('/').pop() ?? '');
      const current = BUNDLE_FIXTURES.find((b) => b.slug === slug) ?? BUNDLE_FIXTURES[0]!;
      const change = body as UpdateBundleRequest;
      const pool = bundleSkills(SKILL_FIXTURES.map((s) => s.name));
      const removed = new Set(change.remove_skills?.map(skillKey));
      const refs = change.skills ?? [
        ...current.skills.filter((s) => !removed.has(skillKey(s))),
        ...(change.add_skills ?? []),
      ];
      const skills = refs.flatMap((ref) => pool.filter((s) => skillKey(s) === skillKey(ref)));
      return { data: { ...current, ...change, skills } };
    },
    'DELETE /api/skills/bundles/:slug': new Response(null, { status: 204 }),
  };
}
