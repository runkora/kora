import { expect, it, vi } from 'vitest';
import { screen } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { LogsProvider } from '../_context/logs-context';
import { LogsTab } from './logs-tab';

vi.mock('next/navigation', () => ({ useSearchParams: () => new URLSearchParams() }));

it.each(['key-a', 'other'])('shows inference stats only for the selected key (%s)', (id) => {
  renderWithProviders(
    <LogsProvider
      initialRecords={[]}
      initialHasNextPage={false}
      initialNextCursor={null}
      initialPats={[
        {
          id: 'key-a',
          revision: 'revision-1',
          name: 'laptop-cli',
          created_at: '2026-01-01',
          expires_at: '2099-01-01',
          revoked_at: null,
          scopes: [],
        },
      ]}
      initialKeyUsage={{ token_id: id, request_count: 4, last_used: '2026-12-10T00:00:00Z' }}
      initialError={null}
      selectedKeyId="key-a"
    >
      <LogsTab selectedKeyId="key-a" />
    </LogsProvider>,
  );
  expect(screen.queryByText(/laptop-cli · 4 inference requests/) !== null).toBe(id === 'key-a');
});
