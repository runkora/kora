'use client';

/** @tier 3 — skills-scoped. The Marketplace pill, and the skills of a bundle as dense lines. */

import { Badge, Button, Icon, Separator, Stack, Text } from '@runkora/hades';
import type { BundleSkill } from '@runkora/shared/api';
import { bundleSkillTitle, skillKey } from '../_types';

/** The Marketplace a skill comes from, by its repository, as the pill the catalog uses for tags. */
export function MarketplaceBadge({ repository }: { repository: string }) {
  return (
    <Badge variant="secondary" size="sm">
      {repository}
    </Badge>
  );
}

/** A skill's title with its Marketplace pill beside it, over its one-line description. */
export function SkillNameCell({
  title,
  description,
  repository,
}: {
  title: string;
  description: string;
  repository: string;
}) {
  return (
    <Stack gap="tight" minWidth="none">
      <Stack direction="horizontal" align="baseline" gap="snug" minWidth="none">
        <Text as="span" size="supporting" weight="emphasis" truncate>
          {title}
        </Text>
        <Stack shrink={false} noWrap>
          <MarketplaceBadge repository={repository} />
        </Stack>
      </Stack>
      <Text as="span" size="caption" color="muted" truncate>
        {description}
      </Text>
    </Stack>
  );
}

/** A bundle skill's description, or why it shows none. */
export const bundleSkillDescription = (s: BundleSkill) =>
  s.skill ? s.skill.description : 'Its Marketplace cannot be read right now.';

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
    <Stack key={skillKey(s)} gap="none">
      {i > 0 && <Separator />}
      <Stack
        direction="horizontal"
        align="center"
        gap="cozy"
        paddingInline={inset}
        paddingBlock="cozy"
      >
        <Stack grow minWidth="none">
          <SkillNameCell
            title={bundleSkillTitle(s)}
            description={bundleSkillDescription(s)}
            repository={s.repository}
          />
        </Stack>
        {onRemove && (
          <Button
            variant="ghost"
            size="icon-sm"
            onClick={() => onRemove(s)}
            aria-label={`Remove ${bundleSkillTitle(s)}`}
          >
            <Icon name="close" size="xs" color="muted" />
          </Button>
        )}
      </Stack>
    </Stack>
  ));
}
