'use client';

import { useEffect, useState } from 'react';
import { fetchRead } from '@runkora/app/(dashboard)/agents/_services/agents-api';
import { ApiRoute } from '@runkora/lib/routing';
import type { RunLinkChainResponse } from '@runkora/shared/api';
import { chainRunsOf, type ChainRun } from '../_lib/chain-runs';

/** The open run's link chain: its runs, the label of what linked them, and a read error. */
export interface ChainRuns {
  runs: ChainRun[];
  linkedBy: string | null;
  error: string | null;
}

const NONE: ChainRuns = { runs: [], linkedBy: null, error: null };

/** The runs of the run's link chain. A run in no chain reads nothing and returns none. */
export function useChainRuns(runId: string, chainId: string | undefined): ChainRuns {
  const [read, setRead] = useState<{ key: string; chain: ChainRuns } | null>(null);
  const key = `${runId}:${chainId ?? ''}`;
  useEffect(() => {
    if (!chainId) return;
    let current = true;
    void fetchRead<RunLinkChainResponse>(ApiRoute.runs.chain(runId)).then(({ data }) => {
      if (!current) return;
      setRead({
        key,
        chain: data
          ? { runs: chainRunsOf(data.runs, runId), linkedBy: data.linked_by, error: null }
          : { ...NONE, error: 'The chain’s runs could not be loaded.' },
      });
    });
    return () => {
      current = false;
    };
  }, [runId, chainId, key]);
  return chainId && read?.key === key ? read.chain : NONE;
}
