import type { Meta, StoryObj } from '@storybook/react';
import { Grid, Heading, Stack, TooltipProvider } from '@runkora/hades';
import { bundleBySlug } from '@runkora/app/(dashboard)/skills/_components/skill-bundles-proposed-fixtures';
import { doneRun, runStory, runningRun } from '../_lib/run-page-mock-data';
import { RunProvider, useRunContext } from '../_context/run-context';
import { toRunView } from '../_lib/to-run-view';
import { RunRailProposed } from './run-rail-proposed';
import type { RunBundle } from './run-rail-proposed';

/** Proposed: the run rail with a Skills section between Runs on and Spend. */
const meta: Meta = {
  title: 'Pages/Agents/Run/Rail (proposed)',
  parameters: { layout: 'fullscreen' },
  decorators: [
    (Story) => (
      <TooltipProvider>
        <Story />
      </TooltipProvider>
    ),
  ],
};
export default meta;

/** A sample bundle as a run got it. Every skill from the `unreadable` Marketplace was not delivered. */
function bundle(slug: string, unreadable?: string): RunBundle {
  const b = bundleBySlug(slug);
  return {
    name: b.name,
    slug: b.slug,
    skills: b.skills.map((s) => ({
      title: s.skill.title,
      marketplace: s.marketplace,
      path: s.path,
      commit: s.marketplace === unreadable ? null : s.commit,
    })),
  };
}

const REVIEW = bundle('code-review-kit');
const OFFICE = bundle('office-documents');

const run = (id: string) => {
  const r = doneRun();
  r.body.data.id = id;
  return r;
};

const STATES = [
  { label: 'Two bundles', run: run('two-bundles'), bundles: [REVIEW, OFFICE] },
  { label: 'One bundle', run: run('one-bundle'), bundles: [REVIEW] },
  {
    label: 'A Marketplace not read',
    run: run('missing'),
    bundles: [
      bundle('code-review-kit', 'mattpocock-skills'),
      bundle('engineering-basics', 'mattpocock-skills'),
    ],
  },
  { label: 'No bundles', run: runningRun(), bundles: [] },
];

function Rail({ bundles }: { bundles: RunBundle[] }) {
  return <RunRailProposed run={toRunView(useRunContext())} bundles={bundles} />;
}

export const States: StoryObj = {
  decorators: runStory(STATES.map((s) => s.run)),
  render: () => (
    <Stack padding="loose" minHeight="screen" style={{ background: 'var(--color-background)' }}>
      <Grid
        gapX="spacious"
        gapY="loose"
        style={{ gridTemplateColumns: `repeat(${STATES.length}, 320px)`, alignItems: 'start' }}
      >
        {STATES.map((s) => (
          <Stack key={s.label} gap="snug">
            <Heading variant="subsection">{s.label}</Heading>
            <RunProvider slug="code-reviewer" runId={s.run.body.data.id}>
              <Rail bundles={s.bundles} />
            </RunProvider>
          </Stack>
        ))}
      </Grid>
    </Stack>
  ),
};
