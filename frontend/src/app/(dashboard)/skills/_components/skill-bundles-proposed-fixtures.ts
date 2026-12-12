/** @tier 3 — skills-scoped. Proposed: the skill bundle shape and one builder of sample bundles. */

import type { SkillSummary } from '@runkora/shared/api';
import { MARKETPLACE_FIXTURES, SKILL_FIXTURES } from './skills-story-fixtures';

/** A skill in a bundle. A skill its Marketplace no longer serves drops out of the bundle. */
export interface BundleSkill {
  marketplace: string;
  path: string;
  skill: SkillSummary;
  /** The ref the Marketplace follows, and the commit a run would get now. */
  ref: string;
  commit: string;
}

export interface BundleAgent {
  name: string;
  slug: string;
  state: 'active' | 'provisioning' | 'deleting';
  /** When the agent's newest run started; absent when it has never run. */
  lastRunAt?: string;
}

export interface SkillBundle {
  slug: string;
  name: string;
  description: string;
  skills: BundleSkill[];
  agents: BundleAgent[];
  /** Declared as a SkillBundle in git: read only here. */
  declared: boolean;
  repository?: string;
  updatedAt: string;
}

const COMMIT = '3f2a9c1e0b7d4f5a6c8e9d0f1a2b3c4d5e6f7a8b';
const DAY = 24 * 60 * 60 * 1000;

export const keyOf = (s: { marketplace: string; path: string }) => `${s.marketplace}:${s.path}`;

/** Catalog skills by name. A name not in the catalog drops out. */
export function bundleSkills(names: string[]): BundleSkill[] {
  return SKILL_FIXTURES.filter((s) => names.includes(s.name)).map((skill) => ({
    marketplace: skill.marketplace,
    path: skill.path,
    skill,
    ref: 'main',
    commit: COMMIT,
  }));
}

const HOUR = 60 * 60 * 1000;

/** Sample agents by name: how many hours ago each last ran, and one still provisioning that never has. */
const AGENTS: Record<string, Pick<BundleAgent, 'state'> & { ranHoursAgo?: number }> = {
  'Code Reviewer': { state: 'active', ranHoursAgo: 0.3 },
  'Release Bot': { state: 'active', ranHoursAgo: 26 },
  'Invoice Processor': { state: 'active', ranHoursAgo: 5 },
  'Contract Summariser': { state: 'provisioning' },
  'Support Triage': { state: 'active', ranHoursAgo: 2 },
};

const agent = (name: string): BundleAgent => {
  const { state, ranHoursAgo } = AGENTS[name] ?? { state: 'active' };
  return {
    name,
    slug: name.toLowerCase().replace(/ /g, '-'),
    state,
    lastRunAt:
      ranHoursAgo === undefined
        ? undefined
        : new Date(Date.now() - ranHoursAgo * HOUR).toISOString(),
  };
};

function bundle(
  name: string,
  description: string,
  skills: string[],
  agents: string[],
  extras: Partial<SkillBundle> = {},
): SkillBundle {
  return {
    slug: name.toLowerCase().replace(/ /g, '-'),
    name,
    description,
    skills: bundleSkills(skills),
    agents: agents.map(agent),
    declared: false,
    updatedAt: new Date(Date.now() - 3 * DAY).toISOString(),
    ...extras,
  };
}

export const BUNDLES: SkillBundle[] = [
  bundle(
    'Code review kit',
    'How we review pull requests: read the change, find its callers, test before approving.',
    ['code-review', 'systematic-debugging', 'test-driven-development', 'webapp-testing'],
    ['Code Reviewer', 'Release Bot'],
  ),
  bundle(
    'Office documents',
    'Read and write PDF, Word and PowerPoint files.',
    ['pdf', 'docx', 'pptx'],
    ['Invoice Processor', 'Contract Summariser', 'Code Reviewer'],
    { declared: true, repository: 'example-org/kora-config' },
  ),
  bundle(
    'Design studio',
    'Brand-aligned visual work.',
    ['canvas-design', 'brand-guidelines', 'theme-factory', 'algorithmic-art'],
    [],
  ),
  bundle(
    'Engineering basics',
    'Shared habits for every engineering agent.',
    ['brainstorming', 'condition-based-waiting', 'triage'],
    ['Support Triage'],
  ),
];

export const bundleBySlug = (slug: string) => BUNDLES.find((b) => b.slug === slug)!;

/** The bundles that hold a skill, and the bundles it could be added to. */
export function bundlesFor(key: string, bundles: SkillBundle[] = BUNDLES) {
  const holds = (b: SkillBundle) => b.skills.some((s) => keyOf(s) === key);
  return { bundles: bundles.filter(holds), candidates: bundles.filter((b) => !holds(b)) };
}

/** The distinct skills across bundles: a skill in two bundles reaches a run once. */
export function distinctSkills(bundles: SkillBundle[]): BundleSkill[] {
  const seen = new Map<string, BundleSkill>();
  for (const b of bundles) for (const s of b.skills) seen.set(keyOf(s), s);
  return [...seen.values()];
}

/** A tenant with many bundles: the sample four, then `count - 4` more with one skill each. */
export function manyBundles(count: number): SkillBundle[] {
  const teams = ['Platform', 'Payments', 'Search', 'Mobile', 'Data', 'Support', 'Growth'];
  const kinds = ['review', 'onboarding', 'incident', 'release', 'research'];
  const extra = Array.from({ length: Math.max(0, count - BUNDLES.length) }, (_, i) =>
    bundle(
      `${teams[i % teams.length]} ${kinds[i % kinds.length]}`,
      `Skills for ${teams[i % teams.length]!.toLowerCase()} ${kinds[i % kinds.length]} work.`,
      ['brainstorming'],
      i % 3 === 0 ? [] : ['Support Triage'],
      { declared: i % 4 === 1, repository: i % 4 === 1 ? 'example-org/kora-config' : undefined },
    ),
  );
  return [...BUNDLES, ...extra];
}

/** The Marketplace's repository, the name the catalog chips already use. */
export const marketplaceName = (slug: string) =>
  MARKETPLACE_FIXTURES.find((m) => m.slug === slug)?.repository ?? slug;

/** "A", "A and B", "A, B and C". */
export const listNames = (names: string[]) =>
  new Intl.ListFormat('en-GB', { type: 'conjunction' }).format(names);

export { SKILL_FIXTURES as SKILL_CATALOG };
