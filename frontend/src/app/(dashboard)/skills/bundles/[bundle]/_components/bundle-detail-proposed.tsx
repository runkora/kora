'use client';

/** @tier 3 — skills/bundles/[bundle]-scoped. Proposed: one bundle, its skills, and the agents it is assigned to. */

import { useState } from 'react';
import {
  Anchor,
  Button,
  Callout,
  Card,
  CardContent,
  CardHeader,
  Heading,
  Icon,
  Separator,
  Stack,
  Text,
} from '@runkora/hades';
import type { SkillSummary } from '@runkora/shared/api';
import { plural } from '@runkora/utils';
import { BundleSkillRow } from '../../../_components/bundle-skill-row-proposed';
import { bundleSkills, keyOf } from '../../../_components/skill-bundles-proposed-fixtures';
import type {
  BundleAgent,
  SkillBundle,
} from '../../../_components/skill-bundles-proposed-fixtures';
import { SkillPicker } from '../../../_components/skill-picker-proposed';

function Header({ bundle }: { bundle: SkillBundle }) {
  return (
    <Stack direction="horizontal" align="start" justify="between" gap="comfortable">
      <Stack direction="horizontal" align="start" gap="comfortable" grow minWidth="none">
        <Stack shrink>
          <Icon name="library" size="lg" color="accent" container containerVariant="accent" />
        </Stack>
        <Stack gap="snug" grow minWidth="none">
          <Heading variant="title">{bundle.name}</Heading>
          <Text as="span" mono size="supporting" color="subtle">
            {bundle.slug}
          </Text>
          <Stack maxWidth="document">
            <Text size="supporting" color="muted">
              {bundle.description}
            </Text>
          </Stack>
        </Stack>
      </Stack>
      {!bundle.declared && (
        <Button variant="outline" size="sm">
          <Icon name="trash" size="xs" />
          Delete
        </Button>
      )}
    </Stack>
  );
}

/** The agents the bundle is assigned to. Assignment happens on the agent. */
function AgentsCard({ agents }: { agents: BundleAgent[] }) {
  return (
    <Card>
      <CardHeader
        compact
        title="Agents"
        description={plural(agents.length, 'agent', 'agents')}
        divider
      />
      <CardContent padded>
        {agents.length === 0 ? (
          <Text size="caption" color="subtle">
            No agent has this bundle. Assign it from an agent&apos;s Configure.
          </Text>
        ) : (
          <Stack gap="cozy">
            {agents.map((a) => (
              <Stack key={a.slug} direction="horizontal" align="center" gap="snug">
                <Icon name="bot" size="xs" color="subtle" label="" />
                <Text as="span" size="supporting" truncate>
                  <Anchor href={`/agents/${a.slug}`}>{a.name}</Anchor>
                </Text>
              </Stack>
            ))}
          </Stack>
        )}
      </CardContent>
    </Card>
  );
}

function SourceCard({ bundle }: { bundle: SkillBundle }) {
  const marketplaces = new Set(bundle.skills.map((s) => s.marketplace));
  const rows = [
    { label: 'Managed', value: bundle.declared ? 'In git' : 'In the dashboard' },
    ...(bundle.repository ? [{ label: 'Repository', value: bundle.repository }] : []),
    { label: 'Marketplaces', value: String(marketplaces.size) },
    { label: 'Updated', value: '3d ago' },
  ];
  return (
    <Card>
      <CardHeader compact title="Source" divider />
      <CardContent padded>
        <Stack gap="cozy">
          {rows.map((r) => (
            <Stack key={r.label} direction="horizontal" justify="between" gap="comfortable">
              <Text as="span" size="caption" color="subtle">
                {r.label}
              </Text>
              <Text as="span" size="caption" mono weight="emphasis" color="muted" align="end">
                {r.value}
              </Text>
            </Stack>
          ))}
        </Stack>
      </CardContent>
    </Card>
  );
}

interface Props {
  bundle: SkillBundle;
  catalog: SkillSummary[];
  initialQuery?: string;
}

export function BundleDetailProposed({ bundle, catalog, initialQuery }: Props) {
  const [skills, setSkills] = useState(bundle.skills);
  const editable = !bundle.declared;
  const dirty = skills !== bundle.skills;
  return (
    <Stack gap="relaxed">
      <Header bundle={bundle} />
      {bundle.declared && (
        <Callout aria-label="Managed in git">
          <Stack direction="horizontal" align="center" gap="cozy">
            <Icon
              name="git-branch"
              size="md"
              container
              containerVariant="surface-subtle"
              label=""
            />
            <Text size="supporting" color="muted">
              Declared as a SkillBundle in{' '}
              <Anchor href={`https://github.com/${bundle.repository}`}>{bundle.repository}</Anchor>.
              Change its skills there.
            </Text>
          </Stack>
        </Callout>
      )}
      <Stack direction="horizontal" align="start" gap="relaxed">
        <Stack grow minWidth="none" gap="relaxed">
          <Card>
            <CardHeader
              compact
              leadingIcon="scroll-text"
              title="Skills"
              description={`${plural(skills.length, 'skill', 'skills')}. Runs get each at its Marketplace's current commit.`}
              divider
              action={
                dirty ? (
                  <Stack direction="horizontal" gap="snug">
                    <Button variant="secondary" size="xs" onClick={() => setSkills(bundle.skills)}>
                      Discard
                    </Button>
                    <Button size="xs">Save</Button>
                  </Stack>
                ) : undefined
              }
            />
            <CardContent flush>
              {skills.map((s, i) => (
                <Stack key={keyOf(s)} gap="none">
                  {i > 0 && <Separator />}
                  <BundleSkillRow
                    item={s}
                    onRemove={
                      editable
                        ? () => setSkills(skills.filter((x) => keyOf(x) !== keyOf(s)))
                        : undefined
                    }
                  />
                </Stack>
              ))}
            </CardContent>
          </Card>
          {editable && (
            <Stack gap="cozy">
              <Text as="span" size="caption" weight="heavy" color="muted">
                Add skills
              </Text>
              <SkillPicker
                catalog={catalog}
                taken={skills.map(keyOf)}
                initialQuery={initialQuery}
                onAdd={(s) => setSkills([...skills, ...bundleSkills([s.name])])}
              />
            </Stack>
          )}
          {dirty && bundle.agents.length > 0 && (
            <Text size="caption" color="subtle">
              Saving changes the skills of {plural(bundle.agents.length, 'agent', 'agents')}. Runs
              already started keep theirs.
            </Text>
          )}
        </Stack>
        <Stack gap="comfortable" minWidth="detail-panel" maxWidth="detail-panel">
          <AgentsCard agents={bundle.agents} />
          <SourceCard bundle={bundle} />
        </Stack>
      </Stack>
    </Stack>
  );
}
