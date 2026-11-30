import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { NextRequest } from 'next/server';
import { ApiError } from '@runkora/server/api-error';

const completeIntegrationLink = vi.hoisted(() => vi.fn());

vi.mock('@runkora/server/session', () => ({
  getSession: vi.fn().mockResolvedValue({ accessToken: 'token' }),
  isSessionValid: vi.fn(),
}));
vi.mock('../../../(dashboard)/profile/_services/integration-links-server', () => ({
  completeIntegrationLink,
}));

import { isSessionValid } from '@runkora/server/session';
import { GET } from './route';

const LINK = {
  integration: 'github-example-org',
  provider: 'github',
  display_name: 'example-org',
  state: 'linked',
  external_display_name: 'dev-operator',
  return_to: '/profile',
};

/** The request as the container sees it: its own bind address, with the headers the ingress passes. */
function request(query: string, headers: Record<string, string>): NextRequest {
  return new NextRequest(`http://0.0.0.0:3000/api/integration-links/callback${query}`, { headers });
}

/** Where the callback sends the browser, as a path with its query. The public URL is configured. */
async function landing(query: string): Promise<string> {
  const res = await GET(request(query, { host: 'frontend.kora-system.svc:3000' }));
  expect(res.status).toBe(307);
  const url = new URL(res.headers.get('location') ?? '');
  expect(url.origin).toBe('https://console.test');
  return `${url.pathname}${url.search}`;
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(isSessionValid).mockReturnValue(true);
  vi.stubEnv('KORA_APP_URL', 'https://console.test');
});

afterEach(() => vi.unstubAllEnvs());

describe('GET /api/integration-links/callback', () => {
  it('completes the link with the session token and returns to the profile', async () => {
    completeIntegrationLink.mockResolvedValue(LINK);

    expect(await landing('?code=abc&state=xyz')).toBe('/profile?linked=github-example-org');
    expect(completeIntegrationLink).toHaveBeenCalledWith('token', 'abc', 'xyz');
  });

  it('returns to the profile when identity names a path outside the console', async () => {
    completeIntegrationLink.mockResolvedValue({ ...LINK, return_to: '//elsewhere.test/profile' });

    expect(await landing('?code=abc&state=xyz')).toBe('/profile?linked=github-example-org');
  });

  it('carries the refusal code of a failed link', async () => {
    completeIntegrationLink.mockRejectedValue(
      new ApiError(409, 'account_already_linked', 'already linked'),
    );

    expect(await landing('?code=abc&state=xyz')).toBe('/profile?link_error=account_already_linked');
  });

  it('reports a cancelled sign-in without calling identity', async () => {
    expect(await landing('?error=access_denied&state=xyz')).toBe('/profile?link_error=cancelled');
    expect(completeIntegrationLink).not.toHaveBeenCalled();
  });

  it('reports any other provider error as a failed link', async () => {
    expect(await landing('?error=server_error&state=xyz')).toBe('/profile?link_error=failed');
  });

  it('sends a person with no session to sign in, then to the profile with the reason', async () => {
    vi.mocked(isSessionValid).mockReturnValue(false);

    expect(await landing('?code=abc&state=xyz')).toBe(
      '/login?next=%2Fprofile%3Flink_error%3Dunauthorized',
    );
    expect(completeIntegrationLink).not.toHaveBeenCalled();
  });

  it('adds the result to a return path that has a query of its own', async () => {
    completeIntegrationLink.mockResolvedValue({ ...LINK, return_to: '/profile?tab=accounts' });

    expect(await landing('?code=abc&state=xyz')).toBe(
      '/profile?tab=accounts&linked=github-example-org',
    );
  });

  it('redirects to the configured public URL, whatever the Host and forwarded headers say', async () => {
    completeIntegrationLink.mockResolvedValue(LINK);

    const res = await GET(
      request('?code=abc&state=xyz', {
        host: 'other.test',
        'x-forwarded-host': 'evil.example',
        'x-forwarded-proto': 'ftp',
      }),
    );
    expect(res.headers.get('location')).toBe(
      'https://console.test/profile?linked=github-example-org',
    );
  });

  it('uses the Host header and the request scheme when no public URL is configured', async () => {
    vi.stubEnv('KORA_APP_URL', '');
    completeIntegrationLink.mockResolvedValue(LINK);

    const res = await GET(request('?code=abc&state=xyz', { host: 'kora.localhost:9890' }));
    expect(res.headers.get('location')).toBe(
      'http://kora.localhost:9890/profile?linked=github-example-org',
    );
  });

  it('ignores a forged forwarded host when no public URL is configured', async () => {
    vi.stubEnv('KORA_APP_URL', '');
    vi.mocked(isSessionValid).mockReturnValue(false);

    const res = await GET(
      request('?code=abc&state=xyz', {
        host: 'kora.localhost:9890',
        'x-forwarded-host': 'evil.example',
        'x-forwarded-proto': 'https',
      }),
    );
    expect(res.headers.get('location')).toBe(
      'http://kora.localhost:9890/login?next=%2Fprofile%3Flink_error%3Dunauthorized',
    );
  });
});
