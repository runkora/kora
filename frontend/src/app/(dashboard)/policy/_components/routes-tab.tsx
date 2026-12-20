'use client';

import { useMemo } from 'react';
import { DataTable, EmptyState, Heading, Stack, Text, TruncatingBadge } from '@runkora/hades';
import type { DataTableColumn, TextProps } from '@runkora/hades';
import type { RouteRegistration } from '../_types';
import { ScopeChip, scopeColumnFilter } from '@runkora/components';
import { useCompactTable } from '@runkora/components/use-compact-table';
import { PolicyLoadError } from './policy-load-error';

interface RoutesTabProps {
  initialRegistrations: RouteRegistration[];
  initialError: string | null;
}

interface FlatRoute {
  service: string;
  tenantId: string;
  pathPrefix: string;
  method: string;
  requiredScope: string;
}

const METHOD_COLORS: Record<string, TextProps['color']> = {
  GET: 'status-healthy',
  POST: 'accent',
  PUT: 'status-degraded',
  PATCH: 'status-degraded',
  DELETE: 'status-error',
};

export function RoutesTab({ initialRegistrations, initialError }: RoutesTabProps) {
  const { ref, compact } = useCompactTable(768);
  const flatRoutes = useMemo(() => {
    const rows: FlatRoute[] = [];
    for (const reg of initialRegistrations) {
      for (const route of reg.routes) {
        rows.push({
          service: reg.service,
          tenantId: reg.tenant_id || 'global',
          pathPrefix: route.path_prefix,
          method: route.method,
          requiredScope: route.required_scope,
        });
      }
    }
    return rows;
  }, [initialRegistrations]);

  const serviceOptions = useMemo(
    () =>
      Array.from(new Set(flatRoutes.map((r) => r.service)))
        .sort()
        .map((s) => ({ value: s, label: s })),
    [flatRoutes],
  );

  const methodOptions = useMemo(
    () =>
      Array.from(new Set(flatRoutes.map((r) => r.method)))
        .sort()
        .map((m) => ({ value: m, label: m })),
    [flatRoutes],
  );

  const columns = useMemo<DataTableColumn<FlatRoute>[]>(() => {
    const service: DataTableColumn<FlatRoute> = {
      id: 'service',
      header: 'Service',
      gridWidth: '12rem',
      minWidth: '9rem',
      sortable: true,
      sortAccessor: (r) => r.service,
      filter: {
        mode: 'client',
        options: serviceOptions,
        filterFn: (r, selected) => selected.has(r.service),
      },
      cell: (r) => (
        // Service names are open-ended, so the badge truncates (full name on hover).
        <Stack direction="horizontal" minWidth="none">
          <TruncatingBadge label={r.service} variant="elevated" textColor="foreground" />
        </Stack>
      ),
    };
    if (compact)
      return [
        {
          ...service,
          header: 'Service and route',
          locked: true,
          gridWidth: '1fr',
          wrap: true,
          cell: (r) => (
            <Stack gap="snug">
              <Stack direction="horizontal" align="baseline" gap="snug">
                <Stack asChild noWrap>
                  <Text
                    size="caption"
                    weight="strong"
                    mono
                    color={METHOD_COLORS[r.method] ?? 'muted'}
                  >
                    {r.method}
                  </Text>
                </Stack>
                <Text size="supporting" weight="emphasis" mono>
                  {r.pathPrefix}
                </Text>
              </Stack>
              <Text size="supporting" mono color="accent">
                {r.requiredScope}
              </Text>
              <Text size="caption" color="muted">
                {r.service}
              </Text>
            </Stack>
          ),
        },
      ];
    return [
      service,
      {
        id: 'method',
        header: 'Method',
        gridWidth: '6.5rem',
        minWidth: '4.5rem',
        sortable: true,
        sortAccessor: (r) => r.method,
        filter: {
          mode: 'client',
          options: methodOptions,
          filterFn: (r, selected) => selected.has(r.method),
        },
        cell: (r) => (
          <Text size="micro" mono color={METHOD_COLORS[r.method] ?? 'muted'}>
            {r.method}
          </Text>
        ),
      },
      {
        id: 'pathPrefix',
        header: 'Path prefix',
        gridWidth: 'minmax(0, 2fr)',
        minWidth: '10rem',
        sortable: true,
        sortAccessor: (r) => r.pathPrefix,
        cell: (r) => (
          <Text size="micro" mono color="subtle">
            {r.pathPrefix}
          </Text>
        ),
      },
      {
        id: 'requiredScope',
        header: 'Required scope',
        gridWidth: 'minmax(0, 2fr)',
        minWidth: '12rem',
        sortable: true,
        sortAccessor: (r) => r.requiredScope,
        filter: scopeColumnFilter(flatRoutes, (r) => [r.requiredScope]),
        cell: (r) => <ScopeChip scope={r.requiredScope} />,
      },
    ];
  }, [compact, serviceOptions, methodOptions, flatRoutes]);

  return (
    <Stack ref={ref} minWidth="none" gap="comfortable" style={{ overflowWrap: 'anywhere' }}>
      <Stack gap="none">
        <Heading variant="title">Routes</Heading>
        <Text size="supporting" color="muted">
          Find the scope each service requires for a request method and path.
        </Text>
      </Stack>
      {initialError ? (
        <PolicyLoadError message={initialError} />
      ) : flatRoutes.length === 0 ? (
        <EmptyState
          icon="route"
          title="No routes registered"
          description="Routes appear here when services register their endpoints."
        />
      ) : (
        <DataTable
          data={flatRoutes}
          columns={columns}
          getRowKey={(r) =>
            `${r.tenantId}-${r.service}-${r.method}-${r.pathPrefix}-${r.requiredScope}`
          }
          noun="routes"
          searchPlaceholder="Search routes…"
          searchFn={(r, q) =>
            `${r.method} ${r.pathPrefix}`.toLowerCase().includes(q) ||
            r.requiredScope.toLowerCase().includes(q) ||
            r.service.toLowerCase().includes(q)
          }
          defaultSortId="service"
          defaultSortDir="asc"
          emptyMessage="No routes registered."
          filteredEmptyMessage="No routes match your filters."
        />
      )}
    </Stack>
  );
}
