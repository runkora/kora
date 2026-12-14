'use client';

/**
 * @tier 3 — run-page-scoped. The run page's right rail: the people involved, the run's links,
 * the other runs of its link chain, what it runs on, the skills it started with, what it spent and its grades.
 */

import { useState } from 'react';
import Link from 'next/link';
import {
  Anchor,
  Avatar,
  Button,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  Icon,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Stack,
  Text,
  type IconColor,
  type IconName,
} from '@runkora/hades';
import { isSafeUrl } from '@runkora/lib/safe-url';
import { APP_ROUTES } from '@runkora/lib/routing';
import { MarketplaceBadge, sourceIcon, sourceKey, sourceOrigin } from '@runkora/components';
import { plural as countOf } from '@runkora/utils';
import {
  ENDED,
  harnessLabel,
  participantsOf,
  tokensLine,
  type Participant,
  type RunBundleView,
  type RunSkillView,
  type RunView,
} from '../_lib/run-view';
import { branchName, LINE } from '../_lib/run-styles';
import type { ChainRun } from '../_lib/chain-runs';
import { useRunContext } from '../_context/run-context';
import { useRunGrades } from '../_hooks/use-run-grades';
import { RailGrades } from './run-grades';
import { SystemMark } from './trigger-event';
import { useRunsQuery } from '../_hooks/use-runs-query';
import { RunMark } from './run-mark';

function Label({ children, aside }: { children: React.ReactNode; aside?: string }) {
  return (
    <Stack direction="horizontal" justify="between" align="center">
      <Text size="caption" color="subtle">
        {children}
      </Text>
      {aside && (
        <Text size="caption" color="subtle" tabular>
          {aside}
        </Text>
      )}
    </Stack>
  );
}

// ── People: everyone who started or steered the run ─────────────────────────

/** A participant's mark: a person's avatar, a plain figure for an account with no name, a bot for an agent, a bolt for a trigger. */
function Mark({ p }: { p: Participant }) {
  if (p.unnamed) return <SystemMark icon="user" size={24} />;
  if (p.kind === 'person') return <Avatar name={p.name} size="xs" />;
  return <SystemMark icon={p.kind === 'agent' ? 'bot' : 'zap'} size={24} />;
}

const plural = (n: number, one: string, many: string) => (n ? `${n} ${n === 1 ? one : many}` : '');

/** People as an overlapping row of marks that opens to how each took part. */
function PeopleStack({ run }: { run: RunView }) {
  const ps = participantsOf(run);
  if (!ps.length) return null;
  const count = (k: Participant['kind']) => ps.filter((p) => p.kind === k && !p.outside).length;
  // Outside accounts no person is linked to are counted by provider, never as people.
  const providers = [...new Set(ps.flatMap((p) => (p.outside ? [p.outside] : [])))];
  const outside = providers.map((provider) =>
    plural(
      ps.filter((p) => p.outside === provider).length,
      `${provider} account`,
      `${provider} accounts`,
    ),
  );
  const facts = [
    plural(count('person'), 'person', 'people'),
    ...outside,
    plural(count('agent'), 'agent', 'agents'),
    plural(count('trigger'), 'trigger', 'triggers'),
  ].filter(Boolean);
  return (
    <Stack gap="cozy">
      <Label>People</Label>
      <Popover>
        <PopoverTrigger asChild>
          <Button
            variant="ghost"
            size="sm"
            aria-label="Who took part"
            style={{ justifyContent: 'flex-start', paddingInline: 0, height: 'auto' }}
          >
            <Stack direction="horizontal" align="center" gap="snug">
              <Stack direction="horizontal">
                {ps.map((p, i) => (
                  <Stack
                    key={p.id}
                    style={{
                      marginLeft: i ? -6 : 0,
                      borderRadius: 999,
                      boxShadow: '0 0 0 2px var(--color-background)',
                    }}
                  >
                    <Mark p={p} />
                  </Stack>
                ))}
              </Stack>
              <Stack direction="horizontal" align="center" gap="snug" wrap>
                {facts.map((fact) => (
                  <Text key={fact} as="span" size="caption" color="muted">
                    {fact}
                  </Text>
                ))}
              </Stack>
            </Stack>
          </Button>
        </PopoverTrigger>
        <PopoverContent align="start">
          <Stack gap="snug" padding="tight">
            {ps.map((p) => (
              <Stack key={p.id} direction="horizontal" align="center" gap="snug">
                <Mark p={p} />
                <Stack gap="none" minWidth="none">
                  <Text size="supporting">{p.name}</Text>
                  <Stack direction="horizontal" gap="snug" wrap>
                    {p.details.map((detail) => (
                      <Text key={detail} size="caption" color="subtle">
                        {detail}
                      </Text>
                    ))}
                  </Stack>
                </Stack>
              </Stack>
            ))}
          </Stack>
        </PopoverContent>
      </Popover>
      <Text size="caption" color="subtle">
        {ps.map((p) => p.name).join(', ')}
      </Text>
    </Stack>
  );
}

// ── Links ────────────────────────────────────────────────────────────────────

function Links({ run, chain }: { run: RunView; chain: Map<string, ChainRun> }) {
  if (!run.sources.length) return null;
  return (
    <Stack gap="cozy">
      <Label>Links</Label>
      {run.sources.map((src) => (
        <LinkRow key={sourceKey(src)} src={src} chain={chain} />
      ))}
    </Stack>
  );
}

/**
 * A run of the chain as a link to its page, named by its agent. Its accessible name adds the start
 * time to tell apart two runs of one agent. It keeps the Runs page's filters.
 */
function ChainRunLink({ run }: { run: ChainRun }) {
  const runsQuery = useRunsQuery();
  return (
    <Anchor asChild size="inherit">
      <Link
        href={APP_ROUTES.agents.run(run.slug, run.id, runsQuery)}
        aria-label={`${run.label}, started ${run.meta}`}
      >
        {run.label}
      </Link>
    </Anchor>
  );
}

/**
 * One link with its origin. An inherited one names the agent of the run it came from when the
 * chain holds that run, and otherwise shows the run's full id.
 */
function LinkRow({
  src,
  chain,
}: {
  src: RunView['sources'][number];
  chain: Map<string, ChainRun>;
}) {
  const from = src.origin === 'inherited' && src.from_run ? chain.get(src.from_run) : undefined;
  const origin = sourceOrigin(src, true);
  return (
    <Stack direction="horizontal" align="start" gap="snug">
      <Icon name={sourceIcon(src)} size="2xs" color="subtle" label="" />
      <Stack gap="none" minWidth="none">
        <Text size="supporting" truncate>
          {/* A source URL is recorded data; only an http(s) one becomes a link. */}
          {isSafeUrl(src.url) ? (
            <Anchor href={src.url} target="_blank" rel="noopener noreferrer">
              {branchName(src.label)}
            </Anchor>
          ) : (
            branchName(src.label)
          )}
        </Text>
        {from ? (
          <Text size="caption" color="subtle" truncate>
            Linked from <ChainRunLink run={from} />
          </Text>
        ) : (
          origin && (
            <Text size="caption" color="subtle" truncate>
              {origin}
            </Text>
          )
        )}
      </Stack>
    </Stack>
  );
}

/** How many of the chain's other runs show before "Show all". */
const SHOWN = 5;

/** The chain's other runs in the order they started: the first few, then the rest on request. */
function LinkedRuns({ runs }: { runs: ChainRun[] }) {
  const [all, setAll] = useState(false);
  const others = runs.filter((r) => !r.current);
  if (!others.length) return null;
  const shown = all ? others : others.slice(0, SHOWN);
  return (
    <Stack gap="cozy">
      <Label aside={`${runs.length} in chain`}>Linked runs</Label>
      {shown.map((r) => (
        <Stack key={r.id} direction="horizontal" align="center" gap="snug">
          <RunMark running={r.running} failed={r.failed} />
          <Text size="supporting" truncate style={{ flex: 1, minWidth: 0 }}>
            <ChainRunLink run={r} />
          </Text>
          <Text size="caption" color="subtle" tabular>
            {r.meta}
          </Text>
        </Stack>
      ))}
      {others.length > SHOWN && (
        <Button
          variant="ghost"
          size="sm"
          onClick={() => setAll(!all)}
          style={{ justifyContent: 'flex-start', paddingInline: 0, height: 'auto' }}
        >
          <Text size="caption" color="muted">
            {all ? 'Show fewer' : `Show all ${others.length}`}
          </Text>
        </Button>
      )}
    </Stack>
  );
}

// ── Runs on ──────────────────────────────────────────────────────────────────

/**
 * A connector's access in one line: what it can change, then the rest behind a link that opens
 * every resource and its verbs, the way the header's "+2" opens the rest of the links.
 */
function Access({ actions }: { actions: string[] }) {
  const by = new Map<string, Set<string>>();
  for (const a of actions) {
    const [res, verb] = a.split(':');
    by.set(res, (by.get(res) ?? new Set()).add(verb));
  }
  const all = [...by].sort(([, a], [, b]) => Number(b.has('write')) - Number(a.has('write')));
  const writes = all.filter(([, v]) => v.has('write')).map(([r]) => r);
  const reads = all.length - writes.length;
  return (
    <Text size="caption" color="muted">
      {writes.length ? `Writes ${writes.join(', ')}` : 'Read only'}
      {reads > 0 && (
        <>
          {' · '}
          <Popover>
            <Anchor asChild size="inherit">
              <PopoverTrigger style={{ textDecoration: 'underline', textUnderlineOffset: 4 }}>
                reads {reads} more
              </PopoverTrigger>
            </Anchor>
            <PopoverContent align="start">
              <Stack gap="tight" style={{ minWidth: 200, padding: '4px 6px' }}>
                {all.map(([res, verbs]) => (
                  <Stack key={res} direction="horizontal" justify="between" gap="cozy">
                    <Text size="supporting">{res}</Text>
                    <Text size="supporting" color={verbs.has('write') ? 'foreground' : 'subtle'}>
                      {verbs.has('write') ? 'read, write' : 'read'}
                    </Text>
                  </Stack>
                ))}
              </Stack>
            </PopoverContent>
          </Popover>
        </>
      )}
    </Text>
  );
}

/** An icon centred on the first line of the text beside it, whatever that text's size. */
function LeadIcon({
  name,
  color = 'subtle',
  label = '',
}: {
  name: IconName;
  color?: IconColor;
  label?: string;
}) {
  return (
    <Stack align="center" justify="center" shrink style={{ height: 20, width: 14 }}>
      <Icon name={name} size="2xs" color={color} label={label} />
    </Stack>
  );
}

function RunsOn({ run }: { run: RunView }) {
  const r = run.record;
  const [provider, model] = run.model.includes('/') ? run.model.split('/') : ['', run.model];
  const image = r?.sandbox?.image.split('/').pop() ?? '';
  const [imageName, digest] = image.split('@sha256:');
  return (
    <Stack gap="cozy">
      <Label>Runs on</Label>
      {(run.harness || model) && (
        <Stack direction="horizontal" align="start" gap="snug">
          <LeadIcon name="square-terminal" />
          <Stack grow minWidth="none" gap="none">
            <Text size="supporting">{harnessLabel(run.harness)}</Text>
            <Text size="caption" color="subtle" truncate>
              {model}
              {provider && ` · ${provider}`}
            </Text>
          </Stack>
        </Stack>
      )}
      {r?.sandbox && (
        <Stack direction="horizontal" align="start" gap="snug">
          <LeadIcon name="box" />
          <Stack grow minWidth="none" gap="none">
            <Text size="supporting">{imageName}</Text>
            <Text size="caption" color="subtle" truncate>
              {r.sandbox.environment} environment
              {digest && (
                <>
                  {' · '}
                  <Text as="span" size="caption" color="subtle" mono>
                    {digest.slice(0, 7)}
                  </Text>
                </>
              )}
            </Text>
          </Stack>
        </Stack>
      )}
      {r?.connectors.map((c) => (
        <Stack key={c.connection} direction="horizontal" align="start" gap="snug">
          <LeadIcon name={c.connection.includes('github') ? 'github' : 'key'} />
          <Stack grow minWidth="none" gap="none">
            <Text size="supporting">{c.connection}</Text>
            <Access actions={c.actions} />
          </Stack>
        </Stack>
      ))}
    </Stack>
  );
}

// ── Skills: the bundles the run started with ────────────────────────────────

/** Distinct skills across bundles: a skill in two bundles reaches the run once. */
function skillCounts(bundles: RunBundleView[]) {
  const all = new Map(
    bundles.flatMap((b) => b.skills.map((s) => [`${s.marketplace}:${s.path}`, s] as const)),
  );
  const missing = [...all.values()].filter((s) => !s.commit).length;
  const invoked = [...all.values()].filter((s) => s.calls?.succeeded).length;
  return { total: all.size, delivered: all.size - missing, invoked };
}

/** The warning mark, in a box the width of the rail's lead icons so titles beside it align. */
function NotDeliveredMark() {
  return <LeadIcon name="triangle-alert" color="status-degraded" label="Not delivered" />;
}

/** Why a skill was not delivered, from the reason the run recorded. */
export function notDeliveredReason(s: RunSkillView): string {
  switch (s.reason) {
    case 'marketplace_unavailable':
      return `Not delivered: ${s.marketplace} unreachable`;
    case 'skill_unavailable':
      return "Not delivered: the skill's files could not be read";
    case 'too_large':
      return "Not delivered: the run's skills passed the size limit";
    case 'invalid_name':
      return 'Not delivered: invalid skill name';
    case 'invalid_path':
      return 'Not delivered: invalid file path in the skill';
    case 'duplicate_name':
      return 'Not delivered: another skill has the same name';
    default:
      return 'Not delivered';
  }
}

/** Only Claude Code reports native Skill calls in this format. */
export function skillCallLabel(calls: RunSkillView['calls'], showCalls: boolean) {
  if (!calls || !showCalls) return '';
  return [
    `${calls.succeeded} of ${countOf(calls.attempts, 'call', 'calls')} succeeded`,
    calls.failed && `${calls.failed} failed`,
    calls.running && `${calls.running} running`,
    calls.stopped && `${calls.stopped} stopped`,
  ]
    .filter(Boolean)
    .join(' · ');
}

function SkillRow({ s, showCalls }: { s: RunSkillView; showCalls: boolean }) {
  const label = skillCallLabel(s.calls, showCalls);
  return (
    <Stack direction="horizontal" align="start" gap="snug">
      {s.commit ? <Stack shrink style={{ width: 14 }} /> : <NotDeliveredMark />}
      <Stack grow minWidth="none" gap="tight">
        <Text size="supporting" truncate>
          {s.name}
        </Text>
        <Stack direction="horizontal" align="center" gap="cozy" minWidth="none">
          <Stack shrink={false}>
            <MarketplaceBadge name={s.marketplace} />
          </Stack>
          {s.commit && (
            <Text as="span" size="caption" color="subtle" mono>
              {s.commit.slice(0, 7)}
            </Text>
          )}
        </Stack>
        {label && (
          <Text size="caption" color="muted">
            {label}
          </Text>
        )}
        {!s.commit && (
          <Text size="caption" color="muted">
            {notDeliveredReason(s)}
          </Text>
        )}
      </Stack>
    </Stack>
  );
}

/** One bundle, collapsed unless a skill in it was not delivered. */
function BundleGroup({ b, showCalls }: { b: RunBundleView; showCalls: boolean }) {
  const { total, delivered, invoked } = skillCounts([b]);
  const [open, setOpen] = useState(delivered < total);
  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <CollapsibleTrigger asChild>
        <Button variant="ghost" size="tile" fullWidth>
          <Stack direction="horizontal" align="center" gap="snug" grow minWidth="none">
            <Stack shrink align="center" style={{ width: 14 }}>
              <Icon
                name="chevron-right"
                size="2xs"
                color="subtle"
                rotate={open ? 90 : 0}
                label=""
              />
            </Stack>
            <Stack grow minWidth="none">
              <Text as="span" size="supporting" align="start" truncate>
                {b.name}
              </Text>
            </Stack>
            {delivered < total && <NotDeliveredMark />}
            <Text as="span" size="caption" color="subtle" tabular>
              {delivered} of {total} delivered
            </Text>
          </Stack>
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent>
        <Stack gap="cozy" paddingTop="cozy">
          {showCalls && delivered > 0 && (
            <Text size="caption" color="muted">
              {invoked} of {delivered} invoked
            </Text>
          )}
          {b.skills.map((s) => (
            <SkillRow key={`${s.marketplace}:${s.path}`} s={s} showCalls={showCalls} />
          ))}
        </Stack>
      </CollapsibleContent>
    </Collapsible>
  );
}

/** "7 skills" when every skill arrived, "5 of 7 skills" when some did not. */
export function deliveredLabel(bundles: RunBundleView[]): string {
  const { total, delivered } = skillCounts(bundles);
  const all = countOf(total, 'skill', 'skills');
  return delivered === total ? all : `${delivered} of ${all}`;
}

/** A shared skill counts once overall and contributes to each containing bundle. */
export function invocationLabel(bundles: RunBundleView[]) {
  const used = bundles.filter((b) => skillCounts([b]).invoked > 0).length;
  const invoked = countOf(skillCounts(bundles).invoked, 'skill', 'skills');
  return `${invoked} invoked across ${used} of ${countOf(bundles.length, 'bundle', 'bundles')}`;
}

function Skills({ run }: { run: RunView }) {
  const showCalls = run.harness === 'claude-code';
  const bundles = run.record?.bundles ?? [];
  if (!bundles.length) return null;
  // The run started with no skills: its bundles are listed by name, with nothing to open.
  if (run.record?.skillsUnavailable) {
    return (
      <Stack gap="cozy">
        <Label>Skills</Label>
        <Stack direction="horizontal" align="start" gap="snug">
          <NotDeliveredMark />
          <Text size="caption" color="muted">
            Skills could not be loaded for this run
          </Text>
        </Stack>
        {bundles.map((b) => (
          <Stack key={b.slug} direction="horizontal" align="center" gap="snug">
            <Stack shrink style={{ width: 14 }} />
            <Text size="supporting" truncate>
              {b.name}
            </Text>
          </Stack>
        ))}
      </Stack>
    );
  }
  return (
    <Stack gap="cozy">
      <Label aside={deliveredLabel(bundles)}>Skills</Label>
      {showCalls && (
        <Text size="caption" color="muted">
          {invocationLabel(bundles)}
        </Text>
      )}
      {bundles.map((b) => (
        <BundleGroup key={b.slug} b={b} showCalls={showCalls} />
      ))}
    </Stack>
  );
}

function Spend({ run }: { run: RunView }) {
  const r = run.record;
  if (!r) return null;
  return (
    <Stack gap="tight">
      <Label>Spend</Label>
      <Text size="body" weight="emphasis" tabular>
        ${run.spend.usd.toFixed(3)}
      </Text>
      <Text size="caption" color="muted" tabular>
        {r.requests} model calls
      </Text>
      <Text size="caption" color="muted" tabular>
        {tokensLine(run)}
      </Text>
    </Stack>
  );
}

/** The run's grades, read once it has ended. */
function Grades({ run }: { run: RunView }) {
  const ctx = useRunContext();
  const grades = useRunGrades(
    run.id,
    ctx.agentType?.id,
    ctx.runState === null ? null : ENDED.has(ctx.runState),
  );
  return <RailGrades grades={grades} />;
}

/**
 * The rail: everyone involved, links, the chain's other runs, runtime, spend and grades. As a
 * sheet it fills the panel it opens in instead of standing beside the thread.
 */
export function RunRail({
  run,
  sheet,
  chain = [],
}: {
  run: RunView;
  sheet?: boolean;
  /** The runs of the run's link chain, the open run included. */
  chain?: ChainRun[];
}) {
  const byId = new Map(chain.map((r) => [r.id, r]));
  return (
    <Stack
      gap="loose"
      shrink={!sheet}
      overflowY="auto"
      style={{
        // In a sheet the rail fills the panel's column and scrolls inside it.
        ...(sheet ? { flex: '1 1 0', minHeight: 0 } : {}),
        width: sheet ? '100%' : 320,
        padding: sheet ? '8px 20px 28px' : '24px 22px',
        borderLeft: sheet ? undefined : LINE,
        scrollbarWidth: 'none',
      }}
    >
      <PeopleStack run={run} />
      <Links run={run} chain={byId} />
      <LinkedRuns runs={chain} />
      <RunsOn run={run} />
      <Skills run={run} />
      <Spend run={run} />
      <Grades run={run} />
    </Stack>
  );
}
