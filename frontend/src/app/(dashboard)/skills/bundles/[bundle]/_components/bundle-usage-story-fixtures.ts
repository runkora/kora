/** @tier 3 — Storybook workload for the Product definition bundle. */
import { PERIOD_DAYS, type Period } from '../../../../agents/_lib/spend';

import {
  initialHistory,
  pageSize,
  type HistoryQuery,
  type UsageWindow,
} from '../../../_components/usage-types';
export const slug = (name: string) => name.toLowerCase().replaceAll(' ', '-');
export const skillPath = (name: string) => 'skills/product/' + slug(name);
const skillKey = (name: string) => 'runkora-skills/' + skillPath(name);
export const names = [
  'Acceptance criteria',
  'Requirements analysis',
  'Journey impact assessment',
  'Decision brief',
  'Story mapping',
  'Risk assessment',
  'Release readiness',
  'Dependency analysis',
  'Scope review',
  'Accessibility review',
  'Test scenarios',
  'Stakeholder review',
];
export const agentNames = [
  'Story writer',
  'Product analyst',
  'Backlog triage',
  'Delivery planner',
  'Discovery lead',
  'Service designer',
  'Product operations',
  'Release coordinator',
  'Research analyst',
  'Roadmap planner',
  'Feedback triage',
  'Documentation assistant',
];
const end = Date.UTC(2026, 11, 15);
const hour = 3600000;
export type Scenario = 'regular' | 'empty' | 'single' | 'outlier';
const counter = (name: string) => ({ name, attached: 0, used: 0, calls: 0 });

function sampleStream(index: number) {
  let seed = Math.imul(index, 2654435761);
  return () => {
    seed = (Math.imul(1664525, seed) + 1013904223) >>> 0;
    return seed / 4294967296;
  };
}

export function workload(
  period: Period,
  scenario: Scenario = 'regular',
  options: Partial<HistoryQuery> = {},
) {
  const filters = { ...initialHistory, ...options };
  const { page, query, sort, dir } = filters;
  const selectedSkills = filters.skills.map((key) =>
    names.findIndex((name) => skillKey(name) === key),
  );
  const days = PERIOD_DAYS[period];
  const skills = names.map(counter);
  const agents = agentNames.map(counter);
  if (scenario === 'outlier')
    agents[0]!.name = 'International customer experience and accessibility requirements analyst';
  const buckets = Array.from({ length: days === 1 ? 24 : days }, (_, i) => ({
    at: end - days * 24 * hour + i * (days === 1 ? hour : 24 * hour),
    used: 0,
    attached: 0,
    calls: 0,
  }));
  const search = query.trim().replace(/^#/, '').toLowerCase();
  let single = 0;
  let repeats = 0;
  const runs: {
    members: number;
    at: number;
    agent: string;
    calls: number;
    id: string;
    counts: number[];
  }[] = [];

  const total = counter('Product definition');
  // Seed each hour independently so shorter windows are exact subsets of longer ones.
  for (let h = 0; h < days * 24; h++) {
    const random = sampleStream(h + 19);
    const extra = sampleStream(h + 28);
    const at = end - (h + 1) * hour;
    const day = new Date(at);
    const weekend = day.getUTCDay() % 6 === 0;
    const busy = day.getUTCHours() >= 7 && day.getUTCHours() < 19;
    const size =
      scenario === 'empty'
        ? 0
        : scenario === 'single'
          ? Number(h === 0)
          : Math.round(
              (busy ? 146 : 49) *
                (weekend ? 0.31 : 1) *
                (0.7 + random() * 0.6) *
                (scenario === 'outlier' && Math.floor(h / 24) === 0 ? 5 : 1),
            );
    const bucket = buckets[buckets.length - 1 - (days === 1 ? h : Math.floor(h / 24))]!;
    for (let n = 0; n < size; n++) {
      const idx = Math.floor(random() ** 2.15 * agents.length);
      const agent = agents[idx]!;

      // Older runs retain the three skills attached before the bundle expanded.
      const members = h < 14 * 24 ? names.length : 3;
      const counts = Array<number>(members).fill(0);
      const core = Math.min(members, 4);
      const invoke =
        random() <
        ([0.95, 0.89, 0.81, 0.84, 0.75, 0.88, 0.74, 0.49, 0.8, 0.61, 0.28, 0][idx] ?? 0) -
          (h >= 12 * 24 ? 0.08 : 0);
      if (invoke) {
        const primary = [0, 1, 1, 0, 2, 2, 0, 0, 1, 3, 2, 0][idx]! % core;
        for (let k = 0; k < core; k++) {
          if (k === primary || random() < [0.53, 0.39, 0.17, 0.065][k]!)
            counts[k] = random() < 0.14 ? 2 : 1;
        }
        // A full review calls most skills. Other runs use a few specialised skills.
        const review = extra() < 0.02;
        for (let k = core; k < members; k++) {
          if (extra() < (review ? 0.9 : 0.15 / k)) counts[k] = 1;
        }
      }
      let calls = 0;
      for (let k = 0; k < members; k++) {
        const skill = skills[k]!;
        skill.attached++;
        const count = counts[k]!;
        if (count) {
          skill.used++;
          skill.calls += count;
          calls += count;
        }
      }
      for (const item of [total, agent, bucket]) {
        item.attached++;
        if (calls) item.used++;
        item.calls += calls;
      }
      const repeated = counts.some((c) => c > 1);
      if (calls === 1) single++;
      if (repeated) repeats++;
      if (
        filters.invocations.length &&
        !filters.invocations.some((option) => {
          switch (option) {
            case 'No invocations':
              return calls === 0;
            case 'One invocation':
              return calls === 1;
            case 'Multiple invocations':
              return calls > 1;
            case 'Repeated skill':
              return repeated;
          }
        })
      )
        continue;
      if (filters.agents.length && !filters.agents.includes(slug(agent.name))) continue;
      if (selectedSkills.length && !selectedSkills.some((i) => counts[i])) continue;
      const id = (900000 - total.attached).toString();
      if (search && !id.includes(search)) continue;
      runs.push({
        id,
        members,
        calls,
        agent: agent.name,
        at: at + Math.floor((hour * (size - n - 1)) / size),
        counts,
      });
    }
  }
  // Runs arrive newest first. Stable sorting keeps ties in that order.
  if (sort === 'calls')
    runs.sort((a, b) => (dir === 'asc' ? a.calls - b.calls : b.calls - a.calls));
  else if (dir === 'asc') runs.reverse();
  return {
    skills: skills.filter((s) => s.attached).map((s) => ({ ...s, key: skillKey(s.name) })),
    agents: agents
      .filter((a) => a.attached)
      .sort((a, b) => b.attached - a.attached)
      .map((a) => ({ ...a, key: slug(a.name) })),
    buckets,
    bundles: [],
    total,
    runs: runs.slice(page * pageSize, (page + 1) * pageSize).map((r) => ({
      ...r,
      agent_slug: slug(r.agent),
      title: r.agent + ' · Run #' + r.id,
      bundles: ['Product definition'],
      skills: r.counts
        .flatMap((count, i) =>
          count ? [{ key: skillKey(names[i]!), name: names[i]!, count }] : [],
        )
        .sort((a, b) => b.count - a.count),
    })),
    matches: runs.length,
    single,
    repeats,
  } satisfies UsageWindow;
}
