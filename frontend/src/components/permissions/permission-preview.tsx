'use client';

/** @tier 2 — Inspect the permissions assigned to roles and direct grants. */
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
import { permissionGroups, type IntegrationInfo } from './permission-model';
import { breakdown, groupIcon, actionPreview, ReviewRow } from './permission-summary';
import { countScopes, ScopeNames } from './permission-changes';

export function PermissionPreview({
  name,
  scopes: assigned,
  scopeOptions,
  integrations,
  description,
}: {
  name: string;
  scopes: string[];
  scopeOptions?: ScopeOption[] | undefined;
  integrations?: IntegrationInfo[] | undefined;
  description?: string | undefined;
}) {
  const [query, setQuery] = useState('');
  // Inspect stored scopes, including retired names. Never add requirements from today's policy.
  const scopes = useMemo(() => [...new Set(assigned)], [assigned]);
  const groups = useMemo(() => {
    const selected = new Map<string, ScopeOption>(scopes.map((scope) => [scope, { scope }]));
    for (const option of scopeOptions ?? []) {
      if (selected.has(option.scope)) selected.set(option.scope, option);
    }
    return breakdown(permissionGroups([...selected.values()], integrations), scopes);
  }, [scopes, scopeOptions, integrations]);
  const term = query.trim().toLowerCase();
  const results = term ? scopes.filter((s) => s.toLowerCase().includes(term)) : [];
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
              aria-label={'Inspect ' + name}
              aria-description={countScopes(scopes.length)}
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
