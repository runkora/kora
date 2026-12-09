/** @tier 3 — skills-scoped. Proposed: the Skills page with a Bundles tab. */

import type { Meta, StoryObj } from '@storybook/react';
import { dashboardPage } from '@runkora/storybook/dashboard-frame';
import type { MockRequest } from '@runkora/storybook/mock-api';
import { PreferencesProvider } from '../../_preferences/preferences-context';
import { PREFERENCE_DEFAULTS } from '../../_preferences/preferences.schema';
import { toBrowse } from '../_types';
import { BUNDLES, SKILL_CATALOG, bundleSkills } from './skill-bundles-proposed-fixtures';
import { SkillsPageProposed } from './skills-page-proposed';
import { skillsPage, storyOverview } from './skills-story-fixtures';

const meta: Meta<typeof SkillsPageProposed> = {
  title: 'Pages/Skills/Overview (proposed)',
  component: SkillsPageProposed,
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/skills' } },
  },
  decorators: [
    (Story) => (
      <PreferencesProvider initialPreferences={PREFERENCE_DEFAULTS}>
        <Story />
      </PreferencesProvider>
    ),
    dashboardPage({
      'GET /api/skills': ({ url }: MockRequest) => ({
        data: skillsPage(toBrowse(Object.fromEntries(url.searchParams))),
      }),
      'PUT /api/preferences': {},
    }),
  ],
  args: { initialOverview: storyOverview(), bundles: BUNDLES, catalog: SKILL_CATALOG },
};
export default meta;
type Story = StoryObj<typeof SkillsPageProposed>;

export const Bundles: Story = {};

export const BundlesEmpty: Story = { args: { bundles: [] } };

export const CatalogCards: Story = { args: { initialTab: 'catalog' } };

/** The view toggle's table view. */
export const CatalogTable: Story = { args: { initialTab: 'catalog', initialView: 'list' } };

const DRAFT = {
  name: 'Report writing',
  description: 'Turn findings into PDF and Word reports.',
  skills: bundleSkills(['pdf', 'docx', 'code-review']),
};

/** The slug follows the name until it is edited. */
export const NewBundleDetails: Story = {
  args: { newBundle: { name: DRAFT.name } },
};

/** The chosen skills sit above the catalog, which leaves them out. */
export const NewBundleSkills: Story = {
  args: { newBundle: { ...DRAFT, step: 1, initialQuery: 'document' } },
};

export const NewBundleSkillsEmpty: Story = {
  args: { newBundle: { ...DRAFT, skills: [], step: 1 } },
};

/** The catalog failed to load: Try again loads it. */
export const NewBundleCatalogFailed: Story = {
  args: {
    newBundle: { ...DRAFT, skills: bundleSkills(['pdf']), step: 1, catalogFailed: true },
  },
};

export const NewBundleReview: Story = {
  args: { newBundle: { ...DRAFT, step: 2 } },
};
