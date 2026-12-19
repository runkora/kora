import { expect, it } from 'vitest';
import { activityFormat } from './activity-time';
import { mergeWithDefaults, PREFERENCE_DEFAULTS, serializeSparse } from './preferences.schema';

it('keeps existing favourites and column choices when display preferences change', () => {
  const doc = {
    tables: { defaultPageSize: 50, columns: { logs: { id: false } } },
    skills: { favouriteSkills: ['test:one'] },
    display: {
      home: '/skills',
      density: 'compact',
      clock: '24',
      timestamps: 'absolute',
      timeZone: 'Australia/Sydney',
    },
  };
  expect(serializeSparse(mergeWithDefaults(doc))).toEqual(doc);
  expect(
    mergeWithDefaults({
      display: { home: 'https://evil.invalid', density: 23, clock: '09', timeZone: 'unknown' },
    }),
  ).toEqual(PREFERENCE_DEFAULTS);
  expect(serializeSparse(PREFERENCE_DEFAULTS)).toEqual({});
});
it('handles midnight in the chosen zone and honours 24-hour time', () => {
  const fmt = activityFormat({ timeZone: 'Australia/Sydney', clock: '24', timestamps: 'absolute' });
  const instant = '2026-12-18T13:02:03Z';
  expect(fmt.date(instant)).toContain('19');
  expect(fmt.time(instant)).toBe('00:02:03');
  expect(fmt.full(instant)).toContain('Australia/Sydney');
});
