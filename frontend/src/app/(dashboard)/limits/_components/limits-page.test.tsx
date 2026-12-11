import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { USAGE_REFRESH_MS, USAGE_REPORT_MS } from '../constants';
import { LimitsPage } from './limits-page';
import { MOCK_CONFIGURED, MOCK_USAGE } from './limits-mock-data';

describe('LimitsPage', () => {
  it('lists each limit with its use, bar and level badge', () => {
    renderWithProviders(
      <LimitsPage usage={MOCK_USAGE} configured={MOCK_CONFIGURED} error={null} />,
    );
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

  it('shows the request rate and the sandbox size cap as values with no bar, badge or update time', () => {
    renderWithProviders(
      <LimitsPage usage={MOCK_USAGE} configured={MOCK_CONFIGURED} error={null} />,
    );
    const items = within(screen.getByRole('list', { name: 'Configured limits' })).getAllByRole(
      'listitem',
    );
    expect(items.map((i) => i.getAttribute('aria-label'))).toEqual([
      'Request rate',
      'Sandbox size',
    ]);
    expect(within(items[0]!).getByText('600 requests per minute')).toBeInTheDocument();
    expect(within(items[1]!).getByText('CPU 2, Memory 4Gi')).toBeInTheDocument();
    for (const item of items) {
      expect(within(item).queryByRole('progressbar')).not.toBeInTheDocument();
      expect(within(item).queryByText(/used|At limit|Below/)).not.toBeInTheDocument();
      expect(within(item).queryByText(/^Updated /)).not.toBeInTheDocument();
    }
    expect(screen.getAllByRole('progressbar')).toHaveLength(5);
  });

  it('shows the configured values when no count is reported yet', () => {
    renderWithProviders(
      <LimitsPage usage={{}} configured={{ requestsPerMinute: 30 }} error={null} />,
    );
    expect(screen.queryByText('No usage to show')).not.toBeInTheDocument();
    expect(screen.getByText('30 requests per minute')).toBeInTheDocument();
    expect(screen.queryByRole('list', { name: 'Tenant limits' })).not.toBeInTheDocument();
  });

  it('leaves out the configured section when the tenant sets neither value', () => {
    renderWithProviders(<LimitsPage usage={MOCK_USAGE} configured={{}} error={null} />);
    expect(screen.queryByRole('list', { name: 'Configured limits' })).not.toBeInTheDocument();
  });

  it('shows the time of the last count', () => {
    renderWithProviders(
      <LimitsPage usage={MOCK_USAGE} configured={MOCK_CONFIGURED} error={null} />,
    );
    expect(screen.getAllByText(/^Updated /)).toHaveLength(5);
  });

  it('does not claim that no limit is set when no usage is reported', () => {
    renderWithProviders(<LimitsPage usage={{}} configured={{}} error={null} />);
    expect(screen.getByText('No usage to show')).toBeInTheDocument();
    expect(screen.getByText(/Usage is not reported for this tenant yet/)).toBeInTheDocument();
    expect(screen.queryByText(/No limits are set/)).not.toBeInTheDocument();
    expect(screen.queryByRole('list')).not.toBeInTheDocument();
  });

  it('shows the error and no empty state when the load failed', () => {
    renderWithProviders(
      <LimitsPage
        usage={null}
        configured={{}}
        error="Could not load the tenant limits. Try again."
      />,
    );
    expect(screen.getByRole('alert')).toHaveTextContent('Could not load the tenant limits');
    expect(screen.queryByText('No usage to show')).not.toBeInTheDocument();
  });

  it('states the refresh and report intervals from their constants', () => {
    renderWithProviders(<LimitsPage usage={{}} configured={{}} error={null} />);
    expect(
      screen.getByText(
        new RegExp(
          `refreshed every ${USAGE_REFRESH_MS / 1000} seconds.*lag by up to ${USAGE_REPORT_MS / 1000} seconds`,
        ),
      ),
    ).toBeInTheDocument();
  });

  it('shows a note beside the counts when a refresh failed', () => {
    renderWithProviders(
      <LimitsPage
        usage={MOCK_USAGE}
        configured={MOCK_CONFIGURED}
        error={null}
        refreshError="Could not load the tenant limits. Try again."
      />,
    );
    expect(screen.getByRole('status')).toHaveTextContent('Could not load the tenant limits');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getByText('8 / 10')).toBeInTheDocument();
  });

  it('offers no way to change a limit', () => {
    renderWithProviders(
      <LimitsPage usage={MOCK_USAGE} configured={MOCK_CONFIGURED} error={null} />,
    );
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument();
    expect(screen.getByText(/install operator sets limits on the KoraTenant/)).toBeInTheDocument();
  });
});
