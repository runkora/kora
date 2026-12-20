'use client';

/** @tier 2 — Shared permission selection and review. Used by: API keys, direct grants and roles. */
import { Fragment, useState } from 'react';
import {
  Button,
  Checkbox,
  Collapsible,
  CollapsibleTrigger,
  CollapsibleContent,
  Separator,
  Grid,
  Icon,
  IconTile,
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
import { ProviderLogo } from '@runkora/components/provider-logo';
import { ScopeNames } from './permission-changes';
import {
  coveringScope,
  type PermissionGroup,
  type PermissionTable,
  type PermissionSection,
} from './permission-model';

interface Props {
  group: PermissionGroup;
  selected: string[];
  access: Set<string>;
  requiredBy: Map<string, string[]>;
  compact: boolean;
  initialSelected: boolean;
  canAssign: (scope: string) => boolean;
  apply: (next: string[]) => void;
}

// Keep the full counts on collapsed sections, even when a search only shows a few rows.
function filterSection(
  section: PermissionSection,
  terms: string[],
  selectedOnly: boolean,
  access: Set<string>,
) {
  let total = 0,
    selected = 0,
    hidden = 0;
  const tables = section.tables.flatMap((table) => {
    const rows = table.rows.filter((row) => {
      const cells = Object.values(row.cells);
      total += cells.length;
      const count = cells.filter((c) => access.has(c.scope)).length;
      selected += count;
      const text = [
        section.label,
        table.label,
        row.label,
        ...cells.flatMap((c) => [c.scope, c.description]),
      ]
        .join(' ')
        .toLowerCase();
      const matches = (!selectedOnly || count > 0) && terms.every((term) => text.includes(term));
      if (!matches) hidden += count;
      return matches;
    });
    return rows.length ? [{ ...table, rows }] : [];
  });
  return { ...section, tables, total, selected, hidden };
}

export function PermissionMatrix({ group, initialSelected, ...props }: Props) {
  const { compact } = props;
  const [query, setQuery] = useState('');
  const [selectedOnly, setSelectedOnly] = useState(initialSelected);
  const terms = query.toLowerCase().trim().split(/\s+/).filter(Boolean);
  return (
    <>
      <Stack direction="horizontal" align="center" gap="snug">
        <Stack grow minWidth="none">
          <Input
            type="search"
            aria-label="Search permissions"
            placeholder={
              compact
                ? 'Search…'
                : group.id === 'integrations'
                  ? 'Search integrations, tools or permissions…'
                  : 'Search resources or scopes…'
            }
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

      <PermissionResults
        key={query + String(selectedOnly)}
        group={group}
        {...props}
        terms={terms}
        selectedOnly={selectedOnly}
        reset={() => {
          setQuery('');
          setSelectedOnly(false);
        }}
      />
    </>
  );
}

function hasBulkChoice(table: PermissionTable) {
  return table.actions.some(
    (action) => table.rows.filter((row) => row.individual && row.cells[action]).length > 1,
  );
}

function PermissionResults({
  group,
  terms,
  selectedOnly,
  reset,
  ...props
}: Omit<Props, 'initialSelected'> & { terms: string[]; selectedOnly: boolean; reset: () => void }) {
  const { access } = props;
  const sections = group.sections.map((section) =>
    filterSection(section, terms, selectedOnly, access),
  );
  const selectedCount = sections.reduce((sum, section) => sum + section.selected, 0);
  const hidden = sections.reduce((sum, section) => sum + section.hidden, 0);
  const visible = sections.filter((section) => section.tables.length);
  const integrations = group.id === 'integrations';
  const collapsible = integrations || sections.length > 1;
  const filtered = terms.length > 0 || selectedOnly;
  const tables = visible.flatMap((section) => section.tables);
  const individual = visible.length === 1 && visible[0].id === 'agents';
  const countGroups = sections.length > 1 && !individual && !integrations;
  const total = countGroups
    ? sections.length
    : group.sections.flatMap((s) => s.tables).reduce((sum, table) => sum + table.rows.length, 0);
  const count = countGroups
    ? visible.length
    : tables.reduce((sum, table) => sum + table.rows.length, 0);
  const noun = countGroups ? 'group' : individual ? 'agent' : 'resource';

  const panels = visible.filter((s) => s.id !== 'mcp');
  const [open, setOpen] = useState(
    () => new Set(panels.filter((s, i) => filtered || i === 0 || s.selected > 0).map((s) => s.id)),
  );
  const anyOpen = panels.some((section) => open.has(section.id));
  return (
    <>
      <Stack direction="horizontal" align="center" justify="between" gap="tight" wrap>
        <Text size="caption" weight="emphasis" aria-live="polite">
          {count} of {total} {noun}
          {total === 1 ? '' : 's'}
        </Text>
        {panels.length > 1 ? (
          <Button
            size="xs"
            variant="muted"
            onClick={() => setOpen(anyOpen ? new Set() : new Set(panels.map((s) => s.id)))}
          >
            {anyOpen ? 'Collapse all' : 'Expand all'}
          </Button>
        ) : (
          tables.some(hasBulkChoice) && (
            <Text size="caption" color="muted">
              {tables.some((t) => t.rows.some((row) => !row.individual))
                ? 'Column checkboxes select individual matches only.'
                : filtered
                  ? 'Column checkboxes affect only matches in that table.'
                  : 'Use the header to select a column in one table.'}
            </Text>
          )
        )}
      </Stack>
      <TableRoot
        style={{
          flex: '0 1 auto',
          minHeight: 0,
          overflow: 'auto',
          scrollPaddingTop: '6rem',
          border: '1px solid var(--color-border-subtle)',
          borderRadius: 'var(--radius-lg)',
        }}
      >
        {!visible.length && (
          <Stack align="center" gap="snug" padding="comfortable">
            <Text size="supporting" color="muted">
              No matching permissions.
            </Text>
            <Button variant="outline" size="sm" onClick={reset}>
              Show all
            </Button>
          </Stack>
        )}
        {visible.map((section, index) => {
          const content = section.tables.map((table) => (
            <ActionTable
              key={table.id}
              {...props}
              group={table}
              label={
                integrations && section.label !== table.label
                  ? section.label + ' · ' + table.label
                  : table.label
              }
              header={
                integrations || table.id === 'inference:models'
                  ? table.label
                  : table.id === 'agents'
                    ? 'Agent'
                    : 'Resource'
              }
            />
          ));
          if (!collapsible || section.id === 'mcp')
            return <Fragment key={section.id}>{content}</Fragment>;
          return (
            <SectionPanel
              key={section.id}
              section={section}
              integration={integrations}
              first={index === 0}
              open={open.has(section.id)}
              onOpenChange={(expanded) => {
                const next = new Set(open);
                if (expanded) next.add(section.id);
                else next.delete(section.id);
                setOpen(next);
              }}
            >
              {content}
            </SectionPanel>
          );
        })}
      </TableRoot>
      <Text size="caption" color="muted">
        {selectedCount} selected in this group{hidden ? ' · ' + hidden + ' hidden by filter' : ''}
      </Text>
    </>
  );
}

function SectionPanel({
  section,
  first,
  integration,
  open,
  onOpenChange,
  children,
}: {
  section: ReturnType<typeof filterSection>;
  first: boolean;
  integration: boolean;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  children: React.ReactNode;
}) {
  return (
    <Collapsible open={open} onOpenChange={onOpenChange}>
      {!first && <Separator />}
      <CollapsibleTrigger asChild>
        <Button
          aria-label={
            section.label + ', ' + section.selected + ' of ' + section.total + ' selected'
          }
          variant="ghost"
          size="sm"
          style={{
            width: '100%',
            minHeight: 46,
            height: 'auto',
            paddingBlock: 8,
            whiteSpace: 'normal',
            textAlign: 'start',
            justifyContent: 'flex-start',
          }}
        >
          <Icon name="chevron-right" size="xs" shrink={false} rotate={open ? 90 : 0} />
          {section.provider ? (
            <ProviderLogo provider={section.provider} size="sm" />
          ) : (
            integration && (
              <IconTile size="sm">
                <Icon
                  name={
                    section.id.startsWith('connection:')
                      ? 'network'
                      : section.id.startsWith('mcp:')
                        ? 'server'
                        : 'webhook'
                  }
                  size="xs"
                />
              </IconTile>
            )
          )}
          <Stack grow minWidth="none">
            <Text size="supporting" weight="strong" style={{ lineHeight: 1.4 }}>
              {section.label}
            </Text>
          </Stack>
          <Text
            size="caption"
            tabular
            color={section.selected ? 'accent' : 'muted'}
            style={{ whiteSpace: 'nowrap' }}
          >
            {section.selected} / {section.total}
          </Text>
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent style={{ overflow: 'visible' }}>{children}</CollapsibleContent>
    </Collapsible>
  );
}

interface TableProps extends Omit<Props, 'group' | 'initialSelected'> {
  group: PermissionTable;
  label: string;
  header: string;
}

function ActionTable({
  group,
  label,
  header,
  selected,
  access,
  requiredBy,
  compact,
  apply,
  canAssign,
}: TableProps) {
  const [expanded, setExpanded] = useState<string>();
  const explicit = new Set(selected);
  const { rows } = group;
  const agents = group.id === 'agents';
  const noun = agents ? 'agents' : 'resources';
  const multiple = hasBulkChoice(group);
  const gateway =
    group.id === 'mcp' && rows.length === 1 && rows[0].cells.Allow?.scope === 'mcp:invoke';
  function column(action: string) {
    // Match the editable checkboxes exactly. A bulk edit must never pin a
    // requirement, clear a locked selection or modify a filtered-out row.
    const names = rows.flatMap((row) => {
      const scope = row.cells[action]?.scope;
      return row.individual && scope && !requiredBy.has(scope) && canAssign(scope) ? [scope] : [];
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
          verticalAlign: multiple ? 'top' : 'middle',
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
          {multiple && rows.filter((row) => row.individual && row.cells[action]).length > 1 && (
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
    <Table aria-label={label + ' permissions'} style={{ tableLayout: 'fixed' }}>
      {!gateway && (
        <TableHeader style={{ position: 'sticky', top: 0, zIndex: 1 }}>
          <TableRow>
            <TableHead
              style={{
                width:
                  group.actions.length === 1 ? '60%' : group.actions.length === 2 ? '46%' : '37%',
                paddingInline: compact ? 6 : 12,
              }}
            >
              {header}
            </TableHead>
            {group.actions.map(column)}
          </TableRow>
        </TableHeader>
      )}
      <TableBody>
        {rows.map((row) => {
          const cells = Object.values(row.cells);
          const id = cells[0].scope;
          const open = expanded === id;
          return (
            <Fragment key={id}>
              <TableRow data-selected={cells.some((c) => access.has(c.scope))}>
                <TableCell style={{ padding: '4px 0', width: gateway ? '60%' : undefined }}>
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
                    <Stack gap="tight">
                      <Text
                        size={compact ? 'micro' : 'caption'}
                        weight="emphasis"
                        style={{ lineHeight: 1.4 }}
                      >
                        {row.label}
                      </Text>
                      {gateway && (
                        <Text size="caption" color="muted" style={{ lineHeight: 1.4 }}>
                          Included with any tool. On its own, this grants no tools.
                        </Text>
                      )}
                    </Stack>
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
                              !!reasons || (!canAssign(cell.scope) && !explicit.has(cell.scope))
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
                            {!canAssign(cell.scope) && (
                              <Text size="caption" color="muted">
                                You cannot assign this permission directly.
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
                                  disabled={!canAssign(cell.scope) && !explicit.has(cell.scope)}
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
  );
}
