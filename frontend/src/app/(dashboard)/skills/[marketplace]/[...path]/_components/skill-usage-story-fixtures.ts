/** @tier 3 — Skill usage examples for the PDF skill in two bundles. */
import { bundleFixture } from '../../../_components/bundle-story-fixtures';
import { pageSize, type SkillUsageRun } from '../../../_types/usage';
import type { MockRequest } from '@runkora/storybook/mock-api';
import type { SkillUsageResponse } from '@runkora/shared/api';
import { pdfSkill } from '../../../_components/skills-story-fixtures';

const office = bundleFixture('office-documents');
const engineering = bundleFixture('engineering-basics');
const { name, marketplace, commit } = pdfSkill();

function example(
  id: string,
  title: string,
  agent: string,
  bundles: (typeof office)[],
  calls: number | 'undelivered',
): SkillUsageRun {
  return {
    id,
    at: Date.UTC(2026, 11, 14, 12) - (900000 - Number(id)) * 3600000,
    agent_slug: agent.toLowerCase().replaceAll(' ', '-'),
    skills: [],
    title,
    agent,
    bundles: bundles.map((b) => b.name),
    name,
    marketplace,
    commit: calls === 'undelivered' ? undefined : commit,
    calls: calls === 'undelivered' ? 0 : calls,
  };
}
const rows = [
  example('899999', 'Compare agreements', 'Contract Summariser', [office], 2),
  example('899998', 'Publish release notes', 'Release Bot', [office], 0),
  example('899997', 'Review specifications', 'Code Reviewer', [office, engineering], 1),
  example('899996', 'Review templates', 'Code Reviewer', [office], 0),
  example('899995', 'Compile changes', 'Release Bot', [office], 'undelivered'),
  example('899994', 'Check API documentation', 'Code Reviewer', [engineering], 0),
];

function totals(runs: SkillUsageRun[]) {
  return {
    attached: runs.length,
    used: runs.filter((r) => r.calls).length,
    calls: runs.reduce((sum, r) => sum + r.calls, 0),
  };
}

const agents = Array.from(new Set(rows.map((r) => r.agent)), (agent) => ({
  key: agent.toLowerCase().replaceAll(' ', '-'),
  name: agent,
  ...totals(rows.filter((r) => r.agent === agent)),
}));
const bundles = [office, engineering].map((b) => ({
  key: b.slug,
  name: b.name,
  ...totals(rows.filter((r) => r.bundles.includes(b.name))),
}));

export function skillUsageResponse({ url }: MockRequest) {
  const params = url.searchParams;
  const query = params.get('q')?.toLowerCase();
  const agent = params.get('agent');
  const bundle = bundles.find((b) => b.key === params.get('in_bundle'));
  const calls = params.get('calls');
  const page = Number(params.get('page'));
  const runs = rows.filter((run) => {
    if (agent && run.agent_slug !== agent) return false;
    if (bundle && !run.bundles.includes(bundle.name)) return false;
    if (
      query &&
      ![run.id, run.title, run.agent].some((field) => field.toLowerCase().includes(query))
    )
      return false;
    const status = !run.commit ? 'undelivered' : run.calls ? 'used' : 'unused';
    return !calls || calls === status;
  });
  return {
    data: {
      total: totals(rows),
      agents,
      bundles,
      skills: [],
      single: 1,
      repeats: 1,
      buckets: [],
      runs: runs.slice(page * pageSize, (page + 1) * pageSize),
      matches: runs.length,
    } satisfies SkillUsageResponse,
  };
}
