'use client';

/**
 * @tier 3 — agents/[slug]-scoped. Proposed: the Skills section where bundles are assigned, shared by
 * the Configure modal and the Agent Builder. Bundles are the shipped Tools & access cards with their
 * skill names on the second line.
 */

import { useState } from 'react';
import {
  Button,
  Card,
  CardContent,
  Checkbox,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  Icon,
  Separator,
  Stack,
  Text,
} from '@runkora/hades';
import { plural } from '@runkora/utils';
import { distinctSkills, keyOf } from '../../../skills/_components/skill-bundles-proposed-fixtures';
import type {
  BundleSkill,
  SkillBundle,
} from '../../../skills/_components/skill-bundles-proposed-fixtures';

const BUNDLES_HREF = '/skills?tab=bundles';

/** Assigned bundles first, in the order they were assigned when the section opened. */
function useAssignedFirst(bundles: SkillBundle[], assigned: string[]) {
  const [initial] = useState(assigned);
  const rank = (b: SkillBundle) => (initial.includes(b.slug) ? 0 : 1);
  return [...bundles].sort((a, b) => rank(a) - rank(b));
}

const toggle = (assigned: string[], slug: string, on: boolean) =>
  on ? [...assigned, slug] : assigned.filter((s) => s !== slug);

/** For each skill in more than one assigned bundle, the other assigned bundles that hold it. */
function sharedWith(bundles: SkillBundle[], assigned: string[]) {
  const holders = new Map<string, string[]>();
  for (const b of bundles.filter((b) => assigned.includes(b.slug)))
    for (const s of b.skills) holders.set(keyOf(s), [...(holders.get(keyOf(s)) ?? []), b.name]);
  return (bundle: SkillBundle, skill: BundleSkill) =>
    (holders.get(keyOf(skill)) ?? []).filter((n) => n !== bundle.name);
}

/** "2 bundles, 7 skills", counting a skill in two bundles once. Nothing until a bundle is chosen. */
function Summary({ bundles, assigned }: { bundles: SkillBundle[]; assigned: string[] }) {
  const chosen = bundles.filter((b) => assigned.includes(b.slug));
  if (!chosen.length) return null;
  const skills = distinctSkills(chosen).length;
  return (
    <Text as="span" size="supporting" color="muted" tabular>
      <Text as="span" size="supporting" weight="heavy" color="accent">
        {chosen.length}
      </Text>{' '}
      {chosen.length === 1 ? 'bundle' : 'bundles'},{' '}
      <Text as="span" size="supporting" weight="heavy">
        {skills}
      </Text>{' '}
      {skills === 1 ? 'skill' : 'skills'}
    </Text>
  );
}

/** Bundles are edited on the Skills page; a new tab keeps unsaved agent changes. */
function BundlesLink({
  label,
  variant = 'ghost',
}: {
  label: string;
  variant?: 'ghost' | 'outline';
}) {
  return (
    <Button asChild variant={variant} size="xs">
      <a href={BUNDLES_HREF} target="_blank" rel="noopener noreferrer">
        {label}
        <Icon name="external-link" size="2xs" label="" />
      </a>
    </Button>
  );
}

function EmptyBundles({ anyBundles }: { anyBundles: boolean }) {
  return (
    <Card>
      <CardContent padded>
        <Stack direction="horizontal" align="center" justify="between" gap="cozy">
          <Text size="supporting" color="muted">
            {anyBundles ? 'No bundles assigned.' : 'No bundles yet.'}
          </Text>
          {!anyBundles && <BundlesLink label="Create a bundle" variant="outline" />}
        </Stack>
      </CardContent>
    </Card>
  );
}

/** One skill: its name and what it does, and the other assigned bundles that also hold it. */
function SkillLine({ skill, alsoIn }: { skill: BundleSkill; alsoIn: string[] }) {
  return (
    <Stack direction="horizontal" align="center" gap="cozy" minWidth="none">
      <Stack grow gap="tight" minWidth="none">
        <Text as="span" size="caption" weight="heavy" truncate>
          {skill.skill.title}
        </Text>
        <Text as="span" size="micro" color="subtle" truncate>
          {skill.skill.description}
        </Text>
      </Stack>
      {alsoIn.length > 0 && (
        <Stack shrink={false}>
          <Text as="span" size="micro" color="subtle">
            Also in {alsoIn.join(', ')}
          </Text>
        </Stack>
      )}
    </Stack>
  );
}

function BundleCard({
  bundle,
  on,
  readOnly,
  alsoIn,
  onToggle,
}: {
  bundle: SkillBundle;
  on: boolean;
  readOnly: boolean;
  alsoIn: (skill: BundleSkill) => string[];
  onToggle: (on: boolean) => void;
}) {
  const [open, setOpen] = useState(false);
  return (
    <Card selected={on && !readOnly} selectedVariant="outline">
      <Collapsible open={open} onOpenChange={setOpen}>
        <CardContent flush>
          <Stack direction="horizontal" align="center" gap="cozy" padding="cozy">
            {!readOnly && (
              <Checkbox
                size="md"
                checked={on}
                onChange={onToggle}
                aria-label={`Assign ${bundle.name}`}
              />
            )}
            <Stack grow gap="tight" minWidth="none">
              <Text as="span" size="supporting" weight="heavy">
                {bundle.name}
              </Text>
              <Text as="span" size="micro" color="muted" truncate>
                {bundle.skills.map((s) => s.skill.title).join(', ')}
              </Text>
            </Stack>
            <Text as="span" size="micro" weight="heavy" color={on ? 'accent' : 'muted'} tabular>
              {plural(bundle.skills.length, 'skill', 'skills')}
            </Text>
            <CollapsibleTrigger asChild>
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={`${open ? 'Collapse' : 'Expand'} ${bundle.name} skills`}
              >
                <Icon name="chevron-down" rotate={open ? 180 : 0} />
              </Button>
            </CollapsibleTrigger>
          </Stack>
          <CollapsibleContent>
            {bundle.skills.map((s) => (
              <Stack key={keyOf(s)} gap="none">
                <Separator />
                <Stack padding="cozy" paddingInline="relaxed">
                  <SkillLine skill={s} alsoIn={on ? alsoIn(s) : []} />
                </Stack>
              </Stack>
            ))}
          </CollapsibleContent>
        </CardContent>
      </Collapsible>
    </Card>
  );
}

interface Props {
  bundles: SkillBundle[];
  assigned: string[];
  /** Without edit access, or with the agent managed in git: only the assigned bundles, no checkboxes. */
  readOnly: boolean;
  onChange: (next: string[]) => void;
}

export function AgentSkillsSection({ bundles, assigned, readOnly, onChange }: Props) {
  const sorted = useAssignedFirst(bundles, assigned);
  const shown = readOnly ? sorted.filter((b) => assigned.includes(b.slug)) : sorted;
  const shared = sharedWith(bundles, assigned);

  if (!shown.length) return <EmptyBundles anyBundles={readOnly || bundles.length > 0} />;

  return (
    <Stack gap="relaxed">
      <Stack direction="horizontal" align="center" gap="cozy">
        <Stack grow>
          <Summary bundles={bundles} assigned={assigned} />
        </Stack>
        {!readOnly && <BundlesLink label="Manage bundles" />}
      </Stack>
      <Stack gap="snug">
        {shown.map((b) => (
          <BundleCard
            key={b.slug}
            bundle={b}
            on={assigned.includes(b.slug)}
            readOnly={readOnly}
            alsoIn={(s) => shared(b, s)}
            onToggle={(on) => onChange(toggle(assigned, b.slug, on))}
          />
        ))}
      </Stack>
    </Stack>
  );
}
