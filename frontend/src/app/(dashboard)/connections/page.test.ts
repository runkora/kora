/** Unit tests for the old Connections route, which redirects to its Integrations tab. */
import { describe, expect, it, vi } from 'vitest';
import { redirect } from 'next/navigation';
import ConnectionsRedirect from './page';

vi.mock('next/navigation', () => ({ redirect: vi.fn() }));

describe('ConnectionsRedirect', () => {
  it('redirects to the Connections tab, keeping the query', async () => {
    await ConnectionsRedirect({ searchParams: Promise.resolve({ q: 'a' }) });
    expect(redirect).toHaveBeenCalledWith('/integrations?q=a&tab=connections');
  });
});
