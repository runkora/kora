'use client';

/** @tier 3 — Keep the scope selection when a policy table becomes cards. */
import { useMemo, useState } from 'react';
import { Button, Stack, Text, type DataTableServerFilter } from '@runkora/hades';
import { scopeColumnFilter } from '@runkora/components';

export function usePolicyFilter(
  options: DataTableServerFilter['options'],
  setPage?: (page: number) => void,
) {
  const [selected, setSelected] = useState(new Set<string>());
  const column = useMemo<DataTableServerFilter>(() => {
    function change(next: Set<string>) {
      setSelected(next);
      setPage?.(1);
    }
    return {
      mode: 'server',
      searchable: true,
      mono: true,
      options,
      selected,
      onToggle(value) {
        const next = new Set(selected);
        if (next.has(value)) next.delete(value);
        else next.add(value);
        change(next);
      },
      onClear: () => change(new Set()),
    };
  }, [options, selected, setPage]);
  return column;
}

export function useAssignmentFilter<T extends { scopes?: string[] | null }>(
  rows: T[],
  setPage: (page: number) => void,
) {
  const options = useMemo(() => scopeColumnFilter(rows, (r) => r.scopes ?? []).options, [rows]);
  const column = usePolicyFilter(options, setPage);
  const { selected } = column;
  const matches = useMemo(
    () => (selected.size ? rows.filter((r) => r.scopes?.some((s) => selected.has(s))) : rows),
    [rows, selected],
  );
  return { column, matches };
}

export function ActiveScopes({ column }: { column: DataTableServerFilter }) {
  if (!column.selected.size) return null;
  return (
    <Stack direction="horizontal" align="center" gap="snug" wrap>
      <Text size="caption" color="muted" style={{ overflowWrap: 'anywhere' }}>
        {column.selected.size === 1
          ? [...column.selected][0]
          : column.selected.size + ' scopes selected'}
      </Text>
      <Button size="sm" variant="ghost" onClick={column.onClear}>
        Clear scope filter
      </Button>
    </Stack>
  );
}
