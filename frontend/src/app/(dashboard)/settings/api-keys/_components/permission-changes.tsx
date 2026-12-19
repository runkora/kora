'use client';

/** @tier 3 — Preview and apply changes to the explicit permissions on a personal API key. */
import { useState } from 'react';
import {
  Alert,
  Button,
  Checkbox,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  Icon,
  Modal,
  ModalBody,
  ModalFooter,
  ModalHeader,
  Stack,
  Text,
  Textarea,
} from '@runkora/hades';
import type { ScopeOption } from '@runkora/components';
import type { PAT } from '@runkora/shared/api';
import { plural } from '@runkora/utils';
import {
  assignable,
  coveringScope,
  resolvePermissions,
  type PermissionRow,
} from './permission-model';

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

export type Change =
  | { kind: 'bulk'; rows: PermissionRow[]; actions: string[]; query: string; selectedOnly: boolean }
  | { kind: 'copy'; keys: PAT[] }
  | { kind: 'paste' }
  | { kind: 'suggestions'; names: string[] }
  | { kind: 'remove'; names: string[]; label: string };

interface Props {
  change: Change;
  options: ScopeOption[];
  selected: string[];
  current: Set<string>;
  onApply: (scopes: string[]) => void;
  onClose: () => void;
}

export function PermissionChanges({ change, options, selected, current, onApply, onClose }: Props) {
  const [actions, setActions] = useState<string[]>(
    change.kind === 'bulk' && change.actions.length === 1 ? change.actions : [],
  );
  const [remove, setRemove] = useState(change.kind === 'remove');
  const [source, setSource] = useState('');
  const [input, setInput] = useState('');
  const allowed = new Set(options.map((o) => o.scope));
  const chosen = new Set(selected);
  let title: string;
  let description: string;
  let controls;
  let candidates: string[];
  switch (change.kind) {
    case 'bulk': {
      title = 'Apply to ' + plural(change.rows.length, 'row', 'rows');
      description =
        (change.query ? 'Matching “' + change.query + '”. ' : '') +
        (change.selectedOnly ? 'Only selected rows are shown. ' : '') +
        'Changes apply only to the current results.';
      const columns = change.actions
        .map((action) => ({
          action,
          names: change.rows.flatMap((row) => (row.cells[action] ? [row.cells[action].scope] : [])),
        }))
        .filter((c) => c.names.length);
      candidates = columns.filter((c) => actions.includes(c.action)).flatMap((c) => c.names);
      controls = (
        <Stack gap="snug">
          <Stack direction="horizontal" gap="snug" wrap>
            {['Add', 'Remove'].map((label, i) => (
              <Button
                key={label}
                size="sm"
                variant={remove === !!i ? 'accent-outline' : 'ghost'}
                aria-pressed={remove === !!i}
                onClick={() => setRemove(!!i)}
              >
                {label}
              </Button>
            ))}
          </Stack>
          {columns.map(({ action, names }) => {
            const matched = names.filter(
              (s) => (remove || assignable(s)) && chosen.has(s) === remove,
            ).length;
            return (
              <Checkbox
                variant="row"
                key={action}
                checked={actions.includes(action)}
                onChange={(on) =>
                  setActions(on ? [...actions, action] : actions.filter((a) => a !== action))
                }
              >
                {action} · {remove ? '−' : '+'}
                {matched}
              </Checkbox>
            );
          })}
          {remove && (
            <Button
              size="xs"
              variant="ghost"
              onClick={() => setActions(columns.map((c) => c.action))}
            >
              Select all actions
            </Button>
          )}
        </Stack>
      );
      break;
    }
    case 'copy':
      title = 'Copy permissions';
      description = 'Add permissions from another key. Its credential and expiry stay unchanged.';
      candidates = change.keys.find((k) => k.id === source)?.scopes ?? [];
      controls = (
        <Stack gap="snug">
          {change.keys.map((key) => (
            <Button
              key={key.id}
              aria-pressed={source === key.id}
              variant={source === key.id ? 'accent-outline' : 'outline'}
              onClick={() => setSource(key.id)}
            >
              <Text size="supporting" mono truncate>
                {key.name}
              </Text>{' '}
              · {countScopes(key.scopes?.length ?? 0)}
            </Button>
          ))}
        </Stack>
      );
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
        'These permissions can help the selected actions work. Only add the ones your key needs.';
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
  const unavailable = unique.filter((s) => !allowed.has(s) || (!remove && !assignable(s)));
  const changes = unique.filter(
    (s) => allowed.has(s) && (remove || assignable(s)) && chosen.has(s) === remove,
  );
  const overlap = unique.length - changes.length - unavailable.length;
  const targets = new Set(changes);
  const next = remove ? selected.filter((s) => !targets.has(s)) : [...selected, ...changes];
  const after = resolvePermissions(options, next);
  const pinned = remove ? [] : changes.filter((s) => current.has(s) || after.requiredBy.has(s));
  return (
    <Modal open onClose={onClose} size="lg">
      <ModalHeader title={title} description={description} />
      <ModalBody>
        <Stack gap="cozy">
          {controls}
          <Stack aria-live="polite" gap="tight">
            <Text size="supporting" weight="heavy">
              Key access after applying
            </Text>
            <Text size="supporting">
              {current.size} → {countScopes(after.all.length)} · {after.all.length - next.length}{' '}
              required
            </Text>
            <Text size="caption" color="muted">
              {countScopes(changes.length)} {remove ? 'removed' : 'added'}
              {overlap > 0 && !remove ? ' · ' + overlap + ' already selected' : ''}
              {candidates.length > unique.length
                ? ' · ' + (candidates.length - unique.length) + ' repeated'
                : ''}
            </Text>
          </Stack>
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
                The key will keep these permissions independently even if the scopes that require
                them are removed.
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
          {remove ? 'Remove' : 'Add'} {countScopes(changes.length)}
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
        The key will still have this access.
        <ScopeDetails label="Still covered" names={remaining} />
      </Stack>
    </Alert>
  ) : null;
}
