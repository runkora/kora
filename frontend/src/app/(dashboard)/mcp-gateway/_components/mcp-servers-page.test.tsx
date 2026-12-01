/** Unit tests for the MCP servers list's cards and selection tray. */
import { describe, expect, it, vi } from 'vitest';
import { fireEvent, screen } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { McpServersPage } from './mcp-servers-page';
import { CUSTOM, GITHUB } from './mcp-mock-data';

vi.mock('next/navigation', () => ({ useRouter: () => ({ push: vi.fn() }) }));

describe('McpServersPage', () => {
  it('separates the card footer facts by layout, not a mid-dot', () => {
    const { container } = renderWithProviders(
      <McpServersPage servers={[GITHUB, CUSTOM]} error={null} />,
    );
    expect(screen.getByText('Never synced')).toBeVisible();
    expect(screen.getAllByText(/^Synced /)).toHaveLength(1);
    expect(container.textContent).not.toContain('·');
  });

  it('builds a config from the selection tray only', () => {
    renderWithProviders(<McpServersPage servers={[GITHUB]} error={null} />);
    expect(screen.queryByRole('button', { name: /Build config/ })).not.toBeInTheDocument();

    fireEvent.click(screen.getByLabelText(`Select ${GITHUB.display_name}`));
    expect(screen.getByRole('button', { name: /Build config/ })).toBeVisible();
    expect(screen.getByText('1 selected')).toBeVisible();
  });
});
