import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, render, screen } from '@testing-library/react';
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

  it('keeps the newer period when the older answer arrives late', async () => {
    let finishOld: (body: unknown) => void = () => {};
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce({ ok: false, json: () => new Promise((r) => (finishOld = r)) })
        .mockResolvedValueOnce({ ok: true, json: async () => ({ data: { people: [person] } }) }),
    );
    const { rerender } = render(<AnalyticsStartedByTable days={7} />);
    rerender(<AnalyticsStartedByTable days={30} />);
    expect(await screen.findByText('Maya Chen')).toBeInTheDocument();

    await act(async () => finishOld({ message: 'Old failure.' }));
    expect(screen.getByText('Maya Chen')).toBeInTheDocument();
  });
});

describe('startedByName', () => {
  it('names a person the gateway sends with no name', () => {
    expect(startedByName({ ...person, display_name: '' })).toBe('usr_1');
    expect(startedByName(person)).toBe('Maya Chen');
  });
});
