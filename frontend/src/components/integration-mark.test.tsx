import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, renderHook, screen } from '@testing-library/react';
import { Stack } from '@runkora/hades';
import {
  adapterProvider,
  IntegrationMark,
  isIntegrationProvider,
  readIntegrationsList,
  useIntegrationSummaries,
} from './integration-mark';

afterEach(() => vi.unstubAllGlobals());

describe('IntegrationMark', () => {
  it('keeps a click on the link from reaching the row around it', () => {
    const onRow = vi.fn();
    render(
      <Stack onClick={onRow}>
        <IntegrationMark integration="github-example-org" />
      </Stack>,
    );
    fireEvent.click(screen.getByRole('link'));
    expect(onRow).not.toHaveBeenCalled();
  });
});

describe('integration providers', () => {
  it('maps the GitHub App adapter to GitHub, and knows the providers an Integration connects', () => {
    expect(adapterProvider('github_app')).toBe('github');
    expect(adapterProvider('kubernetes')).toBeUndefined();
    expect(isIntegrationProvider('slack')).toBe(true);
    expect(isIntegrationProvider('alertmanager')).toBe(false);
    expect(isIntegrationProvider('constructor')).toBe(false);
  });
});

describe('useIntegrationSummaries', () => {
  it('stays empty when the reader may not list integrations', async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: false,
      status: 403,
      json: async () => ({ data: { integrations: [{ name: 'gh', provider: 'github' }] } }),
    });
    vi.stubGlobal('fetch', fetchMock);
    const { result } = renderHook(() => useIntegrationSummaries());
    await act(async () => {
      await readIntegrationsList();
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(result.current.size).toBe(0);
  });

  it('shares one request among the readers that ask while it is in flight', async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      json: async () => ({ data: { integrations: [] } }),
    });
    vi.stubGlobal('fetch', fetchMock);
    renderHook(() => [useIntegrationSummaries(), useIntegrationSummaries()]);
    await act(async () => {
      await readIntegrationsList();
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });
});
