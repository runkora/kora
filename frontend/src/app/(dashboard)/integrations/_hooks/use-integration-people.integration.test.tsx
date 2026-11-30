/** Integration tests for useIntegrationPeople: each view is one BFF request, served here by MSW. */
import { describe, expect, it } from 'vitest';
import { act, renderHook, waitFor } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { server } from '@runkora/test-utils';
import { MEMBERS_PAGE_SIZE } from '../_types';
import { useIntegrationPeople } from './use-integration-people';

const TOTAL = MEMBERS_PAGE_SIZE + 10;

/** Serves `TOTAL` members in pages and records each requested page. */
function serveMembers() {
  const pages: number[] = [];
  server.use(
    http.get('/api/integrations/:name/members', ({ request }) => {
      const page = Number(new URL(request.url).searchParams.get('page'));
      pages.push(page);
      const from = (page - 1) * MEMBERS_PAGE_SIZE;
      const count = Math.min(MEMBERS_PAGE_SIZE, TOTAL - from);
      const members = Array.from({ length: count }, (_, i) => ({
        id: `usr_${from + i}`,
        email: `person${from + i}@example.org`,
        display_name: `Person ${from + i}`,
        method: null,
      }));
      return HttpResponse.json({
        data: { members, total: TOTAL, linked: 3, page, limit: MEMBERS_PAGE_SIZE },
      });
    }),
  );
  return pages;
}

describe('useIntegrationPeople', () => {
  it('reads the first page, then one more page when asked', async () => {
    const pages = serveMembers();
    const { result } = renderHook(() => useIntegrationPeople('github-example-org'));

    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.members).toHaveLength(MEMBERS_PAGE_SIZE);
    expect(result.current.counts).toEqual({ linked: 3, everyone: TOTAL });
    expect(result.current.hasMore).toBe(true);

    act(() => result.current.loadMore());
    await waitFor(() => expect(result.current.members).toHaveLength(TOTAL));
    expect(result.current.hasMore).toBe(false);
    expect(pages).toEqual([1, 2]);
  });

  it('reports a refused read', async () => {
    server.use(
      http.get('/api/integrations/:name/members', () => new HttpResponse(null, { status: 403 })),
    );
    const { result } = renderHook(() => useIntegrationPeople('github-example-org'));

    await waitFor(() => expect(result.current.error).toEqual({ status: 403 }));
    expect(result.current.members).toEqual([]);
  });
});
