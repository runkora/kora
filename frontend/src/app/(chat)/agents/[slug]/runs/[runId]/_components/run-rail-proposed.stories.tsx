import type { Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from 'storybook/test';
import { Grid, Heading, Stack, TooltipProvider } from '@runkora/hades';
import {
  bundleBySlug,
  SKILL_CATALOG,
} from '@runkora/app/(dashboard)/skills/_components/skill-bundles-proposed-fixtures';
import { doneRun, runStory } from '../_lib/run-page-mock-data';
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

const COMMIT = '3f2a9c1e0b7d4f5a6c8e9d0f1a2b3c4d5e6f7a8b';

/** A sample bundle as a run got it. Every skill from the `unreachable` Marketplace was not delivered. */
function runBundle(slug: string, unreachable?: string): RunBundle {
  const b = bundleBySlug(slug);
  return {
    name: b.name,
    slug: b.slug,
    skills: b.skills.map((s) => ({
      title: s.skill.title,
      marketplace: s.marketplace,
      path: s.path,
      commit: s.marketplace === unreachable ? null : s.commit,
    })),
  };
}

/** One bundle of sixteen skills from the sample catalog, all delivered. */
const MANY: RunBundle = {
  name: 'Engineering handbook',
  slug: 'engineering-handbook',
  skills: SKILL_CATALOG.slice(0, 16).map((s) => ({
    title: s.title,
    marketplace: s.marketplace,
    path: s.path,
    commit: COMMIT,
  })),
};

const OPENED = 'Every bundle open';

function Rail({ bundles }: { bundles: RunBundle[] }) {
  return <RunRailProposed run={toRunView(useRunContext())} bundles={bundles} />;
}

/** The rail as the page opens it, and beside it with every bundle open to show its skills. */
const story = (id: string, bundles: RunBundle[]): StoryObj => {
  const run = doneRun();
  run.body.data.id = id;
  const columns = bundles.length ? ['As the run page opens it', OPENED] : ['No bundles'];
  return {
    decorators: runStory([run]),
    render: () => (
      <Stack padding="loose" minHeight="screen" style={{ background: 'var(--color-background)' }}>
        <Grid
          gapX="spacious"
          gapY="loose"
          style={{ gridTemplateColumns: `repeat(${columns.length}, 320px)`, alignItems: 'start' }}
        >
          {columns.map((label) => (
            <Stack key={label} gap="snug" role="group" aria-label={label}>
              <Heading variant="subsection">{label}</Heading>
              <RunProvider slug="code-reviewer" runId={id}>
                <Rail bundles={bundles} />
              </RunProvider>
            </Stack>
          ))}
        </Grid>
      </Stack>
    ),
    play: async ({ canvasElement }) => {
      if (!bundles.length) return;
      const column = within(await within(canvasElement).findByRole('group', { name: OPENED }));
      for (const b of bundles) {
        const trigger = await column.findByRole('button', { name: new RegExp(`^${b.name}`) });
        if (trigger.getAttribute('aria-expanded') === 'false') await userEvent.click(trigger);
      }
      (canvasElement.ownerDocument.activeElement as HTMLElement | null)?.blur();
    },
  };
};

export const AllDelivered = story('all-delivered', [
  runBundle('code-review-kit'),
  runBundle('office-documents'),
]);

/** partner-skills could not be read when the run started: two skills in Code review kit are missing. */
export const SomeNotDelivered = story('some-not-delivered', [
  runBundle('code-review-kit', 'partner-skills'),
  runBundle('office-documents', 'partner-skills'),
]);

export const OneBundleManySkills = story('one-bundle-many-skills', [MANY]);

export const NoBundles = story('no-bundles', []);
