import { act, renderHook } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { fetchUsage } from '../_services/usage-api';
import { useLogs } from './use-logs';

vi.mock('../_services/usage-api', () => ({ fetchUsage: vi.fn() }));

it('keeps a personal key deep link filtered across pages and clears its summary with the filter', async () => {
  const summary = { token_id: 'key-1', last_used: '2026-01-01', request_count: 60 };
  vi.mocked(fetchUsage).mockResolvedValue({
    records: [],
    pats: [],
    hasNextPage: false,
    nextCursor: null,
    error: null,
  });
  const { result } = renderHook(() => useLogs([], true, 'cursor', [], null, 'key-1', summary));
  await act(() => result.current.goNext());
  expect(fetchUsage).toHaveBeenCalledWith({ key: 'key-1', cursor: 'cursor' });
  expect(result.current.keyUsage).toEqual(summary);
  await act(() => result.current.refresh());
  expect(result.current.keyUsage).toBeNull();
});
