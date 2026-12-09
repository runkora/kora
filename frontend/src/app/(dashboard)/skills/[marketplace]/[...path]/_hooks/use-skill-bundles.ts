'use client';

import { useCallback, useMemo, useState } from 'react';
import type { BundleSkill } from '@runkora/shared/api';
import { updateBundle } from '../../../_services/skills-api';
import { bundleRefs, skillKey, type BundleRow } from '../../../_types';

export interface SkillBundlesState {
  /** The bundles that hold the skill. */
  holding: BundleRow[];
  /** The bundles it could be added to, declared ones included so the picker can show them disabled. */
  candidates: BundleRow[];
  /** Adds the skill to `bundle`. Resolves true once saved. */
  add(bundle: BundleRow): Promise<boolean>;
  pending: boolean;
  error: string | null;
}

/** The skill page's bundles. The RSC page loads them; adding the skill saves the bundle through the BFF. */
export function useSkillBundles(skill: BundleSkill, initial: BundleRow[]): SkillBundlesState {
  const [bundles, setBundles] = useState(initial);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const key = skillKey(skill);

  const add = useCallback(
    async (bundle: BundleRow) => {
      setPending(true);
      setError(null);
      const result = await updateBundle(bundle.slug, {
        skills: bundleRefs([...bundle.skills, skill]),
      });
      setPending(false);
      if (result.error) {
        setError(`${bundle.name}: ${result.error.message}`);
        return false;
      }
      // The response lacks the agent count, which adding a skill does not change.
      const saved = { ...result.data, agentCount: bundle.agentCount };
      setBundles((prev) => prev.map((b) => (b.slug === saved.slug ? saved : b)));
      return true;
    },
    [skill],
  );

  const [holding, candidates] = useMemo(() => {
    const holds = (b: BundleRow) => b.skills.some((s) => skillKey(s) === key);
    return [bundles.filter(holds), bundles.filter((b) => !holds(b))];
  }, [bundles, key]);

  return { holding, candidates, add, pending, error };
}
