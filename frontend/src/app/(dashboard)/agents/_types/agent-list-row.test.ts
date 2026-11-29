import { describe, expect, it } from 'vitest';
import type { AgentType } from '@runkora/shared/api';
import { toAgentListRow, toAgentTypeRow } from './index';

const agent = {
  id: 'agt-1',
  tenant_id: 't',
  name: 'Reviewer',
  slug: 'reviewer',
  description: 'Reviews pull requests',
  framework: 'claude-code',
  identity_mode: 'autonomous',
  state: 'active',
  grant_scopes: ['inference:invoke'],
  mcp_tools: ['mcp:github:create_issue:use'],
  connectors: [{ connection: 'github', actions: ['pulls:read'] }],
  system_prompt: 'A long prompt',
  max_concurrent_runs: 10,
  created_at: '2026-11-01T00:00:00Z',
  updated_at: '2026-11-02T00:00:00Z',
  can_run: true,
  can_edit: true,
  can_delete: true,
} as unknown as AgentType;

describe('toAgentListRow', () => {
  it('keeps the fields the list draws and drops prompts, tools and grants', () => {
    const row = toAgentListRow(toAgentTypeRow(agent));
    expect(row).toMatchObject({
      id: 'agt-1',
      name: 'Reviewer',
      slug: 'reviewer',
      description: 'Reviews pull requests',
      framework: 'Claude Code',
      frameworkKey: 'claude-code',
      identityMode: 'autonomous',
      state: 'active',
      createdAt: '2026-11-01T00:00:00Z',
      canRun: true,
      declared: false,
    });
    for (const dropped of ['systemPrompt', 'mcpTools', 'grantScopes', 'connectors', 'guardrails']) {
      expect(row).not.toHaveProperty(dropped);
    }
  });
});
