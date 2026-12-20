import { describe, expect, it } from 'vitest';
import { scopeOptionsFor } from '@runkora/components/scope-option';
import { permissionGroups, permissionTables, resolvePermissions } from './permission-model';

const options = (...scopes: string[]) => scopes.map((scope) => ({ scope }));

describe('permissionTables', () => {
  it('aligns only named agents and keeps mode and family grants out of their bulk actions', () => {
    const agents = Array.from({ length: 72 }, (_, i) => 'worker-' + i);
    const ids = agents.flatMap((slug) => [
      'agents:runs:' + slug + ':write',
      'agents:types:' + slug + ':read',
      'agents:runs:' + slug + ':read',
    ]);
    const groups = permissionTables(
      options(
        ...ids,
        'agents:runs:write',
        'agents:runs:delegated:write',
        'agents:types:autonomous:write',
        'agents:usage:worker-0:read',
      ),
    );
    const group = groups[0];
    expect(group.id).toBe('agents');
    expect(group.actions).toEqual(['View agent', 'Read runs', 'Manage runs']);
    expect(group.rows).toHaveLength(72);
    expect(group.rows[0]).toEqual({
      label: 'Worker 0',
      individual: true,
      cells: {
        'View agent': { scope: 'agents:types:worker-0:read' },
        'Read runs': { scope: 'agents:runs:worker-0:read' },
        'Manage runs': { scope: 'agents:runs:worker-0:write' },
      },
    });
    expect(group.rows.flatMap((r) => Object.values(r.cells).map((c) => c.scope)).sort()).toEqual(
      [...ids].sort(),
    );
    expect(groups.find((g) => g.id === 'agents:usage')?.rows[0].cells.Read.scope).toBe(
      'agents:usage:worker-0:read',
    );
  });
  it('aligns new vocabulary resources by path and keeps their original scope names', () => {
    const [group] = permissionTables([
      { scope: 'catalog:project-a:read', resourceType: 'catalog', path: ['project-a'] },
      { scope: 'catalog:project-a:write', resourceType: 'catalog', path: ['project-a'] },
      { scope: 'catalog:project-b:read' },
    ]);
    expect(group.actions).toEqual(['Read', 'Write']);
    expect(group.rows.map((row) => row.label)).toEqual(['Project a', 'Project b']);
    expect(group.rows[0].cells.Write.scope).toBe('catalog:project-a:write');
    expect(group.rows[1].cells.Write).toBeUndefined();
  });
  it('groups categories and tools by service, independently of family grants', () => {
    const input = options(
      'connection:org:issues:write',
      'connection:org:issues:read',
      'connection:org:metadata:read',
      'connection:org:read',
      'connection:other:issues:read',
      'mcp:org:use',
      'mcp:org:issues:use',
      'mcp:other:issues:use',
    );
    const groups = permissionTables(input);
    expect(groups).toEqual(permissionTables([...input].reverse()));
    expect(groups.map((g) => g.id)).toEqual([
      'connection:org',

      'connection:other',
      'mcp:org',

      'mcp:other',
    ]);
    expect(groups[0].actions).toEqual(['Read', 'Write']);
    expect(groups[0].rows[2].cells.Read.scope).toBe('connection:org:metadata:read');
    expect(groups[0].rows[2].cells.Write).toBeUndefined();
  });
  it('retains unknown, duplicate and colliding names without inflating the column count', () => {
    const input = options(
      'other',
      'egress:a',
      'egress:b',
      'egress:c',
      'egress:d',
      'egress:a',
      'plugin:some-tool:use',
      'plugin:some_tool:use',
      'test:__proto__',
      'test:constructor',
    );
    const groups = permissionTables(input);
    expect(groups.every((g) => g.actions.length <= 3)).toBe(true);
    expect(groups.find((g) => g.id === 'egress')?.actions).toEqual(['Allow']);
    const result = groups.flatMap((g) =>
      g.rows.flatMap((r) => Object.values(r.cells).map((c) => c.scope)),
    );
    expect(result.sort()).toEqual([...new Set(input.map((o) => o.scope))].sort());
    expect(groups).toEqual(permissionTables([...input].reverse()));
  });
});

describe('permissionGroups', () => {
  it('keeps a single sidebar entry per category and isolates family grants from column selection', () => {
    const input = options(
      'agents:types:dev:read',
      'agents:usage:dev:read',
      'agents:read',
      'inference:anthropic:use',
      'inference:anthropic:sonnet:use',
      'trigger:build:fire',
      'triggers:read',
      'trigger:fire',
      'egress:connect',
      'egress:example:connect',
      'platform:users:read',
      'connection:repo:read',
      'connection:repo:issues:read',
      'connection:repo:issues:project:read',
      'mcp:repo:use',
      'mcp:repo:list_issues:use',
      'mcp:invoke',
    );
    const groups = permissionGroups(input);
    expect(groups.map((g) => g.label)).toEqual([
      'Agents',
      'Integrations',
      'Inference',
      'Triggers',
      'Network access',
      'Platform',
    ]);
    expect(groups).toEqual(permissionGroups([...input].reverse()));
    const tables = groups.flatMap((g) => g.sections.flatMap((s) => s.tables));
    const names = tables.flatMap((t) =>
      t.rows.flatMap((r) => Object.values(r.cells).map((c) => c.scope)),
    );
    expect(names.sort()).toEqual(input.map((c) => c.scope).sort());
    const individual = tables.flatMap((t) =>
      t.rows.filter((r) => r.individual).flatMap((r) => Object.values(r.cells).map((c) => c.scope)),
    );
    expect(individual.sort()).toEqual(
      [
        'agents:types:dev:read',
        'agents:usage:dev:read',
        'connection:repo:issues:project:read',
        'connection:repo:issues:read',
        'egress:example:connect',
        'inference:anthropic:sonnet:use',
        'mcp:repo:list_issues:use',
        'platform:users:read',
        'trigger:build:fire',
      ].sort(),
    );
  });

  it('keeps skills, triggers and inference in one visible section each', () => {
    const input = options(
      'skills:bundle:use',
      'skills:bundles:write',
      'skills:read',
      'trigger:fire',
      'triggers:read',
      'triggers:write',
      'inference:invoke',
      'inference:list',
      'inference:use',
      'inference:anthropic:use',
      'inference:anthropic:haiku:use',
    );
    const groups = permissionGroups(input);
    expect(groups.every((g) => g.sections.length === 1)).toBe(true);
    const tables = groups.flatMap((g) => g.sections[0].tables);
    const rows = (id: string) => tables.find((t) => t.id === id)!.rows;
    expect(rows('skills').map((r) => r.label)).toEqual(['Skills and bundles', 'Skill bundles']);
    expect(rows('skills')[1].cells).toMatchObject({
      Use: { scope: 'skills:bundle:use' },
      Write: { scope: 'skills:bundles:write' },
    });
    expect(rows('trigger').map((r) => r.label)).toEqual([
      'Triggers and sources',
      'All manual triggers',
    ]);
    expect(rows('inference:models').map((r) => r.label)).toEqual([
      'All models',
      'Anthropic / All models',
      'Anthropic / haiku',
    ]);
    expect(groups).toEqual(permissionGroups(input.reverse()));
  });

  it('uses projected child names, keeps standalone resources separate and distinguishes duplicate account labels', () => {
    const scopes = options(
      'connection:a:issues:read',
      'mcp:b:list:use',
      'mcp:a:search:use',
      'connection:b:write',
      'connection:c:issues:write',
    );
    const integration = {
      provider: 'github' as const,
      display_name: 'Org',
      name: 'first',
      connection: 'a',
      mcp_server: 'b',
    };
    const [group] = permissionGroups(scopes, [
      integration,
      { ...integration, name: 'second', connection: 'c', mcp_server: '' },
      { ...integration, name: 'absent', connection: 'other', mcp_server: '' },
    ]);
    expect(group.sections.map((s) => s.label)).toEqual([
      'GitHub · Org (first)',
      'GitHub · Org (second)',
      'Connection · b',
      'MCP server · a',
    ]);
    expect(group.sections[0].tables.map((t) => t.id)).toEqual(['connection:a', 'mcp:b']);
    expect(
      permissionGroups(options('connection:a:read', 'mcp:a:list:use'), [])[0].sections,
    ).toHaveLength(2);
    expect(
      permissionGroups(options('connection:a:read', 'mcp:a:list:use'))[0].sections.map(
        (s) => s.label,
      ),
    ).toEqual(['a']);
  });
});

describe('resolvePermissions', () => {
  it('carries requires from effective entries and releases shared dependencies only after the last choice', () => {
    const root = 'mcp:team:use';
    const leaf = 'mcp:team:issues:use';
    const read = 'connection:team:issues:read';
    const meta = 'connection:team:metadata:read';
    const second = 'connection:team:content:read';
    const entries = scopeOptionsFor(
      [root, leaf, read, meta, second],
      [
        { scope: leaf, requires: [read] },
        { scope: read, requires: [meta] },
        { scope: second, requires: [meta] },
      ],
    );
    const first = resolvePermissions(entries, [root, second, second]);
    expect(first.all).toEqual([root, second, read, meta]);
    expect(first.requiredBy.get(meta)).toEqual([root, second]);
    expect(first.requiredBy.get(read)).toEqual([root]);
    expect(resolvePermissions(entries, [second]).requiredBy.get(meta)).toEqual([second]);
    expect(resolvePermissions(entries, []).all).toEqual([]);
    expect(resolvePermissions(entries, [meta, second]).requiredBy.get(meta)).toEqual([second]);
    expect(resolvePermissions(entries, [meta])).toMatchObject({
      all: [meta],
      requiredBy: new Map(),
    });
  });
  it('handles cycles, self references and a required scope absent from the options', () => {
    const entries = [
      { scope: 'a:read', requires: ['b:read', 'a:read'] },
      { scope: 'b:read', requires: ['a:read', 'c:read'] },
    ];
    const { all, requiredBy } = resolvePermissions(entries, ['a:read']);
    expect(all).toEqual(['a:read', 'b:read', 'c:read']);
    expect(requiredBy.has('a:read')).toBe(false);
    expect(requiredBy.get('c:read')).toEqual(['a:read']);
  });
  it('takes dependencies only from covered descendants with the same action', () => {
    const entries = [
      { scope: 'mcp:github:use', requires: ['global:read'] },
      { scope: 'mcp:github:issues:use', requires: ['issues:read'] },
      { scope: 'mcp:github:issues:write', requires: ['issues:write'] },
      { scope: 'mcp:github-other:issues:use', requires: ['other:read'] },
    ];
    expect(resolvePermissions(entries, ['mcp:github:issues:use']).all).toEqual([
      'mcp:github:issues:use',
      'issues:read',
    ]);
    expect(resolvePermissions(entries, ['mcp:github:use']).all).toEqual([
      'mcp:github:use',
      'global:read',
      'issues:read',
    ]);
  });
});

it('marks covered families with redacted dependencies and keeps optional suggestions separate', () => {
  const family = 'mcp:ci:use';
  const child = 'mcp:ci:report:use';
  const other = 'mcp:invoke';
  const options = scopeOptionsFor(
    [family, child, other],
    [
      { scope: child, requires_unavailable: true },
      { scope: family, suggests: [other] },
    ],
  );
  const access = resolvePermissions(options, [family]);
  expect(access.unavailable.has(family)).toBe(true);
  expect(access.unavailable.has(other)).toBe(false);
  expect(access.suggestions).toEqual([other]);
  expect(access.all).toEqual([family]);
  expect(resolvePermissions(options, [family, other]).suggestions).toEqual([]);
});
