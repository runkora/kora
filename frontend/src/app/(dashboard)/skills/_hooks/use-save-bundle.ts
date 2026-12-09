'use client';

import { useCallback, useState } from 'react';
import type { BundleSkill, SkillBundle } from '@runkora/shared/api';
import { createBundle, updateBundle } from '../_services/skills-api';
import { bundleRefs, skillKey } from '../_types';

/** What the bundle wizard saves. */
export interface BundleDraft {
  slug: string;
  name: string;
  description: string;
  skills: BundleSkill[];
}

export interface SaveBundleState {
  pending: boolean;
  /** The last save's failure, cleared when the next one starts. */
  error: string | null;
  /** Creates the bundle, or changes `editing` when given. Resolves with the saved bundle, or null. */
  save(draft: BundleDraft, editing?: SkillBundle): Promise<SkillBundle | null>;
}

const keysOf = (skills: BundleSkill[]) => skills.map(skillKey);

export function useSaveBundle(): SaveBundleState {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const save = useCallback(async (draft: BundleDraft, editing?: SkillBundle) => {
    setPending(true);
    setError(null);
    const fields = { name: draft.name.trim(), description: draft.description.trim() };
    const skills = bundleRefs(draft.skills);
    // The view leaves out refs its Marketplace no longer serves; an edit that keeps the list sends none.
    const sameSkills =
      editing && keysOf(editing.skills).join('\n') === keysOf(draft.skills).join('\n');
    const result = editing
      ? await updateBundle(editing.slug, sameSkills ? fields : { ...fields, skills })
      : await createBundle({ slug: draft.slug, ...fields, skills });
    setPending(false);
    setError(result.error?.message ?? null);
    return result.data;
  }, []);

  return { pending, error, save };
}
