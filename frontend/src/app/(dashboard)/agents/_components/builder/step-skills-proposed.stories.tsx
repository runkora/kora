/** @tier 3 — agents-scoped. Proposed: the Agent Builder's Skills step after Behaviour. */

import type { Meta, StoryObj } from '@storybook/react';
import { BUNDLES } from '../../../skills/_components/skill-bundles-proposed-fixtures';
import { OVERLAP_BUNDLES } from '../../[slug]/_components/agent-skills-section-proposed-fixtures';
import { AgentBuilderSkillsProposed } from './step-skills-proposed';

const meta: Meta<typeof AgentBuilderSkillsProposed> = {
  title: 'Pages/Agents/Builder (proposed)',
  component: AgentBuilderSkillsProposed,
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/agents', query: { agent: 'new' } } },
  },
  args: { bundles: BUNDLES, assigned: [] },
};
export default meta;
type Story = StoryObj<typeof AgentBuilderSkillsProposed>;

/** Bundles to choose from, none chosen yet. */
export const SkillsStep: Story = {};

export const SkillsStepSomeChosen: Story = {
  args: { assigned: ['code-review-kit', 'engineering-basics'] },
};

/** Two chosen bundles that share skills: the summary counts each skill once. */
export const SkillsStepOverlap: Story = {
  args: { bundles: OVERLAP_BUNDLES, assigned: ['code-review-kit', 'debugging'] },
};

export const SkillsStepNoBundles: Story = { args: { bundles: [] } };
