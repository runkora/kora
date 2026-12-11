'use client';

/**
 * @tier 3 — run-page-scoped. The run's sessions and the agent's other runs, beside the thread. A
 * run in a link chain shows the chain's runs in the order they started, with its own in place.
 */

import type { ReactNode } from 'react';
import Link from 'next/link';
import { useSearchParams } from 'next/navigation';
import { Icon, Stack, Text, type IconName } from '@runkora/hades';
import { APP_ROUTES } from '@runkora/lib/routing';
import type { EarlierRun } from '../_lib/to-run-view';
import type { ChainRuns } from '../_hooks/use-chain-runs';
import { commandParts, formatSpan, type Row, type RunView } from '../_lib/run-view';
import { LINE, NOWRAP } from '../_lib/run-styles';

export function SessionRow({
  label,
  meta,
  href,
  active,
  running,
  failed,
  indent,
  icon,
}: {
  label: string;
  meta: string;
  href?: string;
  active?: boolean;
  running?: boolean;
  failed?: boolean;
  indent?: boolean;
  /** Replaces the state mark, for a row that is an action rather than a run. */
  icon?: IconName;
}) {
  const row = (
    <Stack
      direction="horizontal"
      align="center"
      gap="snug"
      style={{
        padding: '7px 10px',
        paddingLeft: indent ? 28 : 10,
        borderRadius: 6,
        background: active ? 'var(--color-surface-elevated)' : 'transparent',
      }}
    >
      <Icon
        name={icon ?? (running ? 'loader' : failed ? 'circle-x' : 'circle-check')}
        spin={running}
        size="2xs"
        color={running ? 'accent' : failed ? 'status-error' : 'subtle'}
        label={icon ? '' : running ? 'Running' : failed ? 'Failed' : 'Done'}
      />
      <Text
        size="supporting"
        color={active ? 'foreground' : 'muted'}
        truncate
        style={{ flex: 1, minWidth: 0 }}
      >
        {label}
      </Text>
      <Text size="caption" color="subtle" style={NOWRAP}>
        {meta}
      </Text>
    </Stack>
  );
  return href ? (
    <Stack asChild>
      <Link href={href} style={{ textDecoration: 'none', color: 'inherit' }}>
        {row}
      </Link>
    </Stack>
  ) : (
    row
  );
}

/**
 * The Runs page's filters when the run was opened from it, undefined otherwise. Only `from=runs`
 * counts, and the back link's path is fixed, so the URL cannot send the reader elsewhere.
 */
export function useRunsQuery(): string | undefined {
  const params = useSearchParams();
  return params?.get('from') === 'runs'
    ? new URLSearchParams(params.get('runs') ?? '').toString()
    : undefined;
}

/** The left pane's column: beside the thread, or filling the drawer it opens in. */
export function PaneFrame({ drawer, children }: { drawer?: boolean; children: ReactNode }) {
  return (
    <Stack
      gap="relaxed"
      shrink={!drawer}
      overflowY="auto"
      style={{
        // In a drawer the pane fills the panel's column and scrolls inside it.
        ...(drawer ? { flex: '1 1 0', minHeight: 0 } : {}),
        width: drawer ? '100%' : 264,
        borderRight: drawer ? undefined : LINE,
        padding: '18px 12px',
      }}
    >
      {children}
    </Stack>
  );
}

/** The pane's top link, back to where the reader came from. */
export function BackLink({ href, label }: { href: string; label: string }) {
  return (
    <Stack asChild direction="horizontal" align="center" gap="snug">
      <Link href={href} style={{ padding: '0 10px', textDecoration: 'none', color: 'inherit' }}>
        <Icon name="arrow-left" size="2xs" color="subtle" label="" />
        <Text size="supporting" color="muted">
          {label}
        </Text>
      </Link>
    </Stack>
  );
}

/** A group's caption, with what the group is about on the right. */
function GroupLabel({ children, aside }: { children: string; aside?: string | null }) {
  return (
    <Stack
      direction="horizontal"
      justify="between"
      align="center"
      gap="snug"
      style={{ padding: '0 10px 6px' }}
    >
      <Text size="caption" color="subtle">
        {children}
      </Text>
      {aside && (
        <Text size="caption" color="subtle" truncate>
          {aside}
        </Text>
      )}
    </Stack>
  );
}

/** The open run's row, active, with its subagents indented beneath it. */
export function RunSessionRows({
  label,
  run,
  rows,
  running,
}: {
  label: string;
  run: RunView;
  rows: Row[];
  running: boolean;
}) {
  const subagents = rows.flatMap((r) =>
    r.type === 'step' && r.step.kind === 'subagent' ? [r.step] : [],
  );
  return (
    <>
      <SessionRow label={label} meta={formatSpan(run.durationMs)} active running={running} />
      {subagents.map((s) => (
        <SessionRow
          key={s.id}
          label={commandParts(s)[0]}
          meta={s.status === 'running' ? 'now' : formatSpan(s.durationMs ?? 0)}
          running={s.status === 'running'}
          indent
        />
      ))}
    </>
  );
}

/** This run's main session and subagents, or its chain's runs, then the agent's other runs. */
export function SessionsPane({
  run,
  rows,
  earlier,
  earlierError,
  chain,
  drawer,
}: {
  run: RunView;
  rows: Row[];
  earlier: EarlierRun[];
  earlierError: string | null;
  /** The runs of the run's link chain, the open run included. */
  chain?: ChainRuns;
  /** Fills the drawer it opens in instead of standing beside the thread. */
  drawer?: boolean;
}) {
  const runsQuery = useRunsQuery();
  const back =
    runsQuery === undefined
      ? APP_ROUTES.agents.detail(run.agent.slug)
      : `${APP_ROUTES.runs}${runsQuery ? `?${runsQuery}` : ''}`;
  const runs = chain?.runs ?? [];
  const inChain = runs.length > 1;
  // A run of the chain shows once, in the chain.
  const others = earlier.filter((r) => !runs.some((c) => c.id === r.id));
  return (
    <PaneFrame drawer={drawer}>
      <BackLink href={back} label={runsQuery === undefined ? run.agent.name : 'Runs'} />
      <Stack gap="tight">
        <GroupLabel aside={inChain ? chain?.linkedBy : null}>
          {inChain ? 'This chain' : 'This run'}
        </GroupLabel>
        {inChain ? (
          runs.map((c) =>
            c.current ? (
              <RunSessionRows
                key={c.id}
                label={c.label}
                run={run}
                rows={rows}
                running={run.state === 'active'}
              />
            ) : (
              <SessionRow
                key={c.id}
                label={c.label}
                meta={c.meta}
                running={c.running}
                failed={c.failed}
                href={APP_ROUTES.agents.run(c.slug, c.id, runsQuery)}
              />
            ),
          )
        ) : (
          <RunSessionRows
            label="Main session"
            run={run}
            rows={rows}
            running={run.state === 'active'}
          />
        )}
        {chain?.error && (
          <Text size="caption" color="status-error" style={{ padding: '0 10px' }}>
            {chain.error}
          </Text>
        )}
      </Stack>
      {(others.length > 0 || earlierError) && (
        <Stack gap="tight">
          <GroupLabel>Other runs</GroupLabel>
          {earlierError && (
            <Text size="caption" color="status-error" style={{ padding: '0 10px' }}>
              {earlierError}
            </Text>
          )}
          {others.map((r) => (
            <SessionRow
              key={r.id}
              label={r.label}
              meta={r.meta}
              running={r.running}
              failed={r.failed}
              href={APP_ROUTES.agents.run(run.agent.slug, r.id, runsQuery)}
            />
          ))}
        </Stack>
      )}
    </PaneFrame>
  );
}
