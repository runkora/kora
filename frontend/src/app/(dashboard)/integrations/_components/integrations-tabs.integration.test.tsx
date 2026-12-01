/** Integration tests for the Integrations page's tabs, their URL and their scopes. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { renderWithProviders, server } from '@runkora/test-utils';
import { MOCK_CONNECTIONS } from '../../connections/_components/connections-mock-data';
import { MOCK_SERVERS } from '../../mcp-gateway/_components/mcp-mock-data';
import { IntegrationsTabs } from './integrations-tabs';
import { DEFAULT_INTEGRATIONS, listOf } from './integrations-mock-data';

// The search params as Next keeps them: a history replace updates them, as Next's patch does.
const nav = vi.hoisted(() => ({ search: '', listeners: new Set<() => void>() }));
vi.mock('next/navigation', async () => {
  const { useSyncExternalStore } = await import('react');
  const subscribe = (listener: () => void) => {
    nav.listeners.add(listener);
    return () => nav.listeners.delete(listener);
  };
  return {
    useRouter: () => ({ push: vi.fn() }),
    useSearchParams: () => new URLSearchParams(useSyncExternalStore(subscribe, () => nav.search)),
  };
});
let replaceState: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
  nav.search = '';
  server.use(
    http.get('/api/integrations', () => HttpResponse.json({ data: listOf(DEFAULT_INTEGRATIONS) })),
  );
  replaceState = vi
    .spyOn(window.history, 'replaceState')
    .mockImplementation((_data, _unused, url) => {
      nav.search = new URL(String(url), window.location.href).search.slice(1);
      nav.listeners.forEach((listener) => listener());
    });
});

afterEach(() => {
  replaceState.mockRestore();
  window.history.pushState(null, '', '/');
});

// An awaited act lets the streamed tabs resolve their data.
async function renderPage(scopes = ['platform:read']) {
  await act(async () => {
    renderWithProviders(
      <IntegrationsTabs
        connections={Promise.resolve({ rows: MOCK_CONNECTIONS, error: null, usedByError: null })}
        mcpServers={Promise.resolve({ servers: MOCK_SERVERS, error: null })}
      />,
      { scopes },
    );
  });
}

const tab = (name: string) => screen.getByRole('tab', { name });
const tabNames = () => screen.getAllByRole('tab').map((t) => t.textContent);

describe('IntegrationsTabs', () => {
  it('opens on Integrations with no tab in the URL', async () => {
    await renderPage();
    expect(screen.getByRole('heading', { name: 'Integrations' })).toBeVisible();
    expect(
      screen.getByText(
        'Events, credentials and tools from GitHub, Slack and the other systems your agents use.',
      ),
    ).toBeVisible();
    expect(tabNames()).toEqual(['Integrations', 'Connections', 'MCP servers']);
    expect(tab('Integrations')).toHaveAttribute('aria-selected', 'true');
    expect(await screen.findByText('3 integrations')).toBeVisible();
  });

  it.each([
    ['connections', 'Connections', 'github-example-org'],
    ['mcp-servers', 'MCP servers', 'kora Platform'],
  ])('opens on the tab in ?tab=%s with its streamed rows', async (param, name, row) => {
    nav.search = `tab=${param}`;
    await renderPage();
    expect(tab(name)).toHaveAttribute('aria-selected', 'true');
    expect(await within(screen.getByRole('tabpanel')).findByText(row)).toBeVisible();
  });

  it('keeps a search on one tab across a visit to another', async () => {
    nav.search = 'tab=mcp-servers';
    await renderPage();
    const search = within(screen.getByRole('tabpanel')).getByPlaceholderText('Search servers…');
    await userEvent.type(search, 'linear');

    await userEvent.click(tab('Integrations'));
    await userEvent.click(tab('MCP servers'));
    expect(
      within(screen.getByRole('tabpanel')).getByPlaceholderText('Search servers…'),
    ).toHaveValue('linear');
  });

  it('opens a connection named in ?connection= on the Connections tab', async () => {
    nav.search = 'tab=connections&connection=prod-cluster';
    await renderPage();
    expect(await screen.findByRole('dialog', { name: 'prod-cluster' })).toBeVisible();
  });

  it('opens no connection named in ?connection= on another tab', async () => {
    nav.search = 'tab=mcp-servers&connection=prod-cluster';
    await renderPage();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('marks the connection an Integration owns with a link to it', async () => {
    nav.search = 'tab=connections';
    await renderPage();
    const panel = within(screen.getByRole('tabpanel'));
    const marks = panel.getAllByRole('link', { name: /^Open .*example-org$/ });
    expect(marks).toHaveLength(1);
    expect(marks[0]).toHaveAttribute('href', '/integrations/github-example-org');
  });

  it('writes the selected tab to the URL with a history replace, keeping other params', async () => {
    window.history.pushState(null, '', '/integrations?from=docs');
    await renderPage();

    await userEvent.click(tab('MCP servers'));
    expect(tab('MCP servers')).toHaveAttribute('aria-selected', 'true');
    expect(replaceState).toHaveBeenLastCalledWith(
      null,
      '',
      '/integrations?from=docs&tab=mcp-servers',
    );

    await userEvent.click(tab('Integrations'));
    expect(replaceState).toHaveBeenLastCalledWith(null, '', '/integrations?from=docs');
  });

  it('shows no tab before the session loads', async () => {
    // No permissions provider: the session never loads.
    await act(async () => {
      render(
        <IntegrationsTabs
          connections={Promise.resolve({ rows: [], error: null, usedByError: null })}
          mcpServers={Promise.resolve({ servers: [], error: null })}
        />,
      );
    });
    expect(screen.queryAllByRole('tab')).toEqual([]);
  });

  it('reads the integrations list once for the list and the MCP servers marks', async () => {
    let reads = 0;
    server.use(
      http.get('/api/integrations', () => {
        reads += 1;
        return HttpResponse.json({ data: listOf(DEFAULT_INTEGRATIONS) });
      }),
    );
    nav.search = 'tab=mcp-servers';
    await renderPage();
    await userEvent.click(tab('Integrations'));
    expect(await screen.findByText('3 integrations')).toBeVisible();
    expect(reads).toBe(1);
  });

  it.each([
    [['platform:integrations:read'], ['Integrations', 'MCP servers'], 'Integrations'],
    [[], ['MCP servers'], 'MCP servers'],
  ])('shows a reader with scopes %j only the tabs %j', async (scopes, tabs, selected) => {
    nav.search = 'tab=connections';
    await renderPage(scopes);
    expect(tabNames()).toEqual(tabs);
    expect(tab(selected)).toHaveAttribute('aria-selected', 'true');
  });
});
