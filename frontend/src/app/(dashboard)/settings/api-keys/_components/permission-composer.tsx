'use client';

/** @tier 3 — Compose personal key access from the caller's effective scope vocabulary. */
import { useState } from 'react';
import {
  Button,
  Eyebrow,
  Heading,
  Icon,
  InlineSelect,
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
  apply: (next: string[]) => void;
  undo?: () => void;
}

function breakdown(groups: PermissionGroup[], all: string[]) {
  const scopes = new Set(all);
  return groups.map((group) => {
    const actions = group.actions
      .map((action) => ({
        action,
        names: group.rows.flatMap((row) => {
          const name = row.cells[action]?.scope;
          return name && scopes.has(name) ? [name] : [];
        }),
      }))
      .filter((a) => a.names.length);
    const names = actions.flatMap((a) => a.names);
    return {
      group,
      actions,
      names,
      total: group.rows.reduce((n, r) => n + Object.keys(r.cells).length, 0),
    };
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
          <Text size="caption" weight="strong">
            <Icon name="lock" size="2xs" /> {name}
            {selected.includes(name) ? ' · also selected' : ''}
          </Text>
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
  apply,
  undo,
}: Props) {
  const { ref, compact } = useCompactTable(1020);
  const [view, setView] = useState({ id: groups[0].id, only: false, revision: 0 });
  const [panel, setPanel] = useState<'access' | 'add' | 'exact'>();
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
  const add = (
    <Stack gap="tight">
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
      <Text size="caption" color="muted" truncate title={keyName}>
        {keyName}
      </Text>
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
          Pick permissions individually or filter the list and apply actions to matching rows.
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
                <Stack key={action} direction="horizontal" justify="between">
                  <Text size="caption" color="muted">
                    {action}
                  </Text>
                  <Text size="caption" tabular>
                    {names.length}
                  </Text>
                </Stack>
              ))}
              {names.some((s) => access.requiredBy.has(s)) && (
                <Text size="caption" color="accent">
                  <Icon name="lock" size="2xs" /> Includes required access
                </Text>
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
      {!compact && (
        <>
          <Stack padding="cozy" gap="comfortable" overflowY="auto" style={{ width: '16%' }}>
            <Eyebrow>Permissions</Eyebrow>
            <Stack gap="tight">
              {info.map(({ group, names, total }) => (
                <Button
                  key={group.id}
                  variant={group === active ? 'accent-outline' : 'ghost'}
                  size="sm"
                  aria-pressed={group === active}
                  style={{
                    justifyContent: 'space-between',
                    height: 'auto',
                    minHeight: 36,
                    whiteSpace: 'normal',
                    textAlign: 'left',
                    padding: '6px 8px',
                  }}
                  onClick={() => navigate(group.id)}
                >
                  {group.label}
                  <Text size="micro" color="muted" style={{ whiteSpace: 'nowrap' }}>
                    {names.length ? names.length + ' / ' : ''}
                    {total}
                  </Text>
                </Button>
              ))}
            </Stack>
            <Separator />
            <Eyebrow>Add permissions</Eyebrow>
            {add}
          </Stack>
          <Separator orientation="vertical" />
        </>
      )}
      <Stack
        grow
        minWidth="none"
        padding={compact ? 'snug' : 'comfortable'}
        gap="snug"
        overflowY="auto"
      >
        {compact ? (
          <Stack direction="horizontal" align="center" gap="tight">
            <Stack grow minWidth="none">
              <InlineSelect
                aria-label="Permission group"
                value={active.id}
                options={groups.map((g) => ({ value: g.id, label: g.label }))}
                onValueChange={(id) => navigate(id)}
              />
            </Stack>
            <Button variant="ghost" size="xs" onClick={() => setPanel('add')}>
              <Icon name="plus" size="2xs" />
              Add
            </Button>
            <Button variant="outline" size="xs" onClick={() => setPanel('access')}>
              Key access ({all.size})
            </Button>
          </Stack>
        ) : (
          <Heading variant="section">{active.label}</Heading>
        )}
        {active.actions.includes('Manage runs') && (
          <Text size="caption" color="muted" style={{ lineHeight: 1.4 }}>
            Manage runs allows starting, messaging, interrupting and stopping runs.
          </Text>
        )}
        <PermissionMatrix
          key={view.revision}
          group={active}
          initialSelected={view.only}
          selected={selected}
          access={all}
          requiredBy={access.requiredBy}
          apply={apply}
          preview={preview}
          compact={compact}
        />
      </Stack>
      {!compact && (
        <>
          <Separator orientation="vertical" />
          <Stack style={{ width: '23%' }} padding="comfortable" overflowY="auto">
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
                : panel === 'add'
                  ? 'Add permissions'
                  : 'Exact scopes'
            }
          />
          <ModalBody>
            {panel === 'access' ? (
              summary
            ) : panel === 'add' ? (
              add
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
