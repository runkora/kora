import { expect, it } from 'vitest';
import { activityFormat } from './activity-time';

it('handles midnight in the chosen zone and honours 24-hour time', () => {
  const fmt = activityFormat({ timeZone: 'Australia/Sydney', clock: '24', timestamps: 'absolute' });
  const instant = '2026-12-18T13:02:03Z';
  expect(fmt.date(instant)).toContain('19');
  expect(fmt.time(instant)).toBe('00:02:03');
  expect(fmt.full(instant)).toContain('Australia/Sydney');
});

it('formats server markup independently of the device and uses a valid local fallback', () => {
  const instant = '2026-12-18T13:02:03Z';
  const prefs = { timeZone: 'Australia/Sydney', clock: '12', timestamps: 'absolute' } as const;
  const server = activityFormat(prefs, false);
  expect(server.full(instant)).toMatch(/01:02:03\s*PM UTC/);
  const fmt = activityFormat(prefs);
  expect(fmt.time(instant)).toMatch(/12:02:03\s*AM/i);
  expect(fmt.full('invalid')).toBe('—');
  expect(fmt.time('invalid')).toBe('—');
  const fallback = activityFormat({ ...prefs, clock: 'auto', timeZone: 'Missing/Zone' });
  expect(fallback.time(instant)).toBe(
    new Intl.DateTimeFormat(undefined, {
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
    }).format(new Date(instant)),
  );
});
