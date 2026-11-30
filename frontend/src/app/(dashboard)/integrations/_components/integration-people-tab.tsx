'use client';

/** @tier 3 — integrations-scoped. Every member and the outside account linked to them. */

import { useMemo } from 'react';
import { DataTable, EmptyState, Skeleton, Stack, Text } from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
import { PROVIDER_LABEL } from '@runkora/components';
import { loadErrorMessage } from '@runkora/lib/load-error';
import { relativeTime } from '@runkora/lib/relative-time';
import type { IntegrationMember, IntegrationProvider } from '@runkora/shared/api';
import type { Load } from '../_hooks/use-load';
import type { IntegrationPeople } from '../_types';

function memberColumns(label: string): DataTableColumn<IntegrationMember>[] {
  return [
    {
      id: 'person',
      header: 'Person',
      locked: true,
      sortable: true,
      sortAccessor: (m) => m.display_name,
      gridWidth: 'minmax(0, 1fr)',
      minWidth: '11rem',
      cell: (m) => (
        <Text size="supporting" weight="emphasis" truncate title={m.email}>
          {m.display_name}
        </Text>
      ),
    },
    {
      id: 'account',
      header: `${label} account`,
      locked: true,
      gridWidth: 'minmax(0, 1fr)',
      minWidth: '9rem',
      filter: {
        mode: 'client',
        options: [
          { value: 'linked', label: 'Linked' },
          { value: 'not_linked', label: 'Not linked' },
        ],
        filterFn: (m, selected) =>
          selected.size === 0 || selected.has(m.method === null ? 'not_linked' : 'linked'),
      },
      cell: (m) =>
        m.method === null ? (
          <Text size="supporting" color="subtle">
            Not linked
          </Text>
        ) : (
          <Text size="supporting" mono truncate title={m.external_display_name}>
            {m.external_display_name}
          </Text>
        ),
    },
    {
      id: 'linked',
      header: 'Linked',
      locked: true,
      align: 'right',
      gridWidth: '8rem',
      minWidth: '6rem',
      cell: (m) =>
        m.method === null || !m.linked_at ? null : (
          <Text size="supporting" color="muted">
            {m.method === 'email' ? 'by email, ' : ''}
            {relativeTime(m.linked_at)}
          </Text>
        ),
    },
  ];
}

interface IntegrationPeopleTabProps {
  provider: IntegrationProvider;
  load: Load<IntegrationPeople>;
}

export function IntegrationPeopleTab({ provider, load }: IntegrationPeopleTabProps) {
  const columns = useMemo(() => memberColumns(PROVIDER_LABEL[provider]), [provider]);
  const loaded = load.status === 'ready' ? load.data.members : null;
  // People with an account come first; the sort is stable, so each group keeps the server's order.
  const members = useMemo(
    () => [...(loaded ?? [])].sort((a, b) => Number(a.method === null) - Number(b.method === null)),
    [loaded],
  );

  if (load.status === 'loading') return <Skeleton shape="block" width="full" size="xl" />;

  if (load.status === 'error') {
    const refused = load.error.status === 403;
    return (
      <EmptyState
        icon={refused ? 'lock' : 'triangle-alert'}
        title={refused ? 'People unavailable' : 'Could not load people'}
        description={loadErrorMessage(load.error.status, "this tenant's people")}
      />
    );
  }

  return (
    <DataTable
      data={members}
      columns={columns}
      getRowKey={(m) => m.id}
      noun="people"
      columnToggle={false}
      pagination={{ pageSizeOptions: [10, 20, 50], defaultPageSize: 10 }}
      toolbarTitle={
        <Stack direction="horizontal" align="baseline" gap="snug">
          <Text size="supporting" weight="emphasis">
            People
          </Text>
          <Text as="span" size="caption" color="subtle" tabular>
            {load.data.linked} of {members.length} linked
          </Text>
        </Stack>
      }
      searchPlaceholder="Search people…"
      searchFn={(m, q) =>
        `${m.display_name} ${m.email} ${m.external_display_name ?? ''}`
          .toLowerCase()
          .includes(q.toLowerCase())
      }
      emptyMessage="This tenant has no members."
      filteredEmptyMessage="No one matches your search."
    />
  );
}
