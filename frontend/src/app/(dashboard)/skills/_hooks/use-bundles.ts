'use client';

import { useCallback, useState } from 'react';
import { fetchBundles } from '../_services/skills-api';
import type { BundleRow, SkillsLoadError } from '../_types';
import type { LoadStatus } from './use-skills';

export interface BundlesStateShape {
  bundles: BundleRow[];
  status: LoadStatus;
  error: SkillsLoadError | null;
  retry(): void;
}

/** The Bundles tab. The RSC page loads the bundles; a retry reloads them through the BFF. */
export function useBundles(
  initialData: BundleRow[],
  initialError: SkillsLoadError | null = null,
): BundlesStateShape {
  const [bundles, setBundles] = useState(initialData);
  const [status, setStatus] = useState<LoadStatus>(initialError ? 'error' : 'success');
  const [error, setError] = useState(initialError);

  // The failure stays on screen until the retry answers.
  const retry = useCallback(() => {
    setStatus('loading');
    void fetchBundles().then((result) => {
      setError(result.error);
      setStatus(result.error ? 'error' : 'success');
      if (result.data) setBundles(result.data);
    });
  }, []);

  return { bundles, status, error, retry };
}
