/** @tier 3 — skills/bundles/[bundle]-scoped. Proposed: the bundle page in each of its states. */

import type { Meta, StoryObj } from '@storybook/react';
import { dashboardPage } from '@runkora/storybook/dashboard-frame';
import {
  BUNDLES,
  SKILL_CATALOG,
  bundleBySlug,
} from '../../../_components/skill-bundles-proposed-fixtures';
import { BundleDetailProposed } from './bundle-detail-proposed';

const meta: Meta<typeof BundleDetailProposed> = {
  title: 'Pages/Skills/Bundle (proposed)',
  component: BundleDetailProposed,
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/skills/bundles/code-review-kit' } },
  },
  decorators: [dashboardPage({})],
  args: { bundle: BUNDLES[0]!, catalog: SKILL_CATALOG },
};
export default meta;
type Story = StoryObj<typeof BundleDetailProposed>;

export const Default: Story = {};

export const AddingSkills: Story = { args: { initialQuery: 'browser' } };

/** The page for the bundle `slug`, at its own address so the breadcrumb names it. */
const at = (slug: string): Story => ({
  args: { bundle: bundleBySlug(slug) },
  parameters: {
    nextjs: { appDirectory: true, navigation: { pathname: `/skills/bundles/${slug}` } },
  },
});

/** Declared as a SkillBundle in git: no Add, Remove or Delete. */
export const ManagedInGit: Story = at('office-documents');

/** No agent has it yet. */
export const Unassigned: Story = at('design-studio');
