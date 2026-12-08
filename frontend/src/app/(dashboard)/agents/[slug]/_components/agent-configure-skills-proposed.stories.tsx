import type { Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from 'storybook/test';
import { BUNDLES } from '../../../skills/_components/skill-bundles-proposed-fixtures';
import { CODE_REVIEWER } from '../../_components/agents-mock-data';
import { rowFor, runRowsFor, withRoutes } from './agent-detail-page-mock-data';
import { mockOverview } from './agent-overview-mock-data';
import { AgentDetailShell } from './agent-detail-shell';
import { AgentConfigureSkillsProposed } from './agent-configure-skills-proposed';

type Props = React.ComponentProps<typeof AgentConfigureSkillsProposed>;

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
    bundles: BUNDLES,
    assigned: ['code-review-kit', 'office-documents'],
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
};
export default meta;
type Story = StoryObj<Props>;

export const ConfigureSkills: Story = {};

/** A bundle opened to show its skills. */
export const ConfigureSkillsExpanded: Story = {
  play: async ({ canvasElement }) => {
    const body = within(canvasElement.ownerDocument.body);
    await userEvent.click(
      await body.findByRole('button', { name: 'Expand Code review kit skills' }),
    );
  },
};

export const ConfigureSkillsNoneAssigned: Story = { args: { assigned: [] } };

export const ConfigureSkillsNoBundles: Story = { args: { bundles: [], assigned: [] } };

/** Two bundles that share a skill: it reaches the run once. */
export const ConfigureSkillsOverlap: Story = {
  args: {
    bundles: [
      ...BUNDLES,
      {
        ...BUNDLES[0]!,
        slug: 'debugging',
        name: 'Debugging',
        description: 'Find the cause before the fix.',
        skills: BUNDLES[0]!.skills.slice(1, 3),
      },
    ],
    assigned: ['code-review-kit', 'debugging'],
  },
};

/** Without edit access, or the agent is managed in git: only the assigned bundles, no checkboxes. */
export const ConfigureSkillsReadOnly: Story = { args: { readOnly: true } };
