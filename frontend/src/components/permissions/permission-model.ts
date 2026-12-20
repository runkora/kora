import type { Integration } from '@runkora/shared/api';
import { PROVIDER_LABEL } from '@runkora/components/provider-logo';
import type { ScopeOption } from '@runkora/components/scope-option';

export interface PermissionRow {
  // A row covering future resources always needs an explicit choice.
  individual: boolean;
  label: string;
  cells: Record<string, ScopeOption>;
}

export type IntegrationInfo = Pick<
  Integration,
  'name' | 'provider' | 'display_name' | 'connection' | 'mcp_server'
>;

export interface PermissionGroup {
  id: string;
  label: string;
  sections: PermissionSection[];
}

export interface PermissionSection {
  id: string;
  label: string;
  provider?: IntegrationInfo['provider'];
  tables: PermissionTable[];
}

export interface PermissionTable {
  id: string;
  label: string;
  actions: string[];
  rows: PermissionRow[];
}

// Index each leaf's dependencies under its own scope and every covering path
// with the same action, just like policy.IndexRequirements. A family choice can
// imply a dependency without adding every leaf to the selection.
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

/** Preview policy expansion. Only explicit selections are submitted. */
export function resolvePermissions(
  options: ScopeOption[],
  selected: string[],
  canAssign = assignable,
) {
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
        canAssign(companion) &&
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
function position({ scope, resourceType, path: segments }: ScopeOption, prefixes: Set<string>) {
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
    const api = resource === 'connection';
    const label = api ? 'API access' : 'MCP tools';
    if (!kind) {
      if (scope === 'mcp:invoke') {
        return {
          id: 'mcp',
          label: 'MCP gateway',
          row: 'Access the MCP gateway',
          action: 'Allow',
          bulk: false,
        };
      }
      return { id: resource, label, row: scope, action: 'Allow', bulk: false };
    }
    const family = path.length === 1;
    const name = path.slice(1).join(' / ');
    const prefix = !api && prefixes.has(scope);
    return {
      id: resource + ':' + kind + (api && path.length > 2 ? ':qualified' : ''),
      label: api && path.length > 2 ? 'Repository access' : label,
      row: family
        ? api
          ? 'All API resources'
          : 'All tools on ' + kind
        : prefix
          ? name + ' · All tools'
          : name,
      action,
      bulk: !family && !prefix,
      first: family,
    };
  }
  if (resource === 'agents') {
    return {
      id: 'agents:general',
      label: 'Agent administration',
      bulk: false,
      row: path.join(' / ') || 'All agents',
      action,
    };
  }
  if (resource === 'skills') {
    if (scope === 'skills:read')
      return {
        id: resource,
        label: 'Skills',
        row: 'Skills and bundles',
        action,
        bulk: false,
        first: true,
      };
    if (scope === 'skills:bundle:use' || scope === 'skills:bundles:write') {
      return { id: resource, label: 'Skills', row: 'Skill bundles', action, bulk: false };
    }
  }
  if (resource === 'trigger' || resource === 'triggers') {
    return {
      id: 'trigger',
      label: 'Triggers',
      action,
      row:
        path.join(' / ') ||
        (resource === 'trigger' ? 'All manual triggers' : 'Triggers and sources'),
      bulk: path.length > 0,
      first: !path.length && resource === 'triggers',
    };
  }
  if (resource === 'inference') {
    if (verb === 'use') {
      return {
        id: 'inference:models',
        label: 'Models',
        action,
        row: !kind ? 'All models' : path.length === 1 ? kind + ' / All models' : path.join(' / '),
        bulk: path.length >= 2,
        first: !kind,
      };
    }
    if (!path.length)
      return { id: resource, label: 'Inference', row: 'Model gateway', action, bulk: false };
  }
  if (resource === 'egress' && !path.length && verb === 'connect') {
    return {
      id: 'egress:general',
      label: 'All destinations',
      bulk: false,
      row: 'All hosts',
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
  individual: boolean;
  first: boolean;
  row: string;
  action: string;
  option: ScopeOption;
}

function matrix(cells: Cell[]) {
  const actions = new Set<string>();
  const rows = new Map<string, PermissionRow>();
  const labels = new Set<string>();
  const pinned = new Set<string>();
  for (const { row, action, option, individual, first } of cells) {
    actions.add(action);
    // Open-ended actions (e.g. host names) and ambiguous display labels
    // fall back to exact scopes. Never drop a choice on a name collision.
    if (actions.size > 3 || action.length > 15) return;
    let target = rows.get(row);
    if (!target) {
      const label = title(row);
      if (labels.has(label)) return;
      labels.add(label);
      target = { label, individual, cells: Object.create(null) };
      if (first) pinned.add(label);
      rows.set(row, target);
    }
    if (target.cells[action] || target.individual !== individual) return;
    target.cells[action] = option;
  }
  return {
    actions: [...actions].sort((a, b) => order(a) - order(b) || a.localeCompare(b)),
    rows: [...rows.values()].sort(
      (a, b) =>
        Number(pinned.has(b.label)) - Number(pinned.has(a.label)) || a.label.localeCompare(b.label),
    ),
  };
}

export function permissionTables(options: ScopeOption[]): PermissionTable[] {
  // Identify MCP rollups before search filters away their descendants.
  const prefixes = new Set<string>();
  for (const { scope } of options) {
    if (!scope.startsWith('mcp:') || !scope.endsWith(':use')) continue;
    const path = scope.split(':').slice(0, -1);
    while (path.length > 2) {
      path.pop();
      prefixes.add(path.join(':') + ':use');
    }
  }
  const groups = new Map<string, { label: string; cells: Cell[] }>();
  for (const option of new Map(options.map((o) => [o.scope, o])).values()) {
    const { id, label, row, action, bulk = true, first = false } = position(option, prefixes);
    let group = groups.get(id);
    if (!group) {
      group = { label, cells: [] };
      groups.set(id, group);
    }
    group.cells.push({ row, action, option, individual: bulk, first });
  }
  return [...groups]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([id, { label, cells }]) => {
      const table = matrix(cells) ?? {
        actions: ['Allow'],
        rows: cells
          .map(({ option, individual }) => ({
            label: option.scope,
            individual,
            cells: { Allow: option },
          }))
          .sort((a, b) => a.label.localeCompare(b.label)),
      };
      return { id, label, ...table };
    });
}

const categories = new Map([
  ['agents', 'Agents'],
  ['integrations', 'Integrations'],
  ['inference', 'Inference'],
  ['trigger', 'Triggers'],
  ['egress', 'Network access'],
  ['platform', 'Platform'],
]);

/** Only the caller's scopes produce rows. The directory supplies names and ownership,
 * never selectable permissions. A missing directory means ownership is unknown. */
export function permissionGroups(
  options: ScopeOption[],
  integrations?: IntegrationInfo[],
): PermissionGroup[] {
  const owners = new Map<string, IntegrationInfo>();
  for (const integration of integrations ?? []) {
    if (integration.connection) owners.set('connection:' + integration.connection, integration);
    if (integration.mcp_server) owners.set('mcp:' + integration.mcp_server, integration);
  }
  const groups = new Map<string, PermissionGroup>();
  const sections = new Map<string, PermissionSection>();
  for (const table of permissionTables(options)) {
    const [resource, name] = table.id.split(':');
    const integration = resource === 'connection' || resource === 'mcp';
    const id = integration ? 'integrations' : resource;
    const group: PermissionGroup = groups.get(id) ?? {
      id,
      label: categories.get(id) ?? title(resource),
      sections: [],
    };
    groups.set(id, group);

    let sectionId = table.id;
    let label = table.label;
    let provider: IntegrationInfo['provider'] | undefined;
    if (integration) {
      const owner = owners.get(resource + ':' + name);
      if (!name) {
        sectionId = resource;
      } else if (owner) {
        sectionId = 'integration:' + owner.name;
        provider = owner.provider;
        label = PROVIDER_LABEL[provider] + ' · ' + (owner.display_name || owner.name);
      } else if (integrations) {
        // A standalone server can share a name with an unrelated connection.
        sectionId = resource + ':' + name;
        label = (resource === 'connection' ? 'Connection · ' : 'MCP server · ') + name;
      } else {
        // Without directory access, group by exact scope path and avoid guessing a provider.
        sectionId = 'name:' + name;
        label = name;
      }
    } else if (table.id === 'agents') {
      label = 'Individual agents';
    } else if (resource === 'inference') {
      sectionId = resource;
      label = group.label;
    } else if (table.id === 'egress') {
      label = 'Destinations';
    }
    const key = id + '/' + sectionId;
    let section = sections.get(key);
    if (!section) {
      section = { id: sectionId, label, provider, tables: [] };
      group.sections.push(section);
      sections.set(key, section);
    }
    section.tables.push(table);
  }
  const integrationsGroup = groups.get('integrations');
  if (integrationsGroup) {
    const rank = (section: PermissionSection) =>
      section.id === 'mcp' ? 0 : section.provider ? 1 : 2;
    const labels = new Map<string, number>();
    for (const { label } of integrationsGroup.sections)
      labels.set(label, (labels.get(label) ?? 0) + 1);
    for (const section of integrationsGroup.sections) {
      if (section.provider && labels.get(section.label)! > 1) {
        section.label += ' (' + section.id.slice('integration:'.length) + ')';
      }
    }
    integrationsGroup.sections.sort((a, b) => rank(a) - rank(b) || a.label.localeCompare(b.label));
  }
  const order = [...categories.keys()];
  const rank = (id: string) => (categories.has(id) ? order.indexOf(id) : order.length);
  return [...groups.values()].sort(
    (a, b) => rank(a.id) - rank(b.id) || a.label.localeCompare(b.label),
  );
}
