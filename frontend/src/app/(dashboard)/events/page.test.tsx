import { fireEvent, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { renderWithProviders } from '@runkora/test-utils';
import { loadEventPage } from './_services/events-server';
import { fetchEventPage, openEventStream } from './_services/events-api';
import EventsRoute from './page';

vi.mock('@runkora/server/session', () => ({
  getSession: async () => ({ accessToken: 'session' }),
  isSessionValid: () => true,
}));
vi.mock('./_services/events-server', () => ({
  loadEventPage: vi.fn(async () => ({ ok: true, data: { events: [] } })),
}));
vi.mock('./_services/events-api', () => ({
  fetchEventTypes: async () => [],
  fetchEventPage: vi.fn(),
  openEventStream: vi.fn(),
}));

it('uses a linked search on the server and opens the same paused feed in the browser', async () => {
  window.history.replaceState(null, '', '/events?tab=policy&q=roles%2Fengineer');
  try {
    renderWithProviders(
      await EventsRoute({
        searchParams: Promise.resolve({ tab: 'policy', q: 'roles/engineer', tenant: 'ignored' }),
      }),
    );

    const params = vi.mocked(loadEventPage).mock.calls[0]![1];
    expect(params.getAll('category')).toEqual(['policy.grant', 'policy.role']);
    expect(params.get('q')).toBe('roles/engineer');
    expect(params.has('tenant')).toBe(false);
    const search = screen.getByPlaceholderText('Search events…');
    expect(search).toHaveValue('roles/engineer');
    expect(await screen.findByText('Paused (search active)')).toBeVisible();
    expect(fetchEventPage).not.toHaveBeenCalled();
    expect(openEventStream).not.toHaveBeenCalled();

    fireEvent.change(search, { target: { value: 'grants/1' } });
    expect(window.location.search).toBe('');
  } finally {
    window.history.replaceState(null, '', '/');
  }
});
