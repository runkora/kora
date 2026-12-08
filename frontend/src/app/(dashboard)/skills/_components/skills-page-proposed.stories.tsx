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

/** The catalog tab is today's Skills page, unchanged under the tabs. */
export const Catalog: Story = { args: { initialTab: 'catalog' } };

export const NewBundle: Story = { args: { newBundle: {} } };

export const NewBundleWithSkills: Story = {
  args: { newBundle: { initial: bundleSkills(['pdf', 'code-review']), initialQuery: 'pptx' } },
};

/** The catalog failed to load: the search is off and Try again loads it. */
export const NewBundleCatalogFailed: Story = {
  args: { newBundle: { initial: bundleSkills(['pdf']), catalogFailed: true } },
};
