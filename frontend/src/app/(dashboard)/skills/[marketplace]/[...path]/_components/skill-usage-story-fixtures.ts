/** @tier 3 — Skill usage examples for the PDF skill in two bundles. */
import { bundleFixture } from '../../../_components/bundle-story-fixtures';
import {
  pageSize,
  type UsageLoader,
  type SkillHistoryQuery,
  type SkillUsageWindow,
  type SkillUsageRun,
} from '../../../_components/usage-types';
import { pdfSkill } from '../../../_components/skills-story-fixtures';

const office = bundleFixture('office-documents');
const engineering = bundleFixture('engineering-basics');
const { name, marketplace, commit } = pdfSkill();

function example(
  title: string,
  agent: string,
  bundles: (typeof office)[],
  calls: number | null,
): SkillUsageRun {
  return {
    id: title,
    title,
    agent,
    bundles: bundles.map((b) => b.name),
    name,
    marketplace,
    commit,
    calls: calls ?? 0,
    untracked: calls === null,
  };
}
const rows = [
  example('Compare agreements', 'Contract Summariser', [office], 2),
  example('Publish release notes', 'Release Bot', [office], 0),
  example('Review specifications', 'Code Reviewer', [office, engineering], 1),
  example('Review templates', 'Code Reviewer', [office], 0),
  example('Compile changes', 'Release Bot', [office], null),
  example('Check API documentation', 'Code Reviewer', [engineering], 0),
];

function totals(runs: SkillUsageRun[]) {
  return {
    attached: runs.length,
    used: runs.filter((r) => r.calls).length,
    calls: runs.reduce((sum, r) => sum + r.calls, 0),
    unknown: runs.filter((r) => r.untracked).length,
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

export const loadSkillUsage: UsageLoader<SkillHistoryQuery, SkillUsageWindow> = async (
  _,
  filters,
) => {
  const query = filters.query.trim().toLowerCase();
  const agent = agents.find((a) => a.key === filters.agent);
  const bundle = bundles.find((b) => b.key === filters.bundle);
  const runs = rows.filter((run) => {
    if (agent && run.agent !== agent.name) return false;
    if (bundle && !run.bundles.includes(bundle.name)) return false;
    if (
      query &&
      !run.title.toLowerCase().includes(query) &&
      !run.agent.toLowerCase().includes(query)
    )
      return false;
    const status = run.untracked ? 'Untracked' : run.calls ? 'Used' : 'No use recorded';
    return filters.outcome === 'All runs' || filters.outcome === status;
  });
  return {
    total: totals(rows),
    agents,
    bundles,
    runs: runs.slice(filters.page * pageSize, (filters.page + 1) * pageSize),
    matches: runs.length,
  };
};
