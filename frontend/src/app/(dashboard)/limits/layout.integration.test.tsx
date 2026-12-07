/**
 * The limits layout guards every page below it with platform:limits:read. The session
 * hook is mocked as in scope-guard.integration.test.tsx, so the test reads the scope the
 * layout asks for rather than the guard's own rules.
 */
import { describe, it, expect, vi } from 'vitest';
import { screen } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { Text } from '@runkora/hades';
import LimitsLayout from './layout';

vi.mock('../_components/permissions-provider', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../_components/permissions-provider')>()),
  useSession: vi.fn().mockReturnValue({ scopes: [], user: null, loaded: true }),
}));

import { useSession } from '../_components/permissions-provider';

function renderLayout() {
  return renderWithProviders(
    <LimitsLayout>
      <Text>Limits content</Text>
    </LimitsLayout>,
  );
}

describe('LimitsLayout', () => {
  it('renders the page for a principal that holds platform:limits:read', () => {
    vi.mocked(useSession).mockReturnValue({
      scopes: ['platform:limits:read'],
      user: null,
      loaded: true,
    });
    renderLayout();
    expect(screen.getByText('Limits content')).toBeInTheDocument();
  });

  it('shows Forbidden to a principal without it', () => {
    vi.mocked(useSession).mockReturnValue({
      scopes: ['platform:grants:read'],
      user: null,
      loaded: true,
    });
    renderLayout();
    expect(screen.getByText('Forbidden')).toBeInTheDocument();
    expect(screen.queryByText('Limits content')).not.toBeInTheDocument();
  });
});
