import { describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import type { McpCatalogTool, McpServer } from '@runkora/shared/api';
import { McpToolTree } from './mcp-tool-tree';

const server = (name: string, integration?: string): McpServer => ({
  name,
  display_name: name,
  description: '',
  transport: 'streamable-http',
  caller_identity: 'none',
  endpoint: '',
  global: false,
  ...(integration && { integration }),
  tool_count: 1,
  domains: [],
  last_synced: '',
  status: 'healthy',
});

const tool = (slug: string): McpCatalogTool => ({
  tenant_id: 't',
  server_slug: slug,
  tool_name: 'issues.list',
  scope: `mcp:${slug}:issues.list:use`,
  description: '',
});

describe('McpToolTree with an Integration server', () => {
  it('lists the Integration server first, labelled with where it comes from', () => {
    render(
      <McpToolTree
        servers={[server('alpha'), server('github-example-org', 'github-example-org')]}
        catalog={[tool('alpha'), tool('github-example-org')]}
        granted={[]}
        onChange={vi.fn()}
      />,
    );
    const grants = screen.getAllByRole('checkbox', { name: /^Grant all .* tools$/ });
    expect(grants.map((c) => c.getAttribute('aria-label'))).toEqual([
      'Grant all github-example-org tools',
      'Grant all alpha tools',
    ]);
    expect(screen.getByText('from github-example-org')).toBeTruthy();
  });
});
