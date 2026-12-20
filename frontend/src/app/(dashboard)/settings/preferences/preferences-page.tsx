'use client';

import { useState, useSyncExternalStore } from 'react';
import { useTheme } from 'next-themes';
import {
  Alert,
  Button,
  ConfirmDialog,
  NativeSelect,
  PageSectionHeader,
  Separator,
  Stack,
  Text,
} from '@runkora/hades';
import { usePreferences } from '../../_preferences/preferences-context';
import {
  VALID_PAGE_SIZES,
  type DisplayPreferences,
  type PageSize,
} from '../../_preferences/preferences.schema';
import { useSession } from '../../_components/permissions-provider';
import { consolePages, homePage, visibleEntry } from '../../_utils';
import { SettingsRow, SettingsSection } from '../_components/settings-section';

const subscribe = () => () => {};
// Browsers and Node can use different IANA aliases. Populate the menu after hydration.
const timeZones =
  typeof Intl.supportedValuesOf === 'function' ? Intl.supportedValuesOf('timeZone') : [];

function Choice({
  label,
  description,
  children,
  value,
  onChange,
}: {
  label: string;
  description?: string;
  children: React.ReactNode;
  value: string;
  onChange: (next: string) => void;
}) {
  return (
    <SettingsRow label={label} description={description}>
      <Stack asChild maxWidth={{ base: 'full', sm: 'compact' }} minWidth="none">
        <NativeSelect aria-label={label} value={value} onChange={(e) => onChange(e.target.value)}>
          {children}
        </NativeSelect>
      </Stack>
    </SettingsRow>
  );
}

export function PreferencesPage() {
  const { preferences, updatePreferences, saveState, retry } = usePreferences();
  const { display, tables } = preferences;
  const { theme, setTheme } = useTheme();
  const ready = useSyncExternalStore(
    subscribe,
    () => true,
    () => false,
  );
  const { scopes } = useSession();
  const [reset, setReset] = useState(false);
  const update = (change: Partial<DisplayPreferences>) =>
    updatePreferences((prev) => ({ ...prev, display: { ...prev.display, ...change } }));
  const savedColumns = Object.values(tables.columns).some((map) => Object.keys(map).length);
  const zones = !ready
    ? []
    : display.timeZone === 'auto' ||
        display.timeZone === 'UTC' ||
        timeZones.includes(display.timeZone)
      ? timeZones
      : [display.timeZone, ...timeZones];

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
        >
          <option value="system">Use system setting</option>
          <option value="light">Light</option>
          <option value="dark">Dark</option>
        </Choice>
        <Separator />
        <Choice
          label="Start page"
          description="Where you land when you open the console."
          value={homePage(display.home, scopes)}
          onChange={(home) => update({ home })}
        >
          {consolePages
            .filter((e) => visibleEntry(e, scopes))
            .map((e) => (
              <option value={e.href} key={e.href}>
                {e.label}
              </option>
            ))}
        </Choice>
      </SettingsSection>
      <SettingsSection title="Date and time">
        <Choice
          label="Time zone"
          description="Applies to the Runs and Events lists and to inference logs."
          value={display.timeZone}
          onChange={(timeZone) => update({ timeZone })}
        >
          <option value="auto">Use device time zone</option>
          <option value="UTC">UTC</option>
          {zones.map((zone) => (
            <option key={zone} value={zone}>
              {zone.replaceAll('_', ' ')}
            </option>
          ))}
        </Choice>
        <Separator />
        <Choice
          label="Clock"
          value={display.clock}
          onChange={(v) => update({ clock: v as DisplayPreferences['clock'] })}
        >
          <option value="auto">Use device setting</option>
          <option value="12">12-hour · 2:30 PM</option>
          <option value="24">24-hour · 14:30</option>
        </Choice>
        <Separator />
        <Choice
          label="Run and event times"
          description="Choose how the Runs and Events lists show timestamps."
          value={display.timestamps}
          onChange={(v) => update({ timestamps: v as DisplayPreferences['timestamps'] })}
        >
          <option value="relative">Relative · 5m ago</option>
          <option value="absolute">Date and time</option>
        </Choice>
      </SettingsSection>
      <SettingsSection title="Tables">
        <Choice
          label="Row spacing"
          value={display.density}
          onChange={(v) => update({ density: v as DisplayPreferences['density'] })}
        >
          <option value="comfortable">Comfortable</option>
          <option value="compact">Compact</option>
        </Choice>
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
        >
          <option value="default">Use each list’s default</option>
          {VALID_PAGE_SIZES.map((size) => (
            <option key={size} value={size}>
              {size}
            </option>
          ))}
        </Choice>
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
