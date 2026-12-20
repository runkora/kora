/**
 * Integration tests for ScopeGuard.
 *
 * Strategy:
 * - `./permissions-provider` is vi.mock'd so `useSession` returns controllable
 *   session state without needing a live PermissionsProvider or MSW.
 * - Tests verify: optimistic children render while loading, children when
 *   scope is held, forbidden message when scope is absent, and covers
 *   semantics.
 */
import { describe, it, expect, vi } from 'vitest';
import { screen } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { Text } from '@runkora/hades';
import { ScopeGuard } from './scope-guard';

// ── Module mocks ──────────────────────────────────────────────────────────────

vi.mock('./permissions-provider', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./permissions-provider')>()),
  useSession: vi.fn().mockReturnValue({ scopes: [], user: null, loaded: false }),
}));

import { useSession } from './permissions-provider';

// ── Helpers ───────────────────────────────────────────────────────────────────

function renderGuard(scope: string) {
  return renderWithProviders(
    <ScopeGuard scope={scope}>
      <Text>Protected content</Text>
    </ScopeGuard>,
  );
}

// ── Tests ─────────────────────────────────────────────────────────────────────

describe('ScopeGuard', () => {
  it('renders children optimistically while the session is not yet loaded', () => {
    vi.mocked(useSession).mockReturnValue({ scopes: [], user: null, loaded: false });
    renderGuard('platform:grants:read');
    expect(screen.getByText('Protected content')).toBeInTheDocument();
  });

  it('renders children when the principal holds the required scope', () => {
    vi.mocked(useSession).mockReturnValue({
      scopes: ['platform:grants:read'],
      user: null,
      loaded: true,
    });
    renderGuard('platform:grants:read');
    expect(screen.getByText('Protected content')).toBeInTheDocument();
  });

  it('renders the Access required message when the required scope is absent', () => {
    vi.mocked(useSession).mockReturnValue({ scopes: [], user: null, loaded: true });
    renderGuard('platform:grants:read');
    expect(screen.getByText('Access required')).toBeInTheDocument();
    expect(screen.getByText('platform:grants:read')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Review my access' })).toHaveAttribute(
      'href',
      '/settings/my-access?scope=platform%3Agrants%3Aread',
    );
  });

  it('does not render children when the scope is absent', () => {
    vi.mocked(useSession).mockReturnValue({ scopes: [], user: null, loaded: true });
    renderGuard('platform:grants:read');
    expect(screen.queryByText('Protected content')).not.toBeInTheDocument();
  });

  it('a different action does not satisfy the guard: platform:grants:read does not satisfy platform:grants:write', () => {
    vi.mocked(useSession).mockReturnValue({
      scopes: ['platform:grants:read'],
      user: null,
      loaded: true,
    });
    renderGuard('platform:grants:write');
    expect(screen.getByText('Access required')).toBeInTheDocument();
    expect(screen.queryByText('Protected content')).not.toBeInTheDocument();
  });

  it('a broader scope covers the guard scope', () => {
    vi.mocked(useSession).mockReturnValue({
      scopes: ['platform:read'],
      user: null,
      loaded: true,
    });
    renderGuard('platform:grants:read');
    expect(screen.getByText('Protected content')).toBeInTheDocument();
  });
});
