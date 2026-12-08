import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { LimitsPage } from './limits-page';
import { MOCK_USAGE } from './limits-mock-data';

describe('LimitsPage', () => {
  it('lists each limit with its use, bar and level badge', () => {
    renderWithProviders(<LimitsPage usage={MOCK_USAGE} error={null} />);
    const items = within(screen.getByRole('list', { name: 'Tenant limits' })).getAllByRole(
      'listitem',
    );
    expect(items.map((i) => i.getAttribute('aria-label'))).toEqual([
      'Agents',
      'Triggers',
      'Roles',
      'Concurrent runs',
      'Concurrent sandboxes',
    ]);
    const agents = within(items[0]!);
    expect(agents.getByText('8 / 10')).toBeInTheDocument();
    expect(agents.getByText('At least 80% used')).toBeInTheDocument();
    expect(agents.getByRole('progressbar', { name: 'Agents use' })).toHaveAttribute(
      'aria-valuenow',
      '80',
    );
    expect(within(items[3]!).getByText('At limit')).toBeInTheDocument();
    expect(within(items[1]!).getByText('Below 50%')).toBeInTheDocument();
    expect(within(items[2]!).getByText('At least 50% used')).toBeInTheDocument();
  });

  it('shows the time of the last count', () => {
    renderWithProviders(<LimitsPage usage={MOCK_USAGE} error={null} />);
    expect(screen.getAllByText(/^Updated /)).toHaveLength(5);
  });

  it('does not claim that no limit is set when no usage is reported', () => {
    renderWithProviders(<LimitsPage usage={{}} error={null} />);
    expect(screen.getByText('No usage to show')).toBeInTheDocument();
    expect(screen.getByText(/Usage is not reported for this tenant yet/)).toBeInTheDocument();
    expect(screen.queryByText(/No limits are set/)).not.toBeInTheDocument();
    expect(screen.queryByRole('list')).not.toBeInTheDocument();
  });

  it('shows the error and no empty state when the load failed', () => {
    renderWithProviders(
      <LimitsPage usage={null} error="Could not load the tenant limits. Try again." />,
    );
    expect(screen.getByRole('alert')).toHaveTextContent('Could not load the tenant limits');
    expect(screen.queryByText('No usage to show')).not.toBeInTheDocument();
  });

  it('offers no way to change a limit', () => {
    renderWithProviders(<LimitsPage usage={MOCK_USAGE} error={null} />);
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument();
    expect(screen.getByText(/install operator sets limits on the KoraTenant/)).toBeInTheDocument();
  });
});
