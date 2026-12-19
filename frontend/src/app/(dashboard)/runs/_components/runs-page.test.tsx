import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import type { RunWithAttribution } from '@runkora/shared/api';
import type { RunsFeed } from '../_hooks/use-runs-feed';

const nav = vi.hoisted(() => ({ push: vi.fn(), search: '' }));
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: nav.push }),
  usePathname: () => '/runs',
  useSearchParams: () => new URLSearchParams(nav.search),
}));
vi.mock('../../agents/_services/agents-api', () => ({
  fetchAgentTypes: () => Promise.resolve({ data: [], error: null }),
}));
const feed = vi.hoisted(() => ({ current: {} as RunsFeed }));
vi.mock('../_hooks/use-runs-feed', () => ({ useRunsFeed: () => feed.current }));

import { RunsPage } from './runs-page';

const run: RunWithAttribution = {
  id: 'run-1',
  tenant_id: 't',
  agent_type_id: 'agt',
  agent_name: 'Coder',
  agent_slug: 'coder',
  state: 'active',
  pod_name: '',
  created_by: 'usr',
  started_at: '2026-11-25T10:00:00Z',
  completed_at: null,
  created_at: '2026-11-25T10:00:00Z',
  updated_at: '2026-11-25T10:00:00Z',
  summary: 'Fix the flaky test',
};

const withFeed = (over: Partial<RunsFeed> = {}) => {
  feed.current = {
    runs: [],
    loading: false,
    provisional: false,
    error: null,
    retry: vi.fn(),
    pageIndex: 0,
    hasNewer: false,
    hasOlder: false,
    newer: vi.fn(),
    older: vi.fn(),
    pageLoading: false,
    pageError: null,
    freshCount: 0,
    showFresh: vi.fn(),
    reconnecting: false,
    liveIds: new Set(),
    ...over,
  };
};

let replaceState: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
  nav.push.mockReset();
  // The page writes filter changes with the history API.
  replaceState = vi.spyOn(window.history, 'replaceState').mockImplementation(() => {});
  replaceState.mockClear();
  nav.search = '';
  withFeed();
});

describe('RunsPage', () => {
  it('offers Clear filters when the filters match nothing, and clearing resets them', () => {
    renderWithProviders(<RunsPage />);
    expect(screen.getByText('No runs yet')).toBeInTheDocument();
    fireEvent.click(screen.getByLabelText('Filter by source'));
    fireEvent.click(screen.getByRole('option', { name: 'Webhooks' }));
    expect(screen.getByText('No runs match these filters')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(screen.getByText('No runs yet')).toBeInTheDocument();
    expect(screen.getByLabelText('Filter by source')).toHaveTextContent('All sources');
  });

  it('shows a failed first page as an error with a retry', () => {
    withFeed({ error: 'Could not load runs.' });
    renderWithProviders(<RunsPage />);
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(feed.current.retry).toHaveBeenCalled();
    expect(screen.getByText('Could not load runs')).toBeInTheDocument();
  });

  it('keeps loaded rows under a reload error and marks live runs New', () => {
    withFeed({ runs: [run], error: 'Could not load runs.', liveIds: new Set(['run-1']) });
    renderWithProviders(<RunsPage />);
    expect(screen.getByRole('alert')).toHaveTextContent('Could not load runs.');
    expect(screen.getByText('Fix the flaky test')).toBeInTheDocument();
    expect(screen.getByText('New')).toBeInTheDocument();
  });

  it('opens a run marked as coming from the Runs page', () => {
    withFeed({ runs: [run] });
    renderWithProviders(<RunsPage />);
    fireEvent.click(screen.getByText('Fix the flaky test'));
    expect(nav.push).toHaveBeenCalledWith('/agents/coder/runs/run-1?from=runs');
  });

  it('restores the filters from the URL and carries them to the run it opens', () => {
    nav.search = 'quick=bogus&trigger_kind=webhook&q=flaky';
    withFeed({ runs: [run] });
    renderWithProviders(<RunsPage />);
    expect(screen.getByLabelText('Filter by source')).toHaveTextContent('Webhooks');
    expect(screen.getByPlaceholderText('Search runs…')).toHaveValue('flaky');
    // The unknown quick filter reads as All; the URL is left as it is until a filter changes.
    expect(screen.getByRole('button', { name: 'All' })).toBeInTheDocument();
    expect(replaceState).not.toHaveBeenCalled();
    fireEvent.click(screen.getByText('Fix the flaky test'));
    expect(nav.push).toHaveBeenCalledWith(
      '/agents/coder/runs/run-1?from=runs&runs=trigger_kind%3Dwebhook%26q%3Dflaky',
    );
  });

  it('writes a filter change to the URL with a history replace', () => {
    renderWithProviders(<RunsPage />);
    expect(replaceState).not.toHaveBeenCalled();
    fireEvent.click(screen.getByLabelText('Filter by source'));
    fireEvent.click(screen.getByRole('option', { name: 'Events' }));
    expect(replaceState).toHaveBeenCalledWith(null, '', '/runs?trigger_kind=event');
    expect(nav.push).not.toHaveBeenCalled();
  });

  it('offers Mine and no Started by me chip', () => {
    renderWithProviders(<RunsPage />);
    expect(screen.getByRole('button', { name: /^Mine/ })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Started by me/ })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /^Mine/ }));
    expect(replaceState).toHaveBeenCalledWith(null, '', '/runs?quick=mine');
  });

  it('keeps query params it does not own', () => {
    nav.search = 'agent=new';
    renderWithProviders(<RunsPage />);
    fireEvent.click(screen.getByLabelText('Filter by source'));
    fireEvent.click(screen.getByRole('option', { name: 'Events' }));
    expect(replaceState).toHaveBeenCalledWith(null, '', '/runs?agent=new&trigger_kind=event');
  });

  it('follows a link to bare /runs instead of putting the filters back', () => {
    nav.search = 'trigger_kind=webhook';
    const { rerender } = renderWithProviders(<RunsPage />);
    nav.search = '';
    rerender(<RunsPage />);
    expect(screen.getByLabelText('Filter by source')).toHaveTextContent('All sources');
    expect(replaceState).not.toHaveBeenCalled();
  });

  it('drops an agent from the URL that the viewer cannot read', async () => {
    nav.search = 'agent_type_id=agt_gone';
    renderWithProviders(<RunsPage />);
    await waitFor(() => expect(replaceState).toHaveBeenCalledWith(null, '', '/runs'));
  });

  it('disables Older until the page read after the stream opens replaces the shown rows', () => {
    withFeed({ runs: [run], hasOlder: true, provisional: true });
    const { rerender } = renderWithProviders(<RunsPage />);
    expect(screen.getByRole('button', { name: 'Older' })).toBeDisabled();
    withFeed({ runs: [run], hasOlder: true, provisional: false });
    rerender(<RunsPage />);
    expect(screen.getByRole('button', { name: 'Older' })).toBeEnabled();
  });

  it('opens at the top of the window and scrolls to the top only when the page changes', () => {
    const scroll = vi.fn();
    Element.prototype.scrollIntoView = scroll;
    withFeed({ runs: [run], hasOlder: true });
    const { rerender } = renderWithProviders(<RunsPage />);
    expect(scroll).not.toHaveBeenCalled();
    withFeed({ runs: [run], hasNewer: true, pageIndex: 1 });
    rerender(<RunsPage />);
    expect(scroll).toHaveBeenCalledTimes(1);
  });

  it('says when the live stream is reconnecting', () => {
    withFeed({ reconnecting: true });
    renderWithProviders(<RunsPage />);
    expect(screen.getByText(/live stream dropped and is reconnecting/)).toBeInTheDocument();
  });
});
