import { expect, it } from 'vitest';
import { screen } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { ProfilePage } from './profile-page';
import { PERSON } from './profile-mock-data';

it('shows identity and eligible organisations without loading permissions or keys', () => {
  renderWithProviders(
    <ProfilePage
      {...PERSON}
      tenants={[
        { id: PERSON.tenantId, displayName: 'Engineering', active: true },
        { id: 'second', displayName: 'Support', active: false },
      ]}
    />,
  );
  expect(screen.getByRole('heading', { name: PERSON.name })).toBeVisible();
  expect(screen.getByText('Engineering')).toBeVisible();
  expect(screen.getByText('Support')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Copy tenant ID' })).toBeVisible();
  expect(screen.queryByText('Permissions')).toBeNull();
  expect(screen.queryByText('API keys')).toBeNull();
});
