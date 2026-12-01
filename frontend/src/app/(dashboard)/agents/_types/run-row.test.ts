import { describe, expect, it } from 'vitest';
import type { RunSender, RunWithAttribution } from '@runkora/shared/api';
import { indexAgentTypes, runRowMatches, toRunRow } from './index';

const run: RunWithAttribution = {
  id: 'run-1',
  tenant_id: 't-1',
  agent_type_id: 'at-1',
  state: 'completed',
  pod_name: 'session-manager-pool-0',
  created_by: 'alice',
  started_at: null,
  completed_at: null,
  created_at: '2026-10-24T00:00:00Z',
  updated_at: '2026-10-24T00:00:00Z',
  identity_mode: 'delegated',
  agent_slug: 'reviewer',
  agent_name: 'Reviewer',
};

describe('toRunRow', () => {
  it('names the agent from the run when the agent list no longer has it', () => {
    const row = toRunRow(run, indexAgentTypes([]));
    expect(row.agentTypeName).toBe('Reviewer');
    expect(row.agentTypeSlug).toBe('reviewer');
    expect(row.delegated).toBe(true);
  });

  const senders: [string, RunSender, { name: string; matched: boolean }][] = [
    [
      'a linked person',
      {
        external_id: '4821',
        name: 'dana-example',
        user_id: 'u-1',
        user_name: 'Dana Lee',
        match: 'link',
      },
      { name: 'Dana Lee', matched: true },
    ],
    [
      'a person linked by email',
      { external_id: 'U04', user_id: 'u-1', user_name: 'Dana Lee', match: 'email' },
      { name: 'Dana Lee', matched: true },
    ],
    [
      'an unmatched outside account',
      { external_id: '4821', name: 'dana-example', match: 'none' },
      { name: 'dana-example', matched: false },
    ],
    // The API sends no name for a person whose profile holds only the subject.
    [
      'the outside account of a matched person with no display name',
      { external_id: '4821', name: 'dana-example', user_id: 'u-1', match: 'link' },
      { name: 'dana-example', matched: false },
    ],
  ];

  it.each(senders)("reads a trigger's sender as %s", (_label, sender, want) => {
    const row = toRunRow(
      { ...run, started_by: { trigger_id: 't-1', sender } },
      indexAgentTypes([]),
    );
    expect(row.startedByTrigger?.sender).toMatchObject({ ...want, provider: null });
  });

  it("gives a sender with no name its trigger source's provider, never the outside id", () => {
    const row = toRunRow(
      {
        ...run,
        started_by: { trigger_id: 't-1', sender: { external_id: 'U04DANA01', match: 'none' } },
        sources: [
          { kind: 'trigger', url: 'https://example.slack.com/1', label: 't', provider: 'slack' },
        ],
      },
      indexAgentTypes([]),
    );
    expect(row.startedByTrigger?.sender).toEqual({ name: null, matched: false, provider: 'slack' });
  });

  it('records no sender for a run whose trigger reported none', () => {
    const row = toRunRow({ ...run, started_by: { trigger_id: 't-1' } }, indexAgentTypes([]));
    expect(row.startedByTrigger?.sender).toBeNull();
  });
});

describe('runRowMatches', () => {
  const row = toRunRow(
    {
      ...run,
      started_by: {
        trigger_id: 't-1',
        trigger_name: 'review-pull-requests',
        sender: {
          external_id: '4821',
          name: 'dana-example',
          user_id: 'u-1',
          user_name: 'Dana Lee',
          match: 'link',
        },
      },
    },
    indexAgentTypes([]),
  );

  it('finds a run by the person its sender was matched to, their outside account, and its trigger', () => {
    expect(runRowMatches(row, 'lee')).toBe(true);
    expect(runRowMatches(row, 'example')).toBe(true);
    expect(runRowMatches(row, 'review-pull')).toBe(true);
  });

  it('never matches on the outside id', () => {
    expect(runRowMatches(row, '4821')).toBe(false);
  });
});
