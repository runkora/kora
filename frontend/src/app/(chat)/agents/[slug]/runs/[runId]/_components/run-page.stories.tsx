import type { Meta, StoryObj } from '@storybook/react';
import {
  BUDGETS,
  budgetRun,
  chainedRun,
  doneRun,
  eventStartedRun,
  joinedByPersonRun,
  runStory,
  runningRun,
} from '../_lib/run-page-mock-data';
import { RunShell } from './run-shell';

/**
 * The run page: sessions on the left, the thread in the middle with trigger messages shown as
 * events, the status composer at its foot, and the run's details on the right. Each story serves
 * the run and its recorded events through the mock BFF, as on a reload.
 */
const meta: Meta<typeof RunShell> = {
  title: 'Pages/Agents/Run',
  component: RunShell,
  parameters: {
    layout: 'fullscreen',
    nextjs: {
      appDirectory: true,
      navigation: { pathname: '/agents/code-reviewer/runs/3f2c9a10-5b7e-4d21-9c8a-6e1f0b7d2a44' },
    },
  },
};

export default meta;
type Story = StoryObj<typeof RunShell>;

const args = (run: ReturnType<typeof runningRun>) => ({
  slug: run.body.agent_type.slug ?? 'code-reviewer',
  runId: run.body.data.id,
});

/** Mid-run: a GitHub mention has joined the working run. */
export const Running: Story = { args: args(runningRun()), decorators: runStory([runningRun()]) };

/**
 * A comment joined the run from a person the GitHub Integration matched: the message names them
 * like the first one, "Maya Chen (pat-reviewer)", and they join the People list.
 */
export const JoinedByPerson: Story = {
  args: args(joinedByPersonRun()),
  decorators: runStory([joinedByPersonRun()]),
};

/** Opened from the Runs page: the back link returns there. */
export const FromRunsPage: Story = {
  args: args(runningRun()),
  decorators: runStory([runningRun()]),
  parameters: {
    nextjs: {
      appDirectory: true,
      navigation: {
        pathname: '/agents/code-reviewer/runs/3f2c9a10-5b7e-4d21-9c8a-6e1f0b7d2a44',
        query: { from: 'runs' },
      },
    },
  },
};

/** Finished: the composer gives way to the result line. */
export const Done: Story = { args: args(doneRun()), decorators: runStory([doneRun()]) };

/** A run started by a platform event, read from its prompt and data block. */
export const EventStarted: Story = {
  args: args(eventStartedRun()),
  decorators: runStory([eventStartedRun()], []),
};

/** Stopped because the agent's monthly budget ran out: says whose budget, and when it resets. */
export const BudgetExhausted: Story = {
  args: args(budgetRun(BUDGETS.monthly)),
  decorators: runStory([budgetRun(BUDGETS.monthly)]),
};

/** Stopped by the run's own ceiling, which has no owner to name and does not reset. */
export const BudgetExhaustedPerRun: Story = {
  args: args(budgetRun(BUDGETS.perRun)),
  decorators: runStory([budgetRun(BUDGETS.perRun)]),
};

/** Stopped by the tenant's budget, which has no name to give: named by its level. */
export const BudgetExhaustedTenant: Story = {
  args: args(budgetRun(BUDGETS.tenant)),
  decorators: runStory([budgetRun(BUDGETS.tenant)]),
};

/** Stopped by a budget the run did not record: a generic stop line. */
export const BudgetExhaustedUnrecorded: Story = {
  args: args(budgetRun()),
  decorators: runStory([budgetRun()]),
};

/**
 * In a chain: the run shares CON-355 in Plane with three earlier runs. The left pane lists the
 * chain in the order it started, and the rail names the run the issue was linked from.
 */
export const InAChain: Story = {
  args: args(chainedRun('short')),
  decorators: runStory([chainedRun('short')]),
};

/** The chain went on after this run: the rail shows the first five runs, then "Show all". */
export const LongChain: Story = {
  args: args(chainedRun('long')),
  decorators: runStory([chainedRun('long')]),
};

/** A run in no chain reads no chain: the pane and the rail are unchanged. */
export const NoChain: Story = Running;

/** The chain's read failed: the run's own sessions still show, with the error beneath them. */
export const ChainError: Story = {
  args: args(chainedRun({ failed: 500 })),
  decorators: runStory([chainedRun({ failed: 500 })]),
};
