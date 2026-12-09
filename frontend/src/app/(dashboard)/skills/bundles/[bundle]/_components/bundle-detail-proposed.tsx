'use client';

/** @tier 3 — skills/bundles/[bundle]-scoped. Proposed: one bundle as a two-column detail, its skills on the left
 * and its agents on the right. Edit opens the bundle wizard. */

import { useState } from 'react';
import Link from 'next/link';
import { useRouter } from 'next/navigation';
import {
  Anchor,
  Button,
  Callout,
  Card,
  CardContent,
  CardHeader,
  ConfirmDialog,
  DataTable,
  Heading,
  Icon,
  Stack,
  Text,
} from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
import { StatusBadge, type KoraStatus } from '@runkora/components';
import { relativeTime } from '@runkora/lib/relative-time';
import { APP_ROUTES } from '@runkora/lib/routing';
import type { SkillSummary } from '@runkora/shared/api';
import { SkillNameCell } from '../../../_components/bundle-skill-row-proposed';
import { NewBundleWizard, editDraft } from '../../../_components/new-bundle-wizard-proposed';
import { keyOf, listNames } from '../../../_components/skill-bundles-proposed-fixtures';
import type {
  BundleAgent,
  BundleSkill,
  SkillBundle,
} from '../../../_components/skill-bundles-proposed-fixtures';

export interface BundleDetailProps {
  bundle: SkillBundle;
  catalog: SkillSummary[];
  /** Opens the Delete confirm, or the confirm for removing the first skill. */
  initialDialog?: 'delete' | 'remove';
  /** Opens the bundle wizard in edit mode at this step. */
  initialEditStep?: number;
}

const stopGetting = (agents: BundleAgent[]) =>
  `${listNames(agents.map((a) => a.name))} ${agents.length === 1 ? 'stops' : 'stop'} getting`;

function skillColumns(onRemove?: (s: BundleSkill) => void): DataTableColumn<BundleSkill>[] {
  const cols: DataTableColumn<BundleSkill>[] = [
    {
      id: 'skill',
      header: 'Skill',
      gridWidth: 'minmax(0, 1fr)',
      minWidth: '14rem',
      locked: true,
      cell: (s) => (
        <SkillNameCell
          title={s.skill.title}
          description={s.skill.description}
          marketplace={s.marketplace}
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
      // The button keeps its width; only the icon shows, on row hover or focus, as on the runs list.
      cell: (s) => (
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={`Remove ${s.skill.title}`}
          onClick={(event) => {
            event.stopPropagation();
            onRemove(s);
          }}
        >
          <Icon name="close" size="xs" color="muted" groupReveal />
        </Button>
      ),
    });
  }
  return cols;
}

/** The agent's state as the Agents page shows it on each agent card. */
const AGENT_STATUS: Record<BundleAgent['state'], KoraStatus> = {
  active: 'healthy',
  provisioning: 'degraded',
  deleting: 'error',
};
const AGENT_STATUS_LABEL: Partial<Record<BundleAgent['state'], string>> = {
  provisioning: 'Provisioning',
  deleting: 'Deleting',
};

/** One agent on the bundle: its name links to the agent, over when it last ran, with its state. */
function AgentRow({ agent }: { agent: BundleAgent }) {
  return (
    // Inline padding matches the card header's, so the names line up under its title.
    <Stack
      direction="horizontal"
      align="center"
      justify="between"
      gap="cozy"
      paddingInline="relaxed"
      paddingBlock="cozy"
    >
      <Stack gap="none" minWidth="none">
        <Text as="span" size="supporting" truncate>
          <Anchor asChild>
            <Link href={APP_ROUTES.agents.detail(agent.slug)}>{agent.name}</Link>
          </Anchor>
        </Text>
        <Text as="span" size="caption" color="muted">
          {agent.lastRunAt ? `Last run ${relativeTime(agent.lastRunAt)}` : 'No runs yet'}
        </Text>
      </Stack>
      <Stack shrink={false} noWrap>
        <StatusBadge status={AGENT_STATUS[agent.state]} label={AGENT_STATUS_LABEL[agent.state]} />
      </Stack>
    </Stack>
  );
}

export function BundleDetailProposed({
  bundle,
  catalog,
  initialDialog,
  initialEditStep,
}: BundleDetailProps) {
  const router = useRouter();
  const editable = !bundle.declared;
  const [skills, setSkills] = useState(bundle.skills);
  const [editStep, setEditStep] = useState(initialEditStep);
  const [deleting, setDeleting] = useState(initialDialog === 'delete');
  const [removing, setRemoving] = useState<BundleSkill | null>(
    initialDialog === 'remove' ? (bundle.skills[0] ?? null) : null,
  );
  const drop = (s: BundleSkill) => setSkills(skills.filter((x) => keyOf(x) !== keyOf(s)));
  // With no agent on the bundle a removal changes no run, so it needs no confirm.
  const askRemove = (s: BundleSkill) => (bundle.agents.length ? setRemoving(s) : drop(s));

  return (
    <Stack gap="relaxed">
      <Stack direction="horizontal" align="start" justify="between" gap="comfortable">
        <Stack gap="snug" minWidth="none" maxWidth="document">
          <Heading variant="title">{bundle.name}</Heading>
          <Text size="supporting" color="muted">
            {bundle.description}
          </Text>
        </Stack>
        {editable && (
          <Stack direction="horizontal" align="center" gap="snug" shrink={false}>
            <Button variant="outline" size="sm" onClick={() => setDeleting(true)}>
              Delete
            </Button>
            <Button size="sm" onClick={() => setEditStep(0)}>
              <Icon name="edit" size="xs" />
              Edit
            </Button>
          </Stack>
        )}
      </Stack>
      {bundle.repository && (
        <Callout aria-label="Managed in git">
          <Stack direction="horizontal" align="center" gap="snug">
            <Icon name="git-branch" size="xs" color="muted" label="" />
            <Text size="supporting" color="muted">
              Managed in{' '}
              <Anchor href={`https://github.com/${bundle.repository}`}>{bundle.repository}</Anchor>.
            </Text>
          </Stack>
        </Callout>
      )}
      <Stack direction="horizontal" align="start" gap="relaxed">
        <Stack grow minWidth="none">
          <DataTable
            data={skills}
            columns={skillColumns(editable ? askRemove : undefined)}
            getRowKey={keyOf}
            onRowClick={(s) => router.push(`/skills/${s.marketplace}/${s.path}`)}
            rowLabel={(s) => `Open ${s.skill.title}`}
            toolbarTitle={
              <Stack direction="horizontal" align="baseline" gap="snug">
                <Text size="supporting" weight="emphasis">
                  Skills
                </Text>
                <Text size="caption" color="subtle" tabular>
                  {skills.length}
                </Text>
              </Stack>
            }
            hideHeader
            columnToggle={false}
            noun="skills"
            emptyMessage="No skills."
          />
        </Stack>
        <Stack minWidth="detail-panel" maxWidth="detail-panel">
          <Card column divide>
            <CardHeader compact title="Agents" />
            {bundle.agents.length === 0 ? (
              <CardContent padded>
                <Text size="supporting" color="muted">
                  Not assigned to any agent.
                </Text>
              </CardContent>
            ) : (
              bundle.agents.map((a) => <AgentRow key={a.slug} agent={a} />)
            )}
          </Card>
        </Stack>
      </Stack>
      <ConfirmDialog
        open={!!removing}
        onClose={() => setRemoving(null)}
        onConfirm={() => {
          if (removing) drop(removing);
          setRemoving(null);
        }}
        title={`Remove ${removing?.skill.title ?? ''}?`}
        description={`${stopGetting(bundle.agents)} it in new runs.`}
        confirmLabel="Remove"
      />
      <ConfirmDialog
        open={deleting}
        onClose={() => setDeleting(false)}
        onConfirm={() => setDeleting(false)}
        title={`Delete ${bundle.name}?`}
        description={
          bundle.agents.length
            ? `${stopGetting(bundle.agents)} its skills in new runs.`
            : 'It is not assigned to any agent.'
        }
        confirmLabel="Delete"
      />
      {editStep !== undefined && (
        <NewBundleWizard
          catalog={catalog}
          draft={editDraft({ ...bundle, skills }, editStep)}
          editing={bundle}
          onClose={() => setEditStep(undefined)}
        />
      )}
    </Stack>
  );
}
