'use client';

/** @tier 2 — Inspect assigned permissions in Settings, including API keys, roles and grants. */
import { useMemo, useState } from 'react';
import {
  Badge,
  Button,
  Icon,
  Input,
  Popover,
  PopoverTrigger,
  PopoverContent,
  Separator,
  Stack,
  Text,
  Show,
} from '@runkora/hades';
import { ClampedList } from '../clamped-list';
import type { ScopeOption } from '../scope-option';
import { permissionGroups, type PermissionGroup, type IntegrationInfo } from './permission-model';
import { breakdown, groupIcon, actionPreview, ReviewRow } from './permission-summary';
import { countScopes, ScopeNames } from './permission-changes';

// The builder uses the full vocabulary to label broad access and disambiguate
// integrations. Include retired and qualified names so every assignment is inspectable.
export function assignmentGroups(
  assignments: { scopes?: string[] | null }[],
  vocabulary: ScopeOption[],
  integrations?: IntegrationInfo[],
) {
  const options = new Map(vocabulary.map((option) => [option.scope, option]));
  for (const assignment of assignments) {
    for (const scope of assignment.scopes ?? []) {
      if (!options.has(scope)) options.set(scope, { scope });
    }
  }
  return permissionGroups([...options.values()], integrations);
}

// Build once per vocabulary. Filtering each assignment should only visit its own scopes.
const labelsByGroups = new WeakMap<PermissionGroup[], Map<string, string>>();
function permissionLabels(groups: PermissionGroup[]) {
  const cached = labelsByGroups.get(groups);
  if (cached) return cached;
  const labels = new Map<string, string>();
  for (const group of groups) {
    for (const section of group.sections) {
      for (const table of section.tables) {
        for (const row of table.rows) {
          for (const [action, option] of Object.entries(row.cells)) {
            labels.set(
              option.scope,
              [group.label, section.label, row.label, action].join(' ').toLowerCase(),
            );
          }
        }
      }
    }
  }
  labelsByGroups.set(groups, labels);
  return labels;
}

function scopeMatches(groups: PermissionGroup[], query: string) {
  const term = query.trim().toLowerCase();
  const labels = permissionLabels(groups);
  return (scope: string) =>
    scope.toLowerCase().includes(term) || !!labels.get(scope)?.includes(term);
}

export function permissionMatches(groups: PermissionGroup[], scopes: string[], query: string) {
  return scopes.some(scopeMatches(groups, query));
}

export function PermissionPreview({
  name,
  scopes: assigned,
  groups: available,
  description,
}: {
  name: string;
  scopes: string[];
  groups: PermissionGroup[];
  description?: string | undefined;
}) {
  const [query, setQuery] = useState('');
  const scopes = useMemo(() => [...new Set(assigned)], [assigned]);
  const groups = useMemo(
    () => breakdown(available, scopes).filter((g) => g.names.length),
    [available, scopes],
  );
  const term = query.trim().toLowerCase();
  const results = term ? scopes.filter(scopeMatches(available, term)) : [];
  const first = groups[0];
  if (!first)
    return (
      <Text size="caption" color="muted">
        No permissions assigned
      </Text>
    );
  return (
    <Stack direction="horizontal" align="center" justify="between" gap="snug" minWidth="none">
      <Stack minWidth="none" grow style={{ overflowWrap: 'anywhere' }}>
        {groups.length === 1 ? (
          <Stack direction="horizontal" gap="snug" align="center" minWidth="none" wrap>
            <Badge variant="elevated" size="sm">
              <Icon name={groupIcon(first.group.id)} size="2xs" />
              {first.group.label}
            </Badge>
            <Text size="caption" color="muted">
              {actionPreview(first.actions)}
            </Text>
          </Stack>
        ) : (
          <>
            <Show below="sm">
              <Text size="caption" color="muted">
                {groups
                  .slice(0, 2)
                  .map((g) => g.group.label + ' (' + g.names.length + ')')
                  .join(' · ')}
                {groups.length > 2 ? ' +' + (groups.length - 2) : ''}
              </Text>
            </Show>
            <Show above="sm">
              <ClampedList
                items={groups}
                getKey={(g) => g.group.id}
                noun="groups"
                maxRows={1}
                renderItem={({ group, names }) => (
                  <Badge size="sm" variant="elevated">
                    <Icon name={groupIcon(group.id)} size="2xs" />
                    {group.label} {names.length}
                  </Badge>
                )}
              />
            </Show>
          </>
        )}
      </Stack>
      <Stack shrink={false}>
        <Popover onOpenChange={() => setQuery('')}>
          <PopoverTrigger asChild>
            <Button
              variant="ghost"
              size="sm"
              aria-label={'Inspect ' + name + ', ' + countScopes(scopes.length)}
              onClick={(e) => e.stopPropagation()}
            >
              {countScopes(scopes.length)}
              <Icon name="chevron-down" size="2xs" />
            </Button>
          </PopoverTrigger>
          <PopoverContent
            wide
            variant="select"
            align="end"
            collisionPadding={12}
            aria-label={'Permissions for ' + name}
            onClick={(e) => e.stopPropagation()}
            style={{
              maxHeight: 'min(28rem, var(--radix-popover-content-available-height))',
              overflowY: 'auto',
              overflowWrap: 'anywhere',
            }}
          >
            {/* The popover provides the hover gutter. Only the header and rows add an inset. */}
            <Stack padding="snug" gap="snug">
              <Text size="supporting" weight="strong">
                {name}
              </Text>
              {description && (
                <Text size="supporting" color="muted">
                  {description}
                </Text>
              )}
              <Input
                type="search"
                aria-label="Search scopes"
                placeholder="Search scopes…"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
              {term && (
                <Text size="caption" color="muted" role="status">
                  {results.length} of {countScopes(scopes.length)}
                </Text>
              )}
            </Stack>
            {term ? (
              <Stack paddingInline="snug" paddingBottom="snug">
                {results.length ? (
                  <ScopeNames names={results} />
                ) : (
                  <Text size="caption">No matching scopes</Text>
                )}
              </Stack>
            ) : (
              groups.map(({ group, actions, names }) => (
                <Stack key={group.id} gap="none">
                  <Separator />
                  <ReviewRow
                    inPopover
                    title={group.label}
                    icon={groupIcon(group.id)}
                    description={actionPreview(actions)}
                    count={names.length}
                  >
                    {actions.map((a) => (
                      <Stack key={a.names[0]} gap="snug">
                        {actions.length > 1 && (
                          <Text size="caption" weight="strong">
                            {a.action} · {countScopes(a.names.length)}
                          </Text>
                        )}
                        <ScopeNames names={a.names} />
                      </Stack>
                    ))}
                  </ReviewRow>
                </Stack>
              ))
            )}
          </PopoverContent>
        </Popover>
      </Stack>
    </Stack>
  );
}
