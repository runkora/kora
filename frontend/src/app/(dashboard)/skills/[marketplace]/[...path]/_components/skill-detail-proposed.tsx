'use client';

/** @tier 3 — skills/[marketplace]/[...path]-scoped. Proposed: the skill page with the bundles that hold it. */

import {
  Anchor,
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  Grid,
  Icon,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Show,
  Stack,
  Text,
} from '@runkora/hades';
import type { IconName } from '@runkora/hades';
import type { Marketplace, Skill } from '@runkora/shared/api';
import { plural } from '@runkora/utils';
import type { SkillBundle } from '../../../_components/skill-bundles-proposed-fixtures';
import { SKILL_MD, useSkillFiles } from '../../../_hooks/use-skill-files';
import { OpenFile } from './skill-detail';
import { SkillFilesCard } from './skill-files-card';
import { SkillHeader, SourceCard } from './skill-header';

function Count({ icon, text }: { icon: IconName; text: string }) {
  return (
    <Stack direction="horizontal" align="center" gap="tight">
      <Icon name={icon} size="xs" color="subtle" label="" />
      <Text as="span" size="supporting" color="muted" tabular>
        {text}
      </Text>
    </Stack>
  );
}

function GitBadge() {
  return (
    <Badge variant="dim" size="sm">
      git
    </Badge>
  );
}

/** Bundles the skill is not in; a bundle declared in git changes only there. */
function AddToBundle({ candidates }: { candidates: SkillBundle[] }) {
  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button variant="outline" size="xs" disabled={candidates.length === 0}>
          <Icon name="plus" size="xs" />
          Add to bundle
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end">
        <Stack gap="tight" padding="snug">
          {candidates.map((b) => (
            <Button key={b.slug} variant="ghost" size="sm" fullWidth disabled={b.declared}>
              <Stack direction="horizontal" align="center" gap="snug" grow>
                <Icon name="library" size="xs" color="muted" label="" />
                <Text as="span" size="supporting">
                  {b.name}
                </Text>
                <Stack grow />
                {b.declared && <GitBadge />}
              </Stack>
            </Button>
          ))}
          <Button variant="ghost" size="sm" fullWidth>
            <Stack direction="horizontal" align="center" gap="snug" grow>
              <Icon name="plus" size="xs" color="muted" label="" />
              <Text as="span" size="supporting">
                New bundle with this skill
              </Text>
            </Stack>
          </Button>
        </Stack>
      </PopoverContent>
    </Popover>
  );
}

export function InBundlesCard({
  bundles,
  candidates,
}: {
  bundles: SkillBundle[];
  candidates: SkillBundle[];
}) {
  const agents = new Set(bundles.flatMap((b) => b.agents.map((a) => a.slug))).size;
  return (
    <Card>
      <CardHeader
        compact
        title="Bundles"
        description={
          bundles.length ? (
            <Stack direction="horizontal" align="center" gap="cozy">
              <Count icon="library" text={plural(bundles.length, 'bundle', 'bundles')} />
              <Count icon="bot" text={plural(agents, 'agent', 'agents')} />
            </Stack>
          ) : (
            'In no bundle'
          )
        }
        divider
        action={<AddToBundle candidates={candidates} />}
      />
      <CardContent padded>
        {bundles.length === 0 ? (
          <Text size="caption" color="subtle">
            Add the skill to a bundle to give it to agents.
          </Text>
        ) : (
          <Stack gap="cozy">
            {bundles.map((b) => (
              <Stack key={b.slug} direction="horizontal" align="center" gap="snug">
                <Icon name="library" size="xs" color="subtle" label="" />
                <Text as="span" size="supporting" truncate>
                  <Anchor href={`/skills/bundles/${b.slug}`}>{b.name}</Anchor>
                </Text>
                {b.declared && <GitBadge />}
                <Stack grow />
                <Text as="span" size="caption" color="subtle" tabular>
                  {b.agents.length ? plural(b.agents.length, 'agent', 'agents') : 'No agents'}
                </Text>
              </Stack>
            ))}
          </Stack>
        )}
      </CardContent>
    </Card>
  );
}

interface Props {
  skill: Skill;
  marketplace?: Marketplace;
  bundles: SkillBundle[];
  candidates: SkillBundle[];
}

export function SkillDetailProposed({ skill, marketplace, bundles, candidates }: Props) {
  const { files, selected, content, failure, open } = useSkillFiles(skill);
  const filesCard = <SkillFilesCard files={files} selectedPath={selected.path} onSelect={open} />;
  const sourceCard = <SourceCard skill={skill} marketplace={marketplace} />;
  const bundlesCard = <InBundlesCard bundles={bundles} candidates={candidates} />;

  return (
    <Stack gap="relaxed">
      <SkillHeader skill={skill} />
      <Show below="xl">
        <Grid cols={{ base: 1, md: 2 }} gap="comfortable">
          {bundlesCard}
          {filesCard}
          {sourceCard}
        </Grid>
      </Show>
      <Stack direction="horizontal" align="start" gap="relaxed">
        <Stack grow minWidth="none">
          <OpenFile
            path={selected.path}
            size={selected.size}
            content={content}
            failure={failure}
            onRetry={() => open(selected.path)}
            onBack={() => open(SKILL_MD)}
          />
        </Stack>
        <Show above="xl">
          <Stack gap="comfortable" minWidth="detail-panel" maxWidth="detail-panel">
            {bundlesCard}
            {filesCard}
            {sourceCard}
          </Stack>
        </Show>
      </Stack>
    </Stack>
  );
}
