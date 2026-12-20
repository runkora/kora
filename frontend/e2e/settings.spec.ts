import { expect, test, type Page } from '@playwright/test';
import { injectSessionCookie } from './fixtures';

async function session(page: Page, scopes: string[], token?: string) {
  await injectSessionCookie(page.context(), token);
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
  await expect(page.getByRole('tab', { name: 'Grant budgets' })).toHaveAttribute(
    'aria-selected',
    'true',
  );
  await expect(page.getByText('person-501', { exact: true })).toBeVisible();
  await page.getByRole('tab', { name: 'Role budgets' }).click();
  await expect(page.getByText('release-engineer', { exact: true })).toBeVisible();
  await expect(page.getByText(/\$300/).first()).toBeVisible();
});

test('members manage personal keys outside Profile and can still use a gateway bookmark', async ({
  page,
}) => {
  await session(page, ['skills:read']);
  await page.goto('/profile');
  await expect(page.getByRole('main').getByText('API keys')).toHaveCount(0);
  await page.getByRole('link', { name: 'API keys' }).click();
  await expect(page).toHaveURL('/settings/api-keys');
  await expect(page.getByRole('link', { name: 'API keys' })).toHaveAttribute(
    'aria-current',
    'page',
  );
  await expect(page.getByText('Access control')).toHaveCount(0);
  await page.getByRole('button', { name: 'Create key' }).click();
  await page.getByLabel(/^Name/).fill('skills-reader');
  await page.getByRole('button', { name: /continue/i }).click();
  await page.getByRole('button', { name: 'Inspect Skills and bundles', exact: true }).click();
  await expect(page.getByText('List available skills')).toBeVisible();
  await expect(page.getByRole('button', { name: /continue/i })).toBeDisabled();
  const read = page.getByRole('checkbox', { name: 'Read · Skills and bundles', exact: true });
  await read.press('Space');
  await expect(read).toBeChecked();
  await page.getByRole('button', { name: /continue/i }).click();
  await expect(page.getByRole('dialog').getByText('skills-reader')).toBeVisible();
  const category = page.getByRole('button', { name: 'Skills 1 scope', exact: true });
  await expect(category).toHaveAccessibleDescription('Read');
  // Only the row supplies vertical padding. The final row, including its
  // expanded content, should meet the inside edge of the card.
  const bottomGap = () =>
    category.evaluate((button) => {
      const card = button.closest('[data-slot="wizard-review-card"]')!;
      const row = button.closest('[data-slot="collapsible"]')!;
      return (
        card.getBoundingClientRect().bottom -
        parseFloat(getComputedStyle(card).borderBottomWidth) -
        row.getBoundingClientRect().bottom
      );
    });
  await expect.poll(bottomGap).toBeCloseTo(0);
  await category.click();
  await expect(page.getByText('skills:read', { exact: true })).toBeVisible();
  await expect.poll(bottomGap).toBeCloseTo(0);
  await page.goto('/model-gateway/keys');
  await expect(page).toHaveURL('/settings/api-keys');
  await expect(page.getByRole('button', { name: 'Create key' })).toBeEnabled();
});

test('API key steps stay above the permission sidebar and groups open in a menu on phones', async ({
  page,
}) => {
  await session(page, [], 'key-dependencies');
  await page.setViewportSize({ width: 1280, height: 844 });
  await page.goto('/settings/api-keys');
  await page.getByRole('button', { name: 'Create key' }).click();
  await page.getByLabel(/^Name/).fill('issues-reader');
  await page.getByRole('button', { name: /continue/i }).click();

  await expect(page.getByRole('dialog', { name: 'Create API key' })).toHaveAccessibleDescription(
    'Step 2 of 3. Permissions',
  );
  const steps = page.getByRole('navigation', { name: 'Create API key' });
  const groups = page.getByRole('navigation', { name: 'Permission groups' });
  const paste = page.getByRole('button', { name: 'Paste scopes' });
  await expect(steps.getByRole('button', { name: 'Permissions' })).toHaveAttribute(
    'aria-current',
    'step',
  );
  await expect(groups).toBeVisible();
  await expect(paste).toBeVisible();
  const table = page.getByRole('table', { name: /permissions/ });
  await expect(table).toBeVisible();
  expect((await steps.boundingBox())!.y).toBeLessThan((await groups.boundingBox())!.y);
  expect((await paste.boundingBox())!.x).toBeLessThan((await table.boundingBox())!.x);

  await page.setViewportSize({ width: 390, height: 844 });
  await expect(paste).toBeHidden();
  await page.getByRole('button', { name: /^Permission groups,/ }).click();
  await expect(
    page.getByRole('dialog', { name: 'Permissions', exact: true }),
  ).toHaveAccessibleDescription('Choose a permission group or add permissions.');
  await expect(groups).toBeVisible();
  await expect(paste).toBeVisible();
  await expect(page.getByRole('button', { name: 'Copy from key' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(table).toBeVisible();
});

test('a required permission stays centered under its column when the lock appears', async ({
  page,
}) => {
  await session(page, [], 'key-dependencies');
  await page.goto('/settings/api-keys');
  await page.getByRole('button', { name: 'Create key' }).click();
  await page.getByLabel(/^Name/).fill('issues-reader');
  await page.getByRole('button', { name: /continue/i }).click();
  await page.getByRole('checkbox', { name: 'Read · Issues' }).press('Space');
  const required = page.getByRole('checkbox', { name: /Read · Metadata/ });
  await expect(required).toBeChecked();
  await expect(required).toBeDisabled();
  const table = page.getByRole('table', { name: /permissions/ });
  const lock = page.getByRole('button', { name: /Why is .*metadata.* required/ });
  // Hades hides the native input. Measure the painted checkbox inside its label.
  const centers = () =>
    table.locator('input[type=checkbox]').evaluateAll((inputs) =>
      inputs.map((input) => {
        const box = input.closest('label')!.getBoundingClientRect();
        return box.left + box.width / 2;
      }),
    );
  for (const width of [1280, 390]) {
    await page.setViewportSize({ width, height: 844 });
    await expect(lock).toBeVisible();
    await expect
      .poll(async () => {
        const xs = await centers();
        return xs.length === 3 && Math.max(...xs) - Math.min(...xs) < 0.5;
      })
      .toBe(true);
  }
  await lock.click();
  await expect(page.getByText('Required by', { exact: true })).toBeVisible();
});

test('a setup link keeps the console return location', async ({ page }) => {
  await session(page, ['inference:invoke']);
  await page.goto('/model-gateway/setup?client=cli');
  await page.getByRole('link', { name: /Personal → API keys/ }).click();
  await expect(page).toHaveURL('/settings/api-keys');
  await page.getByRole('link', { name: 'Back to console' }).click();
  await expect(page).toHaveURL('/model-gateway/setup?client=cli');
});

test('members can inspect access sources, return from a previous link and update preferences', async ({
  page,
}) => {
  await session(page, ['skills:read'], 'settings-test-preferences');
  await page.route('**/api/integration-links', (route) => route.fulfill({ json: { data: [] } }));
  await page.goto('/profile?link_error=cancelled');
  await expect(page.getByText('The sign-in was cancelled.')).toBeVisible();
  await expect(page).toHaveURL('/settings/connected-accounts');
  await page.getByRole('link', { name: 'My access' }).click();
  await page.getByRole('tab', { name: 'Access sources' }).click();
  await expect(page.getByText('No roles or direct grants.')).toBeVisible();
  await page.getByRole('link', { name: 'Preferences' }).click();
  await page.getByLabel('Start page').click();
  await page.getByRole('option', { name: 'Skills' }).click();
  await expect(page.getByText('Saved', { exact: true })).toBeVisible();
  await page.goto('/');
  await expect(page).toHaveURL('/skills');
});

for (const width of [1440, 320]) {
  test(`permission popover rows align with search and fill the panel at ${width}px`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 844 });
    await session(page, ['platform:roles:read']);
    await page.goto('/policy/roles');
    const trigger = page.getByRole('button', { name: 'Inspect release-engineer, 1 scope' });
    await trigger.click();
    const panel = page.getByRole('dialog', { name: 'Permissions for release-engineer' });
    const row = panel.getByRole('button', { name: 'Agents 1 scope' });
    await expect(row).toBeVisible();
    const search = panel.getByLabel('Search scopes');
    await expect(search).toBeFocused();

    // The shell owns the hover gutter. A padded list wrapper would add a second gap.
    await expect
      .poll(() =>
        panel.evaluate((element) => {
          const style = getComputedStyle(element);
          const rect = element.getBoundingClientRect();
          const button = element.querySelector('button')!;
          const input = element.querySelector('input')!.getBoundingClientRect();
          return {
            bottom: Math.round(
              rect.bottom -
                button.getBoundingClientRect().bottom -
                parseFloat(style.borderBottomWidth) -
                parseFloat(style.paddingBottom),
            ),
            offset: Math.round(button.firstElementChild!.getBoundingClientRect().left - input.left),
            fits:
              rect.left >= 0 &&
              rect.right <= innerWidth &&
              element.scrollWidth <= element.clientWidth,
          };
        }),
      )
      .toEqual({ bottom: 0, offset: 0, fits: true });
    await row.click();
    const scope = panel.getByText('agents:read', { exact: true });
    await expect(scope).toBeVisible();
    const insets = () =>
      scope.evaluate((element) => {
        const dialog = element.closest('[role="dialog"]')!;
        const field = dialog.querySelector('input')!.getBoundingClientRect();
        const last = element.getBoundingClientRect();
        const panel = dialog.getBoundingClientRect();
        return Math.round(
          Math.max(
            Math.abs(last.left - field.left),
            Math.abs(panel.bottom - last.bottom - (field.left - panel.left)),
          ),
        );
      });
    await expect.poll(insets).toBeLessThanOrEqual(1);
    await search.fill('agents');
    await expect(panel.getByRole('status')).toHaveText(/1 of 1 scope/);
    await expect.poll(insets).toBeLessThanOrEqual(1);
    await page.keyboard.press('Escape');
    await expect(trigger).toBeFocused();
  });
}

test('direct grants search reaches later pages and keeps the recipient visible on a phone', async ({
  page,
}) => {
  await session(page, ['platform:grants:read', 'platform:grants:write']);
  await page.goto('/policy/grants');
  await expect(page.getByRole('button', { name: 'Create grant', exact: true })).toBeDisabled();
  await expect(page.getByText(/requires directory access/)).toBeVisible();
  await page.getByRole('button', { name: 'Next', exact: true }).click();
  await expect(page).toHaveURL('/policy/grants?page=2');
  await expect(page.getByText('person-51', { exact: true })).toBeVisible();
  await page.goBack();
  await expect(page.getByText('person-1', { exact: true })).toBeVisible();
  const search = page.getByPlaceholder('Search grants…');
  await search.fill('person-501');
  await expect(page.getByText('person-501', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'List view' }).click();
  await expect(search).toHaveValue('person-501');
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.getByRole('button', { name: 'Card view' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Inspect person-501, 1 scope' })).toBeInViewport();
  await page.getByRole('button', { name: 'View details for person-501' }).click();
  await expect(page.getByText('Grant ID · grant-501')).toBeVisible();
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Delete grant' }).click();
  const dialog = page.getByRole('dialog', { name: 'Delete grant' });
  await expect(dialog).toHaveAccessibleDescription(/Other grants or roles/);
  await expect(dialog.getByText('person-501', { exact: true })).toBeVisible();
  await dialog.getByRole('button', { name: 'Inspect person-501, 1 scope' }).click();
  await expect(page.getByRole('searchbox', { name: 'Search scopes' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(dialog.getByRole('button', { name: 'Delete grant' })).toBeVisible();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
});
