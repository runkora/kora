'use client';

import { useMemo, useState, useSyncExternalStore } from 'react';
import { useTheme } from 'next-themes';
import {
  Alert,
  Button,
  ConfirmDialog,
  Select,
  type SelectOption,
  PageSectionHeader,
  Separator,
  Stack,
  Text,
} from '@runkora/hades';
import { activityClockOptions } from '../../_preferences/activity-time';
import { usePreferences } from '../../_preferences/preferences-context';
import {
  VALID_PAGE_SIZES,
  type DisplayPreferences,
  type PageSize,
} from '../../_preferences/preferences.schema';
import { useSession } from '../../_components/permissions-provider';
import { consolePages, homePage, visibleEntry } from '../../_utils';
import { SettingsRow, SettingsSection } from '../_components/settings-section';

const minute = 60_000;

function subscribeToMinute(notify: () => void) {
  // Align to wall-clock minutes, even after a background tab resumes.
  let timer: number;
  function schedule() {
    timer = window.setTimeout(
      () => {
        notify();
        schedule();
      },
      minute - (Date.now() % minute),
    );
  }
  schedule();
  document.addEventListener('visibilitychange', notify);
  return () => {
    window.clearTimeout(timer);
    document.removeEventListener('visibilitychange', notify);
  };
}

const clocks = [
  { value: 'auto', label: 'Use device setting' },
  { value: '12', label: '12-hour' },
  { value: '24', label: '24-hour' },
] as const;

function clockChoices(timeZone: string, now: number | null): readonly SelectOption[] {
  if (now === null) return clocks;
  return clocks.map(({ value, label }) => {
    const time = new Intl.DateTimeFormat(undefined, {
      ...activityClockOptions({ clock: value, timeZone }),
      hour: 'numeric',
      minute: '2-digit',
    }).format(now);
    return { value, label: label + ' · ' + time };
  });
}

// Browsers and Node can use different IANA aliases. Populate the menu after hydration.
const timeZones =
  typeof Intl.supportedValuesOf === 'function'
    ? Intl.supportedValuesOf('timeZone').filter((zone) => zone !== 'UTC')
    : [];

function Choice({
  label,
  description,
  options,
  value,
  onChange,
  searchPlaceholder,
}: {
  label: string;
  description?: string;
  options: readonly SelectOption[];
  value: string;
  onChange: (value: string) => void;
  searchPlaceholder?: string;
}) {
  return (
    <SettingsRow label={label} description={description}>
      <Select
        aria-label={label}
        variant="borderless"
        value={value}
        options={options}
        onValueChange={onChange}
        searchPlaceholder={searchPlaceholder}
      />
    </SettingsRow>
  );
}

function zoneOption(value: string): SelectOption {
  const parts = value.replaceAll('_', ' ').split('/');
  const label = parts.pop()!;
  return { value, label, description: parts.join(' / '), keywords: [value] };
}

// Preserve the stored spelling when this browser lists the same city under an alias.
function zoneChoices(stored: string): SelectOption[] {
  const options = [
    { value: 'auto', label: 'Use device time zone' },
    { value: 'UTC', label: 'UTC' },
  ];
  if (stored === 'auto' || stored === 'UTC' || timeZones.includes(stored))
    return [...options, ...timeZones.map(zoneOption)];

  let alias: string | undefined;
  try {
    alias = new Intl.DateTimeFormat('en', { timeZone: stored }).resolvedOptions().timeZone;
  } catch (error) {
    if (!(error instanceof RangeError)) throw error;
  }
  return [
    ...options.filter((o) => o.value !== alias),
    zoneOption(stored),
    ...timeZones.filter((zone) => zone !== alias).map(zoneOption),
  ];
}

export function PreferencesPage() {
  const { preferences, updatePreferences, saveState, retry } = usePreferences();
  const { display, tables } = preferences;
  const { theme, setTheme } = useTheme();
  const now = useSyncExternalStore(
    subscribeToMinute,
    () => Math.floor(Date.now() / minute) * minute,
    () => null,
  );
  const ready = now !== null;
  const { scopes } = useSession();
  const [reset, setReset] = useState(false);
  const update = (change: Partial<DisplayPreferences>) =>
    updatePreferences((prev) => ({ ...prev, display: { ...prev.display, ...change } }));
  const savedColumns = Object.values(tables.columns).some((map) => Object.keys(map).length);
  const zones = useMemo(
    () => (ready ? zoneChoices(display.timeZone) : []),
    [ready, display.timeZone],
  );

  return (
    <Stack gap="comfortable">
      <PageSectionHeader
        title="Preferences"
        description="Choose how the console looks and where you start."
        action={
          <Text size="caption" color="muted" role="status">
            {saveState === 'saving' ? 'Saving…' : saveState === 'saved' ? 'Saved' : ''}
          </Text>
        }
      />
      {saveState === 'failed' && (
        <Alert variant="error">
          <Stack direction="horizontal" align="center" gap="cozy" wrap>
            Could not save your preferences.
            <Button size="sm" variant="secondary" onClick={retry}>
              Retry
            </Button>
          </Stack>
        </Alert>
      )}
      <SettingsSection title="Console">
        <Choice
          label="Appearance"
          description="Applies to this browser."
          value={ready ? (theme ?? 'system') : 'system'}
          onChange={setTheme}
          options={[
            { value: 'system', label: 'Use system setting', icon: 'monitor' },
            { value: 'light', label: 'Light', icon: 'sun' },
            { value: 'dark', label: 'Dark', icon: 'moon' },
          ]}
        />
        <Separator />
        <Choice
          label="Start page"
          description="Where you land when you open the console."
          value={homePage(display.home, scopes)}
          onChange={(home) => update({ home })}
          searchPlaceholder="Search pages"
          options={consolePages
            .filter((e) => visibleEntry(e, scopes))
            .map((e) => ({ value: e.href, label: e.label }))}
        />
      </SettingsSection>
      <SettingsSection title="Date and time">
        <Choice
          label="Time zone"
          description="Applies to the Runs and Events lists and to inference logs."
          value={display.timeZone}
          onChange={(timeZone) => update({ timeZone })}
          searchPlaceholder="Search cities or regions"
          options={zones}
        />
        <Separator />
        <Choice
          label="Clock"
          value={display.clock}
          onChange={(v) => update({ clock: v as DisplayPreferences['clock'] })}
          options={clockChoices(display.timeZone, now)}
        />
        <Separator />
        <Choice
          label="Run and event times"
          description="Choose how the Runs and Events lists show timestamps."
          value={display.timestamps}
          onChange={(v) => update({ timestamps: v as DisplayPreferences['timestamps'] })}
          options={[
            { value: 'relative', label: 'Relative · 5m ago' },
            { value: 'absolute', label: 'Date and time' },
          ]}
        />
      </SettingsSection>
      <SettingsSection title="Tables">
        <Choice
          label="Row spacing"
          value={display.density}
          onChange={(v) => update({ density: v as DisplayPreferences['density'] })}
          options={[
            { value: 'comfortable', label: 'Comfortable' },
            { value: 'compact', label: 'Compact' },
          ]}
        />
        <Separator />
        <Choice
          label="Rows per page"
          description="For lists with a page size menu."
          value={String(tables.defaultPageSize ?? 'default')}
          onChange={(v) =>
            updatePreferences((prev) => ({
              ...prev,
              tables: {
                ...prev.tables,
                defaultPageSize: v === 'default' ? null : (Number(v) as PageSize),
              },
            }))
          }
          options={[
            { value: 'default', label: 'Use each list’s default' },
            ...VALID_PAGE_SIZES.map((size) => ({ value: String(size), label: String(size) })),
          ]}
        />
        <Separator />
        <SettingsRow
          label="Saved columns"
          description="Restore the original columns across tables."
        >
          <Button
            variant="secondary"
            size="sm"
            disabled={!savedColumns}
            onClick={() => setReset(true)}
          >
            Reset columns
          </Button>
        </SettingsRow>
      </SettingsSection>
      <ConfirmDialog
        open={reset}
        title="Reset saved columns?"
        description="This restores the default columns on every table. Favourites and other preferences stay the same."
        confirmLabel="Reset columns"
        onClose={() => setReset(false)}
        onConfirm={() => {
          updatePreferences((prev) => ({ ...prev, tables: { ...prev.tables, columns: {} } }));
          setReset(false);
        }}
      />
    </Stack>
  );
}
