'use client';

/** @tier 3 — integrations-scoped. The tenant's integrations: a fault if one has it, and what uses each. Read-only. */

import { useMemo } from 'react';
import { useRouter } from 'next/navigation';
import { Alert, DataTable, EmptyState, Heading, Skeleton, Stack, Text } from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
import { ACCOUNT_KIND, PROVIDER_LABEL, ProviderLogo } from '@runkora/components';
import { loadErrorMessage } from '@runkora/lib/load-error';
import { APP_ROUTES } from '@runkora/lib/routing';
import type { Integration, IntegrationLinkCounts } from '@runkora/shared/api';
import { useLoad } from '../_hooks/use-load';
import { fetchIntegrations } from '../_services/integrations-api';
import { faultVariant } from '../_types';

function integrationMatchesSearch(row: Integration, q: string): boolean {
  return `${row.name} ${PROVIDER_LABEL[row.provider]} ${row.display_name}`
    .toLowerCase()
    .includes(q.toLowerCase());
}

/** A count in a column: a quiet dash at zero. */
function Count({ value }: { value: number }) {
  return (
    <Text size="supporting" tabular color={value === 0 ? 'subtle' : 'foreground'}>
      {value === 0 ? '–' : value.toLocaleString()}
    </Text>
  );
}

const COLUMNS: DataTableColumn<Integration>[] = [
  {
    id: 'integration',
    header: 'Integration',
    locked: true,
    gridWidth: 'minmax(0, 1fr)',
    minWidth: '16rem',
    sortable: true,
    sortAccessor: (row) => row.display_name,
    cell: (row) => {
      const { fault } = row;
      return (
        <Stack direction="horizontal" align="center" gap="cozy" grow minWidth="none">
          <ProviderLogo provider={row.provider} />
          <Stack gap="tight" grow minWidth="none">
            <Text size="body" weight="emphasis" truncate title={row.display_name}>
              {row.display_name}
            </Text>
            {/* A fault takes the place of the kind line: it is the one thing to read on that row. */}
            {fault !== undefined ? (
              <Text
                size="caption"
                color={faultVariant(fault) === 'error' ? 'status-error' : 'status-degraded'}
                truncate
                title={fault.message}
              >
                {fault.reason}
              </Text>
            ) : (
              <Text size="caption" color="muted" truncate>
                {ACCOUNT_KIND[row.provider]}
              </Text>
            )}
          </Stack>
        </Stack>
      );
    },
  },
  {
    id: 'triggers',
    header: 'Triggers',
    locked: true,
    align: 'right',
    gridWidth: '7rem',
    minWidth: '5rem',
    cell: (row) => <Count value={row.triggers} />,
  },
  {
    id: 'agents',
    header: 'Agents',
    locked: true,
    align: 'right',
    gridWidth: '7rem',
    minWidth: '5rem',
    cell: (row) => <Count value={row.agents} />,
  },
];

function peopleColumn(counts: IntegrationLinkCounts): DataTableColumn<Integration> {
  return {
    id: 'people',
    header: 'People linked',
    locked: true,
    align: 'right',
    gridWidth: '9rem',
    minWidth: '7rem',
    cell: (row) => {
      // An integration with account linking off has no people to count.
      if (!row.account_linking.enabled) return <Count value={0} />;
      const linked = counts.linked[row.name] ?? 0;
      return (
        <Text size="supporting" tabular color={linked === 0 ? 'subtle' : 'foreground'}>
          {linked} of {counts.members}
        </Text>
      );
    },
  };
}

export function IntegrationsPage() {
  const router = useRouter();
  const load = useLoad('', fetchIntegrations);
  const linkCounts = load.status === 'ready' ? load.data.linkCounts : null;
  // The people column needs the tenant's people, which not every reader of this page can see.
  const columns = useMemo(
    () => (linkCounts === null ? COLUMNS : [...COLUMNS, peopleColumn(linkCounts)]),
    [linkCounts],
  );

  return (
    <Stack gap="comfortable">
      <Heading variant="title">Integrations</Heading>

      {load.status === 'loading' ? (
        <Skeleton shape="block" width="full" size="xl" />
      ) : load.status === 'error' ? (
        <Alert variant="error">{loadErrorMessage(load.error.status, 'integrations')}</Alert>
      ) : load.data.integrations.length === 0 ? (
        <EmptyState
          icon="network"
          title="No integrations"
          description="Integrations are declared as Integration resources in the configuration repository."
        />
      ) : (
        <DataTable
          data={load.data.integrations}
          columns={columns}
          getRowKey={(row) => row.name}
          noun="integrations"
          toolbarTitle={
            <Text size="supporting" weight="emphasis">
              {load.data.integrations.length === 1
                ? '1 integration'
                : `${load.data.integrations.length} integrations`}
            </Text>
          }
          searchPlaceholder="Search integrations…"
          searchFn={integrationMatchesSearch}
          columnToggle={false}
          emptyMessage="No integrations."
          filteredEmptyMessage="No integrations match your search."
          onRowClick={(row) => router.push(APP_ROUTES.integrations.detail(row.name))}
          rowLabel={(row) => `Open ${row.name}`}
        />
      )}
    </Stack>
  );
}
