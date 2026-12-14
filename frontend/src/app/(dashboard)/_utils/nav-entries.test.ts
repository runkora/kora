import { describe, it, expect } from 'vitest';
import { APP_ROUTES } from '@runkora/lib/routing';

import { NAV_GROUPS } from './nav-entries';

describe('nav entries', () => {
  it('lists Limits under Control Plane behind platform:limits:read', () => {
    const group = NAV_GROUPS.find((g) => g.label === 'Control Plane');
    const entry = group?.items.find((item) => item.href === APP_ROUTES.limits);
    expect(entry).toBeDefined();
    expect(entry?.requiredScope).toBe('platform:limits:read');
  });
});
