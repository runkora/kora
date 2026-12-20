import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';

const nav = vi.hoisted(() => ({ replace: vi.fn(), search: '' }));
vi.mock('next/navigation', () => ({
  useRouter: () => ({ refresh: vi.fn(), replace: nav.replace }),
  usePathname: () => '/triggers',
  useSearchParams: () => new URLSearchParams(nav.search),
}));
const api = vi.hoisted(() => ({ listDeliveryPage: vi.fn(), getDelivery: vi.fn() }));
vi.mock('../_services/triggers-api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../_services/triggers-api')>()),
  ...api,
}));
api.listDeliveryPage.mockResolvedValue({ deliveries: [], nextCursor: null, error: null });

import { TriggersPage } from './triggers-page';
import type { SourceRow } from '../_types';
import { makeTrigger } from '../_types/fixtures';

const SOURCE: Omit<SourceRow, 'id' | 'name' | 'provider' | 'category'> = {
  enabled: true,
  createdAt: '2026-07-01T00:00:00Z',
  rejectionCount: 0,
  lastRejectionAt: null,
  lastRejectionReason: null,
  declared: false,
};
const SOURCES: SourceRow[] = [
  { ...SOURCE, id: 'gh', name: 'acme/widgets', provider: 'github', category: 'webhook' },
  { ...SOURCE, id: 'sl', name: 'slack-example-org', provider: 'slack', category: 'chat' },
];
const TRIGGERS = [
  makeTrigger({ id: 'w1', name: 'on-push', sourceId: 'gh', eventType: 'push' }),
  makeTrigger({ id: 'c1', name: 'answer-mentions', sourceId: 'sl', eventType: 'mention' }),
  makeTrigger({ id: 'c2', name: 'dm-helper', sourceId: 'sl', eventType: 'direct_message' }),
];

beforeEach(() => {
  nav.search = '';
  api.listDeliveryPage.mockReset();
  api.listDeliveryPage.mockResolvedValue({ deliveries: [], nextCursor: null, error: null });
  api.getDelivery.mockReset();
});

function renderPage() {
  return renderWithProviders(
    <TriggersPage
      sources={SOURCES}
      triggers={TRIGGERS}
      stats={null}
      range="24h"
      agents={[]}
      error={null}
    />,
  );
}

describe('the kind filter', () => {
  it('counts chat commands apart from webhooks', () => {
    renderPage();
    const filter = screen.getByRole('group', { name: 'Filter triggers by kind' });
    expect(filter.textContent).toContain('Webhook1');
    expect(filter.textContent).toContain('Chat command2');
  });

  it('lists only chat commands under Chat command', () => {
    renderPage();
    fireEvent.click(screen.getByRole('button', { name: /Chat command/ }));
    expect(screen.getByText('answer-mentions')).toBeTruthy();
    expect(screen.getByText('dm-helper')).toBeTruthy();
    expect(screen.queryByText('on-push')).toBeNull();
  });

  it('lists no chat command under Webhook', () => {
    renderPage();
    fireEvent.click(screen.getByRole('button', { name: /^Webhook/ }));
    expect(screen.getByText('on-push')).toBeTruthy();
    expect(screen.queryByText('answer-mentions')).toBeNull();
  });
});

describe('the source filter from a link', () => {
  it('lists only the triggers on the named source, and clears', () => {
    nav.search = 'source=slack-example-org';
    renderPage();
    expect(screen.getByText('answer-mentions')).toBeTruthy();
    expect(screen.getByText('dm-helper')).toBeTruthy();
    expect(screen.queryByText('on-push')).toBeNull();
    const filter = screen.getByRole('group', { name: 'Filter triggers by kind' });
    expect(filter.textContent).toContain('All2');

    fireEvent.click(screen.getByRole('button', { name: 'Clear source filter' }));
    expect(screen.getByText('on-push')).toBeTruthy();
  });
});

describe('a locked tenant', () => {
  it('explains the lock and offers no new trigger', () => {
    renderWithProviders(
      <TriggersPage
        sources={SOURCES}
        triggers={TRIGGERS}
        stats={null}
        range="24h"
        agents={[]}
        error={null}
      />,
      { apiAuthoring: false },
    );
    expect(screen.getByText(/Triggers and sources in this tenant are managed in git/)).toBeTruthy();
    expect(screen.queryByRole('button', { name: /New trigger/ })).toBeNull();
  });

  it('offers a new trigger when the tenant is not locked', () => {
    renderPage();
    expect(screen.queryByText(/are managed in git/)).toBeNull();
    expect(screen.getByRole('button', { name: /New trigger/ })).toBeTruthy();
  });
});

describe('the range selector', () => {
  const stats = {
    deliveries: 1234,
    started: 30,
    failed: 10,
    dispatchP50Ms: null,
    dispatchP95Ms: null,
  };
  const renderRange = (range: '7d' | 'all') =>
    renderWithProviders(
      <TriggersPage
        sources={SOURCES}
        triggers={TRIGGERS}
        stats={stats}
        range={range}
        agents={[]}
        error={null}
      />,
    );

  it('labels the stats and bounds the deliveries with the range the server loaded', () => {
    renderRange('7d');
    expect(screen.getByText('DELIVERIES · 7D')).toBeInTheDocument();
    expect(screen.getByText('1,234')).toBeInTheDocument();
    expect(api.listDeliveryPage).toHaveBeenLastCalledWith(
      expect.objectContaining({ receivedAfter: expect.any(String) }),
    );
  });

  it('shows no window counts and lists all history for All', () => {
    renderRange('all');
    expect(screen.queryByText('1,234')).toBeNull();
    expect(screen.getByText('ACTIVE TRIGGERS')).toBeInTheDocument();
    expect(api.listDeliveryPage.mock.lastCall?.[0]).not.toHaveProperty('receivedAfter');
  });

  it('navigates to the chosen range', () => {
    renderRange('7d');
    fireEvent.click(
      within(screen.getByRole('group', { name: 'Period' })).getByRole('button', { name: 'All' }),
    );
    expect(nav.replace).toHaveBeenCalledWith('/triggers?window=all', { scroll: false });
  });
});

describe('the person filter on deliveries', () => {
  const fromPerson = {
    id: 'dlv-1',
    kind: 'webhook',
    status: 'dispatched',
    event_type: 'mention',
    received_at: '2026-07-29T04:00:00Z',
    sender: {
      external_id: 'U012AB3CD',
      user_id: 'usr_9',
      user_name: 'Maya Chen',
      match: 'email',
    },
    runs: [],
  };

  it('asks for my deliveries, and offers the people the loaded deliveries came from', async () => {
    nav.search = 'tab=deliveries';
    api.listDeliveryPage.mockResolvedValue({
      deliveries: [fromPerson],
      nextCursor: null,
      error: null,
    });
    renderPage();
    const filter = screen.getByLabelText('Filter deliveries by person');
    fireEvent.click(filter);
    await waitFor(() =>
      expect(screen.getByRole('option', { name: 'From Maya Chen' })).toBeTruthy(),
    );
    expect(screen.getAllByText('Maya Chen').length).toBeGreaterThan(0);
    expect(screen.queryByText('U012AB3CD')).toBeNull();

    fireEvent.click(screen.getByRole('option', { name: 'From me' }));
    await waitFor(() =>
      expect(api.listDeliveryPage).toHaveBeenLastCalledWith(
        expect.objectContaining({ senderUser: 'me' }),
      ),
    );
    // A new filter remounts the table and its toolbar, so the control is found again.
    fireEvent.click(screen.getByLabelText('Filter deliveries by person'));
    fireEvent.click(await screen.findByRole('option', { name: 'From Maya Chen' }));
    await waitFor(() =>
      expect(api.listDeliveryPage).toHaveBeenLastCalledWith(
        expect.objectContaining({ senderUser: 'usr_9' }),
      ),
    );
  });
});

describe('links from the Events page', () => {
  /** The API's delivery shape, as little of it as the row mapper needs. */
  const raw = (id: string) => ({
    id,
    kind: 'webhook',
    status: 'failed',
    event_type: 'push',
    received_at: '2026-07-29T04:00:00Z',
    runs: [],
  });

  it('opens the trigger named by ?trigger=', () => {
    nav.search = 'trigger=c1';
    renderPage();
    expect(screen.getByRole('dialog')).toHaveTextContent('answer-mentions');
  });

  it('opens nothing for a trigger it does not know', () => {
    nav.search = 'trigger=gone';
    renderPage();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('opens the delivery named by ?delivery= by id, whatever the page range', async () => {
    nav.search = 'tab=deliveries&delivery=dlv-old';
    api.getDelivery.mockResolvedValue({ delivery: raw('dlv-old'), error: null });
    renderPage();
    await waitFor(() => expect(screen.getByRole('dialog')).toHaveTextContent('Delivery dlv-old'));
    expect(api.getDelivery).toHaveBeenCalledWith('dlv-old');
    expect(api.listDeliveryPage).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('tab', { name: 'Deliveries', hidden: true })).toHaveAttribute(
      'aria-selected',
      'true',
    );
  });

  it('says so when the linked delivery cannot be fetched', async () => {
    nav.search = 'tab=deliveries&delivery=dlv-gone';
    api.getDelivery.mockResolvedValue({ delivery: null, error: 'Not found.' });
    renderPage();
    expect(
      await screen.findByText('The linked delivery could not be opened: Not found.'),
    ).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});
