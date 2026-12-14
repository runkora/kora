import { describe, expect, it } from 'vitest';
import { workload, slug } from './bundle-usage-story-fixtures';
import { pageSize } from '../../../_components/usage-types';

describe('bundle usage windows', () => {
  it.each(['24h', '7d', '30d', '90d'] as const)(
    'reconciles the %s totals across every view',
    (period) => {
      const { skills, agents, total, buckets } = workload(period);
      for (const rows of [agents, buckets]) {
        for (const key of ['attached', 'used', 'calls'] as const) {
          expect(rows.reduce((sum, row) => sum + row[key], 0)).toBe(total[key]);
        }
      }
      expect(skills.reduce((sum, row) => sum + row.calls, 0)).toBe(total.calls);
      expect(total.used).toBeLessThan(total.attached);
      expect(total.used).toBeGreaterThan(total.attached / 2);
      expect(total.calls).toBeGreaterThan(total.used);
      expect(agents.some((a) => a.used === 0)).toBe(true);
    },
  );
  it('retains previous membership and returns the runs that invoked a skill', () => {
    const month = workload('30d');
    const recent = workload('7d');
    expect(month.skills[3]!.attached).toBeLessThan(month.total.attached);
    expect(recent.skills[3]!.attached).toBe(recent.total.attached);
    expect(month.buckets.slice(-7)).toEqual(recent.buckets);
    const skill = month.skills[3]!;
    const first = workload('30d', 'regular', { skills: [skill.key] });
    const second = workload('30d', 'regular', { page: 1, skills: [skill.key] });
    expect(first.matches).toBe(skill.used);
    const rows = [...first.runs, ...second.runs];
    expect(rows.every((r) => r.counts[3]! > 0)).toBe(true);
    expect(new Set(rows.map((r) => r.id)).size).toBe(pageSize * 2);
  });
  it('counts runs with an attachment even if a given agent never used it', () => {
    const agent = workload('30d').agents.find((a) => !a.used)!;
    expect(workload('30d', 'regular', { agents: [agent.key] }).matches).toBe(agent.attached);
    expect(workload('30d', 'empty').total.attached).toBe(0);
    expect(workload('30d', 'single').total.attached).toBe(1);
  });
});

it('keeps the two invocation shortcuts disjoint and limits repeated skills to multi-call runs', () => {
  const all = workload('30d');
  const single = workload('30d', 'regular', { invocations: ['One invocation'] });
  const multiple = workload('30d', 'regular', { invocations: ['Multiple invocations'] });
  const repeated = workload('30d', 'regular', { invocations: ['Repeated skill'] });
  expect(single.matches).toBe(all.single);
  expect(single.matches + multiple.matches).toBe(all.total.used);
  expect(repeated.matches).toBe(all.repeats);
  expect(repeated.matches).toBeLessThan(multiple.matches);
  expect(repeated.runs.every((r) => r.counts.some((n) => n > 1))).toBe(true);
  const run = repeated.runs[0]!;
  expect(workload('90d', 'regular', { query: run.id }).runs).toEqual([run]);
});

it('keeps a large run consistent across history, skill filters and run detail', () => {
  const { runs, skills } = workload('30d');
  const run = runs.find((r) => r.counts.filter(Boolean).length >= 8);
  expect(run).toBeDefined();
  const skill = skills[run!.counts.findLastIndex(Boolean)]!;
  expect(workload('90d', 'regular', { skills: [skill.key], query: run!.id }).runs).toEqual([run]);
});

it('combines filters across columns without changing the summary', () => {
  const all = workload('7d');
  const selection = {
    agents: ['story-writer', 'product-analyst'],
    skills: all.skills.slice(0, 2).map((s) => s.key),
    invocations: ['Multiple invocations'],
  };
  const filtered = workload('7d', 'regular', selection);
  expect(filtered.total).toEqual(all.total);
  expect(filtered.skills).toEqual(all.skills);
  expect(filtered.matches).toBeGreaterThan(pageSize);
  expect(
    filtered.runs.every(
      (r) =>
        selection.agents.includes(slug(r.agent)) && (r.counts[0] || r.counts[1]) && r.calls > 1,
    ),
  ).toBe(true);
  expect(filtered.matches).toBe(
    selection.agents.reduce(
      (sum, agent) => sum + workload('7d', 'regular', { ...selection, agents: [agent] }).matches,
      0,
    ),
  );
  expect(workload('7d', 'regular', { ...selection, invocations: ['No invocations'] }).matches).toBe(
    0,
  );
  expect(
    workload('7d', 'regular', { invocations: ['One invocation', 'Multiple invocations'] }).matches,
  ).toBe(all.total.used);
});

it('orders all matching runs before paging and keeps the newest run first on ties', () => {
  const page = (index: number) =>
    workload('30d', 'regular', {
      sort: 'calls',
      dir: 'desc',
      skills: ['runkora-skills/skills/product/acceptance-criteria'],
      page: index,
    }).runs;
  const rows = [...page(0), ...page(1)];
  expect(new Set(rows.map((r) => r.id)).size).toBe(pageSize * 2);
  expect(rows).toEqual(rows.toSorted((a, b) => b.calls - a.calls || b.at - a.at));
  expect(rows.at(-1)!.calls).toBeGreaterThan(2);
  const oldest = workload('30d', 'regular', { dir: 'asc' });
  expect(oldest.runs[0]!.id).toBe(String(900000 - oldest.matches));
  expect(
    workload('30d', 'regular', { sort: 'calls', dir: 'asc' }).runs.every((r) => !r.calls),
  ).toBe(true);
});
