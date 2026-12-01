'use client';

/**
 * @tier 3 — analytics-scoped. The Analytics page's Started by people table: the runs an
 * integration's trigger started for each person its sender was matched to, and their usage.
 */

import { useEffect, useState } from 'react';
import { Avatar, DataTable, Stack, Text } from '@runkora/hades';
import type { DataTableColumn } from '@runkora/hades';
import { ApiRoute } from '@runkora/lib/routing';
import { fmtCost, fmtNum } from '@runkora/utils';
import type { AnalyticsDays, StartedByUsage, StartedByUsageResponse } from '../../_types';

/** The gateway sends no name for a person whose profile name is the subject, so the id stands in. */
export function startedByName(row: StartedByUsage): string {
  return row.display_name || row.user_id;
}

const number = (value: number) => (
  <Text size="supporting" color="muted" mono align="end">
    {fmtNum(value)}
  </Text>
);

const COLUMNS: DataTableColumn<StartedByUsage>[] = [
  {
    id: 'person',
    header: 'Person',
    gridWidth: 'minmax(0, 2fr)',
    minWidth: '9rem',
    locked: true,
    sortable: true,
    sortAccessor: (row) => startedByName(row).toLowerCase(),
    cell: (row) => (
      <Stack direction="horizontal" align="center" gap="snug" minWidth="none">
        <Avatar name={startedByName(row)} size="2xs" />
        <Text size="supporting" truncate>
          {startedByName(row)}
        </Text>
      </Stack>
    ),
  },
  {
    id: 'runs',
    header: 'Runs',
    gridWidth: '5rem',
    minWidth: '4.5rem',
    align: 'right',
    sortable: true,
    sortAccessor: (row) => row.run_count,
    cell: (row) => number(row.run_count),
  },
  {
    id: 'requests',
    header: 'Requests',
    gridWidth: '6rem',
    minWidth: '6rem',
    align: 'right',
    sortable: true,
    sortAccessor: (row) => row.request_count,
    cell: (row) => number(row.request_count),
  },
  {
    id: 'tokens',
    header: 'Total tokens',
    gridWidth: '7rem',
    minWidth: '5rem',
    align: 'right',
    sortable: true,
    sortAccessor: (row) => row.total_tokens,
    cell: (row) => number(row.total_tokens),
  },
  {
    id: 'cost',
    header: 'Cost',
    gridWidth: '6rem',
    minWidth: '4.5rem',
    align: 'right',
    sortable: true,
    sortAccessor: (row) => row.estimated_cost_usd,
    cell: (row) => (
      <Text size="supporting" color="foreground" mono align="end">
        {fmtCost(row.estimated_cost_usd)}
      </Text>
    ),
  },
];

type Load =
  | { days: AnalyticsDays; people: StartedByUsage[]; error: null }
  | { days: AnalyticsDays; people: null; error: string };

export function AnalyticsStartedByTable({ days }: { days: AnalyticsDays }) {
  const [load, setLoad] = useState<Load | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    void fetch(ApiRoute.analyticsStartedBy.GET(days), {
      cache: 'no-store',
      signal: controller.signal,
    })
      .then(async (res) => {
        const body = (await res.json().catch(() => ({}))) as {
          data?: StartedByUsageResponse;
          message?: string;
        };
        // An answer for a period the table has left must not replace the newer one.
        if (controller.signal.aborted) return;
        setLoad(
          res.ok
            ? { days, people: body.data?.people ?? [], error: null }
            : { days, people: null, error: body.message ?? 'Could not load usage. Try again.' },
        );
      })
      .catch(() => {
        if (!controller.signal.aborted)
          setLoad({ days, people: null, error: 'Could not load usage. Try again.' });
      });
    return () => controller.abort();
  }, [days]);

  const current = load?.days === days ? load : null;
  return (
    <Stack gap="comfortable">
      <Text size="supporting" color="muted">
        Runs started from an integration, by the linked person.
      </Text>
      {current?.error && (
        <Text size="supporting" color="status-error">
          {current.error}
        </Text>
      )}
      <DataTable
        data={current?.people ?? []}
        columns={COLUMNS}
        getRowKey={(row) => row.user_id}
        noun="people"
        searchPlaceholder="Search people…"
        searchFn={(row, q) => startedByName(row).toLowerCase().includes(q)}
        defaultSortId="cost"
        defaultSortDir="desc"
        emptyMessage={
          current === null
            ? 'Loading…'
            : `No runs started through an integration in the last ${days} days.`
        }
        filteredEmptyMessage="No people match your search."
      />
    </Stack>
  );
}
