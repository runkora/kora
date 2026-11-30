'use client';

/** @tier 3: integrations-scoped. Every member and the outside account linked to them. */

import { DataTable, Stack, Text } from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
import { relativeTime } from '@runkora/lib/relative-time';
import { PROVIDER_LABEL, linkedOf } from '../_types';
import type { Integration, MemberRow } from '../_types';

function memberColumns(label: string): DataTableColumn<MemberRow>[] {
  return [
    {
      id: 'person',
      header: 'Person',
      locked: true,
      sortable: true,
      sortAccessor: (m) => m.name,
      gridWidth: 'minmax(0, 1fr)',
      minWidth: '11rem',
      cell: (m) => (
        <Text size="supporting" weight="emphasis" truncate title={m.email}>
          {m.name}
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
          selected.size === 0 || selected.has(m.account === null ? 'not_linked' : 'linked'),
      },
      cell: (m) =>
        m.account === null ? (
          <Text size="supporting" color="subtle">
            Not linked
          </Text>
        ) : (
          <Text size="supporting" mono truncate title={m.account}>
            {m.account}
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
        m.linkedAt === null ? null : (
          <Text size="supporting" color="muted">
            {m.method === 'email' ? 'by email, ' : ''}
            {relativeTime(m.linkedAt)}
          </Text>
        ),
    },
  ];
}

export function IntegrationPeopleTab({ integration }: { integration: Integration }) {
  const { members } = integration;
  return (
    <DataTable
      data={members}
      columns={memberColumns(PROVIDER_LABEL[integration.provider])}
      getRowKey={(m) => m.email}
      noun="people"
      columnToggle={false}
      pagination={{ pageSizeOptions: [10, 20, 50], defaultPageSize: 10 }}
      toolbarTitle={
        <Stack direction="horizontal" align="baseline" gap="snug">
          <Text size="supporting" weight="emphasis">
            People
          </Text>
          <Text as="span" size="caption" color="subtle" tabular>
            {linkedOf(integration).length} of {members.length} linked
          </Text>
        </Stack>
      }
      searchPlaceholder="Search people…"
      searchFn={(m, q) =>
        `${m.name} ${m.email} ${m.account ?? ''}`.toLowerCase().includes(q.toLowerCase())
      }
      emptyMessage="This tenant has no members."
      filteredEmptyMessage="No one matches your search."
    />
  );
}
