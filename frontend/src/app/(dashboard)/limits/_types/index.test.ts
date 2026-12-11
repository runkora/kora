import { describe, expect, it } from 'vitest';
import { toConfiguredRows, toLimitRows, usagePercent } from './index';

const entry = (used: number, limit: number, level: number) => ({
  used,
  limit,
  level,
  updatedAt: '2026-12-07T10:15:00Z',
});

describe('toLimitRows', () => {
  it('returns no rows for an empty map', () => {
    expect(toLimitRows({})).toEqual([]);
  });

  it('lists known limits in a fixed order and skips those not set', () => {
    const rows = toLimitRows({
      concurrent_runs: entry(2, 4, 50),
      agents: entry(8, 10, 80),
    });
    expect(rows.map((r) => r.name)).toEqual(['agents', 'concurrent_runs']);
    expect(rows[0]).toMatchObject({ label: 'Agents', used: 8, limit: 10, level: 80, percent: 80 });
  });

  it('keeps a name it does not know, after the known ones', () => {
    const rows = toLimitRows({
      zeta: entry(1, 2, 50),
      agents: entry(1, 10, 0),
      alpha: entry(0, 1, 0),
    });
    expect(rows.map((r) => r.name)).toEqual(['agents', 'alpha', 'zeta']);
    expect(rows[1]?.label).toBe('alpha');
  });

  it('reads an unknown level as the highest known level below it', () => {
    expect(toLimitRows({ agents: entry(9, 10, 90) })[0]?.level).toBe(80);
  });
});

describe('usagePercent', () => {
  it('holds the share to 100 when use passes the limit', () => {
    expect(usagePercent(12, 10)).toBe(100);
  });
  it('reads a limit of 0 as full, matching the At limit badge', () => {
    expect(usagePercent(0, 0)).toBe(100);
    expect(usagePercent(1, 0)).toBe(100);
  });
});

describe('toConfiguredRows', () => {
  it('says "request" for a rate of one', () => {
    expect(toConfiguredRows({ requestsPerMinute: 1 })[0]?.value).toBe('1 request per minute');
    expect(toConfiguredRows({ requestsPerMinute: 2 })[0]?.value).toBe('2 requests per minute');
  });

  it('returns no rows when neither value is set', () => {
    expect(toConfiguredRows({})).toEqual([]);
    expect(toConfiguredRows({ sandboxSize: {} })).toEqual([]);
  });

  it('lists the request rate, then the size cap with only the dimensions it sets', () => {
    const rows = toConfiguredRows({
      requestsPerMinute: 600,
      sandboxSize: { memory: '4Gi', disk: '20Gi' },
    });
    expect(rows.map((r) => [r.name, r.value])).toEqual([
      ['requests_per_minute', '600 requests per minute'],
      ['sandbox_size', 'Memory 4Gi, Disk 20Gi'],
    ]);
  });
});
