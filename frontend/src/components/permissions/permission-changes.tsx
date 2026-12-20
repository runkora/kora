'use client';

/** @tier 2 — Shared permission selection and review. Used by: API keys, direct grants and roles. */
import { useState } from 'react';
import {
  Alert,
  Button,
  Checkbox,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  DataTable,
  type DataTableColumn,
  Eyebrow,
  Icon,
  Modal,
  ModalBody,
  ModalFooter,
  ModalHeader,
  RadioGroup,
  RadioGroupItem,
  Stack,
  Text,
  Textarea,
} from '@runkora/hades';
import { useCompactTable } from '@runkora/components/use-compact-table';
import type { ScopeOption } from '../scope-option';
import type { PAT } from '@runkora/shared/api';
import { fmtDate, plural } from '@runkora/utils';
import { coveringScope, resolvePermissions } from './permission-model';

export const countScopes = (n: number) => plural(n, 'scope', 'scopes');

export function ScopeNames({ names }: { names: string[] }) {
  return (
    <Stack gap="tight" style={{ overflowWrap: 'anywhere' }}>
      {names.map((name) => (
        <Text key={name} size="caption" mono>
          {name}
        </Text>
      ))}
    </Stack>
  );
}

export function ScopeDetails({ label, names }: { label: string; names: string[] }) {
  if (!names.length) return null;
  return (
    <Collapsible>
      <CollapsibleTrigger asChild>
        <Button variant="ghost" size="xs" style={{ maxWidth: '100%' }}>
          <Icon name="chevron-down" size="2xs" />
          <Text size="caption" truncate>
            {label}
          </Text>
          {names.length}
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent>
        <ScopeNames names={names} />
      </CollapsibleContent>
    </Collapsible>
  );
}

function keyColumns(compact: boolean): DataTableColumn<PAT>[] {
  const columns: DataTableColumn<PAT>[] = [
    {
      id: 'select',
      header: '',
      gridWidth: '24px',
      locked: true,
      cell: (key) => <RadioGroupItem value={key.id} aria-label={key.name} />,
    },
    {
      id: 'name',
      header: 'API key',
      gridWidth: '1fr',
      minWidth: '0px',
      locked: true,
      wrap: true,
      cell: (key) => (
        <Stack gap="tight" minWidth="none" style={{ overflowWrap: 'anywhere' }}>
          <Text size="supporting" mono weight="emphasis">
            {key.name}
          </Text>
          {compact && (
            <Text size="caption" color="muted" style={{ lineHeight: 1.4 }}>
              {countScopes(key.scopes.length)} · {fmtDate(key.created_at)}
            </Text>
          )}
        </Stack>
      ),
    },
  ];
  if (!compact)
    columns.push(
      {
        id: 'created',
        header: 'Created',
        gridWidth: '7rem',
        locked: true,
        cell: (key) => (
          <Text size="caption" color="muted">
            {fmtDate(key.created_at)}
          </Text>
        ),
      },
      {
        id: 'scopes',
        header: 'Scopes',
        align: 'right',
        gridWidth: '4rem',
        locked: true,
        cell: (key) => (
          <Text size="supporting" tabular>
            {key.scopes.length}
          </Text>
        ),
      },
    );
  return columns;
}

function SourceKeyPicker({
  keys,
  value,
  onChange,
}: {
  keys: PAT[];
  value: string;
  onChange: (id: string) => void;
}) {
  const { ref, compact } = useCompactTable(440);
  return (
    <Stack ref={ref} minWidth="none">
      <RadioGroup value={value} onValueChange={onChange} aria-label="Source API key">
        <DataTable
          data={keys}
          columns={keyColumns(compact)}
          hideHeader={compact}
          getRowKey={(key) => key.id}
          onRowClick={(key) => onChange(key.id)}
          rowLabel={(key) => 'Copy from ' + key.name}
          toolbarTitle={compact ? undefined : <Eyebrow>Source key</Eyebrow>}
          searchPlaceholder={compact ? 'Find key or scope…' : 'Search keys or scopes…'}
          searchFn={(key, q) =>
            key.id === value ||
            key.name.toLowerCase().includes(q) ||
            key.scopes.some((scope) => scope.toLowerCase().includes(q))
          }
          filteredEmptyMessage="No matching keys."
          maxHeight={compact ? '17rem' : '21rem'}
          noun="keys"
        />
      </RadioGroup>
    </Stack>
  );
}

export type Change =
  | { kind: 'copy'; keys: PAT[] }
  | { kind: 'paste' }
  | { kind: 'suggestions'; names: string[] }
  | { kind: 'remove'; names: string[]; label: string };

interface Props {
  canAssign: (scope: string) => boolean;
  change: Change;
  options: ScopeOption[];
  selected: string[];
  current: Set<string>;
  onApply: (scopes: string[]) => void;
  onClose: () => void;
}

export function PermissionChanges({
  canAssign,
  change,
  options,
  selected,
  current,
  onApply,
  onClose,
}: Props) {
  const [actions, setActions] = useState<string[]>([]);
  const remove = change.kind === 'remove';
  const copying = change.kind === 'copy';
  const [source, setSource] = useState('');
  const [input, setInput] = useState('');
  const sourceKey = copying ? change.keys.find((key) => key.id === source) : undefined;
  const allowed = new Set(options.map((o) => o.scope));
  const chosen = new Set(selected);
  let title: string;
  let description: string;
  let controls;
  let candidates: string[];
  switch (change.kind) {
    case 'copy':
      title = 'Copy permissions';
      description = 'Add permissions from another key. The original key stays unchanged.';
      candidates = sourceKey?.scopes ?? [];
      controls = <SourceKeyPicker keys={change.keys} value={source} onChange={setSource} />;
      break;
    case 'paste':
      title = 'Paste scopes';
      description = 'Separate scope names with commas, spaces or new lines. Never paste a token.';
      candidates = input.split(/[\s,]+/).filter(Boolean);
      controls = (
        <Textarea
          aria-label="Scope names"
          placeholder="agents:types:release-auditor:read"
          rows={5}
          value={input}
          onChange={(e) => setInput(e.target.value)}
        />
      );
      break;
    case 'suggestions':
      title = 'Suggested permissions';
      description =
        'These permissions can help the selected actions work. Add only the ones you need.';
      controls = (
        <Stack gap="snug">
          {change.names.map((n) => (
            <Checkbox
              key={n}
              variant="row"
              checked={actions.includes(n)}
              onChange={(on) => setActions(on ? [...actions, n] : actions.filter((a) => a !== n))}
            >
              <Text mono size="caption" style={{ overflowWrap: 'anywhere' }}>
                {n}
              </Text>
            </Checkbox>
          ))}
        </Stack>
      );
      candidates = actions;
      break;
    case 'remove':
      title = 'Remove permissions';
      description = change.label;
      candidates = change.names;
  }
  const unique = [...new Set(candidates)];
  const unavailable = unique.filter((s) => !allowed.has(s) || (!remove && !canAssign(s)));
  const changes = unique.filter(
    (s) => allowed.has(s) && (remove || canAssign(s)) && chosen.has(s) === remove,
  );
  const overlap = unique.length - changes.length - unavailable.length;
  const targets = new Set(changes);
  const next = remove ? selected.filter((s) => !targets.has(s)) : [...selected, ...changes];
  const after = resolvePermissions(options, next, canAssign);
  const pinned = remove ? [] : changes.filter((s) => current.has(s) || after.requiredBy.has(s));
  return (
    <Modal open onClose={onClose} size={copying ? 'xl' : 'lg'}>
      <ModalHeader title={title} description={description} />
      <ModalBody flushY>
        <Stack shrink={false} gap="comfortable">
          {controls}
          {(!copying || sourceKey) && (
            <Stack aria-live="polite" gap="snug">
              <Stack direction="horizontal" align="center" justify="between" gap="snug" wrap>
                <Text size="supporting" weight="strong">
                  {copying ? 'After copying' : 'Access after applying'}
                </Text>
                <Text size="supporting" weight="emphasis" tabular>
                  {current.size} → {countScopes(after.all.length)}
                </Text>
              </Stack>
              <Text size="caption" color="muted" style={{ lineHeight: 1.4 }}>
                {countScopes(changes.length)} {remove ? 'removed' : 'added'}
                {overlap > 0 && !remove ? ' · ' + overlap + ' already selected' : ''}
                {candidates.length > unique.length
                  ? ' · ' + (candidates.length - unique.length) + ' repeated'
                  : ''}
                {after.all.length > next.length
                  ? ' · ' + (after.all.length - next.length) + ' required'
                  : ''}
              </Text>
            </Stack>
          )}
          {unavailable.length > 0 && (
            <Alert variant="warning">
              <Stack gap="tight">
                Skipped {countScopes(unavailable.length)} outside your available permissions.
                <ScopeNames
                  names={unavailable.map((s, i) =>
                    /^[\w.-]+(:[\w.-]+)+$/.test(s) ? s : 'Invalid entry ' + (i + 1),
                  )}
                />
              </Stack>
            </Alert>
          )}
          {remove && <RemainingAccess removed={changes} all={after.all} />}
          {!!pinned.length && (
            <Alert variant="info">
              <Stack gap="snug">
                These permissions will stay selected if you remove the permissions that require
                them.
                <ScopeNames names={pinned} />
              </Stack>
            </Alert>
          )}
          <ScopeDetails label="Inspect changed scopes" names={changes} />
        </Stack>
      </ModalBody>
      <ModalFooter>
        <Button variant="outline" onClick={onClose}>
          Cancel
        </Button>
        <Button disabled={!changes.length} onClick={() => onApply(next)}>
          {copying && !changes.length
            ? sourceKey
              ? 'No new scopes'
              : 'Add permissions'
            : (remove ? 'Remove ' : 'Add ') + countScopes(changes.length)}
        </Button>
      </ModalFooter>
    </Modal>
  );
}

export function RemainingAccess({ removed, all }: { removed: string[]; all: string[] }) {
  const held = new Set(all);
  const remaining = removed.flatMap((s) => {
    if (held.has(s)) return [s + ' · required by another permission'];
    const parent = coveringScope(s, held);
    return parent ? [s + ' · covered by ' + parent] : [];
  });
  return remaining.length ? (
    <Alert variant="warning">
      <Stack gap="snug">
        These permissions will still apply.
        <ScopeDetails label="Still covered" names={remaining} />
      </Stack>
    </Alert>
  ) : null;
}
