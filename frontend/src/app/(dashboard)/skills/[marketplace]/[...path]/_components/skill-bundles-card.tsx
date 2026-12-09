'use client';

/** @tier 3 — skills/[marketplace]/[...path]-scoped. The bundles that hold the skill, as the agent Recent Runs list:
 * a titled table without headers. */

import { useMemo, useState } from 'react';
import { useRouter } from 'next/navigation';
import { Button, DataTable, Icon, Stack, Text } from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
import { ManagedInGitBadge } from '@runkora/components';
import { APP_ROUTES } from '@runkora/lib/routing';
import { plural } from '@runkora/utils';
import { isDeclared, type BundleRow } from '../../../_types';

/** Bundles shown before "+N more". */
const SHOWN = 8;

const agentsLine = (count: number | null) =>
  count === null ? '' : count ? plural(count, 'agent', 'agents') : 'No agents';

interface Props {
  bundles: BundleRow[];
  /** The Add picker, left out for a caller who cannot change bundles. */
  addTo?: React.ReactNode;
  /** Why the bundles could not be loaded. */
  error?: string;
}

export function SkillBundlesCard({ bundles, addTo, error }: Props) {
  const router = useRouter();
  const [all, setAll] = useState(false);
  const columns = useMemo<DataTableColumn<BundleRow>[]>(
    () => [
      {
        id: 'bundle',
        header: 'Bundle',
        gridWidth: 'minmax(0, 1fr)',
        locked: true,
        // A run row's shape: title over a caption line, chips on the right.
        cell: (b) => (
          <Stack direction="horizontal" align="center" gap="cozy" grow minWidth="none">
            <Stack gap="tight" grow minWidth="none">
              <Text size="body" weight="emphasis" truncate title={b.name}>
                {b.name}
              </Text>
              <Text as="span" size="caption" color="muted" tabular truncate>
                {agentsLine(b.agentCount)}
              </Text>
            </Stack>
            {isDeclared(b) && <ManagedInGitBadge />}
            <Icon name="chevron-right" size="2xs" color="subtle" label="" />
          </Stack>
        ),
      },
    ],
    [],
  );
  const hidden = all ? 0 : Math.max(0, bundles.length - SHOWN);

  return (
    <Stack gap="snug">
      <DataTable
        data={hidden ? bundles.slice(0, SHOWN) : bundles}
        columns={columns}
        getRowKey={(b) => b.slug}
        noun="bundles"
        hideHeader
        columnToggle={false}
        emptyMessage={error ?? 'Not in a bundle.'}
        toolbarTitle={
          <Text size="supporting" weight="emphasis" tabular>
            Bundles ({bundles.length})
          </Text>
        }
        toolbarActions={addTo}
        onRowClick={(b) => router.push(APP_ROUTES.skills.bundle(b.slug))}
        rowLabel={(b) => `Open ${b.name}`}
      />
      {hidden > 0 && (
        <Stack direction="horizontal">
          <Button variant="ghost" size="xs" onClick={() => setAll(true)}>
            +{hidden} more
          </Button>
        </Stack>
      )}
    </Stack>
  );
}
