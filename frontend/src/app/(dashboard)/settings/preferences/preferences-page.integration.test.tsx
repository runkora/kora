import { it, expect } from 'vitest';
import { screen, within } from '@testing-library/react';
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
