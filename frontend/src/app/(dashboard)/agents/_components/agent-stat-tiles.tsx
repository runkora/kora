'use client';

/** @tier 3 — agents-scoped. The four headline figures above the agent list. */

import { Grid } from '@runkora/hades';
import { StatTile } from '@runkora/components';
import { fmtTokens } from '@runkora/utils';
import { formatDuration } from '../_types';

export interface AgentStatTilesProps {
  agents: { total: number; healthy: number; provisioning: number; delegated: number };
  /** Null when the run counts could not be read, which the tile shows as a dash. */
  runs: { running: number; starting: number; queued: number; longestMs: number } | null;
  outcomes: { completed: number; failed: number };
  /** Null when the window's usage is not loaded, which the tile shows as a dash. */
  tokens: { cached: number; input: number; output: number } | null;
  /** What the tokens tile says in place of its figures while `tokens` is null. */
  tokensNote: string;
  /** The window the token figures cover, for example "last 7 days". */
  periodText: string;
  /** The window the run outcomes cover. Differs from `periodText` when only recent runs are known. */
  outcomesText: string;
}

export function AgentStatTiles({
  agents,
  runs,
  outcomes,
  tokens: tokenFigures,
  tokensNote,
  periodText,
  outcomesText,
}: AgentStatTilesProps) {
  const tokens = tokenFigures ?? { cached: 0, input: 0, output: 0 };
  const counts = runs ?? { running: 0, starting: 0, queued: 0, longestMs: 0 };
  const live = counts.running + counts.starting + counts.queued;
  const finished = outcomes.completed + outcomes.failed;
  const successRate = finished > 0 ? Math.round((outcomes.completed / finished) * 100) : 0;
  const totalTokens = tokens.cached + tokens.input + tokens.output;
  const promptSide = tokens.cached + tokens.input;
  const cachedShare = promptSide > 0 ? Math.round((tokens.cached / promptSide) * 100) : 0;

  return (
    <Grid cols={{ base: 1, sm: 2 }} gap="comfortable">
      <StatTile
        label="Agents"
        value={String(agents.total)}
        segments={[
          { label: 'healthy', value: agents.healthy },
          { label: 'provisioning', value: agents.provisioning },
        ]}
        period="in this workspace"
        trailing={`${agents.delegated} delegated`}
      />
      <StatTile
        label="Active runs"
        value={runs ? String(live) : '–'}
        segments={[
          { label: 'running', value: counts.running },
          { label: 'starting', value: counts.starting },
          { label: 'queued', value: counts.queued },
        ]}
        period="right now"
        trailing={
          !runs
            ? 'Unavailable'
            : live > 0
              ? `Longest ${formatDuration(counts.longestMs)}`
              : 'Nothing running'
        }
      />
      <StatTile
        label="Completed runs"
        value={String(outcomes.completed)}
        segments={[
          { label: 'completed', value: outcomes.completed },
          { label: 'failed', value: outcomes.failed },
        ]}
        period={outcomesText}
        trailing={finished > 0 ? `${successRate}% success` : 'No runs yet'}
      />
      <StatTile
        label="Tokens"
        value={tokenFigures === null ? '–' : totalTokens > 0 ? fmtTokens(totalTokens) : '0'}
        segments={[
          { label: 'cached', value: tokens.cached, text: fmtTokens(tokens.cached) },
          { label: 'input', value: tokens.input, text: fmtTokens(tokens.input) },
          { label: 'output', value: tokens.output, text: fmtTokens(tokens.output) },
        ]}
        period={periodText}
        trailing={
          tokenFigures === null
            ? tokensNote
            : promptSide > 0
              ? `${cachedShare}% cached`
              : 'No usage yet'
        }
      />
    </Grid>
  );
}
