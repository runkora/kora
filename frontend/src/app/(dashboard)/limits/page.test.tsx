import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { ReactElement } from 'react';

const getSession = vi.fn();
const loadTenantUsage = vi.fn();

vi.mock('@runkora/server/session', () => ({
  getSession: () => getSession(),
  isSessionValid: (s: { accessToken?: string } | null) => !!s?.accessToken,
}));
vi.mock('./_services/limits-server', () => ({
  loadTenantUsage: (...args: unknown[]) => loadTenantUsage(...args),
}));
vi.mock('./_components/limits-view', () => ({ LimitsView: () => null }));

import LimitsRoute from './page';

/** The props the route hands to LimitsView. */
async function viewProps() {
  const element = (await LimitsRoute()) as ReactElement<Record<string, unknown>>;
  return element.props;
}

const USAGE = { agents: { used: 1, limit: 2, level: 50, updatedAt: '2026-12-07T10:15:00Z' } };

beforeEach(() => {
  getSession.mockReset().mockResolvedValue({ accessToken: 'tok' });
  loadTenantUsage.mockReset();
});

describe('the Limits route', () => {
  it('passes the loaded usage and configured values', async () => {
    loadTenantUsage.mockResolvedValue({
      ok: true,
      data: { usage: USAGE, configured: { requestsPerMinute: 600 } },
    });
    expect(await viewProps()).toEqual({
      usage: USAGE,
      configured: { requestsPerMinute: 600 },
      error: null,
      transient: false,
    });
    expect(loadTenantUsage).toHaveBeenCalledWith('tok');
  });

  it('reads a missing session as an expired one and loads nothing', async () => {
    getSession.mockResolvedValue(null);
    expect(await viewProps()).toEqual({
      usage: null,
      configured: {},
      error: 'Session expired. Sign in again.',
      transient: false,
    });
    expect(loadTenantUsage).not.toHaveBeenCalled();
  });

  // The view keeps its last counts only for a failure that a later refresh can clear.
  it.each([
    [500, true],
    [503, true],
    [408, true],
    [429, true],
    [400, false],
    [401, false],
    [403, false],
    [404, false],
  ])('marks a status of %i as transient: %s', async (status, transient) => {
    loadTenantUsage.mockResolvedValue({ ok: false, status, message: 'failed' });
    expect(await viewProps()).toMatchObject({ usage: null, error: 'failed', transient });
  });
});
