'use client';

/** @tier 3 — skills/[marketplace]/[...path]-scoped. Where the skill comes from, and its frontmatter's tags and tools. */

import { useSyncExternalStore } from 'react';
import { Anchor, Badge, Card, CardContent, CardHeader, Stack, Text } from '@runkora/hades';
import { relativeTime } from '@runkora/lib/relative-time';
import type { Marketplace, Skill } from '@runkora/shared/api';
import { SHORT_COMMIT, folderUrl, refLabel, repoUrl } from './skill-header';

const noSubscription = () => () => {};

export function SkillDetailsCard({
  skill,
  marketplace,
}: {
  skill: Skill;
  marketplace?: Marketplace;
}) {
  // Synced is relative to now; it renders after hydration to match the server's HTML.
  const hydrated = useSyncExternalStore(
    noSubscription,
    () => true,
    () => false,
  );
  const link = (href: string, text: string) => (
    <Anchor href={href} target="_blank" rel="noopener noreferrer">
      {text}
    </Anchor>
  );
  // Tags and Tools hold chips, which wrap inside the value cell instead of truncating.
  const rows: { label: string; value?: React.ReactNode; chips?: React.ReactNode[] }[] = [
    { label: 'Repository', value: link(repoUrl(skill), skill.repository) },
    { label: 'Ref', value: refLabel(skill.ref) },
    { label: 'Commit', value: skill.commit.slice(0, SHORT_COMMIT) },
    { label: 'Folder', value: link(folderUrl(skill), skill.path) },
    ...(skill.tags.length
      ? [
          {
            label: 'Tags',
            chips: skill.tags.map((tag) => (
              <Badge key={tag} variant="secondary" size="sm">
                {tag}
              </Badge>
            )),
          },
        ]
      : []),
    ...(skill.tools.length
      ? [
          {
            label: 'Tools',
            chips: skill.tools.map((tool) => (
              <Badge key={tool} variant="elevated" size="sm" mono>
                {tool}
              </Badge>
            )),
          },
        ]
      : []),
    ...(marketplace?.syncedAt
      ? [{ label: 'Synced', value: hydrated ? relativeTime(marketplace.syncedAt) : '' }]
      : []),
  ];

  return (
    <Card>
      <CardHeader compact title="Details" divider />
      <CardContent padded>
        <Stack gap="cozy">
          {rows.map((row) => (
            <Stack
              key={row.label}
              direction="horizontal"
              align="center"
              justify="between"
              gap="comfortable"
            >
              <Stack shrink noWrap>
                <Text as="span" size="caption" color="subtle">
                  {row.label}
                </Text>
              </Stack>
              {row.chips ? (
                <Stack direction="horizontal" justify="end" wrap gap="tight" minWidth="none">
                  {row.chips}
                </Stack>
              ) : (
                <Stack minWidth="none">
                  <Text
                    as="span"
                    mono
                    size="caption"
                    weight="emphasis"
                    color="muted"
                    truncate="start"
                    align="end"
                  >
                    {row.value}
                  </Text>
                </Stack>
              )}
            </Stack>
          ))}
        </Stack>
      </CardContent>
    </Card>
  );
}
