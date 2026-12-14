import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from '@testing-library/react';
import { UsageRefresher } from './usage-refresher';

const nav = vi.hoisted(() => ({ refresh: vi.fn() }));
vi.mock('next/navigation', () => ({ useRouter: () => ({ refresh: nav.refresh }) }));

describe('UsageRefresher', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    nav.refresh.mockClear();
  });
  afterEach(() => vi.useRealTimers());

  it('refreshes the route on the interval and stops when it unmounts', () => {
    const { unmount } = render(<UsageRefresher intervalMs={1000} />);
    vi.advanceTimersByTime(3000);
    expect(nav.refresh).toHaveBeenCalledTimes(3);
    unmount();
    vi.advanceTimersByTime(3000);
    expect(nav.refresh).toHaveBeenCalledTimes(3);
  });

  it('skips the refresh while the tab is hidden', () => {
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
    render(<UsageRefresher intervalMs={1000} />);
    vi.advanceTimersByTime(3000);
    expect(nav.refresh).not.toHaveBeenCalled();
  });
});
