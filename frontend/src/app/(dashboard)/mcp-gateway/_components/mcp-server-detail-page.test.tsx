/** Unit tests for the MCP server detail's trust card. */
import { describe, expect, it } from 'vitest';
import { screen } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { McpServerDetailPage } from './mcp-server-detail-page';
import { GITHUB, SLACK } from './mcp-mock-data';

describe('McpServerDetailPage trust card', () => {
  it("says an Integration's server mints its credential from the Integration's connection", () => {
    renderWithProviders(
      <McpServerDetailPage serverSlug={GITHUB.name} server={GITHUB} tools={[]} error={null} />,
    );
    expect(screen.getByText('Credential from')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Open github-example-org' })).toHaveAttribute(
      'href',
      '/integrations/github-example-org',
    );
  });

  it('says nothing of an Integration for a standalone server', () => {
    renderWithProviders(
      <McpServerDetailPage serverSlug={SLACK.name} server={SLACK} tools={[]} error={null} />,
    );
    expect(screen.queryByText('Credential from')).toBeNull();
  });
});
