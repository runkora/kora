'use client';

/** @tier 3 — integrations-scoped. Every member and the outside account linked to them. */

import { useListSize } from '../../_preferences/preferences-context';
import { useMemo } from 'react';
import { DataTable, EmptyState, Skeleton, Stack, Text } from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
import { PROVIDER_LABEL, ReviewAccessLink } from '@runkora/components';
import { loadErrorMessage } from '@runkora/lib/load-error';
import { relativeTime } from '@runkora/lib/relative-time';
import type { IntegrationMember, IntegrationProvider } from '@runkora/shared/api';
import { useIntegrationPeople } from '../_hooks/use-integration-people';
import type { IntegrationPeopleState } from '../_hooks/use-integration-people';
import { PEOPLE_PAGE_SIZES } from '../_types';

function memberColumns(
  label: string,
  people: Pick<IntegrationPeopleState, 'filter' | 'setFilter'>,
): DataTableColumn<IntegrationMember>[] {
  return [
    {
      id: 'person',
      header: 'Person',
      locked: true,
      gridWidth: 'minmax(0, 1fr)',
      minWidth: '11rem',
      cell: (m) => (
        <Text size="supporting" weight="emphasis" truncate title={m.display_name}>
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
      // Identity filters by one state: choosing the other option replaces the first.
      filter: {
        mode: 'server',
        options: [
          { value: 'linked', label: 'Linked' },
          { value: 'not_linked', label: 'Not linked' },
        ],
        selected: new Set(people.filter ? [people.filter] : []),
        onToggle: (value) =>
          people.setFilter(value === people.filter ? '' : (value as 'linked' | 'not_linked')),
        onClear: () => people.setFilter(''),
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
            {relativeTime(m.linked_at)}
            {m.method === 'email' ? ' by email' : ''}
          </Text>
        ),
    },
  ];
}

interface IntegrationPeopleTabProps {
  name: string;
  provider: IntegrationProvider;
}

/** Reads the members itself: a page that does not show the table asks for none. */
export function IntegrationPeopleTab({ name, provider }: IntegrationPeopleTabProps) {
  const pageSizes = useListSize(PEOPLE_PAGE_SIZES, 10);
  const people = useIntegrationPeople(name);
  const { filter, setFilter, counts, error } = people;
  const columns = useMemo(
    () => memberColumns(PROVIDER_LABEL[provider], { filter, setFilter }),
    [provider, filter, setFilter],
  );

  if (error?.status === 403) {
    return (
      <EmptyState
        icon="lock"
        title="Access required"
        action={<ReviewAccessLink scope="identity:users:read" />}
        description="You need permission to read people to see who linked an account."
      />
    );
  }

  return (
    <DataTable
      data={people.members}
      columns={columns}
      getRowKey={(m) => m.id}
      noun="people"
      columnToggle={false}
      pagination={{
        ...pageSizes,
        hasMore: people.hasMore,
        onLoadMore: people.loadMore,
        loadingMore: people.loadingMore,
      }}
      toolbarTitle={
        <Stack direction="horizontal" align="baseline" gap="snug">
          <Text size="supporting" weight="emphasis">
            People
          </Text>
          {counts && (
            <Text as="span" size="caption" color="subtle" tabular>
              {counts.linked} of {counts.everyone} linked
            </Text>
          )}
        </Stack>
      }
      searchPlaceholder="Search people…"
      searchQuery={people.search}
      onSearchChange={people.setSearch}
      emptyMessage="No people."
      filteredEmptyMessage="No people match your search."
      error={
        error && (
          <Text size="supporting" color="status-error" align="center">
            {loadErrorMessage(error.status, 'people')}
          </Text>
        )
      }
      bodyState={people.loading ? <Skeleton shape="block" width="full" size="xl" /> : undefined}
    />
  );
}
