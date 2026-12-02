'use client';

/** @tier 3: integrations-scoped. Story decorator: the proposed Integrations chrome around a page story, at the story's own address. */

import type { Decorator } from '@storybook/react';
import { sessionRoutes } from '@runkora/storybook/dashboard-frame';
import { mockApi } from '@runkora/storybook/mock-api';
import { INTEGRATIONS_PATH, IntegrationsShell } from './integrations-shell';

/** Reads the address from the story's `nextjs.navigation.pathname`. */
export function integrationsPage(): Decorator {
  const withApi = mockApi(sessionRoutes());
  const WithShell: Decorator = (Story, context) => {
    const nextjs = context.parameters.nextjs as { navigation?: { pathname?: string } } | undefined;
    return withApi(
      () => (
        <IntegrationsShell location={nextjs?.navigation?.pathname ?? INTEGRATIONS_PATH}>
          <Story />
        </IntegrationsShell>
      ),
      context,
    );
  };
  return WithShell;
}
