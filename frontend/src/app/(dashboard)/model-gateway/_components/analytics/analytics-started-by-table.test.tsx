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
  it('names a person the gateway sends with no name', () => {
    expect(startedByName({ ...person, display_name: '' })).toBe('usr_1');
    expect(startedByName(person)).toBe('Maya Chen');
  });
});
