import type { Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from 'storybook/test';
import { Grid, Heading, Stack, TooltipProvider } from '@runkora/hades';
import type { RunSender, RunSkills } from '@runkora/shared/api';
import {
  doneRun,
  joinedByPersonRun,
  runStory,
  runningRun,
  slackRun,
} from '../_lib/run-page-mock-data';
import type { MockRun } from '../_lib/run-page-mock-data';
import { RUN_GRADES } from '../_lib/run-grades-mock-data';
import { RunProvider, useRunContext } from '../_context/run-context';
import type { RunSkillView } from '../_lib/run-view';
import { toRunView } from '../_lib/to-run-view';
import { RunRail } from './run-rail';

/** The run page's right rail: the Code Reviewer mid-run and finished, a long Slack session, and its grades. */
const meta: Meta = {
  title: 'Pages/Agents/Run/Rail',
  parameters: { layout: 'fullscreen' },
  // The run page provides tooltips; the grades' question text shows in one.
  decorators: [
    (Story) => (
      <TooltipProvider>
        <Story />
      </TooltipProvider>
    ),
  ],
};
export default meta;

// The finished run takes its own id, so its stream and record are told apart from the live one.
const done = doneRun();
done.body.data.id = 'done-run';

const STATES = [
  { label: 'Code Reviewer, mid-run', run: runningRun() },
  { label: 'Code Reviewer, finished', run: done },
  { label: 'Long session', run: slackRun() },
];

/** The rail as the page draws it, from the run's context. */
function Rail() {
  return <RunRail run={toRunView(useRunContext())} />;
}

export const States: StoryObj = {
  decorators: runStory(STATES.map((s) => s.run)),
  render: () => (
    <Stack style={{ padding: 32, background: 'var(--color-background)', minHeight: '100vh' }}>
      <Grid
        style={{
          gridTemplateColumns: `repeat(${STATES.length}, 320px)`,
          columnGap: 40,
          rowGap: 16,
          alignItems: 'start',
        }}
      >
        {STATES.map((s) => (
          <Heading key={s.label} variant="subsection">
            {s.label}
          </Heading>
        ))}
        {STATES.map((s) => (
          <RunProvider key={s.label} slug="code-reviewer" runId={s.run.body.data.id}>
            <Rail />
          </RunProvider>
        ))}
      </Grid>
    </Stack>
  ),
};

/** A finished run with its own id and `grades`. */
const graded = (key: keyof typeof RUN_GRADES): MockRun => {
  const run = doneRun();
  run.body.data.id = `graded-${key}`;
  run.grades = RUN_GRADES[key];
  return run;
};

const GRADE_STATES = [
  { label: 'Pass', run: graded('pass') },
  { label: 'Fail', run: graded('fail') },
  { label: 'Uncertain', run: graded('uncertain') },
  { label: 'Capped', run: graded('capped') },
  { label: 'Not applicable', run: graded('notApplicable') },
  { label: 'Applies: uncertain', run: graded('appliesUncertain') },
  { label: 'Too large', run: graded('tooLarge') },
  { label: 'Error', run: graded('error') },
  { label: 'Not graded yet', run: runningRun() },
];

/** The rail's Grades section in every state, each read through the run's grades route. */
export const Grades: StoryObj = {
  decorators: runStory(GRADE_STATES.map((s) => s.run)),
  render: () => (
    // Hades has no prop for the background, fixed column widths or cell alignment.
    <Stack padding="loose" minHeight="screen" style={{ background: 'var(--color-background)' }}>
      <Grid
        gapX="spacious"
        gapY="loose"
        style={{ gridTemplateColumns: 'repeat(4, 320px)', alignItems: 'start' }}
      >
        {GRADE_STATES.map((s) => (
          <Stack key={s.label} gap="snug">
            <Heading variant="subsection">{s.label}</Heading>
            <RunProvider slug="code-reviewer" runId={s.run.body.data.id}>
              <Rail />
            </RunProvider>
          </Stack>
        ))}
      </Grid>
    </Stack>
  ),
};

const COMMIT = '3f2a9c1e0b7d4f5a6c8e9d0f1a2b3c4d5e6f7a8b';

/**
 * The run record's skills: each bundle's skills, and each skill once. A skill whose Marketplace is
 * `down` is not delivered as unavailable, and a skill named in `reasons` by path for that reason.
 */
function runSkills(
  bundles: { slug: string; name: string; paths: string[] }[],
  down?: string,
  reasons: Record<string, string> = {},
): RunSkills {
  const refs = (paths: string[]) =>
    paths.map((p) => ({ marketplace: p.split(':')[0]!, path: p.split(':')[1]! }));
  const all = [...new Set(bundles.flatMap((b) => b.paths))];
  return {
    bundles: bundles.map((b) => ({ slug: b.slug, name: b.name, skills: refs(b.paths) })),
    skills: refs(all).map((r) => ({
      ...r,
      name: r.path.split('/').pop()!,
      bundles: bundles
        .filter((b) => b.paths.includes(`${r.marketplace}:${r.path}`))
        .map((b) => b.slug),
      ...(r.marketplace === down
        ? { error: 'marketplace_unavailable' }
        : reasons[r.path]
          ? { error: reasons[r.path] }
          : { commit: COMMIT }),
    })),
  };
}

const REVIEW = {
  slug: 'code-review-kit',
  name: 'Code review kit',
  paths: [
    'mattpocock-skills:skills/code-review',
    'partner-skills:skills/systematic-debugging',
    'partner-skills:skills/test-driven-development',
  ],
};
const OFFICE = {
  slug: 'office-documents',
  name: 'Office documents',
  paths: ['anthropic-skills:skills/pdf', 'anthropic-skills:skills/docx'],
};
const HANDBOOK = {
  slug: 'engineering-handbook',
  name: 'Engineering handbook',
  paths: Array.from({ length: 16 }, (_, i) => `anthropic-skills:skills/practice-${i + 1}`),
};

/** A finished run with its own id that started with `skills`. */
const withSkills = (id: string, skills: RunSkills): MockRun => {
  const run = doneRun();
  run.body.data.id = id;
  run.body.data.skills = skills;
  return run;
};

const SKILL_STATES = [
  { label: 'All delivered', run: withSkills('skills-all', runSkills([REVIEW, OFFICE])) },
  {
    label: 'Some not delivered',
    run: withSkills('skills-some', runSkills([REVIEW, OFFICE], 'partner-skills')),
  },
  { label: 'One bundle, many skills', run: withSkills('skills-many', runSkills([HANDBOOK])) },
  {
    label: 'Past the size limit',
    run: withSkills(
      'skills-too-large',
      runSkills([OFFICE], undefined, { 'skills/pdf': 'too_large', 'skills/docx': 'too_large' }),
    ),
  },
  {
    label: 'Each skill reason',
    run: withSkills(
      'skills-reasons',
      runSkills([REVIEW, OFFICE], undefined, {
        'skills/code-review': 'skill_unavailable',
        'skills/systematic-debugging': 'invalid_name',
        'skills/test-driven-development': 'invalid_path',
        'skills/pdf': 'duplicate_name',
      }),
    ),
  },
  {
    label: 'Skills could not be loaded',
    run: withSkills('skills-unavailable', {
      bundles: [REVIEW, OFFICE].map((b) => ({ slug: b.slug, skills: [] })),
      skills: [],
      error: 'skills_unavailable',
    }),
  },
];

/** The Skills section: bundles collapsed, a bundle with a skill not delivered open on its own. */
export const Skills: StoryObj = {
  decorators: runStory(SKILL_STATES.map((s) => s.run)),
  render: () => (
    <Stack padding="loose" minHeight="screen" style={{ background: 'var(--color-background)' }}>
      <Grid
        gapX="spacious"
        gapY="loose"
        style={{ gridTemplateColumns: 'repeat(3, 320px)', alignItems: 'start' }}
      >
        {SKILL_STATES.map((s) => (
          <Stack key={s.label} gap="snug">
            <Heading variant="subsection">{s.label}</Heading>
            <RunProvider slug="code-reviewer" runId={s.run.body.data.id}>
              <Rail />
            </RunProvider>
          </Stack>
        ))}
      </Grid>
    </Stack>
  ),
};

/** The Slack session's rail with People open, for the sender its starting delivery recorded. */
const senderStory = (sender: RunSender): StoryObj => {
  const run = slackRun(sender);
  return {
    decorators: runStory([run]),
    render: () => (
      <Stack padding="loose" minHeight="screen" style={{ background: 'var(--color-background)' }}>
        <RunProvider slug="platform-help" runId={run.body.data.id}>
          <Rail />
        </RunProvider>
      </Stack>
    ),
    play: async ({ canvasElement }) => {
      await userEvent.click(
        await within(canvasElement).findByRole('button', { name: 'Who took part' }),
      );
    },
  };
};

/** The sender signed in to link the Slack account: the person started the run. */
export const SenderLinked: StoryObj = senderStory({
  external_id: 'U04ABCD12',
  user_id: 'usr_dana',
  user_name: 'Dana Lee',
  match: 'link',
});

/** The Slack account is linked to a person by email. */
export const SenderMatchedByEmail: StoryObj = senderStory({
  external_id: 'U04ABCD12',
  user_id: 'usr_dana',
  user_name: 'Dana Lee',
  match: 'email',
});

/** A comment joined the run from a linked person, who is listed beside the starter. */
export const JoinedSenderInPeople: StoryObj = (() => {
  const run = joinedByPersonRun();
  return {
    decorators: runStory([run]),
    render: () => (
      <Stack padding="loose" minHeight="screen" style={{ background: 'var(--color-background)' }}>
        <RunProvider slug="code-reviewer" runId={run.body.data.id}>
          <Rail />
        </RunProvider>
      </Stack>
    ),
    play: async ({ canvasElement }) => {
      await userEvent.click(
        await within(canvasElement).findByRole('button', { name: 'Who took part' }),
      );
    },
  };
})();

/** No person linked and Slack reported no name: "Slack account", with a neutral mark. */
export const SenderUnrecognized: StoryObj = senderStory({
  external_id: 'U04ABCD12',
  match: 'none',
});

/** A review run in a link chain: an issue inherited from the build run and a branch it created. */
export const LinkedSources: StoryObj = (() => {
  const run = doneRun();
  run.body.data.id = 'linked-run';
  run.body.data.sources = [
    ...(run.body.data.sources ?? []),
    {
      kind: 'issue',
      url: 'https://example-org.atlassian.net/browse/GEO-12',
      label: 'GEO-12',
      provider: 'atlassian',
      origin: 'inherited',
      from_run: '7c3e9a51-2b4d-4f6e-8a1b-9d0c2e3f4a5b',
    },
    {
      kind: 'branch',
      url: 'https://github.com/example-org/geo-utils/tree/GEO-12-followup',
      label: 'branch GEO-12-followup',
      provider: 'github',
      origin: 'observed',
    },
  ];
  return {
    decorators: runStory([run]),
    render: () => (
      <Stack padding="loose" minHeight="screen" style={{ background: 'var(--color-background)' }}>
        <RunProvider slug="code-reviewer" runId={run.body.data.id}>
          <Rail />
        </RunProvider>
      </Stack>
    ),
  };
})();

const usageExamples = [
  { label: 'Invoked', usage: [1, 2, 0] },
  { label: 'Skipped delivery', usage: [0, 0, undefined] },
  { label: 'Untracked', usage: [null, null, null] },
].map((item, i) => ({
  ...item,
  run: withSkills(
    'usage-' + i,
    runSkills(
      [REVIEW],
      undefined,
      i === 1 ? { 'skills/test-driven-development': 'too_large' } : {},
    ),
  ),
}));

function UsageRail({ usage }: { usage: RunSkillView['invocations'][] }) {
  const run = toRunView(useRunContext());
  if (!run.record) return null;
  const bundles = run.record.bundles.map((b) => ({
    ...b,
    skills: b.skills.map((s, i) => ({ ...s, invocations: usage[i] })),
  }));
  return <RunRail run={{ ...run, record: { ...run.record, bundles } }} />;
}

export const SkillUsage: StoryObj = {
  decorators: runStory(usageExamples.map((s) => s.run)),
  render: () => (
    <Stack padding="loose" minHeight="screen" style={{ background: 'var(--color-background)' }}>
      <Stack direction="horizontal" gap="loose" wrap>
        {usageExamples.map(({ label, run, usage }) => (
          <Stack key={label} gap="snug">
            <Heading variant="subsection">{label}</Heading>
            <RunProvider slug="code-reviewer" runId={run.body.data.id}>
              <UsageRail usage={usage} />
            </RunProvider>
          </Stack>
        ))}
      </Stack>
    </Stack>
  ),
  play: async ({ canvasElement }) => {
    for (const { label } of usageExamples) {
      const section = within(canvasElement).getByRole('heading', { name: label }).parentElement!;
      const button = await within(section).findByRole('button', { name: /Code review kit/ });
      if (button.getAttribute('aria-expanded') === 'false') await userEvent.click(button);
    }
  },
};
