'use client';

import type { IntegrationInfo } from '@runkora/components/permissions/permission-model';
import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { useRouter } from 'next/navigation';
import {
  Callout,
  Alert,
  Badge,
  Button,
  Card,
  CardContent,
  CardFooter,
  CardHeader,
  Grid,
  Icon,
  Input,
  Stack,
  Text,
  PageSectionHeader,
  EmptyState,
  ConfirmDialog,
} from '@runkora/hades';
import { useBrand } from '@runkora/theme/brand-provider';
import { EventHistoryLink, SmartTable } from '@runkora/components';
import type { DataTableColumn } from '@runkora/components';
import type { RoleEntry } from '../_types';
import { deleteRoleAction } from '../_actions/roles';
import { RoleWizard } from './role-wizard';
import { useHasScope, useTenantLocked } from '../../_components/permissions-provider';
import { isDeclared, managedInGit } from '@runkora/lib/declarative';
import { fmtDate } from '@runkora/utils';
import { ScopeChipList, scopeColumnFilter } from '@runkora/components';
import type { ScopeOption } from '@runkora/components';
import { ViewToggle } from '@runkora/components';
import { ManagedInGitBadge, ManagedInGitCallout, PermissionHint } from '@runkora/components';

// ── Props ────────────────────────────────────────────────────────────────────

interface RolesTabProps {
  initialRoles: RoleEntry[];
  availableScopes: string[];
  /** Effective permissions of the administrator making the change. */
  viewerScopes?: string[];
  integrations?: IntegrationInfo[];
  /** The vocabulary entries behind `availableScopes`, for grouping and descriptions. */
  scopeOptions?: ScopeOption[];
  /** Set when the scope vocabulary failed to load. The editor shows it in place of a full picker. */
  scopesError?: string | null;
  initialError: string | null;
}

// ── Component ────────────────────────────────────────────────────────────────

export function RolesTab({
  initialRoles,
  availableScopes,
  scopeOptions,
  integrations,
  viewerScopes,
  scopesError = null,
  initialError,
}: RolesTabProps) {
  const router = useRouter();
  const { productName } = useBrand();
  const canWrite = useHasScope('platform:roles:write');
  // A locked tenant takes its roles from the configuration repository.
  const locked = useTenantLocked();
  const [roles, setRoles] = useState(initialRoles);
  const [error, setError] = useState(initialError);

  // Sync error state when parent re-renders with new error
  useEffect(() => {
    setError(initialError);
  }, [initialError]);
  const [search, setSearch] = useState('');
  const [viewMode, setViewMode] = useState<'cards' | 'list'>('cards');
  const [editingRole, setEditingRole] = useState<RoleEntry | null>(null);
  const [creating, setCreating] = useState(false);
  const [deleteCandidate, setDeleteCandidate] = useState<RoleEntry | null>(null);
  const [deletingRole, setDeletingRole] = useState<string | null>(null);
  const [deleteError, setDeleteError] = useState<string | null>(null);

  useEffect(() => {
    setRoles(initialRoles);
  }, [initialRoles]);

  const filtered = useMemo(() => {
    if (!search) return roles;
    const q = search.toLowerCase();
    return roles.filter(
      (r) =>
        r.role.toLowerCase().includes(q) ||
        (r.scopes ?? []).some((s) => s.toLowerCase().includes(q)),
    );
  }, [roles, search]);

  const handleDeleteConfirm = useCallback(
    async (role: string) => {
      setDeletingRole(role);
      setDeleteError(null);
      const result = await deleteRoleAction(role);
      if (result.ok) {
        setDeleteCandidate(null);
        setDeletingRole(null);
        router.refresh();
      } else {
        setDeleteError(result.message);
        setDeletingRole(null);
      }
    },
    [router],
  );

  const createButton = locked ? undefined : (
    <PermissionHint allowed={canWrite} scope="platform:roles:write" action="create roles">
      <Button size="sm" disabled={!canWrite} onClick={() => setCreating(true)}>
        <Icon name="plus" />
        Create Role
      </Button>
    </PermissionHint>
  );

  return (
    <Stack gap="comfortable">
      {/* Header */}
      <PageSectionHeader
        title="Roles"
        description="Choose what people can do through roles assigned by your identity provider."
        action={createButton}
      />

      {locked && <ManagedInGitCallout subject="Roles in this tenant" />}

      {/* Info box */}
      <Callout>
        <Text size="caption" color="muted">
          Roles map OIDC role claims to platform scopes. When a human authenticates, {productName}{' '}
          resolves the union of scopes from all matching roles.
        </Text>
      </Callout>

      {error && (
        <Alert variant="error">
          <Icon name="triangle-alert" color="status-error" />
          <Text size="caption" color="status-error">
            {error}
          </Text>
        </Alert>
      )}

      {/* Search + view toggle — card mode only; list mode toolbar is owned by DataTable */}
      {viewMode === 'cards' && (
        <Stack direction="horizontal" align="center" justify="between">
          <Stack asChild grow maxWidth="compact">
            <Input
              placeholder="Search roles..."
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </Stack>
          <ViewToggle viewMode={viewMode} onToggle={setViewMode} />
        </Stack>
      )}

      {/* Content */}
      {viewMode === 'cards' ? (
        filtered.length === 0 ? (
          search ? (
            <EmptyState
              icon="search"
              title="No matches"
              description="No roles match your search. Try a different query."
            />
          ) : (
            <EmptyState
              icon="user-check"
              title="No roles yet"
              description="Roles map OIDC role claims to platform scopes. Create a role to define what permissions a role name grants."
              action={createButton}
            />
          )
        ) : (
          <RoleCardGrid
            roles={filtered}
            onEdit={setEditingRole}
            onDelete={setDeleteCandidate}
            canWrite={canWrite}
            locked={locked}
          />
        )
      ) : (
        <RoleTable
          roles={roles}
          onEdit={setEditingRole}
          onDelete={setDeleteCandidate}
          canWrite={canWrite}
          locked={locked}
          viewToggle={<ViewToggle viewMode={viewMode} onToggle={setViewMode} />}
        />
      )}

      {/* Delete confirmation modal */}
      <ConfirmDialog
        open={!!deleteCandidate}
        title="Delete Role"
        description={
          deleteCandidate
            ? `Remove the role "${deleteCandidate.role}" and all its scope mappings? ${deleteCandidate.budget ? 'This also removes the attached inference limit. ' : ''}This action cannot be undone.`
            : ''
        }
        confirmLabel="Delete"
        size="md"
        confirming={deletingRole === deleteCandidate?.role}
        error={deleteError}
        onConfirm={() => deleteCandidate && void handleDeleteConfirm(deleteCandidate.role)}
        onClose={() => {
          setDeleteCandidate(null);
          setDeleteError(null);
        }}
      />

      {(creating || editingRole) && (
        <RoleWizard
          role={editingRole ?? undefined}
          availableScopes={availableScopes}
          scopeOptions={scopeOptions}
          viewerScopes={viewerScopes}
          integrations={integrations}
          scopesError={scopesError}
          existingRoleNames={roles.map((r) => r.role)}
          onClose={() => {
            setCreating(false);
            setEditingRole(null);
          }}
          onSaved={() => router.refresh()}
        />
      )}
    </Stack>
  );
}

// ── Card grid view ──────────────────────────────────────────────────────────

function RoleCardGrid({
  roles,
  onEdit,
  onDelete,
  canWrite,
  locked,
}: {
  roles: RoleEntry[];
  onEdit: (role: RoleEntry) => void;
  onDelete: (role: RoleEntry) => void;
  canWrite: boolean;
  locked: boolean;
}) {
  return (
    <Grid cols={{ base: 1, sm: 2 }} gap="comfortable">
      {roles.map((role) => {
        const isReserved = role.reserved === true;
        const editable = !isReserved && !managedInGit(isDeclared(role), locked);
        const scopes = role.scopes ?? [];
        return (
          <Card key={role.id} column>
            <CardHeader compact>
              <Stack direction="horizontal" align="center" gap="tight">
                <Text size="caption" mono weight="emphasis">
                  {role.role}
                </Text>
                {isReserved && (
                  <Badge variant="secondary" size="sm">
                    reserved
                  </Badge>
                )}
                {isDeclared(role) && <ManagedInGitBadge repository={role.repository} />}
              </Stack>
            </CardHeader>

            <CardContent grow>
              {scopes.length === 0 ? (
                <Text size="caption" color="muted">
                  No scopes assigned
                </Text>
              ) : (
                <ScopeChipList scopes={scopes} max={8} />
              )}
            </CardContent>

            <CardFooter compact justify="between">
              <Stack direction="horizontal" align="center" gap="snug">
                <Text size="caption" color="subtle">
                  {scopes.length} {scopes.length === 1 ? 'scope' : 'scopes'}
                </Text>
              </Stack>
              {!isReserved && (
                <Stack direction="horizontal" align="center" gap="snug">
                  {role.created_at && (
                    <Text size="caption" color="subtle">
                      Created {fmtDate(role.created_at)}
                    </Text>
                  )}
                  <EventHistoryLink
                    kind="role"
                    id={role.role}
                    iconLabel={'Find events for ' + role.role}
                  />
                  {editable && (
                    <>
                      <PermissionHint
                        allowed={canWrite}
                        scope="platform:roles:write"
                        action="edit roles"
                      >
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          disabled={!canWrite}
                          onClick={() => onEdit(role)}
                          aria-label="Edit role"
                        >
                          <Icon name="edit" size="2xs" />
                        </Button>
                      </PermissionHint>
                      <PermissionHint
                        allowed={canWrite}
                        scope="platform:roles:write"
                        action="delete roles"
                      >
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          disabled={!canWrite}
                          onClick={() => onDelete(role)}
                          aria-label="Delete role"
                        >
                          <Icon name="trash" size="2xs" />
                        </Button>
                      </PermissionHint>
                    </>
                  )}
                </Stack>
              )}
            </CardFooter>
          </Card>
        );
      })}
    </Grid>
  );
}

// ── Table view ──────────────────────────────────────────────────────────────

function RoleTable({
  roles,
  onEdit,
  onDelete,
  canWrite,
  locked,
  viewToggle,
}: {
  roles: RoleEntry[];
  onEdit: (role: RoleEntry) => void;
  onDelete: (role: RoleEntry) => void;
  canWrite: boolean;
  locked: boolean;
  viewToggle: React.ReactNode;
}) {
  const columns = useMemo<DataTableColumn<RoleEntry>[]>(
    () => [
      {
        id: 'role',
        header: 'Role',
        gridWidth: '14rem',
        minWidth: '12rem',
        locked: true,
        sortable: true,
        sortAccessor: (r) => r.role,
        cell: (r) => {
          const isReserved = r.reserved === true;
          return (
            <Stack direction="horizontal" align="center" gap="tight">
              <Text size="caption" mono weight="emphasis">
                {r.role}
              </Text>
              {isReserved && (
                <Badge variant="secondary" size="sm">
                  reserved
                </Badge>
              )}
              {isDeclared(r) && <ManagedInGitBadge repository={r.repository} />}
            </Stack>
          );
        },
      },
      {
        id: 'scopes',
        header: 'Scopes',
        gridWidth: 'minmax(0, 3fr)',
        minWidth: '14rem',
        wrap: true,
        filter: scopeColumnFilter(roles, (r) => r.scopes ?? []),
        cell: (r) => <ScopeChipList scopes={r.scopes ?? []} maxRows={1} />,
      },
      {
        id: 'created',
        header: 'Created',
        gridWidth: '6rem',
        minWidth: '5.5rem',
        sortable: true,
        sortAccessor: (r) => r.created_at ?? '',
        cell: (r) => {
          const isReserved = r.reserved === true;
          return (
            <Text size="caption" color="subtle">
              {!isReserved && r.created_at ? fmtDate(r.created_at) : '—'}
            </Text>
          );
        },
      },
      {
        id: 'actions',
        header: '',
        pinEnd: true,
        locked: true,
        gridWidth: '7rem',
        cell: (r) => {
          if (r.reserved === true) return null;
          return (
            <Stack direction="horizontal" gap="tight">
              <EventHistoryLink kind="role" id={r.role} iconLabel={'Find events for ' + r.role} />
              {!managedInGit(isDeclared(r), locked) && (
                <>
                  <PermissionHint
                    allowed={canWrite}
                    scope="platform:roles:write"
                    action="edit roles"
                  >
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      disabled={!canWrite}
                      onClick={(e) => {
                        e.stopPropagation();
                        onEdit(r);
                      }}
                      aria-label="Edit role"
                    >
                      <Icon name="edit" size="2xs" />
                    </Button>
                  </PermissionHint>
                  <PermissionHint
                    allowed={canWrite}
                    scope="platform:roles:write"
                    action="delete roles"
                  >
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      disabled={!canWrite}
                      onClick={(e) => {
                        e.stopPropagation();
                        onDelete(r);
                      }}
                      aria-label="Delete role"
                    >
                      <Icon name="trash" size="2xs" />
                    </Button>
                  </PermissionHint>
                </>
              )}
            </Stack>
          );
        },
      },
    ],
    [onEdit, onDelete, canWrite, locked, roles],
  );

  return (
    <SmartTable
      tableId="policyRoles"
      data={roles}
      columns={columns}
      getRowKey={(r) => r.id}
      noun="roles"
      searchPlaceholder="Search roles…"
      searchFn={(r, q) =>
        r.role.toLowerCase().includes(q) ||
        (r.scopes ?? []).some((s) => s.toLowerCase().includes(q))
      }
      defaultSortId="role"
      defaultSortDir="asc"
      emptyMessage="No roles yet."
      filteredEmptyMessage="No roles match your search."
      toolbarActions={viewToggle}
    />
  );
}
