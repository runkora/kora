'use client';

/** @tier 3 — skills-scoped. The Bundles tab: one row per bundle with its skills, agents and last change. */

import { useRouter } from 'next/navigation';
import { Button, DataTable, EmptyState, Icon, Stack, Text, TruncatingBadge } from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
import { ClampedList, ManagedInGitBadge } from '@runkora/components';
import { relativeTime } from '@runkora/lib/relative-time';
import { APP_ROUTES } from '@runkora/lib/routing';
import type { BundleSkill } from '@runkora/shared/api';
import { useBundlesContext } from '../_context/bundles-context';
import { bundleSkillTitle, isDeclared, skillKey, type BundleRow } from '../_types';
import { LoadErrorAlert } from './load-error-alert';

/** As many skills as fit on one line, whole, then "+N more", as the Connections table lists its agents. */
function SkillChipList({ skills }: { skills: BundleSkill[] }) {
  if (!skills.length) {
    return (
      <Text as="span" size="caption" color="subtle">
        No skills
      </Text>
    );
  }
  return (
    <ClampedList
      items={skills}
      getKey={skillKey}
      renderItem={(s) => (
        <TruncatingBadge label={bundleSkillTitle(s)} variant="outline" textColor="foreground" />
      )}
      noun="skills"
      maxRows={1}
    />
  );
}

function columns(open: (b: BundleRow) => void): DataTableColumn<BundleRow>[] {
  return [
    {
      id: 'name',
      header: 'Bundle',
      gridWidth: 'minmax(0, 1fr)',
      minWidth: '10rem',
      locked: true,
      sortable: true,
      sortAccessor: (b) => b.name,
      cell: (b) => (
        <Stack gap="tight" minWidth="none">
          <Text as="span" size="supporting" weight="emphasis" truncate>
            {b.name}
          </Text>
          {/* The badge leads the second line, so the name keeps the row's full width. */}
          {(isDeclared(b) || b.description) && (
            <Stack direction="horizontal" align="center" gap="snug" minWidth="none">
              {isDeclared(b) && <ManagedInGitBadge repository={b.repository} />}
              {b.description && (
                <Text as="span" size="caption" color="muted" truncate>
                  {b.description}
                </Text>
              )}
            </Stack>
          )}
        </Stack>
      ),
    },
    {
      id: 'skills',
      header: 'Skills',
      // The skills take the larger share so whole chips fit; the description truncates first.
      gridWidth: 'minmax(0, 1.6fr)',
      minWidth: '16rem',
      locked: true,
      cell: (b) => <SkillChipList skills={b.skills} />,
    },
    {
      id: 'agents',
      header: 'Agents',
      gridWidth: '6rem',
      align: 'right',
      sortable: true,
      // An unknown count, when the agents could not be read, sorts below every known one.
      sortAccessor: (b) => b.agentCount ?? -1,
      cell: (b) => (
        <Text as="span" size="supporting" tabular color={b.agentCount ? 'foreground' : 'subtle'}>
          {b.agentCount ?? 'Unknown'}
        </Text>
      ),
    },
    {
      id: 'updated',
      header: 'Updated',
      gridWidth: '7rem',
      align: 'right',
      cell: (b) => (
        <Text as="span" size="caption" color="muted" tabular>
          {relativeTime(b.updatedAt)}
        </Text>
      ),
    },
    {
      id: 'open',
      header: '',
      pinEnd: true,
      locked: true,
      gridWidth: '3rem',
      cell: (b) => (
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={`Open ${b.name}`}
          onClick={(event) => {
            event.stopPropagation();
            open(b);
          }}
        >
          <Icon name="chevron-right" size="2xs" />
        </Button>
      ),
    },
  ];
}

const matches = (b: BundleRow, query: string) => {
  const q = query.toLowerCase();
  return [b.name, b.description, ...b.skills.map(bundleSkillTitle)].some((v) =>
    v.toLowerCase().includes(q),
  );
};

/** `newBundle` is the New bundle button, left out for a caller who cannot create bundles. */
export function BundleTable({ newBundle }: { newBundle?: React.ReactNode }) {
  const { bundles, status, error, retry } = useBundlesContext();
  const router = useRouter();
  const open = (b: BundleRow) => router.push(APP_ROUTES.skills.bundle(b.slug));

  if (error) {
    return <LoadErrorAlert error={error} onRetry={retry} retrying={status === 'loading'} />;
  }
  if (!bundles.length) {
    return (
      <EmptyState
        icon="library"
        title="No bundles"
        description="Group skills into a bundle, then assign it to agents."
        action={newBundle}
      />
    );
  }
  return (
    <DataTable
      data={bundles}
      columns={columns(open)}
      getRowKey={(b) => b.slug}
      onRowClick={open}
      rowLabel={(b) => `Open ${b.name}`}
      searchFn={matches}
      searchPlaceholder="Search bundles"
      filteredEmptyMessage="No bundles match."
      noun="bundles"
      columnToggle={false}
      defaultSortId="name"
    />
  );
}
