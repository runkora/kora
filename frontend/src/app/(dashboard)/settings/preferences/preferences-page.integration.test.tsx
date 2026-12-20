import { it, expect, vi } from 'vitest';
import { act, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { renderWithProviders, server } from '@runkora/test-utils';
import { PreferencesProvider } from '../../_preferences/preferences-context';
import { mergeWithDefaults } from '../../_preferences/preferences.schema';
import { PreferencesPage } from './preferences-page';

it('offers eligible start pages and retries a failed write with the selected preferences', async () => {
  const writes: unknown[] = [];
  server.use(
    http.put('/api/preferences', async ({ request }) => {
      writes.push(await request.json());
      return new HttpResponse(null, { status: writes.length === 1 ? 503 : 204 });
    }),
  );
  renderWithProviders(<PreferencesPage />, { scopes: ['skills:read'] });
  await userEvent.click(screen.getByLabelText('Start page'));
  expect(screen.queryByRole('option', { name: 'Agents' })).toBeNull();
  await userEvent.click(screen.getByRole('option', { name: 'Skills' }));
  await userEvent.click(await screen.findByRole('button', { name: 'Retry' }, { timeout: 3000 }));
  expect(await screen.findByText('Saved')).toBeVisible();
  expect(writes).toEqual([{ display: { home: '/skills' } }, { display: { home: '/skills' } }]);
});

it('resets only saved columns after confirmation', async () => {
  const writes: unknown[] = [];
  server.use(
    http.put('/api/preferences', async ({ request }) => {
      writes.push(await request.json());
      return new HttpResponse(null, { status: 204 });
    }),
  );
  const initialPreferences = mergeWithDefaults({
    tables: { defaultPageSize: 25, columns: { logs: { key: false }, roles: { created: false } } },
    skills: { favouriteSkills: ['example:testing'] },
    display: { clock: '24' },
  });
  renderWithProviders(
    <PreferencesProvider initialPreferences={initialPreferences}>
      <PreferencesPage />
    </PreferencesProvider>,
  );
  const reset = screen.getByRole('button', { name: 'Reset columns' });
  await userEvent.click(reset);
  const confirm = within(await screen.findByRole('dialog'));
  expect(writes).toEqual([]);
  await userEvent.click(confirm.getByRole('button', { name: 'Reset columns' }));
  expect(await screen.findByText('Saved', {}, { timeout: 3000 })).toBeVisible();
  expect(reset).toBeDisabled();
  expect(writes).toEqual([
    {
      tables: { defaultPageSize: 25 },
      skills: { favouriteSkills: ['example:testing'] },
      display: { clock: '24' },
    },
  ]);
});

it('shows the saved city, offers UTC once and searches nested zone names', async () => {
  const initialPreferences = mergeWithDefaults({
    display: { timeZone: 'America/Argentina/Buenos_Aires' },
  });
  renderWithProviders(
    <PreferencesProvider initialPreferences={initialPreferences}>
      <PreferencesPage />
    </PreferencesProvider>,
  );
  const zone = screen.getByLabelText('Time zone');
  expect(zone).toHaveTextContent('Buenos Aires');
  await userEvent.click(zone);
  expect(screen.getAllByRole('option', { name: 'UTC' })).toHaveLength(1);
  await userEvent.type(screen.getByRole('combobox'), 'Buenos');
  const match = screen.getByRole('option');
  expect(match).toHaveTextContent('Buenos Aires');
  expect(match).toHaveTextContent('America / Argentina');
  expect(match).toHaveAttribute('aria-selected', 'true');
}, 12000);

it('previews the same instant in the selected zone for every clock format', async () => {
  const instant = new Date('2026-12-18T13:02:03Z');
  vi.setSystemTime(instant);
  try {
    const preview = (timeZone: string) =>
      new Intl.DateTimeFormat(undefined, { timeZone, hour: 'numeric', minute: '2-digit' })
        .format(instant)
        .replace(/\s/g, ' ');
    const initialPreferences = mergeWithDefaults({ display: { timeZone: 'Australia/Sydney' } });
    renderWithProviders(
      <PreferencesProvider initialPreferences={initialPreferences}>
        <PreferencesPage />
      </PreferencesProvider>,
    );
    const clock = screen.getByLabelText('Clock');
    expect(clock).toHaveTextContent('Use device setting · ' + preview('Australia/Sydney'));
    await userEvent.click(clock);
    expect(screen.getByRole('option', { name: /12-hour · 12:02\s*AM/i })).toBeVisible();
    expect(screen.getByRole('option', { name: '24-hour · 00:02' })).toBeVisible();
    await userEvent.keyboard('{Escape}');
    await userEvent.click(screen.getByLabelText('Time zone'));
    await userEvent.click(screen.getByRole('option', { name: 'UTC' }));
    expect(clock).toHaveTextContent('Use device setting · ' + preview('UTC'));
    await userEvent.click(clock);
    expect(screen.getByRole('option', { name: /12-hour · 1:02\s*PM/i })).toBeVisible();
    await userEvent.click(screen.getByRole('option', { name: '24-hour · 13:02' }));
    expect(clock).toHaveTextContent('24-hour · 13:02');
  } finally {
    vi.useRealTimers();
  }
}, 12000);

it('updates the selected clock on the minute without saving a preference', () => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date('2026-12-18T12:59:59.500Z'));
  try {
    const initialPreferences = mergeWithDefaults({ display: { timeZone: 'UTC', clock: '24' } });
    const { unmount } = renderWithProviders(
      <PreferencesProvider initialPreferences={initialPreferences}>
        <PreferencesPage />
      </PreferencesProvider>,
    );
    const clock = screen.getByLabelText('Clock');
    expect(clock).toHaveTextContent('24-hour · 12:59');
    act(() => {
      vi.advanceTimersByTime(500);
    });
    expect(clock).toHaveTextContent('24-hour · 13:00');
    act(() => {
      vi.advanceTimersByTime(60_000);
    });
    expect(clock).toHaveTextContent('24-hour · 13:01');
    expect(screen.getByRole('status')).toBeEmptyDOMElement();
    unmount();
  } finally {
    vi.useRealTimers();
  }
});
