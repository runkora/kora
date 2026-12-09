'use client';

/** @tier 3 — skills/bundles/[bundle]-scoped. One bundle as a two-column detail, its skills on the left and its
 * agents on the right. Edit opens the bundle wizard. */

import { useState } from 'react';
import Link from 'next/link';
import { useRouter } from 'next/navigation';
import {
  Alert,
  Anchor,
  Button,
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
import { ManagedInGitNotice, StatusBadge, type KoraStatus } from '@runkora/components';
import { relativeTime } from '@runkora/lib/relative-time';
import { APP_ROUTES } from '@runkora/lib/routing';
import type { BundleSkill, Marketplace, SkillBundle } from '@runkora/shared/api';
import { useHasScope } from '../../../../_components/permissions-provider';
import { SkillNameCell, bundleSkillDescription } from '../../../_components/bundle-skill-row';
import { BundleWizard } from '../../../_components/bundle-wizard';
import {
  BUNDLES_WRITE_SCOPE,
  SHOWN_BUNDLE_AGENTS,
  bundleSkillTitle,
  isDeclared,
  skillKey,
  type BundleAgent,
} from '../../../_types';
import { useBundle } from '../_hooks/use-bundle';

interface Props {
  initialBundle: SkillBundle;
  /** Null when the agents could not be read. */
  agents: BundleAgent[] | null;
  marketplaces: Marketplace[];
}

/** Agents named in a confirm before the rest are counted. */
const NAMED_AGENTS = 3;

/** "A stops getting", "A, B and 2 more stop getting". */
export function stopGetting(agents: BundleAgent[]): string {
  const names = agents.slice(0, NAMED_AGENTS).map((a) => a.name);
  const rest = agents.length - names.length;
  if (rest > 0) names.push(`${rest} more`);
  const list = new Intl.ListFormat('en-GB', { type: 'conjunction' }).format(names);
  return `${list} ${agents.length === 1 ? 'stops' : 'stop'} getting`;
}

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
      // The button keeps its width; only the icon shows, on row hover or focus, as on the runs list.
      cell: (s) => (
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={`Remove ${bundleSkillTitle(s)}`}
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
        {agent.lastRunAt !== undefined && (
          <Text as="span" size="caption" color="muted">
            {agent.lastRunAt ? `Last run ${relativeTime(agent.lastRunAt)}` : 'No runs yet'}
          </Text>
        )}
      </Stack>
      <Stack shrink={false} noWrap>
        <StatusBadge status={AGENT_STATUS[agent.state]} label={AGENT_STATUS_LABEL[agent.state]} />
      </Stack>
    </Stack>
  );
}

function AgentsCard({ agents }: { agents: BundleAgent[] | null }) {
  const [all, setAll] = useState(false);
  const shown = all ? agents : agents?.slice(0, SHOWN_BUNDLE_AGENTS);
  const hidden = (agents?.length ?? 0) - (shown?.length ?? 0);
  const note = (text: string) => (
    <CardContent padded>
      <Text size="supporting" color="muted">
        {text}
      </Text>
    </CardContent>
  );
  return (
    <Card column divide>
      <CardHeader compact title="Agents" />
      {agents === null
        ? note('The agents could not be loaded.')
        : agents.length === 0
          ? note('Not assigned to any agent.')
          : shown!.map((a) => <AgentRow key={a.slug} agent={a} />)}
      {hidden > 0 && (
        <Stack paddingInline="relaxed" paddingBlock="snug">
          <Stack direction="horizontal">
            <Button variant="ghost" size="xs" onClick={() => setAll(true)}>
              +{hidden} more
            </Button>
          </Stack>
        </Stack>
      )}
    </Card>
  );
}

export function BundleDetail({ initialBundle, agents, marketplaces }: Props) {
  const router = useRouter();
  const { bundle, replace, removeSkill, remove, pending, error, clearError } =
    useBundle(initialBundle);
  const editable = useHasScope(BUNDLES_WRITE_SCOPE) && !isDeclared(bundle);
  const [editing, setEditing] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [removing, setRemoving] = useState<BundleSkill | null>(null);
  // A removal changes no run while no agent has the bundle, so it needs no confirm.
  const askRemove = (s: BundleSkill) =>
    agents?.length === 0 ? void removeSkill(s) : setRemoving(s);
  const close = () => {
    setRemoving(null);
    setDeleting(false);
    clearError();
  };

  return (
    <Stack gap="relaxed">
      <Stack direction="horizontal" align="start" justify="between" gap="comfortable">
        <Stack gap="snug" minWidth="none" maxWidth="document">
          <Heading variant="title">{bundle.name}</Heading>
          {bundle.description && (
            <Text size="supporting" color="muted">
              {bundle.description}
            </Text>
          )}
        </Stack>
        {editable && (
          <Stack direction="horizontal" align="center" gap="snug" shrink={false}>
            <Button variant="outline" size="sm" onClick={() => setDeleting(true)}>
              Delete
            </Button>
            <Button size="sm" onClick={() => setEditing(true)}>
              <Icon name="edit" size="xs" />
              Edit
            </Button>
          </Stack>
        )}
      </Stack>
      {isDeclared(bundle) && <ManagedInGitNotice declared repository={bundle.repository} />}
      {error && !removing && !deleting && (
        <Alert variant="error">
          <Text size="caption" color="status-error">
            {error}
          </Text>
        </Alert>
      )}
      <Stack direction="horizontal" align="start" gap="relaxed">
        <Stack grow minWidth="none">
          <DataTable
            data={bundle.skills}
            columns={skillColumns(editable && !pending ? askRemove : undefined)}
            getRowKey={skillKey}
            onRowClick={(s) => router.push(APP_ROUTES.skills.skill(s.marketplace, s.path))}
            rowLabel={(s) => `Open ${bundleSkillTitle(s)}`}
            toolbarTitle={
              <Stack direction="horizontal" align="baseline" gap="snug">
                <Text size="supporting" weight="emphasis">
                  Skills
                </Text>
                <Text size="caption" color="subtle" tabular>
                  {bundle.skills.length}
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
          <AgentsCard agents={agents} />
        </Stack>
      </Stack>
      <ConfirmDialog
        open={!!removing}
        onClose={close}
        onConfirm={() => {
          if (removing) void removeSkill(removing).then((ok) => ok && setRemoving(null));
        }}
        confirming={pending}
        error={error}
        title={`Remove ${removing ? bundleSkillTitle(removing) : ''}?`}
        description={
          agents
            ? `${stopGetting(agents)} it in new runs.`
            : 'Its agents stop getting it in new runs.'
        }
        confirmLabel="Remove"
      />
      <ConfirmDialog
        open={deleting}
        onClose={close}
        onConfirm={() => void remove().then((ok) => ok && router.push(APP_ROUTES.skills.bundles))}
        confirming={pending}
        error={error}
        title={`Delete ${bundle.name}?`}
        description={
          agents === null
            ? 'Its agents stop getting its skills in new runs.'
            : agents.length
              ? `${stopGetting(agents)} its skills in new runs.`
              : 'It is not assigned to any agent.'
        }
        confirmLabel="Delete"
      />
      {editing && (
        <BundleWizard
          marketplaces={marketplaces}
          editing={bundle}
          onClose={() => setEditing(false)}
          onSaved={(saved) => {
            replace(saved);
            setEditing(false);
          }}
        />
      )}
    </Stack>
  );
}
