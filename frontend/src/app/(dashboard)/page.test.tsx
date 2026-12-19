import { render } from '@testing-library/react';
import { vi } from 'vitest';
import { redirect } from 'next/navigation';
import HomeRoute from './page';
import { PreferencesProvider } from './_preferences/preferences-context';
import { mergeWithDefaults } from './_preferences/preferences.schema';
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

const session = vi.hoisted(() => ({ loaded: false, scopes: ['agents:types:ci:read'] }));
vi.mock('next/navigation', () => ({ redirect: vi.fn(() => null) }));
vi.mock('./_components/permissions-provider', () => ({ useSession: () => session }));
it('waits for session scopes before redirecting to the saved page', () => {
  const view = () => (
    <PreferencesProvider
      initialPreferences={mergeWithDefaults({ display: { home: APP_ROUTES.agents.list } })}
    >
      <HomeRoute />
    </PreferencesProvider>
  );
  const { container, rerender } = render(view());
  expect(container).toBeEmptyDOMElement();
  expect(redirect).not.toHaveBeenCalled();
  session.loaded = true;
  rerender(view());
  expect(redirect).toHaveBeenCalledWith(APP_ROUTES.agents.list);
});
