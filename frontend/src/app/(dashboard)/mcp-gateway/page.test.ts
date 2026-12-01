/** Unit tests for the old MCP servers route, which redirects to its Integrations tab. */
import { describe, expect, it, vi } from 'vitest';
import { redirect } from 'next/navigation';
import McpServersRedirect from './page';

vi.mock('next/navigation', () => ({ redirect: vi.fn() }));

describe('McpServersRedirect', () => {
  it('redirects to the MCP servers tab', async () => {
    await McpServersRedirect({ searchParams: Promise.resolve({}) });
    expect(redirect).toHaveBeenCalledWith('/integrations?tab=mcp-servers');
  });

  it('replaces a tab already in the query', async () => {
    await McpServersRedirect({
      searchParams: Promise.resolve({ tab: 'connections', view: 'table' }),
    });
    expect(redirect).toHaveBeenLastCalledWith('/integrations?tab=mcp-servers&view=table');
  });
});
