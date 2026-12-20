import { expect, it } from 'vitest';
import { APP_ROUTES } from '@runkora/lib/routing';
import { accessLanding } from './nav-entries';

it('opens the first permitted access page for policy bookmarks', () => {
  expect(accessLanding(['platform:roles:read'])).toBe(APP_ROUTES.policy.roles);
  expect(accessLanding(['platform:grants:read'])).toBe(APP_ROUTES.policy.grants);
  expect(accessLanding([])).toBeUndefined();
});
