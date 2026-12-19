import { describe, expect, it } from 'vitest';
import { scopeOptionsFor } from '@runkora/components/scope-option';
import { permissionGroups, resolvePermissions } from './permission-model';

const options = (...scopes: string[]) => scopes.map((scope) => ({ scope }));

describe('permissionGroups', () => {
  it('aligns only named agents and keeps mode and family grants out of their bulk actions', () => {
    const agents = Array.from({ length: 72 }, (_, i) => 'worker-' + i);
    const ids = agents.flatMap((slug) => [
      'agents:runs:' + slug + ':write',
      'agents:types:' + slug + ':read',
      'agents:runs:' + slug + ':read',
    ]);
    const groups = permissionGroups(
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
    const [group] = permissionGroups([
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
    const groups = permissionGroups(input);
    expect(groups).toEqual(permissionGroups([...input].reverse()));
    expect(groups.map((g) => g.id)).toEqual([
      'connection',
      'connection:org',
      'connection:other',
      'mcp',
      'mcp:org',
      'mcp:other',
    ]);
    expect(groups[1].actions).toEqual(['Read', 'Write']);
    expect(groups[1].rows[1].cells.Read.scope).toBe('connection:org:metadata:read');
    expect(groups[1].rows[1].cells.Write).toBeUndefined();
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
    const groups = permissionGroups(input);
    expect(groups.every((g) => g.actions.length <= 3)).toBe(true);
    expect(groups.find((g) => g.id === 'egress')?.actions).toEqual(['Allow']);
    const result = groups.flatMap((g) =>
      g.rows.flatMap((r) => Object.values(r.cells).map((c) => c.scope)),
    );
    expect(result.sort()).toEqual([...new Set(input.map((o) => o.scope))].sort());
    expect(groups).toEqual(permissionGroups([...input].reverse()));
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
