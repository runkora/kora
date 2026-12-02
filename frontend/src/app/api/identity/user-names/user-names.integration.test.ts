/** Integration tests for GET /api/identity/user-names: ids in, display names by id out. */
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { NextRequest } from 'next/server';

vi.mock('@runkora/server/session', () => ({
  getSession: vi.fn(),
  isSessionValid: vi.fn().mockReturnValue(true),
}));

vi.mock('@runkora/server/services/identity-server', () => ({
  resolveUserDisplayNames: vi.fn(),
}));

import { GET } from './route';
import { getSession } from '@runkora/server/session';
import { resolveUserDisplayNames } from '@runkora/server/services/identity-server';

describe('GET /api/identity/user-names', () => {
  beforeEach(() => {
    vi.mocked(getSession).mockResolvedValue({
      user: { sub: 'test-sub', email: 'test@runkora.test', name: 'Test' },
      accessToken: 'test-access-token',
      refreshToken: 'test-refresh',
      expiresAt: Math.floor(Date.now() / 1000) + 3600,
      tenantId: 'test-tenant',
      permissions: { scopes: ['events:read'], evaluatedAt: 0 },
    } as never);
  });

  it('looks up the ids it is given and answers with their names', async () => {
    vi.mocked(resolveUserDisplayNames).mockResolvedValue(new Map([['usr_1', 'Maya Chen']]));

    const res = await GET(
      new NextRequest('http://localhost/api/identity/user-names?ids=usr_1,%20usr_2,'),
      { params: Promise.resolve({}) } as never,
    );

    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({ data: { usr_1: 'Maya Chen' } });
    expect(resolveUserDisplayNames).toHaveBeenCalledWith('test-access-token', ['usr_1', 'usr_2']);
  });

  it('keeps an email name and leaves out a person whose profile holds only the subject', async () => {
    vi.mocked(resolveUserDisplayNames).mockResolvedValue(
      new Map([
        ['usr_1', 'Maya Chen'],
        ['usr_2', 'kim.wells@example.org'],
        ['usr_3', 'usr_3'],
      ]),
    );

    const res = await GET(
      new NextRequest('http://localhost/api/identity/user-names?ids=usr_1,usr_2,usr_3'),
      { params: Promise.resolve({}) } as never,
    );

    expect(await res.json()).toEqual({
      data: { usr_1: 'Maya Chen', usr_2: 'kim.wells@example.org' },
    });
  });
});
