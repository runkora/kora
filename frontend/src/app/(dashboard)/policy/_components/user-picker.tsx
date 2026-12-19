'use client';

/** @tier 3 — policy-scoped. Searchable single-select list of the tenant's users, for the grant wizard. */

import { useEffect, useState } from 'react';
import {
  DataTable,
  type DataTableColumn,
  RadioGroup,
  RadioGroupItem,
  Stack,
  Text,
} from '@runkora/hades';
import { useCompactTable } from '@runkora/components/use-compact-table';
import type { PATAttributionEntry } from '../../model-gateway/_services/tokens-server';
import { searchUsersAction } from '../_actions/grants';

const selectColumn: DataTableColumn<PATAttributionEntry> = {
  id: 'select',
  header: '',
  gridWidth: '24px',
  locked: true,
  cell: (user) => (
    <RadioGroupItem
      value={user.id}
      aria-label={[user.display_name, user.email].filter(Boolean).join(' · ') || user.id}
    />
  ),
};
const compactColumns: DataTableColumn<PATAttributionEntry>[] = [
  selectColumn,
  {
    id: 'person',
    header: 'Person',
    locked: true,
    wrap: true,
    gridWidth: '1fr',
    cell: (user) => (
      <Stack gap="tight" minWidth="none">
        {user.display_name && (
          <Text size="supporting" weight="heavy">
            {user.display_name}
          </Text>
        )}
        <Text size="caption" color="muted">
          {user.email || user.id}
        </Text>
      </Stack>
    ),
  },
];
const columns: DataTableColumn<PATAttributionEntry>[] = [
  selectColumn,
  {
    id: 'name',
    header: 'Name',
    gridWidth: 'minmax(0, 1fr)',
    wrap: true,
    locked: true,
    cell: (user) => (
      <Text as="span" size="supporting" weight="heavy">
        {user.display_name || user.email || user.id}
      </Text>
    ),
  },
  {
    id: 'email',
    header: 'Email',
    gridWidth: 'minmax(0, 1.4fr)',
    wrap: true,
    locked: true,
    cell: (user) => (
      <Text as="span" size="supporting" color="subtle">
        {user.email || '—'}
      </Text>
    ),
  },
];

interface UserPickerProps {
  /** The selected user's ID, or empty. */
  value: string;
  onChange: (id: string, user: PATAttributionEntry) => void;
}

export function UserPicker({ value, onChange }: UserPickerProps) {
  const { ref, compact } = useCompactTable(500);
  const [users, setUsers] = useState<PATAttributionEntry[]>([]);
  const [loading, setLoading] = useState(true);
  const [search, setSearch] = useState('');
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    let cancelled = false;
    const delay = search ? 300 : 0;
    const timer = setTimeout(async () => {
      if (cancelled) return;
      setLoading(true);
      try {
        const result = await searchUsersAction(search);
        if (cancelled) return;
        if (result.ok) {
          setUsers(result.data);
          setFailed(false);
        } else {
          setFailed(true);
        }
      } catch {
        if (!cancelled) setFailed(true);
      } finally {
        if (!cancelled) setLoading(false);
      }
    }, delay);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [search]);

  return (
    <Stack ref={ref} minWidth="none" style={{ overflowWrap: 'anywhere' }}>
      <RadioGroup
        value={value}
        onValueChange={(id) => {
          const user = users.find((person) => person.id === id);
          if (user) onChange(id, user);
        }}
        aria-label="User"
      >
        <DataTable
          data={users}
          columns={compact ? compactColumns : columns}
          getRowKey={(user) => user.id}
          onRowClick={(user) => onChange(user.id, user)}
          rowLabel={(user) => `Choose ${user.display_name || user.email || user.id}`}
          columnToggle={false}
          searchQuery={search}
          onSearchChange={setSearch}
          searchPlaceholder="Search users…"
          noun="users"
          pagination={{ pageSizeOptions: [5, 10, 20], defaultPageSize: 5 }}
          bodyState={
            loading ? (
              <Text size="caption" color="muted">
                Loading…
              </Text>
            ) : undefined
          }
          error={
            !loading &&
            failed && (
              <Text size="caption" color="status-error">
                Could not load users. Try searching again.
              </Text>
            )
          }
          emptyMessage="No users found"
          filteredEmptyMessage="No users match your search"
        />
      </RadioGroup>
    </Stack>
  );
}
