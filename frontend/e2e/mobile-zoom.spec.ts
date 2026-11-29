/**
 * iOS Safari zooms the page when a field with a computed font-size under 16px takes focus.
 * Playwright's WebKit does not emulate that zoom, so this guards the cause: the computed size.
 * Runs under the webkit-iphone project only (see playwright.config.ts).
 */
import { test, expect, type Route } from '@playwright/test';
import { injectSessionCookie } from './fixtures';

const json = (route: Route, body: unknown) =>
  route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });

test('the New Run field computes to at least 16px on an iPhone', async ({ page }) => {
  await injectSessionCookie(page.context());
  await page.route('**/api/auth/session', (route) =>
    json(route, {
      user: { sub: 'user-e2e', email: 'e2e@runkora.test', name: 'Sam Lee' },
      expiresAt: Math.floor(Date.now() / 1000) + 3600,
      permissions: { scopes: [], evaluatedAt: Math.floor(Date.now() / 1000) },
    }),
  );
  await page.route('**/api/agents/types', (route) =>
    json(route, {
      data: [
        {
          id: 'at-coder',
          slug: 'coder',
          name: 'Coder',
          description: 'Coder does things.',
          identity_mode: 'autonomous',
          state: 'active',
          can_run: true,
        },
      ],
    }),
  );
  await page.route('**/api/agents/runs/stream?*', (route) =>
    route.fulfill({ status: 200, contentType: 'text/event-stream', body: ': open\n\n' }),
  );
  await page.route('**/api/agents/runs?*', (route) => json(route, { data: [], next_cursor: null }));

  await page.goto('/chat');
  const field = page.getByRole('textbox', { name: 'Describe the work' });
  await expect(field).toBeVisible();
  const size = await field.evaluate((el) => parseFloat(getComputedStyle(el).fontSize));
  expect(size).toBeGreaterThanOrEqual(16);
});
