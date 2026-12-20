'use client';

import { useMemo, useState } from 'react';
import {
  CopyButton,
  Callout,
  Badge,
  Code,
  Card,
  CardContent,
  Heading,
  Input,
  Stack,
  Text,
  TableRoot,
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
  EmptyState,
} from '@runkora/hades';
import type { ScopeEntryWithUsage } from '../_types';
import { FilterChip, ScopeChip } from '@runkora/components';
import { useCompactTable } from '@runkora/components/use-compact-table';
import { PolicyLoadError } from './policy-load-error';

interface VocabularyTabProps {
  initialScopes: ScopeEntryWithUsage[];
  initialError: string | null;
}

interface ScopeGroup {
  resourceType: string;
  scopes: ScopeEntryWithUsage[];
}

function groupScopes(scopes: ScopeEntryWithUsage[]): ScopeGroup[] {
  const map = new Map<string, ScopeEntryWithUsage[]>();
  for (const scope of scopes) {
    if (!map.has(scope.resource_type)) map.set(scope.resource_type, []);
    map.get(scope.resource_type)!.push(scope);
  }
  return Array.from(map.entries())
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([resourceType, groupScopes]) => ({ resourceType, scopes: groupScopes }));
}

export function VocabularyTab({ initialScopes, initialError }: VocabularyTabProps) {
  return (
    <Stack gap="comfortable" minWidth="none">
      <Stack gap="none">
        <Heading variant="title">Scope reference</Heading>
        <Text size="supporting" color="muted">
          Find scope identifiers and see how many roles and direct grants use them.
        </Text>
      </Stack>
      {initialError ? (
        <PolicyLoadError message={initialError} />
      ) : (
        <ScopeDirectory initialScopes={initialScopes} />
      )}
    </Stack>
  );
}

function ScopeDirectory({ initialScopes }: { initialScopes: ScopeEntryWithUsage[] }) {
  const { ref, compact } = useCompactTable(704);
  const [search, setSearch] = useState('');
  const [activeFilter, setActiveFilter] = useState('all');

  const resourceTypes = useMemo(() => {
    const counts = new Map<string, number>();
    for (const s of initialScopes) {
      counts.set(s.resource_type, (counts.get(s.resource_type) ?? 0) + 1);
    }
    return Array.from(counts.entries()).sort(([a], [b]) => a.localeCompare(b));
  }, [initialScopes]);

  const filtered = useMemo(() => {
    let result = initialScopes;
    if (activeFilter !== 'all') {
      result = result.filter((s) => s.resource_type === activeFilter);
    }
    if (search) {
      const q = search.toLowerCase();
      result = result.filter(
        (s) =>
          s.scope.toLowerCase().includes(q) || (s.description?.toLowerCase().includes(q) ?? false),
      );
    }
    return result;
  }, [initialScopes, search, activeFilter]);

  const groups = useMemo(() => groupScopes(filtered), [filtered]);

  return (
    <Stack ref={ref} minWidth="none" gap="comfortable" style={{ overflowWrap: 'anywhere' }}>
      <Callout>
        <Text size="caption" color="muted">
          Scopes use the format <Code>resource:path:action</Code>. For example,{' '}
          <Code>mcp:github:read</Code> and <Code>mcp:github:write</Code> are separate permissions.
        </Text>
      </Callout>

      {/* Search */}
      <Stack asChild maxWidth="compact">
        <Input
          type="text"
          aria-label="Filter scopes"
          placeholder="Filter scopes…"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
      </Stack>

      {/* Filter chips */}
      <Stack direction="horizontal" align="center" justify="between" wrap>
        <Stack direction="horizontal" align="center" gap="snug" wrap>
          <FilterChip
            label="All"
            count={initialScopes.length}
            active={activeFilter === 'all'}
            onClick={() => setActiveFilter('all')}
          />
          {resourceTypes.map(([type, count]) => (
            <FilterChip
              key={type}
              label={type}
              count={count}
              mono
              active={activeFilter === type}
              onClick={() => setActiveFilter(type)}
            />
          ))}
        </Stack>
        <Text size="caption" color="subtle">
          {filtered.length} of {initialScopes.length} scopes
        </Text>
      </Stack>

      {/* Grouped tables */}
      {groups.length === 0 ? (
        search || activeFilter !== 'all' ? (
          <EmptyState
            icon="search"
            title="No matches"
            description="No scopes match your current filters. Try adjusting your search or selecting a different resource type."
          />
        ) : (
          <EmptyState
            icon="library"
            title="No scopes registered"
            description="Scopes appear here when services register their routes."
          />
        )
      ) : (
        groups.map((group) => (
          <Stack key={group.resourceType}>
            {/* Group header */}
            <Stack direction="horizontal" align="center" gap="snug" marginBottom="snug">
              <Text size="supporting" color="accent" mono weight="strong">
                {group.resourceType}
              </Text>
              <Text size="caption" color="subtle">
                {group.scopes.length} {group.scopes.length === 1 ? 'scope' : 'scopes'}
              </Text>
            </Stack>

            {/* Group table */}
            <Card column>
              <CardContent flush>
                <TableRoot>
                  {/* Every group is its own table, so the layout is fixed and the widths are
                      declared once here: otherwise each group sizes its columns from its own
                      content and the splits differ. Scope takes what the others leave. */}
                  <Table style={{ tableLayout: 'fixed' }}>
                    {compact ? (
                      <TableHeader>
                        <TableRow>
                          <TableHead>Scope and usage</TableHead>
                        </TableRow>
                      </TableHeader>
                    ) : (
                      <>
                        <colgroup>
                          <col />
                          <col style={{ width: '30%' }} />
                          <col style={{ width: '10rem' }} />
                          {/* 28px copy target plus the table's 16px end inset. */}
                          <col style={{ width: '2.75rem' }} />
                        </colgroup>
                        <TableHeader>
                          <TableRow>
                            <TableHead>Scope</TableHead>
                            <TableHead>Description</TableHead>
                            <TableHead align="right">Used in</TableHead>
                            <TableHead srOnly>Copy</TableHead>
                          </TableRow>
                        </TableHeader>
                      </>
                    )}
                    <TableBody>
                      {group.scopes.map((scope) => (
                        <TableRow key={scope.scope}>
                          <ScopeCells compact={compact} scope={scope} />
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </TableRoot>
              </CardContent>
            </Card>
          </Stack>
        ))
      )}
    </Stack>
  );
}

function ScopeCells({ compact, scope }: { compact: boolean; scope: ScopeEntryWithUsage }) {
  const copy = <CopyButton value={scope.scope} label={`Copy ${scope.scope}`} />;
  if (compact)
    return (
      <TableCell>
        <Stack gap="snug">
          <Stack direction="horizontal" align="center" justify="between">
            <Text size="supporting" weight="emphasis" mono>
              {scope.scope}
            </Text>
            <Stack shrink={false}>{copy}</Stack>
          </Stack>
          {scope.description && (
            <Text size="supporting" color="muted">
              {scope.description}
            </Text>
          )}
          <ScopeUsage scope={scope} />
        </Stack>
      </TableCell>
    );
  return (
    <>
      <TableCell>
        <Stack direction="horizontal" minWidth="none">
          <Stack align="stretch" minWidth="none" overflow="hidden">
            <ScopeChip scope={scope.scope} />
          </Stack>
        </Stack>
      </TableCell>
      <TableCell>
        <Text size="caption" color="muted">
          {scope.description || '—'}
        </Text>
      </TableCell>
      <TableCell>
        <ScopeUsage scope={scope} alignEnd />
      </TableCell>
      <TableCell style={{ paddingInlineStart: 0 }}>{copy}</TableCell>
    </>
  );
}

function ScopeUsage({ scope, alignEnd }: { scope: ScopeEntryWithUsage; alignEnd?: boolean }) {
  return (
    <Stack
      direction="horizontal"
      align="center"
      justify={alignEnd ? 'end' : 'start'}
      gap="tight"
      wrap
    >
      <UsagePill count={scope.grant_count} label={scope.grant_count === 1 ? 'grant' : 'grants'} />
      <UsagePill count={scope.role_count} label={scope.role_count === 1 ? 'role' : 'roles'} />
    </Stack>
  );
}

function UsagePill({ count, label }: { count: number; label: string }) {
  return (
    <Badge variant={count > 0 ? 'elevated' : 'muted'} size="sm">
      {count} {label}
    </Badge>
  );
}
