'use client';

import { useMemo } from 'react';
import { useDisplay } from './preferences-context';
import type { DisplayPreferences } from './preferences.schema';

/** Keep duration, expiry and audit payload formatting independent of the activity lists. */
export function activityFormat({
  clock,
  timeZone,
  timestamps,
}: Pick<DisplayPreferences, 'clock' | 'timeZone' | 'timestamps'>) {
  const zone = timeZone === 'auto' ? undefined : timeZone;
  const date = new Intl.DateTimeFormat(undefined, {
    timeZone: zone,
    month: 'short',
    day: 'numeric',
    year: 'numeric',
  });
  const time = new Intl.DateTimeFormat(undefined, {
    timeZone: zone,
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: clock === 'auto' ? undefined : clock === '24' ? 'h23' : 'h12',
  });
  const format = (formatter: Intl.DateTimeFormat, iso: string) =>
    Number.isFinite(Date.parse(iso)) ? formatter.format(new Date(iso)) : '—';
  return {
    absolute: timestamps === 'absolute',
    date: (iso: string) => format(date, iso),
    time: (iso: string) => format(time, iso),
    full: (iso: string) =>
      format(date, iso) + ' · ' + format(time, iso) + ' ' + time.resolvedOptions().timeZone,
  };
}

export function useActivityTime() {
  const { clock, timeZone, timestamps } = useDisplay();
  return useMemo(
    () => activityFormat({ clock, timeZone, timestamps }),
    [clock, timeZone, timestamps],
  );
}
