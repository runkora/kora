import { describe, expect, it, vi } from 'vitest';
import { screen } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { LimitsView } from './limits-view';
import { MOCK_CONFIGURED, MOCK_USAGE } from './limits-mock-data';

vi.mock('next/navigation', () => ({ useRouter: () => ({ refresh: vi.fn() }) }));

const FAILED = 'Could not load the tenant limits. Try again.';

describe('LimitsView', () => {
  it('keeps the last good counts and adds a note when a refresh fails', () => {
    const { rerender } = renderWithProviders(
      <LimitsView usage={MOCK_USAGE} configured={MOCK_CONFIGURED} error={null} />,
    );
    expect(screen.getByText('8 / 10')).toBeInTheDocument();

    rerender(<LimitsView usage={null} configured={{}} error={FAILED} />);
    expect(screen.getByText('8 / 10')).toBeInTheDocument();
    expect(screen.getByText('600 requests per minute')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent(FAILED);
    expect(screen.getByRole('status')).toHaveTextContent('Showing the last counts that loaded');
  });

  it('drops the note when the next refresh succeeds', () => {
    const { rerender } = renderWithProviders(
      <LimitsView usage={MOCK_USAGE} configured={MOCK_CONFIGURED} error={null} />,
    );
    rerender(<LimitsView usage={null} configured={{}} error={FAILED} />);
    rerender(<LimitsView usage={{ ...MOCK_USAGE }} configured={MOCK_CONFIGURED} error={null} />);
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    expect(screen.getByText('8 / 10')).toBeInTheDocument();
  });

  it('shows the error alert when the first load fails, with no counts to keep', () => {
    renderWithProviders(<LimitsView usage={null} configured={{}} error={FAILED} />);
    expect(screen.getByRole('alert')).toHaveTextContent(FAILED);
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });
});
