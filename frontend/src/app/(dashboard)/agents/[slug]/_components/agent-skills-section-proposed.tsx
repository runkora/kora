'use client';

/** @tier 3 — agents/[slug]-scoped. Proposed: the Skills section of the Configure modal, where bundles are assigned. */

import { useState } from 'react';
import {
  Anchor,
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
import { BundleSkillRow } from '../../../skills/_components/bundle-skill-row-proposed';
import { distinctSkills, keyOf } from '../../../skills/_components/skill-bundles-proposed-fixtures';
import type { SkillBundle } from '../../../skills/_components/skill-bundles-proposed-fixtures';

function BundleCard({
  bundle,
  on,
  disabled,
  onToggle,
}: {
  bundle: SkillBundle;
  on: boolean;
  disabled: boolean;
  onToggle: (on: boolean) => void;
}) {
  const [open, setOpen] = useState(false);
  return (
    <Card selected={on} selectedVariant="outline">
      <Collapsible open={open} onOpenChange={setOpen}>
        <CardContent flush>
          <Stack direction="horizontal" align="center" gap="cozy" padding="cozy">
            {!disabled && (
              <Checkbox
                size="md"
                checked={on}
                onChange={onToggle}
                aria-label={`Assign ${bundle.name}`}
              />
            )}
            <Icon
              name="library"
              size="sm"
              color={on ? 'accent' : 'muted'}
              container
              containerVariant={on ? 'accent' : 'surface-subtle'}
              label=""
            />
            <Stack grow gap="tight" minWidth="none">
              <Text as="span" size="supporting" weight="heavy">
                {bundle.name}
              </Text>
              <Text as="span" size="micro" color="subtle" truncate>
                {bundle.description}
              </Text>
            </Stack>
            <Text as="span" size="micro" weight="heavy" color={on ? 'accent' : 'muted'}>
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
              <Stack key={keyOf(s)} gap="none" paddingInline="relaxed">
                <Separator />
                <BundleSkillRow item={s} />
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
  disabled: boolean;
  onChange: (next: string[]) => void;
}

export function AgentSkillsSection({ bundles, assigned, disabled, onChange }: Props) {
  const chosen = bundles.filter((b) => assigned.includes(b.slug));
  const total = chosen.reduce((n, b) => n + b.skills.length, 0);
  const distinct = distinctSkills(chosen).length;
  // Read only shows the assigned bundles; editing lists every bundle to choose from.
  const shown = disabled ? chosen : bundles;

  return (
    <Stack gap="cozy">
      <Stack direction="horizontal" align="center" justify="between">
        <Stack direction="horizontal" align="center" gap="comfortable" wrap>
          <Stack direction="horizontal" align="center" gap="tight">
            <Icon name="library" size="xs" color="accent" label="" />
            <Text as="span" size="supporting" weight="heavy" tabular>
              {plural(chosen.length, 'bundle', 'bundles')}
            </Text>
          </Stack>
          <Stack direction="horizontal" align="center" gap="tight">
            <Icon name="scroll-text" size="xs" color="subtle" label="" />
            <Text as="span" size="supporting" color="muted" tabular>
              {plural(distinct, 'skill', 'skills')}
            </Text>
          </Stack>
          {total > distinct && (
            <Text as="span" size="caption" color="subtle">
              {total - distinct} in more than one bundle, delivered once
            </Text>
          )}
        </Stack>
        <Anchor href="/skills?tab=bundles" size="inherit">
          Manage bundles
        </Anchor>
      </Stack>
      {shown.length === 0 ? (
        <Card>
          <CardContent padded>
            <Stack gap="tight" align="center" textAlign="center">
              <Text size="supporting" weight="heavy">
                {bundles.length ? 'No bundles assigned' : 'No bundles yet'}
              </Text>
              <Text size="caption" color="subtle">
                {bundles.length
                  ? 'The agent runs with its system instructions only.'
                  : 'Create a bundle on the Skills page, then assign it here.'}
              </Text>
            </Stack>
          </CardContent>
        </Card>
      ) : (
        <Stack gap="snug">
          {shown.map((b) => (
            <BundleCard
              key={b.slug}
              bundle={b}
              on={assigned.includes(b.slug)}
              disabled={disabled}
              onToggle={(on) =>
                onChange(on ? [...assigned, b.slug] : assigned.filter((s) => s !== b.slug))
              }
            />
          ))}
        </Stack>
      )}
      <Text size="micro" color="subtle">
        Runs start with every skill in the assigned bundles, at each Marketplace&apos;s current
        commit.
      </Text>
    </Stack>
  );
}
