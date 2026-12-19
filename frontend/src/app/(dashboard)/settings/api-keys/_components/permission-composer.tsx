'use client';

/** @tier 3 — Compose personal key access from the caller's effective scope vocabulary. */
import { useState } from 'react';
import {
  Button,
  Heading,
  Icon,
  Eyebrow,
  type IconName,
  NavItem,
  Show,
  Input,
  Modal,
  ModalBody,
  ModalHeader,
  Separator,
  Stack,
  Text,
} from '@runkora/hades';
import type { ScopeOption } from '@runkora/components';
import { useCompactTable } from '@runkora/components/use-compact-table';
import type { PAT } from '@runkora/shared/api';
import {
  PermissionChanges,
  ScopeNames,
  countScopes,
  ScopeDetails,
  type Change,
} from './permission-changes';
import { PermissionMatrix } from './permission-matrix';
import type { PermissionGroup, resolvePermissions } from './permission-model';

type Access = ReturnType<typeof resolvePermissions>;
interface Props {
  groups: PermissionGroup[];
  options: ScopeOption[];
  selected: string[];
  access: Access;
  keys: PAT[];
  keyName: string;
  expiry: string;
  apply: (next: string[]) => void;
  undo?: () => void;
}

function groupIcon(id: string): IconName {
  switch (id.split(':')[0]) {
    case 'agents':
      return 'bot';
    case 'integrations':
      return 'webhook';
    case 'inference':
      return 'sparkles';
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

function breakdown(groups: PermissionGroup[], all: string[]) {
  const scopes = new Set(all);
  return groups.map((group) => {
    const actions = group.sections.flatMap((section) => {
      const selected = section.tables.flatMap((table) =>
        table.actions
          .map((action) => ({
            action,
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

export function AccessReview({
  groups,
  access,
  selected,
}: Pick<Props, 'groups' | 'access' | 'selected'>) {
  return (
    <Stack gap="cozy" paddingBlock="cozy">
      {breakdown(groups, access.all).map(
        ({ group, actions, names }) =>
          names.length > 0 && (
            <Stack key={group.id} gap="tight">
              <Text size="supporting" weight="strong">
                {group.label} · {countScopes(names.length)}
              </Text>
              {actions.map((a) => (
                <ScopeDetails key={a.action} label={a.action} names={a.names} />
              ))}
            </Stack>
          ),
      )}
      {[...access.requiredBy].map(([name, reasons]) => (
        <Stack gap="tight" key={name} style={{ overflowWrap: 'anywhere' }}>
          <Stack direction="horizontal" gap="tight" align="center">
            <Icon name="lock" size="2xs" shrink={false} />
            <Text size="caption" weight="strong">
              {name}
              {selected.includes(name) ? ' · also selected' : ''}
            </Text>
          </Stack>
          <ScopeDetails label="Required by" names={reasons} />
        </Stack>
      ))}
    </Stack>
  );
}

export function PermissionComposer({
  groups,
  options,
  selected,
  access,
  keys,
  keyName,
  expiry,
  apply,
  undo,
}: Props) {
  const { ref, compact } = useCompactTable(960);
  const [view, setView] = useState({ id: groups[0].id, only: false, revision: 0 });
  const [panel, setPanel] = useState<'access' | 'groups' | 'exact'>();
  const [change, setChange] = useState<Change>();
  const [search, setSearch] = useState('');
  const active = groups.find((g) => g.id === view.id) ?? groups[0];
  const info = breakdown(groups, access.all);
  const all = new Set(access.all);
  const implied = access.all.length - selected.length;
  function close() {
    setPanel(undefined);
    setSearch('');
  }
  function preview(next: Change) {
    close();
    setChange(next);
  }
  function navigate(id: string, only = false) {
    close();
    setView({ id, only, revision: view.revision + 1 });
  }
  const guidance = active.sections.some((s) =>
    s.tables.some((t) => t.actions.includes('Manage runs')),
  ) && (
    <Text size="caption" color="muted" style={{ lineHeight: 1.4 }}>
      Manage runs allows starting, messaging, interrupting and stopping runs.
    </Text>
  );
  const navigation = (
    <Stack gap="comfortable">
      <Stack gap="tight" role="navigation" aria-label="Permission groups">
        {info.map(({ group, names, total }) => (
          <NavItem
            key={group.id}
            state={group === active ? 'active' : 'default'}
            aria-current={group === active ? 'true' : undefined}
            aria-label={group.label + ', ' + names.length + ' of ' + total + ' selected'}
            title={group.label}
            icon={<Icon name={groupIcon(group.id)} />}
            badge={names.length ? names.length + ' / ' + total : total}
            style={{ textAlign: 'start' }}
            onClick={() => navigate(group.id)}
          >
            <Text
              as="span"
              size="caption"
              weight="emphasis"
              style={{ whiteSpace: 'normal', lineHeight: 1.4 }}
            >
              {group.label}
            </Text>
          </NavItem>
        ))}
      </Stack>
      <Separator />
      <Stack gap="tight">
        <Stack paddingInline="cozy">
          <Eyebrow>Add permissions</Eyebrow>
        </Stack>
        <Button
          variant="ghost"
          size="sm"
          style={{ justifyContent: 'flex-start' }}
          disabled={!keys.length}
          onClick={() => preview({ kind: 'copy', keys })}
        >
          <Icon name="copy" size="xs" />
          Copy from key
        </Button>
        <Button
          variant="ghost"
          size="sm"
          style={{ justifyContent: 'flex-start' }}
          onClick={() => preview({ kind: 'paste' })}
        >
          <Icon name="clipboard" size="xs" />
          Paste scopes
        </Button>
      </Stack>
      <Separator />
      <Stack paddingInline="cozy" gap="snug">
        <Stack direction="horizontal" gap="snug" align="center">
          <Icon name="key" size="xs" color="muted" shrink={false} />
          <Text size="supporting" weight="strong" truncate title={keyName}>
            {keyName}
          </Text>
        </Stack>
        <Text size="caption" color="muted" style={{ lineHeight: 1.4 }}>
          {expiry}
        </Text>
      </Stack>
    </Stack>
  );
  const summary = (
    <Stack gap="comfortable">
      <Stack direction="horizontal" align="center" justify="between">
        <Text weight="strong">Key access</Text>
        <Button size="xs" variant="muted" disabled={!undo} onClick={undo}>
          Undo
        </Button>
      </Stack>
      <Stack direction="horizontal" justify="between" aria-live="polite">
        {[
          ['Selected', selected.length],
          ['Required', implied],
          ['Total', all.size],
        ].map(([label, n]) => (
          <Stack gap="snug" key={label}>
            <Heading variant="section">{n}</Heading>
            <Text size="caption" color="muted">
              {label}
            </Text>
          </Stack>
        ))}
      </Stack>
      {access.suggestions.length > 0 && (
        <Button
          variant="outline"
          size="sm"
          onClick={() => preview({ kind: 'suggestions', names: access.suggestions })}
        >
          Check suggestions ({access.suggestions.length})
        </Button>
      )}
      {!selected.length && (
        <Text size="supporting" color="muted">
          Select individual permissions or use a column checkbox to select all matches.
        </Text>
      )}
      {info.map(
        ({ group, actions, names }) =>
          names.length > 0 && (
            <Stack key={group.id} gap="cozy">
              <Separator />
              <Text size="supporting" weight="strong">
                {group.label} · {names.length}
              </Text>
              {actions.map(({ action, names }) => (
                <Stack key={action} direction="horizontal" justify="between" gap="snug">
                  <Text size="caption" color="muted">
                    {action}
                  </Text>
                  <Text size="caption" tabular>
                    {names.length}
                  </Text>
                </Stack>
              ))}
              {names.some((s) => access.requiredBy.has(s)) && (
                <Stack direction="horizontal" gap="tight" align="center">
                  <Icon name="lock" size="2xs" color="accent" shrink={false} />
                  <Text size="caption" color="accent">
                    Includes required access
                  </Text>
                </Stack>
              )}
              <Stack direction="horizontal" justify="between" wrap gap="tight">
                <Button size="xs" variant="outline" onClick={() => navigate(group.id, true)}>
                  View selected
                </Button>
                <Button
                  size="xs"
                  variant="muted"
                  disabled={!names.some((s) => selected.includes(s))}
                  onClick={() =>
                    preview({
                      kind: 'remove',
                      label: 'Remove your selections in ' + group.label + '?',
                      names: names.filter((s) => selected.includes(s)),
                    })
                  }
                >
                  Remove
                </Button>
              </Stack>
            </Stack>
          ),
      )}
      {!!selected.length && (
        <>
          <Separator />
          <Stack direction="horizontal" wrap gap="tight" justify="between">
            <Button size="xs" variant="ghost" onClick={() => setPanel('exact')}>
              <Icon name="braces" size="2xs" />
              Exact scopes
            </Button>
            <Button
              size="xs"
              variant="muted"
              onClick={() =>
                preview({
                  kind: 'remove',
                  label: 'Clear every permission from this selection?',
                  names: selected,
                })
              }
            >
              Clear all
            </Button>
          </Stack>
        </>
      )}
    </Stack>
  );
  return (
    <Stack
      ref={ref}
      direction="horizontal"
      gap="none"
      grow
      overflow="hidden"
      style={{ overflowWrap: 'anywhere' }}
    >
      <Show above="md">
        <Stack direction="horizontal" height="full" gap="none">
          <Stack
            paddingBlock="comfortable"
            paddingInline="cozy"
            gap="cozy"
            overflowY="auto"
            style={{ width: '15rem' }}
          >
            <Stack paddingInline="cozy">
              <Eyebrow>Permissions</Eyebrow>
            </Stack>
            {navigation}
          </Stack>
          <Separator orientation="vertical" />
        </Stack>
      </Show>
      <Stack
        grow
        minWidth="none"
        padding={compact ? 'snug' : 'comfortable'}
        gap="cozy"
        overflowY="auto"
      >
        <Stack gap="snug">
          <Stack direction="horizontal" align="center" justify="between" gap="snug">
            <Show above="md">
              <Stack direction="horizontal" gap="cozy" align="center">
                <Icon
                  name={groupIcon(active.id)}
                  container
                  containerVariant="accent"
                  color="accent"
                  size="md"
                  shrink={false}
                />
                <Stack gap="tight">
                  <Heading variant="section">{active.label}</Heading>
                  {guidance}
                </Stack>
              </Stack>
            </Show>
            <Show below="md">
              <Button
                size="sm"
                variant="ghost"
                aria-label={'Permission groups, ' + active.label}
                onClick={() => setPanel('groups')}
                style={{ whiteSpace: 'normal', textAlign: 'left', height: 'auto', minHeight: 36 }}
              >
                <Icon name="menu" size="xs" shrink={false} />
                {active.label}
              </Button>
            </Show>
            {compact && (
              <Button variant="outline" size="xs" onClick={() => setPanel('access')}>
                Key access ({all.size})
              </Button>
            )}
          </Stack>
          {guidance && <Show below="md">{guidance}</Show>}
        </Stack>
        <PermissionMatrix
          key={view.revision}
          group={active}
          initialSelected={view.only}
          selected={selected}
          access={all}
          requiredBy={access.requiredBy}
          apply={apply}
          compact={compact}
        />
      </Stack>
      {!compact && (
        <>
          <Separator orientation="vertical" />
          <Stack shrink={false} style={{ width: '15rem' }} padding="comfortable" overflowY="auto">
            {summary}
          </Stack>
        </>
      )}
      {panel && (
        <Modal open onClose={close} size="lg">
          <ModalHeader
            title={
              panel === 'access'
                ? 'Current selection'
                : panel === 'groups'
                  ? 'Permissions'
                  : 'Exact scopes'
            }
          />
          <ModalBody>
            {panel === 'access' ? (
              summary
            ) : panel === 'groups' ? (
              navigation
            ) : (
              <Stack gap="cozy">
                <Input
                  aria-label="Find exact scope"
                  type="search"
                  placeholder="Search scopes…"
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                />
                <ScopeNames
                  names={access.all.filter((s) =>
                    s.toLowerCase().includes(search.trim().toLowerCase()),
                  )}
                />
              </Stack>
            )}
          </ModalBody>
        </Modal>
      )}
      {change && (
        <PermissionChanges
          change={change}
          options={options}
          selected={selected}
          current={all}
          onApply={(next) => {
            apply(next);
            setChange(undefined);
          }}
          onClose={() => setChange(undefined)}
        />
      )}
    </Stack>
  );
}
