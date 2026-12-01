import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { StartedForMe } from './started-for-me';

afterEach(() => vi.unstubAllGlobals());

function serve(body: unknown, ok = true) {
  const fetchMock = vi.fn().mockResolvedValue({ ok, statusText: 'x', json: async () => body });
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

describe('StartedForMe', () => {
  it('counts the runs started for me in the period, and links to them', async () => {
    const fetchMock = serve({ data: [{}, {}, {}], next_cursor: null });
    render(<StartedForMe days={30} />);
    expect(await screen.findByText('3')).toBeInTheDocument();
    expect(screen.getByText('Runs integrations started for you, last 30 days')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: /View runs/ })).toHaveAttribute(
      'href',
      '/runs?quick=started-by-me',
    );
    const url = new URL(String(fetchMock.mock.calls[0]?.[0]), 'http://localhost');
    expect(url.pathname).toBe('/api/agents/runs');
    expect(url.searchParams.get('started_by_user')).toBe('me');
    expect(url.searchParams.get('created_after')).not.toBeNull();
  });

  it('says there are more than it counted', async () => {
    serve({ data: Array.from({ length: 200 }, () => ({})), next_cursor: 'c' });
    render(<StartedForMe days={7} />);
    expect(await screen.findByText('200+')).toBeInTheDocument();
  });

  it('says the figure is unavailable when the runs could not be read', async () => {
    serve({}, false);
    render(<StartedForMe days={7} />);
    expect(await screen.findByText('Unavailable')).toBeInTheDocument();
  });
});
