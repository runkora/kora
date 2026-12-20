'use client';

import { useMemo, useState } from 'react';
import {
  Button,
  Checkbox,
  Grid,
  Icon,
  Input,
  Popover,
  PopoverTrigger,
  PopoverContent,
  Select,
  DataTable,
  EmptyState,
  Heading,
  Stack,
  Text,
  TruncatingBadge,
} from '@runkora/hades';
import type { DataTableColumn, DataTableServerFilter, TextProps } from '@runkora/hades';
import type { RouteRegistration } from '../_types';
import { ScopeChip, scopeColumnFilter } from '@runkora/components';
import { useCompactTable } from '@runkora/components/use-compact-table';
import { usePolicyFilter } from './assignment-filter';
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
  requirement: string;
}

const METHOD_COLORS: Record<string, TextProps['color']> = {
  GET: 'status-healthy',
  POST: 'accent',
  PUT: 'status-degraded',
  PATCH: 'status-degraded',
  DELETE: 'status-error',
};

const NO_GATEWAY_SCOPE = 'No gateway scope';

const sortFields = [
  { value: 'service', label: 'Service' },
  { value: 'method', label: 'Method' },
  { value: 'pathPrefix', label: 'Path prefix' },
  { value: 'requirement', label: 'Gateway scope' },
] as const;

function GatewayScope({ route }: { route: FlatRoute }) {
  if (route.requiredScope) return <ScopeChip scope={route.requiredScope} />;
  if (route.requirement === NO_GATEWAY_SCOPE) {
    return (
      <Text
        as="span"
        size="caption"
        color="muted"
        role="img"
        aria-label={NO_GATEWAY_SCOPE}
        title={NO_GATEWAY_SCOPE}
      >
        —
      </Text>
    );
  }
  return (
    <Text size="caption" color="muted">
      {route.requirement}
    </Text>
  );
}

function RouteControls({
  services,
  methods,
  scopes,
  order,
  setOrder,
}: {
  services: DataTableServerFilter;
  methods: DataTableServerFilter;
  scopes: DataTableServerFilter;
  order: string;
  setOrder: (field: string) => void;
}) {
  const [search, setSearch] = useState('');
  const count = services.selected.size + methods.selected.size + scopes.selected.size;
  const options = scopes.options.filter((o) =>
    o.label.toLowerCase().includes(search.trim().toLowerCase()),
  );
  return (
    <Popover
      onOpenChange={(open) => {
        if (!open) setSearch('');
      }}
    >
      <PopoverTrigger asChild>
        <Button
          variant={count ? 'accent-outline' : 'ghost'}
          size="icon-sm"
          aria-label={
            count ? 'Filter and sort routes, ' + count + ' selected' : 'Filter and sort routes'
          }
        >
          <Icon name="filter" size="xs" />
        </Button>
      </PopoverTrigger>
      <PopoverContent
        align="end"
        variant="select"
        collisionPadding={12}
        aria-label="Filter and sort routes"
        style={{
          width: 'min(20rem,90vw)',
          maxHeight: 'var(--radix-popover-content-available-height)',
          overflowY: 'auto',
        }}
      >
        <Stack padding="snug" gap="comfortable" style={{ overflowWrap: 'anywhere' }}>
          <Stack gap="snug">
            <Text size="caption" weight="emphasis">
              Sort by
            </Text>
            <Select
              aria-label="Sort by"
              compact
              value={order}
              options={sortFields}
              onValueChange={setOrder}
            />
          </Stack>
          {(
            [
              ['Method', methods],
              ['Service', services],
              ['Gateway scope', scopes],
            ] as const
          ).map(([label, filter]) => (
            <Stack key={label} gap="snug">
              <Text size="caption" weight="emphasis">
                {label}
              </Text>
              {filter === scopes && (
                <Input
                  aria-label="Search gateway scopes"
                  placeholder="Search scopes…"
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                />
              )}
              <Grid
                cols={filter === methods ? 3 : 1}
                gap="snug"
                style={{ maxHeight: '10rem', overflowY: 'auto' }}
              >
                {(filter === scopes ? options : filter.options).map(({ value, label }) => (
                  <Checkbox
                    key={value}
                    checked={filter.selected.has(value)}
                    onChange={() => filter.onToggle(value)}
                  >
                    <Text as="span" size="caption" mono>
                      {label}
                    </Text>
                  </Checkbox>
                ))}
                {filter === scopes && !options.length && (
                  <Text size="caption" color="muted">
                    No scopes match your search.
                  </Text>
                )}
              </Grid>
            </Stack>
          ))}
          {count > 0 && (
            <Button
              size="sm"
              variant="ghost"
              onClick={() => {
                services.onClear?.();
                methods.onClear?.();
                scopes.onClear?.();
                setSearch('');
              }}
            >
              Clear filters ({count})
            </Button>
          )}
        </Stack>
      </PopoverContent>
    </Popover>
  );
}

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
          requirement:
            route.required_scope ||
            (route.authenticated_only ? NO_GATEWAY_SCOPE : 'Unknown gateway scope'),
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

  const [query, setQuery] = useState('');
  const q = query.trim().toLowerCase();
  const [order, setOrder] = useState('service');
  const services = usePolicyFilter(serviceOptions);
  const methods = usePolicyFilter(methodOptions);
  const scopes = usePolicyFilter(
    useMemo(() => scopeColumnFilter(flatRoutes, (r) => [r.requirement]).options, [flatRoutes]),
  );
  const visible = useMemo(
    () =>
      flatRoutes.filter(
        (r) =>
          (!q ||
            `${r.method} ${r.pathPrefix}`.toLowerCase().includes(q) ||
            r.requirement.toLowerCase().includes(q) ||
            r.service.toLowerCase().includes(q)) &&
          (!services.selected.size || services.selected.has(r.service)) &&
          (!methods.selected.size || methods.selected.has(r.method)) &&
          (!scopes.selected.size || scopes.selected.has(r.requirement)),
      ),
    [flatRoutes, services, methods, scopes, q],
  );

  const columns = useMemo<DataTableColumn<FlatRoute>[]>(() => {
    const service: DataTableColumn<FlatRoute> = {
      id: 'service',
      header: 'Service',
      gridWidth: '12rem',
      minWidth: '9rem',
      sortable: true,
      sortAccessor: (r) => r.service,
      filter: services,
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
          id: 'service',
          sortable: true,
          header: 'Sort by ' + (sortFields.find((f) => f.value === order)?.label ?? 'Service'),
          sortAccessor: (r) => r[order as keyof FlatRoute],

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
              {r.requiredScope && (
                <Text size="supporting" mono color="accent">
                  {r.requiredScope}
                </Text>
              )}
              <Text size="caption" color="muted">
                {r.service}
                {!r.requiredScope && ' · ' + r.requirement}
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
        filter: methods,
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
        header: 'Gateway scope',
        gridWidth: 'minmax(0, 2fr)',
        minWidth: '12rem',
        sortable: true,
        sortAccessor: (r) => r.requirement,
        filter: scopes,
        cell: (r) => <GatewayScope route={r} />,
      },
    ];
  }, [compact, services, methods, scopes, order]);

  return (
    <Stack ref={ref} minWidth="none" gap="comfortable" style={{ overflowWrap: 'anywhere' }}>
      <Stack gap="none">
        <Heading variant="title">Routes</Heading>
        <Text size="supporting" color="muted">
          All routes require a valid token.{' '}
          {!compact && 'A dash means the gateway checks no additional scope. '}Services may still
          check ownership or permissions.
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
          key={compact ? 'mobile-' + order : 'desktop'}
          {...(compact ? {} : { searchQuery: query, onSearchChange: setQuery })}
          data={visible}
          toolbarActions={
            compact ? (
              <Stack direction="horizontal" gap="snug" align="center" minWidth="none">
                <Input
                  aria-label="Search routes"
                  placeholder="Search routes…"
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                />
                <RouteControls
                  services={services}
                  methods={methods}
                  scopes={scopes}
                  order={order}
                  setOrder={setOrder}
                />
              </Stack>
            ) : null
          }
          columns={columns}
          getRowKey={(r) =>
            `${r.tenantId}-${r.service}-${r.method}-${r.pathPrefix}-${r.requiredScope}`
          }
          noun="routes"
          searchPlaceholder="Search routes…"
          defaultSortId="service"
          defaultSortDir="asc"
          emptyMessage="No routes match your filters."
          filteredEmptyMessage="No routes match your filters."
        />
      )}
    </Stack>
  );
}
