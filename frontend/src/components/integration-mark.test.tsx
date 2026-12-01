import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react';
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
  it('links to the owning Integration and shows its provider', () => {
    render(<IntegrationMark integration="github-example-org" provider="github" />);
    const link = screen.getByRole('link', { name: 'Open the github-example-org Integration' });
    expect(link).toHaveTextContent('Integration');
    expect(link.getAttribute('href')).toBe('/integrations/github-example-org');
    expect(screen.getByRole('img', { name: 'GitHub' })).toBeTruthy();
  });

  it('takes its own label and has no logo without a provider', () => {
    render(<IntegrationMark integration="slack-ops" label="Open integration" />);
    expect(screen.getByRole('link', { name: 'Open integration' })).toBeTruthy();
    expect(screen.queryByRole('img')).toBeNull();
  });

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
  it('maps the GitHub App adapter to GitHub and nothing else', () => {
    expect(adapterProvider('github_app')).toBe('github');
    expect(adapterProvider('kubernetes')).toBeUndefined();
  });

  it('knows the providers an Integration connects', () => {
    expect(isIntegrationProvider('slack')).toBe(true);
    expect(isIntegrationProvider('alertmanager')).toBe(false);
    expect(isIntegrationProvider('constructor')).toBe(false);
  });
});

describe('useIntegrationSummaries', () => {
  it('maps each integration to its provider and account', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        json: async () => ({
          data: {
            integrations: [
              {
                name: 'gh',
                provider: 'github',
                display_name: 'example-org',
                connection: 'gh-conn',
              },
            ],
          },
        }),
      }),
    );
    const { result } = renderHook(() => useIntegrationSummaries());
    await waitFor(() => expect(result.current.size).toBe(1));
    expect(result.current.get('gh')).toEqual({
      provider: 'github',
      displayName: 'example-org',
      connection: 'gh-conn',
    });
  });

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
