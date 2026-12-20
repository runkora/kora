import { describe, expect, it } from 'vitest';
import { screen } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { eventFiltersFromLink, filterParams, NO_FILTERS } from '../events/_types';
import { EventHistoryLink } from '@runkora/components';

describe('Event history links', () => {
  it('offers no link without permission to read events', () => {
    renderWithProviders(<EventHistoryLink kind="grant" id="g1" />, {
      scopes: ['platform:grants:read'],
    });
    expect(screen.queryByRole('link')).toBeNull();
  });

  it.each([
    ['role', 'qa & ops', ['policy.grant', 'policy.role'], 'roles/qa & ops'],
    ['grant', 'grant-1', ['policy.grant', 'policy.role'], 'grants/grant-1'],
    [
      'key',
      'key-1',
      [
        'identity.session',
        'identity.pat',
        'identity.delegation',
        'identity.tenant',
        'identity.integration_link',
      ],
      'pats/key-1',
    ],
    ['principal', 'trigger:abc', [], null],
  ] as const)('opens Events with the right filters for a %s', (kind, id, categories, query) => {
    renderWithProviders(<EventHistoryLink kind={kind} id={id} />, { scopes: ['events:read'] });
    const href = new URL((screen.getByRole('link') as HTMLAnchorElement).href);
    expect(href.pathname).toBe('/events');
    const filters = eventFiltersFromLink(Object.fromEntries(href.searchParams));
    expect(filters.exactSubject).toBe(kind !== 'principal');
    const params = filterParams(filters);
    expect(params.getAll('category')).toEqual(categories);
    expect(params.get('principal')).toBe(kind === 'principal' ? id : null);
    expect(params.get('q')).toBe(query);
  });

  it('ignores an unknown tab, repeated fields and upstream-only parameters', () => {
    expect(
      eventFiltersFromLink({
        tab: 'unknown',
        q: ['a', 'b'],
        principal: ['abc'],
        cursor: 'xyz',
        limit: '100',
      }),
    ).toEqual(NO_FILTERS);
  });
});
