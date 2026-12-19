/**
 * Integration tests for DashboardSidebar.
 *
 * Strategy:
 * - `next/navigation` is vi.mock'd so `usePathname` returns a controllable value.
 * - `./permissions-provider` is vi.mock'd so `useSession` returns controllable
 *   scopes without needing a live PermissionsProvider + MSW. The provider's own
 *   fetch behaviour is tested separately.
 * - `next/link` is vi.mock'd with a marker so the "client-side routing" test
 *   below can assert that nav items render through next/link rather than a
 *   plain `<a>` (regression coverage for #385). A raw `<a>` forces a full
 *   document navigation on click, which unmounts the dashboard layout and
 *   resets PermissionsProvider's RBAC state on every nav click. getByRole
 *   ('link', ...) alone can't tell the two apart since both render an <a> with
 *   the same href — this mock makes that distinction testable.
 *
 * Default state (empty scopes) renders Control Plane and Model Gateway groups.
 * Settings replace both groups for account and policy routes.
 * Security and System groups have been removed (no built features behind them yet).
 */
import { describe, it, expect, vi } from 'vitest';
import { fireEvent, screen } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { APP_ROUTES } from '@runkora/lib/routing';
import { DashboardSidebar } from './dashboard-sidebar';

// ── Module mocks ──────────────────────────────────────────────────────────────

const router = vi.hoisted(() => ({ prefetch: vi.fn() }));
vi.mock('next/navigation', () => ({
  usePathname: vi.fn().mockReturnValue('/'),
  useRouter: () => router,
}));

vi.mock('./permissions-provider', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./permissions-provider')>()),
  useSession: vi.fn().mockReturnValue({ scopes: [], user: null, loaded: false }),
}));

vi.mock('next/link', () => ({
  default: ({
    href,
    onClick,
    children,
    ...props
  }: {
    href: string;
    onClick?: () => void;
    children: React.ReactNode;
  } & React.AnchorHTMLAttributes<HTMLAnchorElement>) => (
    <a href={href} onClick={onClick} data-testid="next-link" {...props}>
      {children}
    </a>
  ),
}));

import { usePathname } from 'next/navigation';
import { useSession } from './permissions-provider';

// ── Helpers ───────────────────────────────────────────────────────────────────

function renderSidebar() {
  return renderWithProviders(<DashboardSidebar />);
}

// ── Tests ─────────────────────────────────────────────────────────────────────

describe('DashboardSidebar', () => {
  describe('prefetch', () => {
    it('prefetches a route on mouse hover or focus, and not on render', () => {
      router.prefetch.mockClear();
      renderSidebar();
      expect(router.prefetch).not.toHaveBeenCalled();

      const link = screen.getAllByTestId('next-link')[0]!;
      const href = link.getAttribute('href');
      fireEvent.pointerEnter(link, { pointerType: 'mouse' });
      fireEvent.focus(link);

      expect(router.prefetch).toHaveBeenCalledTimes(2);
      for (const [arg] of router.prefetch.mock.calls) expect(arg).toBe(href);
    });

    it('does nothing on touch, so iOS Safari keeps the tap as a click', () => {
      router.prefetch.mockClear();
      renderSidebar();

      const link = screen.getAllByTestId('next-link')[0]!;
      fireEvent.pointerEnter(link, { pointerType: 'touch' });
      fireEvent.mouseEnter(link);
      fireEvent.touchStart(link);

      expect(router.prefetch).not.toHaveBeenCalled();
    });
  });

  describe('navigation groups', () => {
    it('renders Control Plane and Model Gateway group labels by default', () => {
      renderSidebar();
      expect(screen.getByText('Control Plane')).toBeInTheDocument();
      expect(screen.getByText('Model Gateway')).toBeInTheDocument();
    });

    it('does not render Security or System group labels', () => {
      renderSidebar();
      expect(screen.queryByText('Security')).not.toBeInTheDocument();
      expect(screen.queryByText('System')).not.toBeInTheDocument();
    });

    it('hides the Policy group when the user has no scopes', () => {
      renderSidebar();
      expect(screen.queryByText('Policy')).not.toBeInTheDocument();
    });

    it('keeps policy tools out of everyday navigation even for administrators', () => {
      vi.mocked(useSession).mockReturnValueOnce({
        scopes: ['platform:grants:read'],
        user: null,
        loaded: true,
      });
      renderSidebar();
      expect(screen.queryByText('Policy')).toBeNull();
      expect(screen.queryByText('Direct grants')).toBeNull();
    });
  });

  describe('scoped nav entries', () => {
    it('hides Environments and Models when the user has no scopes', () => {
      renderSidebar();
      expect(screen.queryByRole('link', { name: /environments/i })).not.toBeInTheDocument();
      expect(screen.queryByRole('link', { name: /^models$/i })).not.toBeInTheDocument();
    });

    it('shows Environments when the user holds agents:environments:read', () => {
      vi.mocked(useSession).mockReturnValueOnce({
        scopes: ['agents:environments:read'],
        user: null,
        loaded: true,
      });
      renderSidebar();
      expect(screen.getByRole('link', { name: /environments/i })).toHaveAttribute(
        'href',
        APP_ROUTES.environments,
      );
    });

    it('hides Agents without agents:types:read', () => {
      renderSidebar();
      expect(screen.queryByRole('link', { name: /agents/i })).not.toBeInTheDocument();
    });

    it('shows Agents to a user holding only per-agent read scopes', () => {
      vi.mocked(useSession).mockReturnValueOnce({
        scopes: ['agents:types:pr-summariser:read'],
        user: null,
        loaded: true,
      });
      renderSidebar();
      expect(screen.getByRole('link', { name: /agents/i })).toBeInTheDocument();
    });

    it('shows Integrations to a reader with no scopes, who still sees the MCP servers tab', () => {
      vi.mocked(useSession).mockReturnValueOnce({ scopes: [], user: null, loaded: true });
      renderSidebar();
      expect(screen.getByRole('link', { name: 'Integrations' })).toHaveAttribute(
        'href',
        APP_ROUTES.integrations.list,
      );
    });

    it.each([
      ['the Integrations page', APP_ROUTES.integrations.list],
      ['an integration page', APP_ROUTES.integrations.detail('github-example-org')],
      ['an MCP server page', APP_ROUTES.mcpGateway.server('github-example-org')],
    ])('keeps Integrations active on %s', (_, pathname) => {
      vi.mocked(usePathname).mockReturnValueOnce(pathname);
      renderSidebar();
      expect(screen.getByRole('link', { name: 'Integrations' })).toHaveAttribute(
        'aria-current',
        'page',
      );
    });

    it('hides Agents from a user holding only per-agent write scopes', () => {
      vi.mocked(useSession).mockReturnValueOnce({
        scopes: ['agents:types:pr-summariser:write'],
        user: null,
        loaded: true,
      });
      renderSidebar();
      expect(screen.queryByRole('link', { name: /agents/i })).not.toBeInTheDocument();
    });

    it('a broader scope covers a nav scope', () => {
      vi.mocked(useSession).mockReturnValueOnce({
        scopes: ['agents:read'],
        user: null,
        loaded: true,
      });
      renderSidebar();
      expect(screen.getByRole('link', { name: /agents/i })).toBeInTheDocument();
      expect(screen.getByRole('link', { name: /environments/i })).toBeInTheDocument();
    });

    it('highlights personal API keys in settings', () => {
      vi.mocked(usePathname).mockReturnValueOnce(APP_ROUTES.apiKeys);
      renderSidebar();
      expect(screen.getByRole('link', { name: 'API keys' })).toHaveAttribute(
        'aria-current',
        'page',
      );
    });

    it('shows only personal settings to a member', () => {
      vi.mocked(usePathname).mockReturnValueOnce(APP_ROUTES.profile);
      renderSidebar();
      expect(screen.getByRole('link', { name: 'API keys' })).toHaveAttribute(
        'href',
        APP_ROUTES.apiKeys,
      );
      expect(screen.getByRole('navigation', { name: 'Settings' })).toBeVisible();
      expect(screen.getByRole('link', { name: 'Profile' })).toHaveAttribute('aria-current', 'page');
      expect(screen.getByRole('link', { name: 'Back to console' })).toHaveAttribute(
        'href',
        APP_ROUTES.runs,
      );
      expect(screen.queryByText('Access control')).toBeNull();
      expect(screen.queryByText('Diagnostics')).toBeNull();
      expect(screen.queryByText('Control Plane')).toBeNull();
      expect(screen.queryByText('Model Gateway')).toBeNull();
    });

    it('separates access from diagnostics and respects independent role permissions', () => {
      vi.mocked(usePathname).mockReturnValueOnce(APP_ROUTES.policy.evaluate);
      vi.mocked(useSession).mockReturnValueOnce({
        scopes: ['platform:grants:read'],
        user: null,
        loaded: true,
      });
      renderSidebar();
      expect(screen.getByRole('link', { name: 'Check access' })).toHaveAttribute(
        'aria-current',
        'page',
      );
      expect(screen.getByText('Access control')).toBeVisible();
      expect(screen.getByText('Diagnostics')).toBeVisible();
      expect(screen.getByText('Direct grants')).toBeVisible();
      expect(screen.getByText('Bundle status')).toBeVisible();
      expect(screen.queryByText('Roles')).toBeNull();
    });

    it('shows Roles to a roles-only admin', () => {
      vi.mocked(usePathname).mockReturnValueOnce(APP_ROUTES.policy.roles);
      vi.mocked(useSession).mockReturnValueOnce({
        scopes: ['platform:roles:read'],
        user: null,
        loaded: true,
      });
      renderSidebar();
      expect(screen.queryByText('Direct grants')).toBeNull();
      expect(screen.queryByText('Diagnostics')).toBeNull();
      expect(screen.getByRole('link', { name: /roles/i })).toHaveAttribute(
        'href',
        APP_ROUTES.policy.roles,
      );
    });

    it('shows Models when the user holds inference:list', () => {
      vi.mocked(useSession).mockReturnValueOnce({
        scopes: ['inference:list'],
        user: null,
        loaded: true,
      });
      renderSidebar();
      expect(screen.getByRole('link', { name: /^models$/i })).toBeInTheDocument();
    });
  });

  describe('nav link hrefs', () => {
    it('Runs link points to APP_ROUTES.runs', () => {
      renderSidebar();
      expect(screen.getByRole('link', { name: 'Runs' })).toHaveAttribute('href', APP_ROUTES.runs);
    });

    it('Models link points to the correct route', () => {
      vi.mocked(useSession).mockReturnValueOnce({
        scopes: ['inference:list'],
        user: null,
        loaded: true,
      });
      renderSidebar();
      expect(screen.getByRole('link', { name: /models/i })).toHaveAttribute(
        'href',
        APP_ROUTES.modelGateway.models,
      );
    });

    it('Agents link points to APP_ROUTES.agents.list', () => {
      vi.mocked(useSession).mockReturnValueOnce({
        scopes: ['agents:types:read'],
        user: null,
        loaded: true,
      });
      renderSidebar();
      expect(screen.getByRole('link', { name: /agents/i })).toHaveAttribute(
        'href',
        APP_ROUTES.agents.list,
      );
    });

    it('non-scoped Model Gateway links point to the correct routes', () => {
      renderSidebar();
      expect(screen.getByRole('link', { name: /my usage/i })).toHaveAttribute(
        'href',
        APP_ROUTES.modelGateway.myUsage,
      );
      expect(screen.getByRole('link', { name: /logs/i })).toHaveAttribute(
        'href',
        APP_ROUTES.modelGateway.logs,
      );
      expect(screen.queryByRole('link', { name: /api keys/i })).toBeNull();
      expect(screen.getByRole('link', { name: /setup/i })).toHaveAttribute(
        'href',
        APP_ROUTES.modelGateway.setup,
      );
    });
  });

  describe('active state', () => {
    it('keeps Skills active on a skill page', () => {
      vi.mocked(usePathname).mockReturnValue(APP_ROUTES.skills.skill('team-skills', 'skills/pdf'));
      // Both entries are scope-gated: grant them so the test can check which is active.
      vi.mocked(useSession).mockReturnValueOnce({
        scopes: ['agents:read', 'skills:read'],
        user: null,
        loaded: true,
      });
      renderSidebar();
      expect(screen.getByRole('link', { name: 'Skills' })).toHaveAttribute('aria-current', 'page');
      expect(screen.getByRole('link', { name: 'Agents' })).not.toHaveAttribute('aria-current');
    });

    it('marks Runs as the current page on /runs', () => {
      vi.mocked(usePathname).mockReturnValue(APP_ROUTES.runs);
      renderSidebar();
      expect(screen.getByRole('link', { name: 'Runs' })).toHaveAttribute('aria-current', 'page');
    });
  });

  describe('client-side routing', () => {
    // Regression test for #385: nav items must render through next/link, not
    // a plain `<a>`. Both render an <a href="..."> with the same text, so
    // getByRole('link', ...).toHaveAttribute('href', ...) alone can't tell
    // them apart — a plain anchor would pass every other test in this file.
    // Only next/link preserves the dashboard layout (and PermissionsProvider's
    // RBAC state) across navigation instead of triggering a full page reload.
    // The mock above tags next/link's output with data-testid="next-link" so
    // this test can distinguish the two implementations.
    it('renders every non-wip nav item through next/link', () => {
      vi.mocked(useSession).mockReturnValueOnce({
        scopes: ['platform:grants:read', 'agents:environments:read', 'inference:list'],
        user: null,
        loaded: true,
      });
      renderSidebar();

      const links = screen.getAllByRole('link');
      expect(links.length).toBeGreaterThan(0);
      for (const link of links) {
        expect(link).toHaveAttribute('data-testid', 'next-link');
      }
    });
  });
});
