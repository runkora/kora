'use client';

/** @tier 3 — run-page-scoped. Proposed: the run rail with the skill bundles the run launched with. */

import { Anchor, Stack, Text } from '@runkora/hades';
import { plural } from '@runkora/utils';
import type { RunView } from '../_lib/run-view';
import { LINE } from '../_lib/run-styles';
import { Grades, Label, LeadIcon, Links, PeopleStack, RunsOn, Spend } from './run-rail';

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

function SkillLine({ s }: { s: RunSkill }) {
  return (
    <Stack direction="horizontal" align="start" gap="snug">
      <LeadIcon name={s.commit ? 'scroll-text' : 'circle-alert'} />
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
          <Text size="caption" color="status-error">
            Not delivered. Its Marketplace could not be read.
          </Text>
        )}
      </Stack>
    </Stack>
  );
}

export function RunSkills({ bundles }: { bundles: RunBundle[] }) {
  if (!bundles.length) return null;
  const count = new Set(bundles.flatMap((b) => b.skills.map((s) => `${s.marketplace}:${s.path}`)))
    .size;
  return (
    <Stack gap="cozy">
      <Label aside={plural(count, 'skill', 'skills')}>Skills</Label>
      {bundles.map((b) => (
        <Stack key={b.slug} gap="snug">
          <Text size="caption" color="muted" weight="emphasis">
            <Anchor href={`/skills/bundles/${b.slug}`} size="inherit">
              {b.name}
            </Anchor>
          </Text>
          {b.skills.map((s) => (
            <SkillLine key={`${s.marketplace}:${s.path}`} s={s} />
          ))}
        </Stack>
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
