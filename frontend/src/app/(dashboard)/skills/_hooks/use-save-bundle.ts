'use client';

import { useCallback, useState } from 'react';
import type { BundleSkill, SkillBundle } from '@runkora/shared/api';
import { createBundle, updateBundle } from '../_services/skills-api';
import { bundleRefs, skillKey } from '../_types';

type BundleDraft = Pick<SkillBundle, 'slug' | 'name' | 'description' | 'skills'>;

function difference(skills: BundleSkill[], other: BundleSkill[]) {
  const keys = new Set(other.map(skillKey));
  const refs = bundleRefs(skills.filter((s) => !keys.has(skillKey(s))));
  return refs.length ? refs : undefined;
}

export function useSaveBundle() {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const save = useCallback(async (draft: BundleDraft, editing?: SkillBundle) => {
    setPending(true);
    setError(null);
    const name = draft.name.trim();
    const description = draft.description.trim();
    // Reads omit absent refs. Send only changes to the fields and memberships the editor saw.
    const result = editing
      ? await updateBundle(editing.slug, {
          name: editing.name === name ? undefined : name,
          description: editing.description === description ? undefined : description,
          add_skills: difference(draft.skills, editing.skills),
          remove_skills: difference(editing.skills, draft.skills),
        })
      : await createBundle({
          slug: draft.slug,
          name,
          description,
          skills: bundleRefs(draft.skills),
        });
    setPending(false);
    setError(result.error?.message ?? null);
    return result.data;
  }, []);

  return { pending, error, save };
}
