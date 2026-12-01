import { describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import type { ConnectionCatalogEntry } from '@runkora/shared/api';

import { ConnectionCards, ownedFirst } from './connection-cards';

const AVAILABLE = [
  { name: 'github', adapter: 'github', actions: ['issues:read'], baseline: [] },
] as unknown as ConnectionCatalogEntry[];

describe('ConnectionCards read-only', () => {
  it('disables the grant checkboxes and keeps the expand control', () => {
    render(<ConnectionCards available={AVAILABLE} value={[]} onChange={vi.fn()} disabled />);
    expect(screen.getByRole('checkbox', { name: 'Grant all github actions' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Expand github actions' })).toBeEnabled();
  });
});

describe('ConnectionCards with an Integration connection', () => {
  const MIXED: ConnectionCatalogEntry[] = [
    { name: 'prod-cluster', adapter: 'kubernetes', actions: ['pods:read'], baseline: [] },
    {
      name: 'github-example-org',
      adapter: 'github_app',
      actions: ['issues:read'],
      baseline: [],
      integration: 'github-example-org',
    },
  ];

  it('lists the Integration connection first, labelled with where it comes from', () => {
    render(<ConnectionCards available={MIXED} value={[]} onChange={vi.fn()} />);
    const grants = screen.getAllByRole('checkbox', { name: /^Grant all / });
    expect(grants.map((c) => c.getAttribute('aria-label'))).toEqual([
      'Grant all github-example-org actions',
      'Grant all prod-cluster actions',
    ]);
    expect(screen.getByText('from github-example-org')).toBeTruthy();
  });
});

describe('ownedFirst', () => {
  it('keeps each Integration together ahead of the rest, the rest in order', () => {
    const items = [
      { id: 'a' },
      { id: 'b', integration: 'slack-ops' },
      { id: 'c' },
      { id: 'd', integration: 'github-example-org' },
      { id: 'e', integration: 'slack-ops' },
    ];
    expect(ownedFirst(items).map((i) => i.id)).toEqual(['d', 'b', 'e', 'a', 'c']);
  });
});
