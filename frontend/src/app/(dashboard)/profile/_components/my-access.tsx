'use client';
/** @tier 3 — Personal access review in Settings. */
import {
  Badge,
  Callout,
  PageSectionHeader,
  Tabs,
  TabsList,
  TabsTrigger,
  TabsContent,
  DataTable,
  Stack,
  Text,
  type DataTableColumn,
} from '@runkora/hades';
import { PermissionLibrary } from './permission-library';
import { useMemo } from 'react';
import {
  assignmentGroups,
  PermissionPreview,
} from '@runkora/components/permissions/permission-preview';
import type {
  IntegrationInfo,
  PermissionGroup,
} from '@runkora/components/permissions/permission-model';
import { scopeOptionsFor } from '@runkora/components/scope-option';
import { ScopeChipList, scopeColumnFilter } from '@runkora/components';
import { useCompactTable } from '@runkora/components/use-compact-table';
import { loadErrorMessage } from '@runkora/lib/load-error';
import { usePermissions } from '../../_components/permissions-provider';
import type { ScopesExplainResponse } from '../_types';
import {
  accessSummary,
  permissionSources,
  type Capability,
  type PermissionSource,
} from './access-summary';

type AccessResult =
  { ok: true; data: ScopesExplainResponse } | { ok: false; status: number; message: string };
function permissionColumns(
  sources: PermissionSource[],
  groups: PermissionGroup[],
  compact: boolean,
): DataTableColumn<PermissionSource>[] {
  const source: DataTableColumn<PermissionSource> = {
    id: 'source',
    header: 'Granted by',
    locked: true,
    gridWidth: '16rem',
    minWidth: '10rem',
    cell: (row) => (
      <Stack gap="tight" minWidth="none">
        <Text size="supporting" mono weight="emphasis" truncate title={row.name}>
          {row.name}
        </Text>
        <Text size="caption" color="muted">
          {row.kind === 'Role' ? 'Role' : 'Direct grant'}
        </Text>
      </Stack>
    ),
  };
  const scopes: DataTableColumn<PermissionSource> = {
    id: 'scopes',
    header: 'Permissions',
    locked: true,
    wrap: true,
    gridWidth: 'minmax(0, 1fr)',
    minWidth: '16rem',
    filter: scopeColumnFilter(sources, (row) => row.scopes),
    cell: (row) => <PermissionPreview name={row.name} groups={groups} scopes={row.scopes} />,
  };
  if (!compact) return [source, scopes];
  return [
    {
      id: 'scopes',
      header: 'Granted by and permissions',
      wrap: true,
      gridWidth: '1fr',
      cell: (row) => (
        <Stack gap="snug">
          <Stack direction="horizontal" align="center" justify="between" gap="snug">
            <Text mono size="supporting" weight="emphasis" truncate title={row.name}>
              {row.name}
            </Text>
            <Text size="caption" color="muted">
              {row.kind === 'Role' ? 'Role' : 'Direct grant'}
            </Text>
          </Stack>
          {scopes.cell(row)}
        </Stack>
      ),
      filter: scopes.filter,
    },
  ];
}

function coverage(row: Capability) {
  return (
    <Badge
      size="sm"
      variant={
        row.coverage === 'Granted'
          ? 'healthy'
          : row.coverage === 'Limited'
            ? 'degraded'
            : 'secondary'
      }
    >
      {row.coverage}
    </Badge>
  );
}

function task(row: Capability) {
  return (
    <Text size="supporting" weight="emphasis">
      {row.label}
    </Text>
  );
}

function source(row: Capability) {
  return (
    <Text size="supporting" color="muted">
      {row.sources.join(', ') || '—'}
    </Text>
  );
}

function scopeChips(row: Capability) {
  return <ScopeChipList scopes={row.matches.length ? row.matches : [row.scope]} maxRows={1} />;
}

function capabilityColumns(compact: boolean): DataTableColumn<Capability>[] {
  if (compact)
    return [
      {
        id: 'task',
        header: 'Permission and source',
        gridWidth: '1fr',
        wrap: true,
        cell: (row) => (
          <Stack gap="snug">
            <Stack direction="horizontal" justify="between" align="center" gap="snug">
              {task(row)}
              {coverage(row)}
            </Stack>
            {row.sources.length > 0 && source(row)}
            {scopeChips(row)}
          </Stack>
        ),
      },
    ];
  return [
    { id: 'task', header: 'Permission', gridWidth: 'minmax(0,1.15fr)', wrap: true, cell: task },
    {
      id: 'coverage',
      header: 'Scope coverage',
      gridWidth: '10rem',
      cell: coverage,
      sortable: true,
      sortAccessor: (r) => r.coverage,
    },
    { id: 'source', header: 'Granted by', gridWidth: 'minmax(0,1fr)', wrap: true, cell: source },
    { id: 'scopes', header: 'Scopes', gridWidth: 'minmax(0,1.25fr)', wrap: true, cell: scopeChips },
  ];
}

interface MyAccessProps {
  explain: AccessResult;
  entries?: Parameters<typeof scopeOptionsFor>[1];
  requestedScope?: string;
  integrations?: IntegrationInfo[];
  fallback?: string[];
}

export function MyAccess({
  explain,
  entries,
  fallback,
  requestedScope,
  integrations,
}: MyAccessProps) {
  const { ref, compact } = useCompactTable(800);
  const { scopes: cached } = usePermissions();
  const scopes = fallback ?? cached;
  const fallbackLabel = fallback ? 'Current permissions' : 'Last known session permissions';
  const sources = useMemo(() => (explain.ok ? permissionSources(explain.data) : []), [explain]);
  const activeScopes = explain.ok ? explain.data.effective_scopes : scopes;
  const groups = useMemo(
    () => assignmentGroups(sources, scopeOptionsFor(activeScopes, entries ?? []), integrations),
    [sources, activeScopes, entries, integrations],
  );
  const requested =
    requestedScope && explain.ok
      ? accessSummary(explain.data, entries, requestedScope)[0]
      : undefined;
  return (
    <Stack ref={ref} minWidth="none" gap="comfortable" style={{ overflowWrap: 'anywhere' }}>
      <PageSectionHeader
        title="My access"
        description="See what your roles and direct grants cover in this organisation. Individual resources may have additional checks."
      />
      {requested && (
        <Callout>
          <Stack gap="snug">
            <Stack direction="horizontal" gap="snug" align="center" wrap>
              <Text size="supporting" weight="strong">
                Requested permission
              </Text>
              {coverage(requested)}
            </Stack>
            <Text size="supporting" mono>
              {requested.scope}
            </Text>
            <Text size="supporting">
              {requested.coverage === 'Granted'
                ? 'Your scopes cover this action. The resource may have additional restrictions.'
                : requested.coverage === 'Limited'
                  ? 'Only some resources are covered. Ask an administrator about the resource you need.'
                  : 'Ask an administrator for this permission on the resource you need.'}
            </Text>
            {requested.sources.length > 0 && source(requested)}
            {requested.matches.length > 0 && scopeChips(requested)}
          </Stack>
        </Callout>
      )}
      {!explain.ok ? (
        <Stack gap="cozy">
          <Text size="supporting" color="status-error">
            {loadErrorMessage(explain.status, 'roles and grants')}
          </Text>
          {requestedScope && (
            <Callout>
              <Stack gap="snug">
                <Text size="supporting" weight="strong">
                  Requested permission
                </Text>
                <Text size="supporting" mono>
                  {requestedScope}
                </Text>
                <Text size="supporting">We couldn’t check whether you have this permission.</Text>
              </Stack>
            </Callout>
          )}
          {!!scopes.length && (
            <>
              <Text size="supporting">{fallbackLabel}</Text>
              <PermissionPreview name={fallbackLabel} groups={groups} scopes={scopes} />
            </>
          )}
        </Stack>
      ) : (
        <Tabs defaultValue="permissions" size={compact ? 'compact' : 'default'}>
          <TabsList style={compact ? { paddingInline: 0 } : undefined}>
            <TabsTrigger value="permissions">Permissions</TabsTrigger>
            <TabsTrigger value="coverage">Coverage</TabsTrigger>
            <TabsTrigger value="sources" aria-label="Access sources">
              {compact ? 'Sources' : 'Access sources'}
            </TabsTrigger>
          </TabsList>
          <TabsContent value="permissions">
            <PermissionLibrary
              scopes={explain.data.effective_scopes}
              entries={entries}
              sources={sources}
              integrations={integrations}
            />
          </TabsContent>
          <TabsContent value="coverage">
            <Stack gap="cozy">
              <Text size="supporting" color="muted">
                Limited means only some resources are covered. No match means you don’t hold a scope
                for that action.
              </Text>
              <DataTable
                data={accessSummary(explain.data, entries)}
                columns={capabilityColumns(compact)}
                getRowKey={(r) => r.scope}
                noun="permissions"
                columnToggle={false}
                searchPlaceholder="Search permissions…"
                searchFn={(r, q) =>
                  [r.scope, r.label, r.coverage, ...r.matches, ...r.sources].some((s) =>
                    s.toLowerCase().includes(q),
                  )
                }
                filteredEmptyMessage="No matching permissions."
              />
            </Stack>
          </TabsContent>
          <TabsContent value="sources">
            <DataTable
              data={sources}
              columns={permissionColumns(sources, groups, compact)}
              getRowKey={(r) => r.key}
              noun="permission sources"
              columnToggle={false}
              hideHeader={!sources.length}
              toolbarTitle={
                <Text size="supporting" weight="emphasis">
                  {explain.data.effective_scopes.length} distinct{' '}
                  {explain.data.effective_scopes.length === 1 ? 'scope' : 'scopes'}
                </Text>
              }
              emptyMessage="No roles or direct grants."
            />
          </TabsContent>
        </Tabs>
      )}
    </Stack>
  );
}
