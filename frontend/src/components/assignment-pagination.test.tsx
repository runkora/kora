import { afterEach, expect, it } from 'vitest';
import { screen, fireEvent } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { AssignmentPagination } from './assignment-pagination';

afterEach(() => {
  window.history.replaceState(null, '', '/');
});

it('keeps the grant budget tab addressable past the first 500 grants', () => {
  renderWithProviders(
    <AssignmentPagination page={2} limit={500} total={501} parameter="grantPage" />,
  );
  expect(screen.getByText('501–501 of 501 grants')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Next' })).toBeDisabled();
  fireEvent.click(screen.getByRole('button', { name: 'Previous' }));
  expect(window.location.search).toBe('?grantPage=1');
});

it('returns from a deleted last page to the first page in Settings', () => {
  renderWithProviders(<AssignmentPagination page={2} limit={50} total={50} />);
  fireEvent.click(screen.getByRole('button', { name: 'Back to first page' }));
  expect(new URLSearchParams(window.location.search).get('page')).toBe('1');
});
