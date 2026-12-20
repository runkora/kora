'use client';
/** @tier 3 — Inspect the scopes returned by the caller's access explanation. */
import { Fragment, useMemo, useState } from 'react';
import { Card, Input, Separator, Stack, Text } from '@runkora/hades';
import { scopeOptionsFor } from '@runkora/components/scope-option';
import {
  coveringScope,
  permissionGroups,
  type IntegrationInfo,
} from '@runkora/components/permissions/permission-model';
import {
  ReviewRow,
  groupIcon,
  previewLabels,
} from '@runkora/components/permissions/permission-summary';
import type { PermissionSource } from './access-summary';

interface Props {
  scopes: string[];
  entries?: Parameters<typeof scopeOptionsFor>[1];
  integrations?: IntegrationInfo[];
  sources: PermissionSource[];
}

export function PermissionLibrary({ scopes, entries, integrations, sources }: Props) {
  const [search, setSearch] = useState('');
  const groups = useMemo(
    () => permissionGroups(scopeOptionsFor(scopes, entries ?? []), integrations),
    [scopes, entries, integrations],
  );
  const labelsByScope = useMemo(() => {
    const holders = sources.map((source) => ({
      scopes: new Set(source.scopes),
      label: (source.kind === 'Grant' ? 'Direct grant · ' : 'Role · ') + source.name,
    }));
    return new Map(
      scopes.map((scope) => [
        scope,
        holders
          .filter((source) => source.scopes.has(scope) || coveringScope(scope, source.scopes))
          .map((source) => source.label),
      ]),
    );
  }, [scopes, sources]);
  const terms = search.trim().toLowerCase().split(/\s+/);
  if (!scopes.length)
    return (
      <Text size="supporting" color="muted">
        No permissions granted.
      </Text>
    );
  const results = groups.flatMap((group) => {
    const matches = group.sections.flatMap((section) =>
      section.tables.flatMap((table) =>
        table.rows.flatMap((row) =>
          Object.entries(row.cells).flatMap(([action, option]) => {
            const { scope, description } = option;
            const labels = labelsByScope.get(scope) ?? [];
            const name = [group.id === 'integrations' ? section.label : '', row.label, action]
              .filter(Boolean)
              .join(' · ');
            const text = [group.label, section.label, name, scope, description, ...labels]
              .join(' ')
              .toLowerCase();
            return terms.every((term) => text.includes(term))
              ? [
                  {
                    name,
                    scope,
                    description,
                    labels,
                    summary: group.id === 'integrations' ? section.label : action,
                  },
                ]
              : [];
          }),
        ),
      ),
    );
    return matches.length ? [{ group, matches }] : [];
  });
  return (
    <Card column>
      <Stack paddingInline="comfortable" paddingTop="comfortable" gap="cozy">
        <Input
          type="search"
          aria-label="Search permissions"
          placeholder="Search permissions, scopes or sources…"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
        <Text size="caption" color="muted" aria-live="polite">
          {results.reduce((n, r) => n + r.matches.length, 0)} of {scopes.length}{' '}
          {scopes.length === 1 ? 'scope' : 'scopes'}
        </Text>
      </Stack>
      <Stack paddingInline="cozy" gap="none">
        {results.map(({ group, matches }, index) => (
          <Fragment key={group.id}>
            {index > 0 && <Separator />}
            <ReviewRow
              icon={groupIcon(group.id)}
              title={group.label}
              count={matches.length}
              description={previewLabels([...new Set(matches.map((m) => m.summary))])}
            >
              {matches.map(({ name, scope, description, labels }) => (
                <Stack key={scope} gap="tight">
                  <Text size="supporting" weight="strong">
                    {name}
                  </Text>
                  {description && (
                    <Text size="caption" color="muted">
                      {description}
                    </Text>
                  )}
                  <Text size="caption" mono>
                    {scope}
                  </Text>
                  <Text size="caption" color="muted">
                    {labels.join(', ') || 'Source unavailable'}
                  </Text>
                </Stack>
              ))}
            </ReviewRow>
          </Fragment>
        ))}
        {!results.length && (
          <Stack padding="cozy">
            <Text size="supporting">No matching permissions.</Text>
          </Stack>
        )}
      </Stack>
    </Card>
  );
}
