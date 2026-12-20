'use client';

import { useMemo, useSyncExternalStore } from 'react';
import { useDisplay } from './preferences-context';
import type { DisplayPreferences } from './preferences.schema';

const subscribe = () => () => {};

/** Device clock format and device time zone are independent choices. */
export function activityClockOptions(
  { clock, timeZone }: Pick<DisplayPreferences, 'clock' | 'timeZone'>,
  hydrated = true,
): Intl.DateTimeFormatOptions {
  let zone: string | undefined = 'UTC';
  if (hydrated) {
    try {
      zone =
        timeZone === 'auto'
          ? undefined
          : new Intl.DateTimeFormat('en', { timeZone }).resolvedOptions().timeZone;
    } catch (err) {
      if (!(err instanceof RangeError)) throw err;
      zone = undefined;
    }
  }
  return {
    timeZone: zone,
    hourCycle: clock === 'auto' ? undefined : clock === '24' ? 'h23' : 'h12',
  };
}

/** Format activity dates, clock times and full timestamps in the selected zone. */
export function activityFormat(
  { clock, timeZone, timestamps }: Pick<DisplayPreferences, 'clock' | 'timeZone' | 'timestamps'>,
  hydrated = true,
) {
  // The server and the initial client render must agree, even on different devices.
  const locale = hydrated ? undefined : 'en-US';
  const options = activityClockOptions({ clock, timeZone }, hydrated);
  const date = new Intl.DateTimeFormat(locale, {
    timeZone: options.timeZone,
    month: 'short',
    day: 'numeric',
    year: 'numeric',
  });
  const time = new Intl.DateTimeFormat(locale, {
    ...options,
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });
  const format = (formatter: Intl.DateTimeFormat, iso: string) =>
    Number.isFinite(Date.parse(iso)) ? formatter.format(new Date(iso)) : '—';
  return {
    absolute: timestamps === 'absolute',
    date: (iso: string) => format(date, iso),
    time: (iso: string) => format(time, iso),
    full: (iso: string) =>
      Number.isFinite(Date.parse(iso))
        ? format(date, iso) + ' · ' + format(time, iso) + ' ' + time.resolvedOptions().timeZone
        : '—',
  };
}

export function useActivityTime() {
  const { clock, timeZone, timestamps } = useDisplay();
  const hydrated = useSyncExternalStore(
    subscribe,
    () => true,
    () => false,
  );
  return useMemo(
    () => activityFormat({ clock, timeZone, timestamps }, hydrated),
    [clock, timeZone, timestamps, hydrated],
  );
}
