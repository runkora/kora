import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { RunView } from '../_lib/run-view';
import type { ChainRun } from '../_lib/chain-runs';
import { RunRail } from './run-rail';

vi.mock('../_context/run-context', () => ({
  useRunContext: () => ({ agentType: null, runState: null }),
}));
vi.mock('../_hooks/use-run-grades', () => ({ useRunGrades: () => null }));
const search = vi.hoisted(() => ({ params: new URLSearchParams() }));
vi.mock('next/navigation', () => ({ useSearchParams: () => search.params }));

const run = {
  id: 'run-1',
  agent: { name: 'Code Reviewer', slug: 'code-reviewer' },
  model: '',
  harness: '',
  entries: [],
  sources: [
    {
      kind: 'issue',
      url: 'https://plane.example.com/issues/355/',
      label: 'CON-355',
      origin: 'inherited',
      from_run: 'run-a',
    },
  ],
} as unknown as RunView;

const chainRun = (i: number, current = false): ChainRun => ({
  id: current ? 'run-1' : `run-${String.fromCharCode(97 + i)}`,
  slug: 'factory',
  label: current ? 'Code Reviewer' : `Factory ${i}`,
  meta: `08:0${i}`,
  running: false,
  failed: i === 2,
  current,
});

describe('RunRail chain', () => {
  beforeEach(() => {
    search.params = new URLSearchParams();
  });

  it('names the run an inherited link came from and links to it', () => {
    render(<RunRail run={run} chain={[chainRun(0), chainRun(1, true)]} />);
    expect(screen.getAllByRole('link', { name: 'Factory 0, started 08:00' })[0]).toHaveAttribute(
      'href',
      '/agents/factory/runs/run-a',
    );
    expect(screen.getByText(/Linked from/)).toBeInTheDocument();
    expect(screen.getByText('2 in chain')).toBeInTheDocument();
  });

  it('keeps the Runs page filters on a chain link and marks a failed run', () => {
    search.params = new URLSearchParams('from=runs&runs=q%3Dbuild');
    render(<RunRail run={{ ...run, sources: [] }} chain={[chainRun(2), chainRun(1, true)]} />);
    expect(screen.getByRole('link', { name: 'Factory 2, started 08:02' })).toHaveAttribute(
      'href',
      '/agents/factory/runs/run-c?from=runs&runs=q%3Dbuild',
    );
    expect(screen.getByRole('img', { name: 'Failed' })).toBeInTheDocument();
  });

  it('shows five of the other runs, then all of them on request', async () => {
    const chain = [0, 1, 2, 3, 4, 5, 6].map((i) => chainRun(i)).concat(chainRun(9, true));
    render(<RunRail run={{ ...run, sources: [] }} chain={chain} />);
    expect(screen.getByText('8 in chain')).toBeInTheDocument();
    expect(screen.getAllByRole('link')).toHaveLength(5);
    await userEvent.click(screen.getByRole('button', { name: 'Show all 7' }));
    expect(screen.getAllByRole('link')).toHaveLength(7);
    expect(screen.getByRole('button', { name: 'Show fewer' })).toBeInTheDocument();
  });

  it('shows no linked runs for a run in no chain, and an inherited link names no run page', () => {
    render(<RunRail run={run} />);
    expect(screen.queryByText('Linked runs')).toBeNull();
    expect(screen.getAllByRole('link').map((a) => a.textContent)).toEqual(['CON-355']);
  });
});
