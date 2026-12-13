import { expect, it } from 'vitest';
import { screen } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { OverviewTab } from './overview-tab';
import { STATS_EMPTY } from './policy-mock-data';

it.each([
  { states: [], header: 'No Bundles' },
  { states: ['current'], header: 'Bundles Current' },
  { states: ['stale'], header: 'Bundle Stale' },
  { states: ['current', 'pending'], header: 'Bundle Status Unknown' },
  { states: ['pending', 'failing'], header: 'Bundle Failing' },
  { states: ['failing', 'denied'], header: 'Bundle Denied' },
])('reports $header for $states', ({ states, header }) => {
  const tenants = states.map((status, index) => ({ tenant_id: String(index), status }));
  renderWithProviders(
    <OverviewTab
      stats={{ ...STATS_EMPTY, bundles: { tenants } }}
      recentGrants={[]}
      roles={[]}
      vocabulary={[]}
      routes={[]}
    />,
  );
  expect(screen.getByText(header)).toBeVisible();
  for (const status of states) expect(screen.getByText(status)).toBeVisible();
});
