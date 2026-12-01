/**
 * Integration tests for the header of DashboardHeader in Integrations and Skills.
 *
 * An integration page shows the section and the integration's name. The Skills overview shows the section title; a skill page shows the section and the
 * skill's folder name, following the Agents detail pattern.
 *
 * `next/navigation` is mocked, so each test controls the path.
 */
import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { SidebarStateProvider } from './sidebar-state';
import { DashboardHeader } from './dashboard-header';
import { APP_ROUTES } from '@runkora/lib/routing';

vi.mock('next/navigation', () => ({
  usePathname: vi.fn(),
}));

import { usePathname } from 'next/navigation';

function renderHeader(pathname: string) {
  vi.mocked(usePathname).mockReturnValue(pathname);
  return renderWithProviders(
    <SidebarStateProvider>
      <DashboardHeader />
    </SidebarStateProvider>,
  );
}

afterEach(() => {
  vi.mocked(usePathname).mockReset();
});

describe('DashboardHeader in Integrations', () => {
  it('shows the section, and the integration name on its page', () => {
    renderHeader(APP_ROUTES.integrations.detail('github-example-org'));

    expect(screen.getByRole('link', { name: 'Integrations' })).toHaveAttribute(
      'href',
      '/integrations',
    );
    expect(screen.getByText('github-example-org')).toBeInTheDocument();
  });

  it("leads from an MCP server's page back to the MCP servers tab", () => {
    renderHeader(APP_ROUTES.mcpGateway.server('github-example-org'));

    expect(screen.getByRole('link', { name: 'MCP Servers' })).toHaveAttribute(
      'href',
      '/integrations?tab=mcp-servers',
    );
    expect(screen.getByText('github-example-org')).toBeInTheDocument();
  });
});

describe('DashboardHeader in Skills', () => {
  it('overview: shows "Skills" as the section title', () => {
    renderHeader('/skills');

    expect(screen.getByText('Skills')).toBeInTheDocument();
  });

  it('overview: has no Back link', () => {
    renderHeader('/skills');

    expect(screen.queryByRole('link', { name: 'Back' })).not.toBeInTheDocument();
  });

  it("skill page: shows the skill's folder name as the breadcrumb label", () => {
    renderHeader(APP_ROUTES.skills.skill('team-skills', 'skills/react-expert'));

    expect(screen.getByText('Skills')).toBeInTheDocument();
    expect(screen.getByText('react-expert')).toBeInTheDocument();
    expect(screen.queryByText('team-skills')).not.toBeInTheDocument();
  });
});
