'use client';

/**
 * @tier 3 — run-page-scoped. Proposed: the run rail with the skill bundles the run launched with,
 * one collapsed row per bundle. A bundle with a skill that was not delivered opens on its own.
 */

import { useState } from 'react';
import {
  Button,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  Icon,
  Stack,
  Text,
} from '@runkora/hades';
import { plural } from '@runkora/utils';
import type { RunView } from '../_lib/run-view';
import { LINE } from '../_lib/run-styles';
import { Grades, Label, Links, PeopleStack, RunsOn, Spend } from './run-rail';

/** A skill delivered to the run, at the commit its Marketplace resolved to when the run started. */
export interface RunSkill {
  title: string;
  marketplace: string;
  path: string;
  /** Null when the skill could not be delivered. */
  commit: string | null;
}

export interface RunBundle {
  name: string;
  slug: string;
  skills: RunSkill[];
}

const keyOf = (s: RunSkill) => `${s.marketplace}:${s.path}`;

/** Distinct skills across bundles: a skill in two bundles reaches the run once. */
function skillCounts(bundles: RunBundle[]) {
  const all = new Map(bundles.flatMap((b) => b.skills.map((s) => [keyOf(s), s] as const)));
  const missing = [...all.values()].filter((s) => !s.commit).length;
  return { total: all.size, delivered: all.size - missing };
}

/** "7 skills" when every skill arrived, "5 of 7 skills" when some did not. */
const deliveredLabel = (delivered: number, total: number) =>
  delivered === total
    ? plural(total, 'skill', 'skills')
    : `${delivered} of ${plural(total, 'skill', 'skills')}`;

/** The warning mark, in a box the width of the rail's lead icons so titles beside it align. */
function NotDeliveredMark() {
  return (
    <Stack align="center" justify="center" shrink style={{ height: 20, width: 14 }}>
      <Icon name="triangle-alert" size="2xs" color="status-degraded" label="Not delivered" />
    </Stack>
  );
}

/** A skill: its title, then its Marketplace and commit, or why it was not delivered. */
function SkillRow({ s }: { s: RunSkill }) {
  return (
    <Stack direction="horizontal" align="start" gap="snug">
      {s.commit ? <Stack shrink style={{ width: 14 }} /> : <NotDeliveredMark />}
      <Stack grow minWidth="none" gap="none">
        <Text size="supporting" truncate>
          {s.title}
        </Text>
        {s.commit ? (
          <Stack direction="horizontal" align="center" gap="cozy" minWidth="none">
            <Text size="caption" color="subtle" truncate>
              {s.marketplace}
            </Text>
            <Text as="span" size="caption" color="subtle" mono>
              {s.commit.slice(0, 7)}
            </Text>
          </Stack>
        ) : (
          <Text size="caption" color="muted">
            Not delivered: {s.marketplace} unreachable
          </Text>
        )}
      </Stack>
    </Stack>
  );
}

function BundleGroup({ b }: { b: RunBundle }) {
  const { total, delivered } = skillCounts([b]);
  const [open, setOpen] = useState(delivered < total);
  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <CollapsibleTrigger asChild>
        {/* Hades has no full-width, flush-left ghost button; the shipped People row sets the same. */}
        <Button
          variant="ghost"
          size="sm"
          style={{
            width: '100%',
            height: 24,
            paddingInline: 0,
            justifyContent: 'flex-start',
            textAlign: 'left',
          }}
        >
          <Stack
            direction="horizontal"
            align="center"
            gap="snug"
            minWidth="none"
            style={{ width: '100%' }}
          >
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
              <Text as="span" size="supporting" truncate>
                {b.name}
              </Text>
            </Stack>
            {delivered < total && <NotDeliveredMark />}
            <Text as="span" size="caption" color="subtle" tabular>
              {delivered < total ? `${delivered} of ${total}` : total}
            </Text>
          </Stack>
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent>
        <Stack gap="cozy" paddingTop="cozy">
          {b.skills.map((s) => (
            <SkillRow key={keyOf(s)} s={s} />
          ))}
        </Stack>
      </CollapsibleContent>
    </Collapsible>
  );
}

export function RunSkills({ bundles }: { bundles: RunBundle[] }) {
  if (!bundles.length) return null;
  const { total, delivered } = skillCounts(bundles);
  return (
    <Stack gap="cozy">
      <Label aside={deliveredLabel(delivered, total)}>Skills</Label>
      {bundles.map((b) => (
        <BundleGroup key={b.slug} b={b} />
      ))}
    </Stack>
  );
}

export function RunRailProposed({ run, bundles }: { run: RunView; bundles: RunBundle[] }) {
  return (
    <Stack
      gap="loose"
      shrink
      overflowY="auto"
      style={{ width: 320, padding: '24px 22px', borderLeft: LINE, scrollbarWidth: 'none' }}
    >
      <PeopleStack run={run} />
      <Links run={run} chain={new Map()} />
      <RunsOn run={run} />
      <RunSkills bundles={bundles} />
      <Spend run={run} />
      <Grades run={run} />
    </Stack>
  );
}
