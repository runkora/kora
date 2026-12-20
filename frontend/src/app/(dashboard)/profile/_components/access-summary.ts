import { scopeCovers } from '@runkora/lib/permissions';
import type { ScopesExplainResponse } from '@runkora/shared/api';

export interface PermissionSource {
  key: string;
  kind: 'Role' | 'Grant';
  name: string;
  scopes: string[];
}

export function permissionSources(data: ScopesExplainResponse): PermissionSource[] {
  return [
    ...data.from_roles.map((r) => ({
      key: 'role:' + r.role,
      kind: 'Role' as const,
      name: r.role,
      scopes: r.scopes,
    })),
    ...data.from_grants.map((g) => ({
      key: 'grant:' + g.grant_id,
      kind: 'Grant' as const,
      name: g.grant_id,
      scopes: g.scopes,
    })),
  ];
}

// Common questions have a stable label even when there is no matching scope.
// Keep narrower scopes separate so a specific agent never looks like all agents.
const tasks = new Map([
  ['agents:types:read', 'View agents'],
  ['agents:types:write', 'Create and edit agents'],
  ['agents:runs:write', 'Start agent runs'],
  ['agents:environments:read', 'View environments'],
  ['skills:read', 'Browse skills'],
  ['triggers:read', 'View triggers'],
  ['triggers:write', 'Manage triggers'],
  ['events:read', 'View events'],
  ['inference:list', 'List available models'],
  ['inference:invoke', 'Send inference requests'],
  ['platform:roles:read', 'View roles'],
  ['platform:roles:write', 'Manage roles'],
  ['platform:grants:read', 'View direct grants'],
  ['platform:grants:write', 'Manage direct grants'],
]);

export interface Capability {
  label: string;
  scope: string;
  matches: string[];
  coverage: 'Granted' | 'Limited' | 'No match';
  sources: string[];
}

export function accessSummary(
  data: ScopesExplainResponse,
  entries: { scope: string; description?: string }[] = [],
  requestedScope?: string,
): Capability[] {
  const descriptions = new Map(entries.map((e) => [e.scope, e.description]));
  const sources = permissionSources(data);
  const effective = [...new Set(data.effective_scopes)];
  const categories = requestedScope ? [requestedScope] : [...tasks.keys()];
  // Every scope not explained by a task still appears in the summary.
  const other = requestedScope
    ? []
    : effective.filter((s) => !categories.some((c) => scopeCovers(c, s) || scopeCovers(s, c)));
  return [...categories, ...other]
    .map<Capability>((scope) => {
      const full = effective.filter((s) => scopeCovers(s, scope));
      const matches = full.length ? full : effective.filter((s) => scopeCovers(scope, s));
      const labels = sources
        .filter((source) => source.scopes.some((s) => matches.includes(s)))
        .map((s) => (s.kind === 'Role' ? s.name : 'Direct grant'));
      return {
        scope,
        label: tasks.get(scope) || descriptions.get(scope) || scope,
        matches,
        coverage: full.length ? 'Granted' : matches.length ? 'Limited' : 'No match',
        sources: [...new Set(labels)],
      };
    })
    .sort((a, b) => Number(!a.matches.length) - Number(!b.matches.length));
}
