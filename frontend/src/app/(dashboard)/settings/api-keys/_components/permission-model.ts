import type { ScopeOption } from '@runkora/components/scope-option';

export interface PermissionRow {
  label: string;
  cells: Record<string, ScopeOption>;
}

export interface PermissionGroup {
  id: string;
  label: string;
  actions: string[];
  rows: PermissionRow[];
}

// Index each leaf's dependencies under its own scope and every covering path
// with the same action, just like policy.IndexRequirements. A family choice can
// imply a dependency without adding every leaf to the key.
function dependencyIndex(options: ScopeOption[]) {
  const edges = new Map<string, Set<string>>();
  const unavailable = new Set<string>();
  for (const { scope, requires, requiresUnavailable } of options) {
    if (!requires?.length && !requiresUnavailable) continue;
    const path = scope.split(':');
    const action = path.pop()!;
    do {
      const parent = [...path, action].join(':');
      if (requiresUnavailable) unavailable.add(parent);
      const deps = edges.get(parent) ?? new Set<string>();
      for (const dependency of requires ?? []) deps.add(dependency);
      edges.set(parent, deps);
      path.pop();
    } while (path.length);
  }
  return { edges, unavailable };
}

// Mirrors policy.ScopeNameGrammar in backend/internal/platform/policy/hierarchy.go. A dependency
// with a different spelling may still be conferred by policy.
export function assignable(scope: string) {
  return /^[a-z0-9:_-]{1,255}$/.test(scope);
}

export function coveringScope(scope: string, held: Set<string>) {
  const parts = scope.split(':');
  const action = parts.pop()!;
  while (parts.length > 1) {
    parts.pop();
    const family = [...parts, action].join(':');
    if (held.has(family)) return family;
  }
}

/** Preview policy expansion. Only the explicit selections are sent to Identity. */
export function resolvePermissions(options: ScopeOption[], selected: string[]) {
  const { edges, unavailable } = dependencyIndex(options);
  const all = new Set(selected);
  const requiredBy = new Map<string, string[]>();
  // Track reachability separately for each root. A shared dependency must
  // stay locked until its last reason goes away, even through a cycle.
  for (const root of new Set(selected)) {
    if (!edges.has(root)) continue;
    const reached = new Set([root]);
    for (const scope of reached) {
      for (const next of edges.get(scope) ?? []) {
        if (reached.has(next)) continue;
        reached.add(next);
        all.add(next);
        const reasons = requiredBy.get(next) ?? [];
        reasons.push(root);
        requiredBy.set(next, reasons);
      }
    }
  }
  const available = new Set(options.map((o) => o.scope));
  const suggestions = new Set<string>();
  for (const entry of options) {
    if (!all.has(entry.scope)) continue;
    for (const companion of entry.suggests ?? []) {
      if (
        available.has(companion) &&
        assignable(companion) &&
        !all.has(companion) &&
        !coveringScope(companion, all)
      )
        suggestions.add(companion);
    }
  }
  return { all: [...all], requiredBy, unavailable, suggestions: [...suggestions] };
}

function title(value: string) {
  return value.replace(/[-_]/g, ' ').replace(/^./, (c) => c.toUpperCase());
}

const agentActions = new Map([
  ['types:read', 'View agent'],
  ['runs:read', 'Read runs'],
  ['runs:write', 'Manage runs'],
]);

// Use vocabulary metadata when present. Bare entries fall back to the canonical scope.
// Keep mode-wide and family grants out of bulk selections of named resources.
function position({ scope, resourceType, path: segments }: ScopeOption) {
  const parts = scope.split(':');
  const resource = resourceType || parts[0];
  const verb = parts.at(-1)!;
  const path = segments?.length ? segments : parts.slice(1, -1);
  const [kind, slug] = path;
  if (resource === 'agents' && path.length === 2 && slug !== 'autonomous' && slug !== 'delegated') {
    const action = agentActions.get(kind + ':' + verb);
    if (action) return { id: 'agents', label: 'Agents', row: slug, action };
    if (kind === 'usage' && verb === 'read') {
      return { id: 'agents:usage', label: 'Agent usage', row: slug, action: 'Read' };
    }
  }
  const action = title(verb);
  if (resource === 'mcp' || resource === 'connection') {
    const label = resource === 'mcp' ? 'MCP' : 'Connection';
    if (path.length > 1) {
      return {
        id: resource + ':' + kind,
        label: label + ' · ' + kind,
        row: path.slice(1).join(' / '),
        action,
      };
    }
    return {
      id: resource,
      label: label + ' access',
      row: path.length ? 'All · ' + kind : label,
      action,
    };
  }
  if (resource === 'agents') {
    return {
      id: 'agents:general',
      label: 'Agent administration',
      row: path.join(' / ') || 'All agents',
      action,
    };
  }
  if (resource === 'trigger' && !path.length && verb === 'fire') {
    return { id: 'trigger:general', label: 'All triggers', row: 'All manual triggers', action };
  }
  if (resource === 'inference' && verb === 'use' && path.length < 2) {
    return {
      id: 'inference:families',
      label: 'Model families',
      row: path.length ? 'All · ' + kind : 'All models',
      action,
    };
  }
  return { id: resource, label: title(resource), row: path.join(' / ') || resource, action };
}

const columnOrder = [...agentActions.values(), 'Read', 'Write', 'Use'];
function order(action: string) {
  const i = columnOrder.indexOf(action);
  return i < 0 ? columnOrder.length : i;
}

interface Cell {
  row: string;
  action: string;
  option: ScopeOption;
}

function matrix(cells: Cell[]) {
  const actions = new Set<string>();
  const rows = new Map<string, PermissionRow>();
  const labels = new Set<string>();
  for (const { row, action, option } of cells) {
    actions.add(action);
    // Open-ended actions (e.g. host names) and ambiguous display labels
    // fall back to exact scopes. Never drop a choice on a name collision.
    if (actions.size > 3 || action.length > 15) return;
    let target = rows.get(row);
    if (!target) {
      const label = title(row);
      if (labels.has(label)) return;
      labels.add(label);
      target = { label, cells: Object.create(null) };
      rows.set(row, target);
    }
    if (target.cells[action]) return;
    target.cells[action] = option;
  }
  return {
    actions: [...actions].sort((a, b) => order(a) - order(b) || a.localeCompare(b)),
    rows: [...rows.values()].sort((a, b) => a.label.localeCompare(b.label)),
  };
}

export function permissionGroups(options: ScopeOption[]): PermissionGroup[] {
  const groups = new Map<string, { label: string; cells: Cell[] }>();
  for (const option of new Map(options.map((o) => [o.scope, o])).values()) {
    const { id, label, row, action } = position(option);
    let group = groups.get(id);
    if (!group) {
      group = { label, cells: [] };
      groups.set(id, group);
    }
    group.cells.push({ row, action, option });
  }
  return [...groups]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([id, { label, cells }]) => {
      const table = matrix(cells) ?? {
        actions: ['Allow'],
        rows: cells
          .map(({ option }) => ({ label: option.scope, cells: { Allow: option } }))
          .sort((a, b) => a.label.localeCompare(b.label)),
      };
      return { id, label, ...table };
    });
}
