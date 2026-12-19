import { expect, it } from 'vitest';
import { APP_ROUTES } from '@runkora/lib/routing';
import { homePage } from './_utils';

it('only opens a visible console page at the dashboard root', () => {
  expect(homePage('/runs', [])).toBe('/runs');
  expect(homePage('/agents', [])).toBe('/runs');
  expect(homePage('/agents', ['agents:types:ci:read'])).toBe(APP_ROUTES.agents.list);
  expect(homePage('//example.com', [])).toBe('/runs');
  expect(homePage(APP_ROUTES.apiKeys, [])).toBe('/runs');
});
