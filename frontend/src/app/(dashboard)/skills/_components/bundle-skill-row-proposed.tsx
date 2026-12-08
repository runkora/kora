'use client';

/** @tier 3 — skills-scoped. Proposed: one skill in a bundle, with the commit runs get. */

import { Anchor, Button, Icon, Stack, Text } from '@runkora/hades';
import type { BundleSkill } from './skill-bundles-proposed-fixtures';

export function BundleSkillRow({
  item,
  onRemove,
}: {
  item: BundleSkill;
  /** Absent when the bundle is read only. */
  onRemove?: () => void;
}) {
  const name = item.skill.title;
  return (
    <Stack direction="horizontal" align="center" gap="cozy" padding="cozy">
      <Icon
        name="scroll-text"
        size="sm"
        color="accent"
        container
        containerVariant="accent"
        label=""
      />
      <Stack grow gap="tight" minWidth="none">
        <Text as="span" size="supporting" weight="heavy" truncate>
          <Anchor href={`/skills/${item.marketplace}/${item.path}`}>{name}</Anchor>
        </Text>
        <Stack direction="horizontal" align="center" gap="cozy" minWidth="none">
          <Text as="span" size="micro" mono color="muted">
            {item.marketplace}
          </Text>
          <Text as="span" size="micro" mono color="subtle" truncate>
            {item.path}
          </Text>
        </Stack>
      </Stack>
      <Text as="span" size="micro" mono color="muted">
        {item.ref} @ {item.commit.slice(0, 7)}
      </Text>
      {onRemove && (
        <Button variant="ghost" size="icon-sm" onClick={onRemove} aria-label={`Remove ${name}`}>
          <Icon name="close" size="xs" color="muted" />
        </Button>
      )}
    </Stack>
  );
}
