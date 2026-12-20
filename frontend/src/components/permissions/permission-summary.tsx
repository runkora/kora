'use client';

/** @tier 2 — Shared permission selection and review. Used by: API keys, direct grants and roles. */
import { Fragment, useState } from 'react';
import {
  Button,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  Eyebrow,
  Grid,
  Heading,
  Icon,
  type IconName,
  IconTile,
  Separator,
  Stack,
  Text,
} from '@runkora/hades';
import { countScopes, RemainingAccess, ScopeNames } from './permission-changes';
import type { PermissionGroup, resolvePermissions } from './permission-model';

export function scopeCounts(selected: number, total: number) {
  return [
    ['Selected', selected],
    ['Required', total - selected],
    ['Total', total],
  ] as const;
}

export function groupIcon(id: string): IconName {
  switch (id.split(':')[0]) {
    case 'agents':
      return 'bot';
    case 'integrations':
      return 'webhook';
    case 'inference':
      return 'sparkles';
    case 'skills':
      return 'box';
    case 'platform':
      return 'layers';
    case 'trigger':
      return 'zap';
    case 'egress':
      return 'globe';
    default:
      return 'shield';
  }
}

export function breakdown(groups: PermissionGroup[], all: string[]) {
  const scopes = new Set(all);
  return groups.map((group) => {
    const actions = group.sections.flatMap((section) => {
      const selected = section.tables.flatMap((table) =>
        table.actions
          .map((action) => ({
            action:
              action === 'Fire' && scopes.has('trigger:fire') && table.id === 'trigger'
                ? 'Fire all manual triggers'
                : action,
            names: table.rows.flatMap((row) => {
              const name = row.cells[action]?.scope;
              return name && scopes.has(name) ? [name] : [];
            }),
          }))
          .filter((a) => a.names.length),
      );
      if (!selected.length) return [];
      if (group.id === 'integrations' || (group.sections.length > 1 && section.id !== 'agents')) {
        return [{ action: section.label, names: selected.flatMap((a) => a.names) }];
      }
      return selected;
    });
    const names = actions.flatMap((a) => a.names);
    const total = group.sections
      .flatMap((s) => s.tables)
      .flatMap((t) => t.rows)
      .reduce((n, r) => n + Object.keys(r.cells).length, 0);
    return { group, actions, names, total };
  });
}

export function ReviewRow({
  icon,
  title,
  count,
  description,
  required = 0,
  inPopover = false,
  children,
}: {
  icon: IconName;
  title: string;
  count: number;
  description: string;
  required?: number;
  inPopover?: boolean;
  children: React.ReactNode;
}) {
  const [open, setOpen] = useState(false);
  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <CollapsibleTrigger asChild>
        <Button
          variant="ghost"
          size="sm"
          aria-label={
            title + ' ' + countScopes(count) + (required ? ', ' + required + ' required' : '')
          }
          aria-description={description}
          style={{
            width: '100%',
            height: 'auto',
            padding: inPopover ? 8 : '10px 6px',
            whiteSpace: 'normal',
            textAlign: 'left',
            gap: 10,
          }}
        >
          <IconTile>
            <Icon
              name={icon}
              size="sm"
              color={
                icon === 'plus' ? 'status-healthy' : icon === 'minus' ? 'status-error' : 'accent'
              }
            />
          </IconTile>
          <Stack grow minWidth="none" gap="tight">
            <Text size="supporting" weight="strong">
              {title}
            </Text>
            <Text size="caption" color="muted" style={{ lineHeight: 1.45 }}>
              {description}
            </Text>
          </Stack>
          <Stack gap="tight" align="end" shrink={false}>
            <Text tabular size="caption" color="muted" style={{ whiteSpace: 'nowrap' }}>
              {countScopes(count)}
            </Text>
            {required > 0 && (
              <Stack direction="horizontal" gap="tight" align="center">
                <Icon name="lock" size="2xs" color="accent" />
                <Text size="micro" color="accent" tabular>
                  {required} required
                </Text>
              </Stack>
            )}
          </Stack>
          <Icon
            name="chevron-right"
            size="xs"
            color="muted"
            rotate={open ? 90 : 0}
            shrink={false}
          />
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent>
        <Stack
          padding={inPopover ? 'snug' : 'cozy'}
          gap="cozy"
          style={{
            ...(inPopover ? {} : { maxHeight: '16rem', overflowY: 'auto' }),
            background: 'var(--color-surface-overlay)',
            borderRadius: 'var(--radius-md)',
          }}
        >
          {children}
        </Stack>
      </CollapsibleContent>
    </Collapsible>
  );
}

function describeChanges(groups: PermissionGroup[], changes: string[]) {
  const labels = new Map<string, string>();
  const preview = new Set(changes.slice(0, 3));
  for (const group of groups) {
    for (const section of group.sections) {
      for (const table of section.tables) {
        for (const row of table.rows) {
          for (const [action, cell] of Object.entries(row.cells)) {
            if (!preview.has(cell.scope)) continue;
            const title = action === 'Allow' ? row.label : action + ' · ' + row.label;
            labels.set(
              cell.scope,
              group.id === 'integrations' ? section.label + ' · ' + title : title,
            );
          }
        }
      }
    }
  }
  return previewLabels(changes.map((name) => labels.get(name) ?? name));
}

export function previewLabels(labels: string[]) {
  return (
    labels.slice(0, 3).join(' · ') +
    (labels.length > 3 ? ' · +' + (labels.length - 3) + ' more' : '')
  );
}

export function actionPreview(actions: ReturnType<typeof breakdown>[number]['actions']) {
  return previewLabels(
    actions.map((a) => (actions.length > 1 ? a.action + ' (' + a.names.length + ')' : a.action)),
  );
}

export function AccessReview({
  groups,
  access,
  selected,
  changes,
}: {
  groups: PermissionGroup[];
  access: ReturnType<typeof resolvePermissions>;
  selected: string[];
  changes?: { added: string[]; removed: string[] };
}) {
  const explicit = new Set(selected);
  return (
    <Stack gap="none" paddingInline="cozy" style={{ overflowWrap: 'anywhere' }}>
      {changes && (
        <>
          <Stack paddingInline="snug" paddingTop="comfortable">
            <Eyebrow>Changes</Eyebrow>
          </Stack>
          {changes.added.length > 0 && (
            <ReviewRow
              icon="plus"
              title="Added"
              count={changes.added.length}
              description={describeChanges(groups, changes.added)}
            >
              <ScopeNames names={changes.added} />
            </ReviewRow>
          )}
          {changes.removed.length > 0 && (
            <ReviewRow
              icon="minus"
              title="Removed"
              count={changes.removed.length}
              description={describeChanges(groups, changes.removed)}
            >
              <ScopeNames names={changes.removed} />
            </ReviewRow>
          )}
          <RemainingAccess removed={changes.removed} all={access.all} />
          <Separator />
          <Stack paddingInline="snug" paddingTop="comfortable">
            <Eyebrow>After saving</Eyebrow>
          </Stack>
        </>
      )}
      <Stack paddingBlock="cozy">
        <Grid cols={3} gap="none">
          {scopeCounts(selected.length, access.all.length).map(([label, value], index) => (
            <Stack
              key={label}
              align="center"
              gap="snug"
              style={index ? { borderLeft: '1px solid var(--color-border-subtle)' } : undefined}
            >
              <Heading variant="section">{value}</Heading>
              <Text size="caption" color="muted">
                {label}
              </Text>
            </Stack>
          ))}
        </Grid>
      </Stack>
      {breakdown(groups, access.all).map(
        ({ group, actions, names }) =>
          names.length > 0 && (
            <Fragment key={group.id}>
              <Separator />
              <ReviewRow
                icon={groupIcon(group.id)}
                title={group.label}
                count={names.length}
                required={names.filter((name) => !explicit.has(name)).length}
                description={actionPreview(actions)}
              >
                {actions.map((a) => (
                  <Stack key={a.action} gap="snug">
                    {actions.length > 1 && (
                      <Text size="caption" weight="strong">
                        {a.action} · {countScopes(a.names.length)}
                      </Text>
                    )}
                    {a.names.map((name) => {
                      const reasons = access.requiredBy.get(name);
                      if (!reasons)
                        return (
                          <Text key={name} size="caption" mono>
                            {name}
                          </Text>
                        );
                      return (
                        <Stack key={name} gap="snug">
                          <Stack direction="horizontal" gap="snug" align="center">
                            <Icon name="lock" size="2xs" shrink={false} color="accent" />
                            <Text size="caption" mono>
                              {name}
                            </Text>
                          </Stack>
                          <Stack paddingInline="comfortable" gap="tight">
                            <Text size="caption" color="accent" weight="emphasis">
                              {explicit.has(name)
                                ? 'Selected independently · Also required by'
                                : 'Required by'}
                            </Text>
                            <ScopeNames names={reasons} />
                          </Stack>
                        </Stack>
                      );
                    })}
                  </Stack>
                ))}
              </ReviewRow>
            </Fragment>
          ),
      )}
      {access.suggestions.length > 0 && (
        <>
          <Separator />
          <ReviewRow
            icon="sparkles"
            title="Suggested permissions"
            count={access.suggestions.length}
            description="Optional and excluded from this selection"
          >
            <ScopeNames names={access.suggestions} />
          </ReviewRow>
        </>
      )}
    </Stack>
  );
}
