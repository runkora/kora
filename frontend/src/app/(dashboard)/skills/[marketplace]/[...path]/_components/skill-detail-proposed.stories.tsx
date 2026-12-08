/** @tier 3 — skills/[marketplace]/[...path]-scoped. Proposed: the skill page with the bundles that hold it. */

import type { Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from 'storybook/test';
import { dashboardPage } from '@runkora/storybook/dashboard-frame';
import type { MockRequest } from '@runkora/storybook/mock-api';
import { BUNDLES, bundlesFor, keyOf } from '../../../_components/skill-bundles-proposed-fixtures';
import {
  MARKETPLACE_FIXTURES,
  pdfFile,
  pdfSkill,
} from '../../../_components/skills-story-fixtures';
import { SkillDetailProposed } from './skill-detail-proposed';

const PDF = keyOf(pdfSkill());

/** The sample bundles with the skill taken out of every one of them. */
const WITHOUT_PDF = BUNDLES.map((b) => ({
  ...b,
  skills: b.skills.filter((s) => keyOf(s) !== PDF),
}));

const meta: Meta<typeof SkillDetailProposed> = {
  title: 'Pages/Skills/Detail (proposed)',
  component: SkillDetailProposed,
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/skills/anthropic-skills/skills/pdf' } },
  },
  args: {
    skill: pdfSkill(),
    marketplace: MARKETPLACE_FIXTURES[0],
    ...bundlesFor(PDF),
  },
  decorators: [
    dashboardPage({
      'GET /api/skills/file': ({ url }: MockRequest) => pdfFile(url.searchParams.get('file') ?? ''),
      'PUT /api/preferences': {},
    }),
  ],
};
export default meta;
type Story = StoryObj<typeof SkillDetailProposed>;

export const InBundles: Story = {};

export const InNoBundle: Story = { args: bundlesFor(PDF, WITHOUT_PDF) };

/** The Add to bundle list: a bundle declared in git is disabled. */
export const AddToBundle: Story = {
  args: bundlesFor(PDF, WITHOUT_PDF),
  play: async ({ canvasElement }) => {
    const buttons = await within(canvasElement).findAllByRole('button', { name: /Add to bundle/ });
    await userEvent.click(buttons[buttons.length - 1]!);
  },
};
