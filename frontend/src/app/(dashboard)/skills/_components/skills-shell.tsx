'use client';

/** @tier 3 — skills-scoped. Client boundary: mounts the catalog and bundle providers and renders the Skills page. */

import { BundlesProvider } from '../_context/bundles-context';
import { SkillsProvider } from '../_context/skills-context';
import type { BundleRow, SkillsLoadError, SkillsOverview } from '../_types';
import { SkillsPage } from './skills-page';

interface SkillsShellProps {
  initialOverview: SkillsOverview;
  initialError: SkillsLoadError | null;
  initialBundles: BundleRow[];
  initialBundlesError: SkillsLoadError | null;
}

export function SkillsShell({
  initialOverview,
  initialError,
  initialBundles,
  initialBundlesError,
}: SkillsShellProps) {
  return (
    <SkillsProvider initialData={initialOverview} initialError={initialError}>
      <BundlesProvider initialData={initialBundles} initialError={initialBundlesError}>
        <SkillsPage />
      </BundlesProvider>
    </SkillsProvider>
  );
}
