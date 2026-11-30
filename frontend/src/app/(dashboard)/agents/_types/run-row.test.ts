import { describe, expect, it } from 'vitest';
import type { RunSender, RunWithAttribution } from '@runkora/shared/api';
import { indexAgentTypes, toRunRow } from './index';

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

  it("reads a trigger's sender as the matched person, or as the outside account", () => {
    const sender = (s: RunSender) =>
      toRunRow({ ...run, started_by: { trigger_id: 't-1', sender: s } }, indexAgentTypes([]))
        .startedByTrigger?.sender;
    expect(
      sender({
        external_id: '4821',
        name: 'dana-example',
        user_id: 'u-1',
        user_name: 'Dana Lee',
        match: 'link',
      }),
    ).toEqual({ name: 'Dana Lee', matched: true, provider: null });
    expect(
      sender({ external_id: 'U04', user_id: 'u-1', user_name: 'Dana Lee', match: 'email' }),
    ).toEqual({ name: 'Dana Lee', matched: true, provider: null });
    expect(sender({ external_id: '4821', name: 'dana-example', match: 'none' })).toEqual({
      name: 'dana-example',
      matched: false,
      provider: null,
    });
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

  it('keeps the outside account for a matched person with no display name', () => {
    const row = toRunRow(
      {
        ...run,
        started_by: {
          trigger_id: 't-1',
          sender: { external_id: '4821', name: 'dana-example', user_id: 'u-1', match: 'link' },
        },
      },
      indexAgentTypes([]),
    );
    expect(row.startedByTrigger?.sender).toEqual({
      name: 'dana-example',
      matched: false,
      provider: null,
    });
  });

  it('records no sender for a run whose trigger reported none', () => {
    const row = toRunRow({ ...run, started_by: { trigger_id: 't-1' } }, indexAgentTypes([]));
    expect(row.startedByTrigger?.sender).toBeNull();
  });
});
