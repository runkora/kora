/** Unit tests for the old MCP servers route, which redirects to its Integrations tab. */
import { describe, expect, it, vi } from 'vitest';
import { redirect } from 'next/navigation';
import McpServersRedirect from './page';

vi.mock('next/navigation', () => ({ redirect: vi.fn() }));

describe('McpServersRedirect', () => {
  it('redirects to the MCP servers tab, keeping the query', async () => {
    await McpServersRedirect({ searchParams: Promise.resolve({ q: 'a' }) });
    expect(redirect).toHaveBeenCalledWith('/integrations?q=a&tab=mcp-servers');
  });
});
