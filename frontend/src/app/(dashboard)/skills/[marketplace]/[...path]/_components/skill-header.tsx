'use client';

/** @tier 3 — skills/[marketplace]/[...path]-scoped. The skill page header, laid out as the agent detail header:
 * icon tile, title and origin, the identifier line, the description, then the actions. */

import {
  Button,
  Heading,
  Icon,
  Stack,
  Text,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@runkora/hades';
import type { Skill } from '@runkora/shared/api';
import { usePreferences } from '../../../../_preferences/preferences-context';
import { FavouriteButton, OriginBadge } from '../../../_components/skill-chips';
import { skillKey, toggleFavouriteKey } from '../../../_types';

export const SHORT_COMMIT = 7;

/** The ref as the resource names it; an empty ref follows the repository's default branch. */
export const refLabel = (ref: string) => ref || 'default branch';

const encode = (value: string) => value.split('/').map(encodeURIComponent).join('/');

export const repoUrl = (skill: Skill) => `https://github.com/${encode(skill.repository)}`;

/** The skill folder on its host at the served commit, the same files this page shows. */
export function folderUrl(skill: Skill): string {
  const at = skill.commit || skill.ref || 'HEAD';
  return `${repoUrl(skill)}/tree/${encode(at)}/${encode(skill.path)}`;
}

/** The skill's name, Marketplace repository and version, separated by gaps. */
function IdentifierLine({ skill }: { skill: Skill }) {
  return (
    <Stack direction="horizontal" align="center" gap="relaxed" wrap>
      <Text as="span" mono size="supporting" color="subtle">
        {skill.name}
      </Text>
      <Stack direction="horizontal" align="center" gap="tight">
        <Icon name="github" size="xs" color="subtle" label="" />
        <Text as="span" mono size="supporting" color="subtle">
          {skill.repository}
        </Text>
      </Stack>
      {skill.version && (
        <Text as="span" mono size="supporting" color="subtle">
          v{skill.version}
        </Text>
      )}
    </Stack>
  );
}

/** `addToBundle` is the Add to bundle picker, left out for a caller who cannot change bundles. */
export function SkillHeader({
  skill,
  addToBundle,
}: {
  skill: Skill;
  addToBundle?: React.ReactNode;
}) {
  const { preferences, updatePreferences } = usePreferences();
  const key = skillKey(skill);
  const favourite = preferences.skills.favouriteSkills.includes(key);

  return (
    <Stack direction="horizontal" align="start" justify="between" wrap gap="comfortable">
      <Stack direction="horizontal" align="start" gap="cozy" minWidth="none">
        <Icon name="file" size="lg" color="accent" container containerVariant="accent" label="" />
        <Stack gap="tight" minWidth="none">
          <Stack direction="horizontal" align="center" gap="snug" wrap>
            <Heading variant="title">{skill.title}</Heading>
            <OriginBadge origin={skill.origin} />
          </Stack>
          <IdentifierLine skill={skill} />
          <Stack maxWidth="document" minWidth="none">
            {skill.description ? (
              <Tooltip>
                <TooltipTrigger asChild>
                  <Text size="supporting" color="muted" truncate>
                    {skill.description}
                  </Text>
                </TooltipTrigger>
                <TooltipContent>{skill.description}</TooltipContent>
              </Tooltip>
            ) : (
              <Text size="supporting" color="subtle">
                No description in SKILL.md.
              </Text>
            )}
          </Stack>
        </Stack>
      </Stack>
      <Stack direction="horizontal" align="center" gap="snug">
        <FavouriteButton
          favourite={favourite}
          onToggle={() => updatePreferences((prev) => toggleFavouriteKey(prev, key))}
        />
        <Button asChild variant="outline" size="sm">
          <a href={folderUrl(skill)} target="_blank" rel="noopener noreferrer">
            <Icon name="external-link" size="xs" />
            View source
          </a>
        </Button>
        {addToBundle}
      </Stack>
    </Stack>
  );
}
