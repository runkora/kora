import type { RunWithAttribution } from '@runkora/shared/api';
import { clockOf } from './run-view';

/** One run of the open run's link chain, for the sessions pane and the rail. */
export interface ChainRun {
  id: string;
  /** The agent's slug, for the run's page. */
  slug: string;
  /** The agent's name. The runs of a chain often share a summary, so the agent tells them apart. */
  label: string;
  /** When it started, as the header writes it: "19:06". The runs of a chain start minutes apart. */
  meta: string;
  running: boolean;
  /** The run ended in failure. */
  failed: boolean;
  current: boolean;
}

/** The chain's runs in the order they started, the open run marked current. */
export function chainRunsOf(runs: RunWithAttribution[], currentId: string): ChainRun[] {
  return (
    [...runs]
      // Timestamps differ in fraction length, so they compare as times.
      .sort((a, b) => Date.parse(a.created_at) - Date.parse(b.created_at))
      .map((r) => ({
        id: r.id,
        slug: r.agent_slug ?? '',
        label: r.agent_name || r.agent_slug || `Run ${r.id.slice(0, 8)}`,
        meta: clockOf(r.created_at),
        running: r.state === 'active' || r.state === 'starting',
        failed: r.state === 'failed',
        current: r.id === currentId,
      }))
  );
}
