'use client';

import type { IntegrationInfo, PermissionGroup } from '@runkora/components';
import { assignmentGroups, permissionMatches, PermissionPreview } from '@runkora/components';
import { assignmentPagination } from '../_utils/collection-page-size';
import { useCompactTable } from '@runkora/components/use-compact-table';
import { ActiveScopes, useAssignmentFilter } from './assignment-filter';
import type { DataTableServerFilter } from '@runkora/hades';
import { DeleteAssignmentDialog } from './delete-assignment-dialog';
import { PolicyLoadError } from './policy-load-error';
import React, { useCallback, useMemo, useState } from 'react';
import { useRouter } from 'next/navigation';
import {
  Callout,
  Button,
  Card,
  Grid,
  Icon,
  Input,
  Stack,
  Text,
  PageSectionHeader,
  EmptyState,
} from '@runkora/hades';
import { AssignmentPagination, useAssignmentPage } from '@runkora/components/assignment-pagination';
import { SmartTable } from '@runkora/components';
import type { DataTableColumn, ScopeOption } from '@runkora/components';
import type {
  PATAttributionEntry,
  PATGrantAttribution,
} from '@runkora/server/services/tokens-server';
import type { Grant, PrincipalType } from '../_types';
import { resolveGrantIdentity } from '../_utils/grant-identity';
import type { GrantSource } from '../_utils/grant-identity';
import { isGrantEditable } from '../_utils/grant-owner';

import { deleteGrantAction } from '../_actions/grants';
import { useHasScope } from '../../_components/permissions-provider';
import { fmtDate } from '@runkora/utils';
import { PrincipalBadge, principalLabel } from '@runkora/components';
import { FilterChip } from '@runkora/components';
import { GrantWizard } from './grant-wizard';
import { GrantDetailModal, GrantSummary } from './grant-detail-modal';
import { GrantReviewLinks } from './grant-review-links';
import { GrantOwnerLink } from './grant-owner-link';
import { ViewToggle } from '@runkora/components';
import { PermissionHint } from '@runkora/components';

const PRINCIPAL_TYPES: PrincipalType[] = ['AGENT', 'HUMAN', 'PAT', 'SERVICE'];

function grantMatches(
  g: Grant,
  q: string,
  patAttribution: Record<string, PATGrantAttribution>,
  userAttribution: Record<string, PATAttributionEntry>,
  sources: Record<string, GrantSource>,
  groups: PermissionGroup[],
): boolean {
  const identity = resolveGrantIdentity(g, patAttribution, userAttribution, sources);
  return (
    identity.primary.toLowerCase().includes(q) ||
    (identity.email?.toLowerCase().includes(q) ?? false) ||
    (identity.ownerName?.toLowerCase().includes(q) ?? false) ||
    (identity.ownerEmail?.toLowerCase().includes(q) ?? false) ||
    g.principal_id.toLowerCase().includes(q) ||
    g.principal_type.toLowerCase().includes(q) ||
    principalLabel(g.principal_type).toLowerCase().includes(q) ||
    (g.principal_type === 'HUMAN' && q === 'people') ||
    permissionMatches(groups, g.scopes, q)
  );
}

// ── Props ────────────────────────────────────────────────────────────────────

interface GrantsTabProps {
  initialGrants: Grant[];
  availableScopes: string[];
  /** Effective permissions of the administrator making the change. */
  viewerScopes?: string[];
  integrations?: IntegrationInfo[];
  scopesError?: string | null;
  /** The vocabulary entries behind `availableScopes`, so the wizard can group and describe them. */
  scopeOptions?: ScopeOption[];
  patAttribution: Record<string, PATGrantAttribution>;
  userAttribution: Record<string, PATAttributionEntry>;
  /** The trigger source behind each `trigger-source:<id>` principal. */
  sourceAttribution?: Record<string, GrantSource>;
  initialError: string | null;
  limit: number;
}

const NO_SOURCES: Record<string, GrantSource> = {};

// ── Component ────────────────────────────────────────────────────────────────

export function GrantsTab({
  initialGrants,
  availableScopes,
  scopeOptions,
  integrations,
  viewerScopes,
  scopesError,
  patAttribution,
  userAttribution,
  sourceAttribution = NO_SOURCES,
  initialError,
  limit,
}: GrantsTabProps) {
  const router = useRouter();
  const canWrite = useHasScope('platform:grants:write');
  const directory = useHasScope('identity:users:read');
  const canCreate = canWrite && directory && !scopesError;
  const page = useAssignmentPage('page');
  const grants = initialGrants;
  const { ref, compact } = useCompactTable(880);
  const [preferredView, setViewMode] = useState<'cards' | 'list'>('cards');
  const viewMode = compact ? 'cards' : preferredView;
  const toggle = compact ? null : <ViewToggle viewMode={viewMode} onToggle={setViewMode} />;
  const [search, setSearch] = useState('');
  const [typeFilter, setTypeFilter] = useState<PrincipalType | 'all'>('all');
  const [editing, setEditing] = useState<Grant | null>(null);
  const [creating, setCreating] = useState(false);
  const [selectedGrant, setSelectedGrant] = useState<Grant | null>(null);
  const [deleteCandidate, setDeleteCandidate] = useState<Grant | null>(null);
  const [deletingId, setDeletingId] = useState<string | null>(null);
  const [deleteError, setDeleteError] = useState<string | null>(null);

  const typeCounts = useMemo(() => {
    const counts: Record<string, number> = {};
    for (const g of grants) {
      counts[g.principal_type] = (counts[g.principal_type] ?? 0) + 1;
    }
    return counts;
  }, [grants]);

  const groups = useMemo(
    () =>
      assignmentGroups(
        grants,
        scopeOptions?.length ? scopeOptions : availableScopes.map((scope) => ({ scope })),
        integrations,
      ),
    [grants, availableScopes, scopeOptions, integrations],
  );
  const [filteredPage, setFilteredPage] = useState(1);
  const { column: scopeFilter, matches } = useAssignmentFilter(grants, setFilteredPage);
  const filtered = useMemo(() => {
    let result = matches;
    if (typeFilter !== 'all') {
      result = result.filter((g) => g.principal_type === typeFilter);
    }
    const q = search.trim().toLowerCase();
    if (q) {
      result = result.filter((g) =>
        grantMatches(g, q, patAttribution, userAttribution, sourceAttribution, groups),
      );
    }
    return result;
  }, [matches, search, typeFilter, patAttribution, userAttribution, sourceAttribution, groups]);

  const handleDeleteConfirm = useCallback(
    async (id: string) => {
      setDeletingId(id);
      setDeleteError(null);
      const result = await deleteGrantAction(id);
      if (result.ok) {
        setDeleteCandidate(null);
        setDeletingId(null);
        router.refresh();
      } else {
        setDeleteError(result.message);
        setDeletingId(null);
      }
    },
    [router],
  );

  const filtering = Boolean(search.trim()) || typeFilter !== 'all' || scopeFilter.selected.size > 0;
  const currentPage = Math.min(
    filtering ? filteredPage : page,
    Math.max(1, Math.ceil(filtered.length / limit)),
  );
  const visible = filtered.slice((currentPage - 1) * limit, currentPage * limit);
  const changeSearch = (value: string) => {
    setSearch(value);
    setFilteredPage(1);
  };
  const changeType = (value: typeof typeFilter) => {
    setTypeFilter(value);
    setFilteredPage(1);
  };

  const createButton = (
    <PermissionHint
      allowed={canWrite && directory}
      scope={canWrite ? 'identity:users:read' : 'platform:grants:write'}
      action={canWrite ? 'choose a person from the directory' : 'create grants'}
    >
      <Button size="sm" disabled={!canCreate} onClick={() => setCreating(true)}>
        <Icon name="plus" />
        Create grant
      </Button>
    </PermissionHint>
  );

  return (
    <Stack ref={ref} gap="comfortable">
      <PageSectionHeader
        title="Direct grants"
        description="Manage access for people here. Edit other grants on the agent, trigger or API key."
        action={initialError ? undefined : createButton}
      />
      {initialError ? (
        <PolicyLoadError message={initialError} />
      ) : (
        <>
          {canWrite && !directory && (
            <Callout>
              <Text size="caption" color="muted">
                Creating a grant requires directory access. You can still edit or delete existing
                grants for people.
              </Text>
            </Callout>
          )}
          {scopesError && <PolicyLoadError message={scopesError} />}
          {viewMode === 'cards' && <ActiveScopes column={scopeFilter} />}
          {viewMode === 'cards' && (
            <Stack direction="horizontal" align="center" justify="between">
              <Stack asChild grow maxWidth="compact">
                <Input
                  placeholder="Search grants…"
                  value={search}
                  onChange={(e) => changeSearch(e.target.value)}
                />
              </Stack>
              {toggle}
            </Stack>
          )}
          <Stack direction="horizontal" align="center" justify="between" gap="snug" wrap>
            <Stack direction="horizontal" align="center" gap="snug" wrap>
              <FilterChip
                label="All"
                count={grants.length}
                active={typeFilter === 'all'}
                onClick={() => changeType('all')}
              />
              {PRINCIPAL_TYPES.map((type) => (
                <FilterChip
                  key={type}
                  label={type === 'HUMAN' ? 'People' : principalLabel(type) + 's'}
                  count={typeCounts[type] ?? 0}
                  active={typeFilter === type}
                  onClick={() => changeType(type)}
                />
              ))}
            </Stack>
            <Text size="caption" color="subtle">
              {filtering ? filtered.length + ' of ' : ''}
              {grants.length} {grants.length === 1 ? 'grant' : 'grants'}
            </Text>
          </Stack>

          {/* Content */}
          {viewMode === 'cards' ? (
            filtered.length === 0 ? (
              filtering ? (
                <EmptyState
                  icon="search"
                  title="No matches"
                  description="No grants match your current filters. Try adjusting your search or clearing the filter."
                />
              ) : (
                <EmptyState
                  icon="shield-check"
                  title="No grants yet"
                  description="Direct grants give a person permissions independently of their roles."
                />
              )
            ) : (
              <GrantCardGrid
                onSelect={setSelectedGrant}
                groups={groups}
                grants={visible}
                patAttribution={patAttribution}
                userAttribution={userAttribution}
                sources={sourceAttribution}
                onEdit={setEditing}
                onDelete={setDeleteCandidate}
                canWrite={canWrite}
              />
            )
          ) : (
            <GrantTable
              limit={limit}
              key={typeFilter}
              filteredByType={typeFilter !== 'all'}
              groups={groups}
              grants={filtered}
              patAttribution={patAttribution}
              userAttribution={userAttribution}
              sources={sourceAttribution}
              onSelect={setSelectedGrant}
              onEdit={setEditing}
              onDelete={setDeleteCandidate}
              canWrite={canWrite}
              scopeFilter={scopeFilter}
              viewToggle={toggle}
              search={search}
              changeSearch={changeSearch}
            />
          )}

          {viewMode === 'cards' && (
            <AssignmentPagination
              page={currentPage}
              limit={limit}
              total={filtered.length}
              onPageChange={filtering ? setFilteredPage : undefined}
            />
          )}
        </>
      )}

      {/* Delete confirmation modal */}
      <DeleteAssignmentDialog
        open={!!deleteCandidate}
        title="Delete grant"
        description={`This removes the permissions assigned by this grant. Other grants or roles may still provide access. ${deleteCandidate?.budget ? 'The attached inference limit will also be removed. ' : ''}This action cannot be undone.`}
        confirming={deletingId === deleteCandidate?.id}
        error={deleteError}
        onConfirm={() => deleteCandidate && void handleDeleteConfirm(deleteCandidate.id)}
        onClose={() => {
          setDeleteCandidate(null);
          setDeleteError(null);
        }}
      >
        {deleteCandidate && (
          <GrantSummary
            grant={deleteCandidate}
            identity={resolveGrantIdentity(
              deleteCandidate,
              patAttribution,
              userAttribution,
              sourceAttribution,
            )}
            groups={groups}
          />
        )}
      </DeleteAssignmentDialog>

      <GrantDetailModal
        groups={groups}
        grant={selectedGrant}
        identity={
          selectedGrant
            ? resolveGrantIdentity(
                selectedGrant,
                patAttribution,
                userAttribution,
                sourceAttribution,
              )
            : null
        }
        source={selectedGrant ? sourceAttribution[selectedGrant.principal_id] : undefined}
        onClose={() => setSelectedGrant(null)}
      />

      {(creating || editing) && (
        <GrantWizard
          grant={editing ?? undefined}
          owner={editing ? userAttribution[editing.principal_id] : undefined}
          availableScopes={availableScopes}
          scopeOptions={scopeOptions}
          viewerScopes={viewerScopes}
          integrations={integrations}
          scopesError={scopesError}
          onClose={() => {
            setCreating(false);
            setEditing(null);
          }}
          onSaved={() => router.refresh()}
        />
      )}
    </Stack>
  );
}

function GrantActions({
  grant,
  canWrite,
  onEdit,
  onDelete,
}: {
  grant: Grant;
  canWrite: boolean;
  onEdit: (grant: Grant) => void;
  onDelete: (grant: Grant) => void;
}) {
  return (
    <Stack
      direction="horizontal"
      align="center"
      gap="tight"
      onClick={(event) => event.stopPropagation()}
    >
      <PermissionHint allowed={canWrite} scope="platform:grants:write" action="edit grants">
        <Button
          variant="ghost"
          size="icon-sm"
          disabled={!canWrite}
          onClick={() => onEdit(grant)}
          aria-label="Edit grant"
        >
          <Icon name="edit" size="2xs" />
        </Button>
      </PermissionHint>
      <PermissionHint allowed={canWrite} scope="platform:grants:write" action="delete grants">
        <Button
          variant="ghost"
          size="icon-sm"
          disabled={!canWrite}
          onClick={() => onDelete(grant)}
          aria-label="Delete grant"
        >
          <Icon name="trash" size="2xs" />
        </Button>
      </PermissionHint>
    </Stack>
  );
}

// ── Card grid view ──────────────────────────────────────────────────────────

interface GrantViewProps {
  grants: Grant[];
  onSelect: (grant: Grant) => void;
  groups: PermissionGroup[];
  patAttribution: Record<string, PATGrantAttribution>;
  userAttribution: Record<string, PATAttributionEntry>;
  sources: Record<string, GrantSource>;
  onEdit: (grant: Grant) => void;
  onDelete: (grant: Grant) => void;
  canWrite: boolean;
}

function GrantCardGrid({
  onSelect,
  grants,
  groups,
  patAttribution,
  userAttribution,
  sources,
  onEdit,
  onDelete,
  canWrite,
}: GrantViewProps) {
  return (
    <Grid cols={{ base: 1, sm: 2 }} gap="comfortable">
      {grants.map((grant) => {
        const identity = resolveGrantIdentity(grant, patAttribution, userAttribution, sources);
        const owner = [identity.ownerName, identity.ownerEmail].filter(Boolean).join(' · ');
        const secondary =
          identity.email ||
          owner ||
          (identity.rawId !== identity.primary ? identity.rawId : undefined);
        return (
          <Card key={grant.id} column>
            <Stack gap="cozy" padding="comfortable" minWidth="none">
              <Stack direction="horizontal" align="center" justify="between" gap="snug">
                <Stack minWidth="none" gap="tight">
                  <Stack direction="horizontal" align="center" gap="snug" minWidth="none">
                    <PrincipalBadge type={grant.principal_type} />
                    <Text
                      size="supporting"
                      mono={grant.principal_type !== 'HUMAN'}
                      weight="strong"
                      title={identity.primary}
                      truncate
                    >
                      {identity.primary}
                    </Text>
                  </Stack>
                  {secondary && (
                    <Text size="caption" color="muted" truncate title={secondary}>
                      {secondary}
                    </Text>
                  )}
                </Stack>
                <Stack direction="horizontal" align="center" gap="tight" shrink={false}>
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    aria-label={'View details for ' + identity.primary}
                    title="Grant details"
                    onClick={() => onSelect(grant)}
                  >
                    <Icon name="info" size="2xs" />
                  </Button>
                  {isGrantEditable(grant) && (
                    <GrantActions
                      grant={grant}
                      canWrite={canWrite}
                      onEdit={onEdit}
                      onDelete={onDelete}
                    />
                  )}
                </Stack>
              </Stack>
              <PermissionPreview groups={groups} scopes={grant.scopes} name={identity.primary} />
              <Stack direction="horizontal" justify="between" gap="snug" align="center" wrap>
                <GrantReviewLinks grant={grant} />
                {!isGrantEditable(grant) && (
                  <GrantOwnerLink
                    grant={grant}
                    patOwnerId={identity.ownerId}
                    source={sources[grant.principal_id]}
                  />
                )}
              </Stack>
            </Stack>
          </Card>
        );
      })}
    </Grid>
  );
}

// ── Table view ──────────────────────────────────────────────────────────────

function GrantTable({
  limit,
  filteredByType,
  grants,
  groups,
  patAttribution,
  userAttribution,
  sources,
  onSelect,
  onEdit,
  onDelete,
  canWrite,
  viewToggle,
  scopeFilter,
  search,
  changeSearch,
}: GrantViewProps & {
  filteredByType: boolean;
  limit: number;
  viewToggle: React.ReactNode;
  scopeFilter: DataTableServerFilter;
  search: string;
  changeSearch: (value: string) => void;
}) {
  const columns = useMemo<DataTableColumn<Grant>[]>(
    () => [
      {
        id: 'principal',
        header: 'Recipient',
        minWidth: '7rem',
        gridWidth: 'minmax(0, 2fr)',
        locked: true,
        sortable: true,
        sortAccessor: (g) =>
          resolveGrantIdentity(g, patAttribution, userAttribution, sources).primary,
        cell: (g) => {
          const identity = resolveGrantIdentity(g, patAttribution, userAttribution, sources);
          return (
            <Stack gap="none">
              <Text size="caption" mono={g.principal_type !== 'HUMAN'} weight="emphasis">
                {identity.primary}
              </Text>
              {identity.email && (
                <Text size="caption" color="muted">
                  {identity.email}
                </Text>
              )}
              {identity.ownerName && (
                <Text size="caption" color="muted">
                  {identity.ownerEmail
                    ? `${identity.ownerName} · ${identity.ownerEmail}`
                    : identity.ownerName}
                </Text>
              )}
            </Stack>
          );
        },
      },
      {
        id: 'id',
        header: 'ID',
        minWidth: '5rem',
        gridWidth: 'minmax(0, 1.2fr)',
        cell: (g) => {
          const { rawId, primary } = resolveGrantIdentity(
            g,
            patAttribution,
            userAttribution,
            sources,
          );
          const id = rawId ?? primary;
          return (
            <Stack noWrap>
              <Text size="caption" color="subtle" mono>
                {id}
              </Text>
            </Stack>
          );
        },
      },
      {
        id: 'type',
        header: 'Type',
        minWidth: '4.5rem',
        gridWidth: '6rem',
        sortable: true,
        sortAccessor: (g) => g.principal_type,
        cell: (g) => <PrincipalBadge type={g.principal_type} />,
      },
      {
        id: 'scopes',
        header: 'Permissions',
        minWidth: '16rem',
        gridWidth: 'minmax(0, 3fr)',
        wrap: true,
        filter: scopeFilter,
        cell: (g) => (
          <PermissionPreview
            groups={groups}
            name={resolveGrantIdentity(g, patAttribution, userAttribution, sources).primary}
            scopes={g.scopes}
          />
        ),
      },
      {
        id: 'created',
        header: 'Created',
        minWidth: '5.5rem',
        gridWidth: '6rem',
        sortable: true,
        sortAccessor: (g) => g.created_at,
        cell: (g) => (
          <Stack noWrap>
            <Text size="caption" color="subtle">
              {fmtDate(g.created_at)}
            </Text>
          </Stack>
        ),
      },
      {
        id: 'actions',
        header: '',
        pinEnd: true,
        locked: true,
        gridWidth: '7rem',
        cell: (g) =>
          isGrantEditable(g) ? (
            <GrantActions grant={g} canWrite={canWrite} onEdit={onEdit} onDelete={onDelete} />
          ) : (
            <GrantOwnerLink
              grant={g}
              patOwnerId={patAttribution[g.principal_id]?.owner?.id}
              source={sources[g.principal_id]}
            />
          ),
      },
    ],
    [onEdit, onDelete, canWrite, patAttribution, userAttribution, sources, scopeFilter, groups],
  );

  return (
    <SmartTable
      tableId="policyGrants"
      data={grants}
      columns={columns}
      getRowKey={(g) => g.id}
      noun="grants"
      onRowClick={onSelect}
      rowLabel={(g) =>
        `View details for ${resolveGrantIdentity(g, patAttribution, userAttribution, sources).primary}`
      }
      searchPlaceholder="Search grants…"
      searchQuery={search}
      onSearchChange={changeSearch}
      pagination={assignmentPagination(grants.length, limit)}
      defaultSortId="principal"
      defaultSortDir="asc"
      emptyMessage={filteredByType ? 'No grants match your filters.' : 'No grants yet.'}
      filteredEmptyMessage="No grants match your filters."
      toolbarActions={viewToggle}
    />
  );
}
