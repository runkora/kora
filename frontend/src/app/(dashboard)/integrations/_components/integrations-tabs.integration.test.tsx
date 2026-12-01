/** Integration tests for the Integrations page's tabs, their URL and their scopes. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { renderWithProviders, server } from '@runkora/test-utils';
import { MOCK_CONNECTIONS } from '../../connections/_components/connections-mock-data';
import { MOCK_SERVERS } from '../../mcp-gateway/_components/mcp-mock-data';
import { IntegrationsTabs } from './integrations-tabs';
import { DEFAULT_INTEGRATIONS, listOf } from './integrations-mock-data';

const nav = vi.hoisted(() => ({ search: '' }));
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: vi.fn() }),
  useSearchParams: () => new URLSearchParams(nav.search),
}));
let replaceState: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
  nav.search = '';
  server.use(
    http.get('/api/integrations', () => HttpResponse.json({ data: listOf(DEFAULT_INTEGRATIONS) })),
  );
  replaceState = vi.spyOn(window.history, 'replaceState').mockImplementation(() => {});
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
      screen.getByText('Events, credentials and tools from the systems your agents use.'),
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
    expect(await screen.findByText(row)).toBeVisible();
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

  it('hides Connections from a reader without platform:connections:read', async () => {
    nav.search = 'tab=connections';
    await renderPage(['platform:integrations:read']);
    expect(tabNames()).toEqual(['Integrations', 'MCP servers']);
    expect(tab('Integrations')).toHaveAttribute('aria-selected', 'true');
  });

  it('opens on MCP servers for a reader with no scopes', async () => {
    await renderPage([]);
    expect(tabNames()).toEqual(['MCP servers']);
    expect(tab('MCP servers')).toHaveAttribute('aria-selected', 'true');
  });
});
