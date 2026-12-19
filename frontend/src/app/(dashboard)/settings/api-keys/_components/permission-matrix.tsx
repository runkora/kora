'use client';

/** @tier 3 — Filter and inspect the resources and actions available to a personal key. */
import { Fragment, useState } from 'react';
import {
  Button,
  Checkbox,
  Icon,
  Input,
  SegmentedControl,
  Stack,
  Table,
  TableRoot,
  TableHead,
  TableHeader,
  TableBody,
  TableCell,
  TableRow,
  Text,
} from '@runkora/hades';
import { plural } from '@runkora/utils';
import { ScopeNames, type Change } from './permission-changes';
import { assignable, coveringScope, type PermissionGroup } from './permission-model';

interface Props {
  group: PermissionGroup;
  selected: string[];
  access: Set<string>;
  requiredBy: Map<string, string[]>;
  compact: boolean;
  initialSelected: boolean;
  apply: (next: string[]) => void;
  preview: (change: Change) => void;
}

export function PermissionMatrix({
  group,
  selected,
  access,
  requiredBy,
  compact,
  initialSelected,
  apply,
  preview,
}: Props) {
  const [query, setQuery] = useState('');
  const [selectedOnly, setSelectedOnly] = useState(initialSelected);
  const [expanded, setExpanded] = useState<string>();
  const terms = query.toLowerCase().trim().split(/\s+/);
  const explicit = new Set(selected);
  let selectedCount = 0,
    hidden = 0;
  const rows: PermissionGroup['rows'] = [];
  for (const row of group.rows) {
    const cells = Object.values(row.cells);
    const count = cells.filter((c) => access.has(c.scope)).length;
    selectedCount += count;
    const text = [row.label, ...cells.flatMap((c) => [c.scope, c.description])]
      .join(' ')
      .toLowerCase();
    const matches = (!selectedOnly || count > 0) && terms.every((term) => text.includes(term));
    if (!matches) hidden += count;
    else rows.push(row);
  }
  function bulk(actions: string[]) {
    preview({ kind: 'bulk', rows, actions, query, selectedOnly });
  }
  function toggle(scope: string) {
    apply(explicit.has(scope) ? selected.filter((s) => s !== scope) : [...selected, scope]);
  }
  return (
    <>
      <Stack direction="horizontal" align="center" gap="snug">
        <Stack grow minWidth="none">
          <Input
            type="search"
            aria-label="Search permissions"
            placeholder={compact ? 'Search…' : 'Search resources or scopes…'}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
        </Stack>
        <SegmentedControl
          aria-label="Show permissions"
          options={[
            { label: 'All', value: 'all' },
            { label: 'Selected', value: 'selected' },
          ]}
          value={selectedOnly ? 'selected' : 'all'}
          onChange={(v) => setSelectedOnly(v === 'selected')}
        />
      </Stack>
      <Stack direction="horizontal" align="center" justify="between" gap="tight">
        <Text size="caption" weight="emphasis">
          {rows.length} of {group.rows.length} rows
        </Text>
        <Button
          size="xs"
          variant="ghost"
          disabled={!rows.length}
          onClick={() => bulk(group.actions)}
        >
          Apply to {plural(rows.length, 'row', 'rows')}
          <Icon name="chevron-down" size="2xs" />
        </Button>
      </Stack>
      <TableRoot
        key={query + String(selectedOnly)}
        style={{
          flex: '1 1 auto',
          minHeight: '8rem',
          overflow: 'auto',
          scrollPaddingTop: '4rem',
          border: '1px solid var(--color-border-subtle)',
          borderRadius: 'var(--radius-lg)',
        }}
      >
        <Table aria-label={group.label + ' permissions'} style={{ tableLayout: 'fixed' }}>
          <TableHeader style={{ position: 'sticky', top: 0, zIndex: 1 }}>
            <TableRow>
              <TableHead
                style={{
                  width:
                    group.actions.length === 1 ? '60%' : group.actions.length === 2 ? '46%' : '37%',
                  paddingInline: compact ? 6 : 12,
                }}
              >
                Resource
              </TableHead>
              {group.actions.map((action) => (
                <TableHead key={action} align="center" style={{ padding: '4px 0' }}>
                  <Button
                    variant="ghost"
                    size="xs"
                    style={{
                      paddingInline: 2,
                      whiteSpace: 'normal',
                      height: 'auto',
                      minHeight: 32,
                      width: '100%',
                      overflowWrap: 'anywhere',
                      letterSpacing: 'normal',
                    }}
                    disabled={!rows.some((r) => r.cells[action])}
                    onClick={() => bulk([action])}
                  >
                    {action}
                    {!compact && <Icon name="chevron-down" size="2xs" />}
                  </Button>
                </TableHead>
              ))}
            </TableRow>
          </TableHeader>
          <TableBody>
            {!rows.length && (
              <TableRow>
                <TableCell colSpan={group.actions.length + 1}>
                  <Stack align="center" gap="snug" padding="comfortable">
                    <Text size="supporting" color="muted">
                      No matching permissions.
                    </Text>
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => {
                        setQuery('');
                        setSelectedOnly(false);
                      }}
                    >
                      Show all
                    </Button>
                  </Stack>
                </TableCell>
              </TableRow>
            )}
            {rows.map((row) => {
              const cells = Object.values(row.cells);
              const id = cells[0].scope;
              const open = expanded === id;
              return (
                <Fragment key={id}>
                  <TableRow data-selected={cells.some((c) => access.has(c.scope))}>
                    <TableCell style={{ padding: '4px 0' }}>
                      <Button
                        size="sm"
                        variant="ghost"
                        aria-expanded={open}
                        aria-label={'Inspect ' + row.label}
                        onClick={() => setExpanded(open ? undefined : id)}
                        style={{
                          paddingInline: compact ? 4 : 10,
                          whiteSpace: 'normal',
                          minHeight: 36,
                          height: 'auto',
                          width: '100%',
                          justifyContent: 'flex-start',
                          textAlign: 'left',
                          overflowWrap: 'anywhere',
                          gap: 4,
                        }}
                      >
                        <Icon name={open ? 'chevron-down' : 'chevron-right'} size="2xs" />
                        <Text
                          size={compact ? 'micro' : 'caption'}
                          weight="emphasis"
                          style={{ lineHeight: 1.4 }}
                        >
                          {row.label}
                        </Text>
                      </Button>
                    </TableCell>
                    {group.actions.map((action) => {
                      const cell = row.cells[action];
                      if (!cell)
                        return (
                          <TableCell key={action} style={{ padding: 0, textAlign: 'center' }}>
                            —
                          </TableCell>
                        );
                      const reasons = requiredBy.get(cell.scope);
                      return (
                        <TableCell key={action} style={{ padding: '6px 0' }}>
                          <Stack
                            direction="horizontal"
                            gap="tight"
                            justify="center"
                            align="center"
                            title={
                              reasons
                                ? 'Required by ' + reasons.join(', ')
                                : cell.description || cell.scope
                            }
                          >
                            <Checkbox
                              aria-label={
                                action +
                                ' · ' +
                                row.label +
                                (reasons ? ', required by ' + reasons.join(', ') : '')
                              }
                              checked={access.has(cell.scope)}
                              disabled={
                                !!reasons || (!assignable(cell.scope) && !explicit.has(cell.scope))
                              }
                              onChange={() => toggle(cell.scope)}
                            />
                            {reasons && (
                              <Button
                                variant="ghost"
                                aria-label={'Why is ' + cell.scope + ' required?'}
                                size="icon-sm"
                                style={{ width: 18 }}
                                onClick={() => setExpanded(id)}
                              >
                                <Icon name="lock" size="2xs" />
                              </Button>
                            )}
                          </Stack>
                        </TableCell>
                      );
                    })}
                  </TableRow>
                  {open && (
                    <TableRow>
                      <TableCell colSpan={group.actions.length + 1}>
                        <Stack gap="cozy" style={{ overflowWrap: 'anywhere' }}>
                          {cells.map((cell) => {
                            const reasons = requiredBy.get(cell.scope);
                            return (
                              <Stack key={cell.scope} gap="snug">
                                <Text size="caption" mono>
                                  {cell.scope}
                                </Text>
                                {!assignable(cell.scope) && (
                                  <Text size="caption" color="muted">
                                    This scope cannot be assigned directly to a key.
                                  </Text>
                                )}
                                {coveringScope(cell.scope, access) && (
                                  <Text size="caption" color="accent">
                                    Covered by {coveringScope(cell.scope, access)}
                                  </Text>
                                )}
                                {cell.description && (
                                  <Text size="supporting" color="muted">
                                    {cell.description}
                                  </Text>
                                )}
                                {reasons && (
                                  <>
                                    <Text size="caption" weight="strong" color="accent">
                                      Required by
                                    </Text>
                                    <ScopeNames names={reasons} />
                                    <Checkbox
                                      disabled={
                                        !assignable(cell.scope) && !explicit.has(cell.scope)
                                      }
                                      checked={explicit.has(cell.scope)}
                                      onChange={() => toggle(cell.scope)}
                                    >
                                      Keep independently
                                    </Checkbox>
                                  </>
                                )}
                              </Stack>
                            );
                          })}
                        </Stack>
                      </TableCell>
                    </TableRow>
                  )}
                </Fragment>
              );
            })}
          </TableBody>
        </Table>
      </TableRoot>
      <Text size="caption" color="muted">
        {selectedCount} selected in this group{hidden ? ' · ' + hidden + ' hidden by filter' : ''}
      </Text>
    </>
  );
}
