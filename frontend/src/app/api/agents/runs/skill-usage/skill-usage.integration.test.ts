/** The BFF forwards the viewer's token and the skill usage selector to kora-agents. */
import { describe, expect, it, vi } from 'vitest';
import { http, HttpResponse } from 'msw';
import { NextRequest } from 'next/server';
import { server } from '@runkora/test-utils';
import { isSessionValid } from '@runkora/server/session';
import { GET } from './route';

vi.mock('@runkora/server/config', () => ({
  config: { koraAgentsUrl: 'http://test-agents' },
}));
vi.mock('@runkora/server/session', () => ({
  getSession: async () => ({ accessToken: 'viewer' }),
  isSessionValid: vi.fn().mockReturnValue(true),
}));

const upstream = 'http://test-agents/api/v1/runs/skill-usage';
const get = (query: string) =>
  GET(new NextRequest('http://localhost/api/agents/runs/skill-usage?' + query));

describe('GET /api/agents/runs/skill-usage', () => {
  it('requires a valid session', async () => {
    vi.mocked(isSessionValid).mockReturnValueOnce(false);
    expect((await get('bundle=review')).status).toBe(401);
  });

  it('keeps repeated filters and drops unrelated parameters', async () => {
    const query =
      'bundle=review&period=30d&page=1&q=docs&sort=calls&dir=desc&agent=a&agent=b&skill=team%2Fskills%2Fpdf&skill=team%2Fskills%2Fdocx&calls=one&calls=multiple';
    const seen = vi.fn();
    server.use(
      http.get(upstream, ({ request }) => {
        seen(request.headers.get('Authorization'), new URL(request.url).searchParams.toString());
        return HttpResponse.json({ matches: 0, runs: [] });
      }),
    );
    const res = await get(query + '&tenant_id=other');
    expect(seen).toHaveBeenCalledWith('Bearer viewer', query);
    expect(await res.json()).toEqual({ data: { matches: 0, runs: [] } });
  });

  it('returns a gateway error for an empty upstream response', async () => {
    server.use(http.get(upstream, () => new HttpResponse(null, { status: 204 })));
    const res = await get('bundle=review');
    expect(res.status).toBe(502);
    expect(await res.json()).toMatchObject({ code: 'upstream_error' });
  });

  it.each([400, 403, 500])('preserves an upstream %i on a skill query', async (status) => {
    const query = 'marketplace=team&path=skills%2Fpdf&in_bundle=review';
    const seen = vi.fn();
    server.use(
      http.get(upstream, ({ request }) => {
        seen(new URL(request.url).searchParams.toString());
        return HttpResponse.json({ code: 'refused', message: 'Unavailable' }, { status });
      }),
    );
    const res = await get(query);
    expect(seen).toHaveBeenCalledWith(query);
    expect(res.status).toBe(status);
    expect(await res.json()).toEqual({ code: 'refused', message: 'Unavailable' });
  });
});
