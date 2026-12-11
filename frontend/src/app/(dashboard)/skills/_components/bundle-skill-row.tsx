'use client';

/** @tier 3 — skills-scoped. The Marketplace pill, and a bundle's skills as table columns or dense lines. */

import {
  Badge,
  Button,
  Icon,
  Separator,
  Stack,
  Text,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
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

/** A bundle's skills as table columns. With `onRemove`, each row's Remove shows on hover or focus, as on the runs list.
 * With `removeBlocked`, Remove is disabled and its tooltip gives the reason. */
export function bundleSkillColumns(
  onRemove?: (s: BundleSkill) => void,
  removeBlocked?: string,
): DataTableColumn<BundleSkill>[] {
  const cols: DataTableColumn<BundleSkill>[] = [
    {
      id: 'skill',
      header: 'Skill',
      gridWidth: 'minmax(0, 1fr)',
      minWidth: '14rem',
      locked: true,
      cell: (s) => (
        <SkillNameCell
          title={bundleSkillTitle(s)}
          description={bundleSkillDescription(s)}
          repository={s.repository}
        />
      ),
    },
  ];
  if (onRemove) {
    cols.push({
      id: 'remove',
      header: '',
      gridWidth: '3rem',
      align: 'right',
      locked: true,
      pinEnd: true,
      cell: (s) => {
        const button = (
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={`Remove ${bundleSkillTitle(s)}`}
            disabled={!!removeBlocked}
            onClick={(event) => {
              event.stopPropagation();
              onRemove(s);
            }}
          >
            <Icon name="close" size="xs" color="muted" groupReveal />
          </Button>
        );
        if (!removeBlocked) return button;
        // A disabled button takes no pointer events, so the span carries the hover.
        return (
          <Tooltip>
            <TooltipTrigger asChild>
              <Text as="span" onClick={(event) => event.stopPropagation()}>
                {button}
              </Text>
            </TooltipTrigger>
            <TooltipContent>{removeBlocked}</TooltipContent>
          </Tooltip>
        );
      },
    });
  }
  return cols;
}

/** "Skills 4", the bundle skill table's title. */
export function SkillCountTitle({ count }: { count: number }) {
  return (
    <Stack direction="horizontal" align="baseline" gap="snug">
      <Text size="supporting" weight="emphasis">
        Skills
      </Text>
      <Text size="caption" color="subtle" tabular>
        {count}
      </Text>
    </Stack>
  );
}

/** Skills as dense lines with full-width rules between them, for the wizard's review card. */
export function BundleSkillLines({ skills }: { skills: BundleSkill[] }) {
  return skills.map((s, i) => (
    <Stack key={skillKey(s)} gap="none">
      {i > 0 && <Separator />}
      <Stack paddingInline="cozy" paddingBlock="cozy" minWidth="none">
        <SkillNameCell
          title={bundleSkillTitle(s)}
          description={bundleSkillDescription(s)}
          repository={s.repository}
        />
      </Stack>
    </Stack>
  ));
}
