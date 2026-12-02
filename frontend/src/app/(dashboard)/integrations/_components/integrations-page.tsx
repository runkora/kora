'use client';

/** @tier 3: integrations-scoped. The tenant's integrations: a fault if one has it, and what uses each. Read-only. */

import { useRouter } from 'next/navigation';
import { Alert, DataTable, EmptyState, Heading, Stack, Text } from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
import { ACCOUNT_KIND, PROVIDER_LABEL, integrationHref, linkedOf } from '../_types';
import type { Integration } from '../_types';
import { faultVariant } from './integration-bits';
import { ProviderLogo } from './provider-logo';

interface IntegrationsPageProps {
  rows: Integration[];
  error: string | null;
}

function integrationMatchesSearch(row: Integration, q: string): boolean {
  return `${row.name} ${PROVIDER_LABEL[row.provider]} ${row.account}`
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
    sortAccessor: (row) => row.account,
    cell: (row) => {
      const { fault } = row;
      return (
        <Stack direction="horizontal" align="center" gap="cozy" grow minWidth="none">
          <ProviderLogo provider={row.provider} />
          <Stack gap="tight" grow minWidth="none">
            <Text size="body" weight="emphasis" truncate title={row.account}>
              {row.account}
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
  {
    id: 'people',
    header: 'People linked',
    locked: true,
    align: 'right',
    gridWidth: '9rem',
    minWidth: '7rem',
    cell: (row) => (
      <Text size="supporting" tabular color={linkedOf(row).length === 0 ? 'subtle' : 'foreground'}>
        {linkedOf(row).length} of {row.members.length}
      </Text>
    ),
  },
];

export function IntegrationsPage({ rows, error }: IntegrationsPageProps) {
  const router = useRouter();

  return (
    <Stack gap="comfortable">
      <Heading variant="title">Integrations</Heading>

      {error !== null ? (
        <Alert variant="error">{error}</Alert>
      ) : rows.length === 0 ? (
        <EmptyState
          icon="network"
          title="No integrations"
          description="Integrations are declared as Integration resources in the configuration repository."
        />
      ) : (
        <DataTable
          data={rows}
          columns={COLUMNS}
          getRowKey={(row) => row.name}
          noun="integrations"
          toolbarTitle={
            <Text size="supporting" weight="emphasis">
              {rows.length === 1 ? '1 integration' : `${rows.length} integrations`}
            </Text>
          }
          searchPlaceholder="Search integrations…"
          searchFn={integrationMatchesSearch}
          columnToggle={false}
          emptyMessage="No integrations."
          filteredEmptyMessage="No integrations match your search."
          onRowClick={(row) => router.push(integrationHref(row.name))}
          rowLabel={(row) => `Open ${row.name}`}
        />
      )}
    </Stack>
  );
}
