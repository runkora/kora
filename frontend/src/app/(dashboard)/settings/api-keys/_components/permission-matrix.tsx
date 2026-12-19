'use client';

/** @tier 3 — Filter and inspect the resources and actions available to a personal key. */
import { Fragment, useState } from 'react';
import {
  Button,
  Checkbox,
  Grid,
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
import { ScopeNames } from './permission-changes';
import { assignable, coveringScope, type PermissionGroup } from './permission-model';

interface Props {
  group: PermissionGroup;
  selected: string[];
  access: Set<string>;
  requiredBy: Map<string, string[]>;
  compact: boolean;
  initialSelected: boolean;
  apply: (next: string[]) => void;
}

export function PermissionMatrix({
  group,
  selected,
  access,
  requiredBy,
  compact,
  initialSelected,
  apply,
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
  const agents = group.id === 'agents';
  const noun = agents ? 'agents' : 'resources';
  const multiple = rows.length > 1;
  function column(action: string) {
    // Match the editable checkboxes exactly. A bulk edit must never pin a
    // requirement, clear a locked selection or modify a filtered-out row.
    const names = rows.flatMap((row) => {
      const scope = row.cells[action]?.scope;
      return scope && !requiredBy.has(scope) && assignable(scope) ? [scope] : [];
    });
    const count = names.filter((name) => explicit.has(name)).length;
    const checked = count > 0 && count === names.length;
    function setColumn(on: boolean) {
      const next = new Set(selected);
      for (const name of names) {
        if (on) next.add(name);
        else next.delete(name);
      }
      apply([...next]);
    }
    return (
      <TableHead
        key={action}
        scope="col"
        align="center"
        style={{
          verticalAlign: multiple ? 'bottom' : 'middle',
          padding: '8px 2px',
          whiteSpace: 'normal',
          letterSpacing: 'normal',
          textTransform: 'none',
          overflowWrap: 'anywhere',
        }}
      >
        <Stack align="center" justify="end" gap="snug">
          <Text size={compact ? 'micro' : 'caption'} weight="emphasis" style={{ lineHeight: 1.3 }}>
            {action}
          </Text>
          {multiple && (
            <Checkbox
              aria-label={
                action +
                ' for ' +
                names.length +
                ' editable ' +
                (names.length === 1 ? (agents ? 'agent' : 'resource') : noun)
              }
              disabled={!names.length}
              checked={checked}
              indeterminate={!checked && count > 0}
              onChange={setColumn}
            />
          )}
        </Stack>
      </TableHead>
    );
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
      <Stack direction="horizontal" align="center" justify="between" gap="tight" wrap>
        <Text size="caption" weight="emphasis" aria-live="polite">
          {rows.length} of {group.rows.length}{' '}
          {group.rows.length === 1 ? (agents ? 'agent' : 'resource') : noun}
        </Text>
        {multiple && (
          <Text size="caption" color="muted">
            {rows.length < group.rows.length
              ? 'Column checkboxes affect only these matches.'
              : 'Use the header to select a whole column.'}
          </Text>
        )}
      </Stack>
      <TableRoot
        key={query + String(selectedOnly)}
        style={{
          flex: '1 1 auto',
          minHeight: '8rem',
          overflow: 'auto',
          scrollPaddingTop: '6rem',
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
                {agents ? 'Agent' : 'Resource'}
              </TableHead>
              {group.actions.map(column)}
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
                          <Grid
                            gap="none"
                            style={{
                              // Equal tracks keep the checkbox centered even when the lock is present.
                              gridTemplateColumns: 'minmax(0, 1fr) auto minmax(0, 1fr)',
                              alignItems: 'center',
                            }}
                            title={
                              reasons
                                ? 'Required by ' + reasons.join(', ')
                                : cell.description || cell.scope
                            }
                          >
                            <Stack style={{ gridColumn: 2 }}>
                              <Checkbox
                                aria-label={
                                  action +
                                  ' · ' +
                                  row.label +
                                  (reasons ? ', required by ' + reasons.join(', ') : '')
                                }
                                checked={access.has(cell.scope)}
                                disabled={
                                  !!reasons ||
                                  (!assignable(cell.scope) && !explicit.has(cell.scope))
                                }
                                onChange={() => toggle(cell.scope)}
                              />
                            </Stack>
                            {reasons && (
                              <Button
                                variant="ghost"
                                aria-label={'Why is ' + cell.scope + ' required?'}
                                size="icon-sm"
                                style={{ maxWidth: '100%' }}
                                onClick={() => setExpanded(id)}
                              >
                                <Icon name="lock" size="2xs" />
                              </Button>
                            )}
                          </Grid>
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
