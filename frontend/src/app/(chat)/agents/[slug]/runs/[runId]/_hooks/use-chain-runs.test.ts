import { renderHook, waitFor } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { describe, expect, it } from 'vitest';
import { server } from '@runkora/test-utils/msw/server';
import { useChainRuns } from './use-chain-runs';

// The API returns a chain oldest first.
const RUNS = [
  { id: 'run-0', created_at: '2026-10-14T08:00:00Z', state: 'completed', agent_name: 'Builder' },
  { id: 'run-1', created_at: '2026-10-14T08:10:00Z', state: 'active', agent_name: 'Reviewer' },
];

describe('useChainRuns', () => {
  it('reads nothing for a run in no chain', async () => {
    let reads = 0;
    server.use(
      http.get('/api/agents/runs/run-1/chain', () => {
        reads += 1;
        return HttpResponse.json({ runs: RUNS, linked_by: null });
      }),
    );
    const { result } = renderHook(() => useChainRuns('run-1', undefined));
    await new Promise((r) => setTimeout(r, 20));
    expect(result.current).toEqual({ runs: [], linkedBy: null, error: null });
    expect(reads).toBe(0);
  });

  it("returns the chain's runs in the API's order with its label", async () => {
    server.use(
      http.get('/api/agents/runs/run-1/chain', () =>
        HttpResponse.json({ runs: RUNS, linked_by: 'CON-355' }),
      ),
    );
    const { result } = renderHook(() => useChainRuns('run-1', 'chain-1'));
    await waitFor(() => expect(result.current.runs).toHaveLength(2));
    expect(result.current.runs.map((r) => [r.label, r.current])).toEqual([
      ['Builder', false],
      ['Reviewer', true],
    ]);
    expect(result.current.linkedBy).toBe('CON-355');
    expect(result.current.error).toBeNull();
  });

  it('reports a failed read', async () => {
    server.use(
      http.get('/api/agents/runs/run-1/chain', () => new HttpResponse(null, { status: 500 })),
    );
    const { result } = renderHook(() => useChainRuns('run-1', 'chain-1'));
    await waitFor(() => expect(result.current.error).toBe('The chain’s runs could not be loaded.'));
    expect(result.current.runs).toEqual([]);
  });
});
