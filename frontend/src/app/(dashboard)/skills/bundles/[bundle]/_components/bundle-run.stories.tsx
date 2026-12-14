/** @tier 3 — skills/bundles/[bundle]-scoped. The run opened from a bundle's history. */
import type { Meta, StoryObj } from '@storybook/react';
import { RunShell } from '@runkora/app/(chat)/agents/[slug]/runs/[runId]/_components/run-shell';
import {
  doneRun,
  runStory,
  type MockRun,
} from '@runkora/app/(chat)/agents/[slug]/runs/[runId]/_lib/run-page-mock-data';
import { names, workload, slug, skillPath } from './bundle-usage-story-fixtures';

const query = new URLSearchParams(window.location.search);
const mode = query.get('scenario');
const row = workload('90d', mode === 'outlier' || mode === 'single' ? mode : 'regular', {
  query: query.get('run') ?? '899997',
}).runs[0];
const bundle = 'product-definition';
function mock(): MockRun {
  if (!row) throw new Error('Run not found');
  const at = (seconds: number) => new Date(row.at + seconds * 1000).toISOString();
  const event = (seconds: number, type: string, payload: unknown) => ({
    type,
    data: { at: at(seconds), payload },
  });
  const refs = names
    .slice(0, row.members)
    .map((name) => ({ marketplace: 'runkora-skills', path: skillPath(name) }));
  const calls = row.counts.flatMap((count, i) =>
    Array.from({ length: count }, () => slug(names[i]!)),
  );
  const summary = row.agent + ' · Run #' + row.id;
  const agent = slug(row.agent);
  const { tenant_id, usage } = doneRun().body.data;
  const end = 12 + calls.length * 6;
  return {
    body: {
      data: {
        id: row.id,
        tenant_id,
        agent_type_id: agent,
        created_by: 'system',
        created_at: at(0),
        updated_at: at(end),
        started_at: at(0),
        completed_at: at(end),
        state: 'completed',
        pod_name: '',
        summary,
        usage,
        skills: {
          bundles: [{ slug: bundle, name: 'Product definition', skills: refs }],
          skills: refs.map((ref, i) => ({
            ...ref,
            name: slug(names[i]!),
            invocations: row.counts[i]!,
            commit: '3f2a9c1e0b7d4f5a6c8e9d0f1a2b3c4d5e6f7a8b',
            bundles: [bundle],
          })),
        },
      },
      agent_type: {
        id: agent,
        name: row.agent,
        slug: agent,
        framework: 'claude-code',
        identity_mode: 'autonomous',
      },
      can_steer: false,
      trace_url: null,
    },
    usage: { spend_usd: usage?.cost_usd ?? 0 },
    events: [
      event(0, 'run_state', { state: 'active' }),
      ...calls.flatMap((skill, i) => [
        event(4 + i * 6, 'tool_use', { id: String(i + 1), name: 'Skill', input: { skill } }),
        event(5 + i * 6, 'tool_result', {
          tool_use_id: String(i + 1),
          content: 'Launching skill: ' + skill,
        }),
      ]),
      event(end, 'run_state', { state: 'completed' }),
    ],
  };
}
const run = mock();
const meta: Meta<typeof RunShell> = {
  title: 'Pages/Skills/Bundle/Run',
  component: RunShell,
  parameters: {
    layout: 'fullscreen',
    nextjs: {
      appDirectory: true,
      navigation: {
        pathname: '/agents/' + run.body.agent_type.slug + '/runs/' + run.body.data.id,
        query: { from: 'runs' },
      },
    },
  },
  decorators: runStory([run], []),
};
export default meta;
export const Detail: StoryObj<typeof RunShell> = {
  args: { slug: run.body.agent_type.slug!, runId: run.body.data.id },
};
