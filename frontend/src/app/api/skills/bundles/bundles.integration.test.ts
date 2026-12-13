/** Integration tests for the /api/skills/bundles BFF routes over a stubbed skills-service client. */
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { NextRequest } from 'next/server';
import { ApiError } from '@runkora/server/api-error';

const mocks = vi.hoisted(() => ({
  createBundle: vi.fn(),
  updateBundle: vi.fn(),
  deleteBundle: vi.fn(),
}));
vi.mock('@runkora/server/session', () => ({
  getSession: vi.fn().mockResolvedValue({ accessToken: 'test-token' }),
  isSessionValid: vi.fn().mockReturnValue(true),
}));
vi.mock('@runkora/server/skills-client', () => mocks);
vi.mock('../../../(dashboard)/skills/_services/skills-server', () => ({ loadBundles: vi.fn() }));
import { POST } from './route';
import { DELETE, PATCH } from './[slug]/route';

const request = (method: string, body: string) =>
  new NextRequest('http://localhost/api/skills/bundles/code-review', { method, body });
const params = { params: Promise.resolve({ slug: 'code-review' }) };

beforeEach(() => Object.values(mocks).forEach((m) => m.mockReset()));

describe('/api/skills/bundles', () => {
  it('creates a bundle with only the request fields skills-service takes', async () => {
    mocks.createBundle.mockResolvedValue({ slug: 'code-review' });

    const res = await POST(
      request(
        'POST',
        JSON.stringify({
          slug: 'code-review',
          name: 'Code review',
          skills: [{ marketplace: 'team', path: 'skills/pdf', skill: { title: 'PDF' } }],
          extra: true,
        }),
      ),
    );

    expect(res.status).toBe(201);
    expect(mocks.createBundle).toHaveBeenCalledExactlyOnceWith('test-token', {
      slug: 'code-review',
      name: 'Code review',
      description: '',
      skills: [{ marketplace: 'team', path: 'skills/pdf' }],
    });
  });

  it('answers a body that is not JSON with a 400', async () => {
    const res = await PATCH(request('PATCH', 'not json'), params);

    expect(res.status).toBe(400);
    expect(mocks.updateBundle).not.toHaveBeenCalled();
  });

  it('passes a refused change through with its status and code', async () => {
    mocks.updateBundle.mockRejectedValue(
      new ApiError(409, 'managed_by_resource', 'Managed in git.'),
    );

    const res = await PATCH(request('PATCH', JSON.stringify({ name: 'New' })), params);

    expect(res.status).toBe(409);
    expect(await res.json()).toMatchObject({ code: 'managed_by_resource' });
    expect(mocks.updateBundle).toHaveBeenCalledWith('test-token', 'code-review', {
      name: 'New',
      description: undefined,
      skills: undefined,
    });
  });

  it('deletes a bundle with no body', async () => {
    mocks.deleteBundle.mockResolvedValue(undefined);

    const res = await DELETE(new NextRequest('http://localhost/x', { method: 'DELETE' }), params);

    expect(res.status).toBe(204);
    expect(mocks.deleteBundle).toHaveBeenCalledWith('test-token', 'code-review');
  });
});

it.each([{}, [null], [{ path: 'skills/pdf' }], 'text'].map((skills) => ({ skills })))(
  'rejects invalid skill refs %j before sending a write',
  async ({ skills }) => {
    const create = JSON.stringify({ name: 'Team', slug: 'team', skills });
    expect((await POST(request('POST', create))).status).toBe(400);
    for (const key of ['skills', 'add_skills', 'remove_skills']) {
      expect(
        (await PATCH(request('PATCH', JSON.stringify({ [key]: skills })), params)).status,
      ).toBe(400);
    }
    expect(mocks.createBundle).not.toHaveBeenCalled();
    expect(mocks.updateBundle).not.toHaveBeenCalled();
  },
);

it('forwards only ref fields and rejects mixed delta and replacement writes', async () => {
  const ref = { marketplace: 'team', path: 'pdf' };
  const change = {
    add_skills: [{ ...ref, skill: { title: 'PDF' } }],
    remove_skills: [{ marketplace: 'team', path: 'old' }],
  };
  mocks.updateBundle.mockResolvedValue({ slug: 'code-review' });
  expect((await PATCH(request('PATCH', JSON.stringify(change)), params)).status).toBe(200);
  expect(mocks.updateBundle).toHaveBeenCalledExactlyOnceWith('test-token', 'code-review', {
    ...change,
    add_skills: [ref],
  });
  expect(
    (await PATCH(request('PATCH', JSON.stringify({ ...change, skills: [ref] })), params)).status,
  ).toBe(400);
});
