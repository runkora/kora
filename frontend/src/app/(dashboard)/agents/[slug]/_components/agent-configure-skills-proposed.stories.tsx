import type { Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from 'storybook/test';
import { BUNDLES } from '../../../skills/_components/skill-bundles-proposed-fixtures';
import { CODE_REVIEWER } from '../../_components/agents-mock-data';
import { rowFor, runRowsFor, withRoutes } from './agent-detail-page-mock-data';
import { mockOverview } from './agent-overview-mock-data';
import { AgentDetailShell } from './agent-detail-shell';
import { AgentConfigureSkillsProposed } from './agent-configure-skills-proposed';
import { OVERLAP_BUNDLES } from './agent-skills-section-proposed-fixtures';

type Props = React.ComponentProps<typeof AgentConfigureSkillsProposed>;
type Story = StoryObj<Props>;

/** Proposed: the Configure modal's Skills section, open over the agent detail page. */
const meta: Meta<Props> = {
  title: 'Pages/Agents/Detail (proposed)',
  component: AgentConfigureSkillsProposed,
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/agents/code-reviewer' } },
  },
  decorators: withRoutes(CODE_REVIEWER),
  args: {
    agentName: CODE_REVIEWER.name,
    agentSlug: CODE_REVIEWER.slug,
    bundles: BUNDLES,
    assigned: ['office-documents', 'code-review-kit'],
  },
  render: (args) => (
    <>
      <AgentDetailShell
        initialAgent={rowFor(CODE_REVIEWER)}
        initialRuns={runRowsFor(CODE_REVIEWER)}
        initialNextCursor={null}
        initialError={null}
        initialStatus="success"
        initialOverview={mockOverview(CODE_REVIEWER.slug, '7d')}
      />
      <AgentConfigureSkillsProposed {...args} />
    </>
  ),
  // The shipped Configure stories select their section from the rail, which leaves it outlined.
  play: async ({ canvasElement }) => {
    const body = within(canvasElement.ownerDocument.body);
    await userEvent.click(await body.findByRole('button', { name: /^Skills/ }));
  },
};
export default meta;

/** Opens Code review kit after selecting the rail step. */
const expandFirst: Story['play'] = async (ctx) => {
  await meta.play!(ctx);
  const body = within(ctx.canvasElement.ownerDocument.body);
  await userEvent.click(await body.findByRole('button', { name: 'Expand Code review kit skills' }));
  // The click leaves the chevron focused, which draws a focus ring over the card.
  (ctx.canvasElement.ownerDocument.activeElement as HTMLElement | null)?.blur();
};

export const ConfigureSkills: Story = {};

/** A bundle opened to show its skills. */
export const ConfigureSkillsExpanded: Story = { play: expandFirst };

export const ConfigureSkillsNoneAssigned: Story = { args: { assigned: [] } };

export const ConfigureSkillsNoBundles: Story = { args: { bundles: [], assigned: [] } };

/** Two bundles that share a skill: it reaches the run once, and each copy names the other bundle. */
export const ConfigureSkillsOverlap: Story = {
  args: { bundles: OVERLAP_BUNDLES, assigned: ['code-review-kit', 'debugging'] },
  play: expandFirst,
};

/** Without edit access, or the agent is managed in git: only the assigned bundles, no checkboxes. */
export const ConfigureSkillsReadOnly: Story = { args: { readOnly: true } };
