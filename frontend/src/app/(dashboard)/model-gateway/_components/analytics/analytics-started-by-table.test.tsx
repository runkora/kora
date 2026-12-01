import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { AnalyticsStartedByTable, startedByName } from './analytics-started-by-table';

afterEach(() => vi.unstubAllGlobals());

const person = {
  user_id: 'usr_1',
  display_name: 'Maya Chen',
  run_count: 21,
  request_count: 655,
  total_tokens: 1_902_311,
  estimated_cost_usd: 23.4,
};

describe('AnalyticsStartedByTable', () => {
  it('lists each person with their runs and usage for the period', async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({ data: { people: [person] } }),
    });
    vi.stubGlobal('fetch', fetchMock);
    render(<AnalyticsStartedByTable days={90} />);
    expect(await screen.findByText('Maya Chen')).toBeInTheDocument();
    expect(screen.getByText('21')).toBeInTheDocument();
    expect(String(fetchMock.mock.calls[0]?.[0])).toBe('/api/analytics/started-by?days=90');
  });

  it('says why the usage could not be read', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({ ok: false, json: async () => ({ message: 'No access.' }) }),
    );
    render(<AnalyticsStartedByTable days={7} />);
    expect(await screen.findByText('No access.')).toBeInTheDocument();
  });
});

describe('startedByName', () => {
  it('never shows an email as a name', () => {
    expect(startedByName({ ...person, display_name: 'maya@example.com' })).toBe('Unnamed person');
    expect(startedByName(person)).toBe('Maya Chen');
  });
});
