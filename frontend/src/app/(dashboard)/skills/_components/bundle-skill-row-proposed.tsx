'use client';

/** @tier 3 — skills-scoped. Proposed: the Marketplace pill, and skills in a bundle as dense lines. */

import Link from 'next/link';
import { Badge, Button, Icon, Separator, Stack, Text } from '@runkora/hades';
import { keyOf, marketplaceName } from './skill-bundles-proposed-fixtures';
import type { BundleSkill } from './skill-bundles-proposed-fixtures';

/** The Marketplace a skill comes from, as the same pill the catalog uses for a skill's tags. */
export function MarketplaceBadge({ marketplace }: { marketplace: string }) {
  return (
    <Badge variant="secondary" size="sm">
      {marketplaceName(marketplace)}
    </Badge>
  );
}

/** A skill's name with its Marketplace pill beside it, over its one-line description. */
export function SkillNameCell({
  title,
  description,
  marketplace,
  href,
}: {
  title: string;
  description: string;
  marketplace: string;
  /** Makes the name a link to the skill. */
  href?: string;
}) {
  return (
    <Stack gap="tight" minWidth="none">
      <Stack direction="horizontal" align="baseline" gap="snug" minWidth="none">
        {href ? (
          <Text asChild size="supporting" weight="emphasis" truncate>
            <Link href={href}>{title}</Link>
          </Text>
        ) : (
          <Text as="span" size="supporting" weight="emphasis" truncate>
            {title}
          </Text>
        )}
        <Stack shrink={false} noWrap>
          <MarketplaceBadge marketplace={marketplace} />
        </Stack>
      </Stack>
      <Text as="span" size="caption" color="muted" truncate>
        {description}
      </Text>
    </Stack>
  );
}

function BundleSkillLine({
  item,
  inset,
  onRemove,
}: {
  item: BundleSkill;
  inset: LineInset;
  onRemove?: () => void;
}) {
  return (
    <Stack
      direction="horizontal"
      align="center"
      gap="cozy"
      paddingInline={inset}
      paddingBlock="cozy"
    >
      <Stack grow minWidth="none">
        <SkillNameCell
          title={item.skill.title}
          description={item.skill.description}
          marketplace={item.marketplace}
          href={`/skills/${item.marketplace}/${item.path}`}
        />
      </Stack>
      {onRemove ? (
        <Button
          variant="ghost"
          size="icon-sm"
          onClick={onRemove}
          aria-label={`Remove ${item.skill.title}`}
        >
          <Icon name="close" size="xs" color="muted" />
        </Button>
      ) : null}
    </Stack>
  );
}

/** The lines' inline padding, matching the rows beside them: the picker table's, or a review card's. */
type LineInset = 'comfortable' | 'cozy';

/** Skills as dense lines with full-width rules between them, for the wizard's chosen list and review. */
export function BundleSkillLines({
  skills,
  inset = 'comfortable',
  onRemove,
}: {
  skills: BundleSkill[];
  inset?: LineInset;
  onRemove?: (skill: BundleSkill) => void;
}) {
  return skills.map((s, i) => (
    <Stack key={keyOf(s)} gap="none">
      {i > 0 && <Separator />}
      <BundleSkillLine item={s} inset={inset} onRemove={onRemove && (() => onRemove(s))} />
    </Stack>
  ));
}
