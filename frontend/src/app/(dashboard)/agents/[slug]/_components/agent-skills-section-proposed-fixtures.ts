/** @tier 3 — agents/[slug]-scoped. Proposed: sample bundles beyond the shared skill bundle fixtures. */

import { BUNDLES } from '../../../skills/_components/skill-bundles-proposed-fixtures';
import type { SkillBundle } from '../../../skills/_components/skill-bundles-proposed-fixtures';

/** Two of Code review kit's skills, so assigning both bundles overlaps. */
const DEBUGGING: SkillBundle = {
  ...BUNDLES[0]!,
  slug: 'debugging',
  name: 'Debugging',
  description: 'Find the cause before the fix.',
  skills: BUNDLES[0]!.skills.slice(1, 3),
};

export const OVERLAP_BUNDLES = [...BUNDLES, DEBUGGING];
