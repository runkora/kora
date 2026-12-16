import { expect, test, type Page } from '@playwright/test';
import { injectSessionCookie } from './fixtures';

async function session(page: Page, scopes: string[]) {
  await injectSessionCookie(page.context());
  await page.route('**/api/auth/session', (route) =>
    route.fulfill({
      json: {
        user: { sub: 'user-e2e', email: 'e2e@runkora.test', name: 'E2E User' },
        tenantId: 'test-tenant',
        permissions: { scopes },
      },
    }),
  );
}

test('Settings replaces console navigation and returns to the filtered page', async ({ page }) => {
  await session(page, [
    'skills:read',
    'platform:grants:read',
    'platform:roles:read',
    'platform:budgets:read',
  ]);
  await page.goto('/skills?search=review');
  await expect(page.getByRole('link', { name: 'Budgets' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Roles' })).toHaveCount(0);
  await page.getByRole('link', { name: 'Settings', exact: true }).click();
  await expect(page).toHaveURL('/profile');
  const settings = page.getByRole('navigation', { name: 'Settings' });
  await expect(settings.getByRole('link', { name: 'Profile' })).toHaveAttribute(
    'aria-current',
    'page',
  );
  await expect(page.getByRole('link', { name: 'Budgets' })).toHaveCount(0);
  await settings.getByRole('link', { name: 'Roles' }).click();
  await expect(page).toHaveURL('/policy/roles');
  await expect(settings.getByRole('link', { name: 'Roles' })).toHaveAttribute(
    'aria-current',
    'page',
  );
  await expect(page.getByText('release-engineer', { exact: true }).first()).toBeVisible();
  await expect(page.getByText(/\$300/)).toHaveCount(0);
  await settings.getByRole('link', { name: 'Back to console' }).click();
  await expect(page).toHaveURL('/skills?search=review');
  await expect(page.getByRole('link', { name: 'Budgets' })).toBeVisible();
});

test('a roles-only reader can use a policy bookmark', async ({ page }) => {
  await session(page, ['platform:roles:read']);
  await page.goto('/policy');
  await expect(page).toHaveURL('/policy/roles');
  await expect(page.getByRole('link', { name: 'Roles' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Direct grants' })).toHaveCount(0);
  await expect(page.getByRole('link', { name: 'Back to console' })).toHaveAttribute(
    'href',
    '/runs',
  );
});

test('a member can leave Settings from the mobile drawer', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await session(page, ['skills:read']);
  await page.goto('/skills');
  const open = page.getByRole('button', { name: 'Open navigation' });
  await open.click();
  await page.getByRole('link', { name: 'Settings', exact: true }).click();
  await expect(page).toHaveURL('/profile');
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await open.click();
  await expect(page.getByRole('link', { name: 'Profile' })).toBeVisible();
  await expect(page.getByText('Access control')).toHaveCount(0);
  await page.getByRole('link', { name: 'Back to console' }).click();
  await expect(page).toHaveURL('/skills');
});

test('Model Gateway retains role limits and reaches later pages of grant budgets', async ({
  page,
}) => {
  await session(page, ['platform:roles:read', 'platform:grants:read', 'platform:budgets:read']);
  await page.goto('/model-gateway/budgets?grantPage=2');
  await expect(page.getByRole('tab', { name: 'Grant Budgets' })).toHaveAttribute(
    'aria-selected',
    'true',
  );
  await expect(page.getByText('person-501', { exact: true })).toBeVisible();
  await page.getByRole('tab', { name: 'Role Budgets' }).click();
  await expect(page.getByText('release-engineer', { exact: true })).toBeVisible();
  await expect(page.getByText(/\$300/).first()).toBeVisible();
});
