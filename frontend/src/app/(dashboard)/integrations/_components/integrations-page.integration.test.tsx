/** Integration tests for the Integrations list and detail pages, with the BFF served by MSW. */
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { renderWithProviders, server } from '@runkora/test-utils';
import { IntegrationDetailPage } from './integration-detail-page';
import { IntegrationsPage } from './integrations-page';
import {
  DEFAULT_INTEGRATIONS,
  GITHUB,
  SLACK,
  SLACK_NEEDS_SETUP,
  listOf,
  membersPage,
} from './integrations-mock-data';
import type { MockIntegration } from './integrations-mock-data';

const push = vi.fn();
vi.mock('next/navigation', () => ({ useRouter: () => ({ push }) }));

const refused = () =>
  HttpResponse.json({ code: 'forbidden', message: 'forbidden' }, { status: 403 });

/** Serves one integration and its members, and records each members query. */
function serveDetail(mock: MockIntegration) {
  const queries: string[] = [];
  server.use(
    http.get('/api/integrations/:name', () => HttpResponse.json({ data: mock.integration })),
    http.get('/api/integrations/:name/members', ({ request }) => {
      const { searchParams } = new URL(request.url);
      queries.push(searchParams.toString());
      return HttpResponse.json({ data: membersPage(mock, searchParams) });
    }),
  );
  return queries;
}

beforeEach(() => push.mockReset());

describe('IntegrationsPage', () => {
  it('lists each integration with its counts and opens one on a row click', async () => {
    server.use(
      http.get('/api/integrations', () =>
        HttpResponse.json({ data: listOf(DEFAULT_INTEGRATIONS) }),
      ),
    );
    renderWithProviders(<IntegrationsPage />);

    expect(await screen.findByText('example-org')).toBeVisible();
    expect(screen.getByText('3 integrations')).toBeVisible();
    expect(screen.getByText('8 of 12')).toBeVisible();
    // A fault's reason takes the place of the kind line.
    expect(screen.getByText('Trigger source has no signing secret')).toBeVisible();
    expect(screen.getAllByText('Slack workspace')).toHaveLength(1);

    await userEvent.click(screen.getByLabelText('Open github-example-org'));
    expect(push).toHaveBeenCalledWith('/integrations/github-example-org');
  });

  it('leaves out the people column for a reader who cannot see the tenant people', async () => {
    server.use(
      http.get('/api/integrations', () =>
        HttpResponse.json({ data: listOf(DEFAULT_INTEGRATIONS, false) }),
      ),
    );
    renderWithProviders(<IntegrationsPage />);

    expect(await screen.findByText('example-org')).toBeVisible();
    expect(screen.queryByText('Linked')).not.toBeInTheDocument();
  });

  it('says so when there are no integrations', async () => {
    server.use(http.get('/api/integrations', () => HttpResponse.json({ data: listOf([]) })));
    renderWithProviders(<IntegrationsPage />);

    expect(await screen.findByText('No integrations')).toBeVisible();
  });

  it('reads a refusal as no access', async () => {
    server.use(http.get('/api/integrations', refused));
    renderWithProviders(<IntegrationsPage />);

    expect(await screen.findByText('You do not have access to integrations.')).toBeVisible();
  });
});

describe('IntegrationDetailPage', () => {
  it('shows the account, the counts as links, and the people', async () => {
    serveDetail(GITHUB);
    renderWithProviders(<IntegrationDetailPage name="github-example-org" />);

    expect(await screen.findByRole('heading', { name: 'example-org' })).toBeVisible();
    expect(screen.getByRole('link', { name: '5 triggers' })).toHaveAttribute(
      'href',
      '/triggers?source=github-example-org',
    );
    expect(screen.getByRole('link', { name: '5 agents' })).toHaveAttribute('href', '/agents');
    expect(screen.getByRole('link', { name: 'Connection github-example-org' })).toHaveAttribute(
      'href',
      '/integrations?connection=github-example-org&tab=connections',
    );
    expect(screen.getByRole('link', { name: 'MCP server github-example-org' })).toHaveAttribute(
      'href',
      '/mcp-gateway/github-example-org',
    );
    expect(await screen.findByText('8 of 12 linked')).toBeVisible();
    expect(screen.getByText('dana-lee')).toBeVisible();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('searches and filters on the server, one request per change', async () => {
    const queries = serveDetail(GITHUB);
    renderWithProviders(<IntegrationDetailPage name="github-example-org" />);
    await screen.findByText('8 of 12 linked');
    expect(queries).toEqual(['page=1']);

    await userEvent.type(screen.getByPlaceholderText('Search people…'), 'dana');
    await waitFor(() => expect(queries).toEqual(['page=1', 'page=1&search=dana']));
    await waitFor(() => expect(screen.queryByText('Dev Operator')).not.toBeInTheDocument());
    expect(screen.getByText('Dana Lee')).toBeVisible();
    // The counts are the tenant's, whatever the search.
    expect(screen.getByText('8 of 12 linked')).toBeVisible();

    await userEvent.clear(screen.getByPlaceholderText('Search people…'));
    await userEvent.click(screen.getByRole('button', { name: 'Filter' }));
    const options = within(screen.getByRole('group', { name: 'Filter options' }));
    await userEvent.click(options.getByText('Not linked'));
    await waitFor(() => expect(queries.at(-1)).toBe('page=1&state=not_linked'));
  });

  it('marks a person matched by email', async () => {
    serveDetail(SLACK);
    renderWithProviders(<IntegrationDetailPage name="slack-engineering" />);

    expect((await screen.findAllByText(/ by email$/)).length).toBeGreaterThan(0);
  });

  it('shows the fault of an integration that needs action', async () => {
    serveDetail(SLACK_NEEDS_SETUP);
    renderWithProviders(<IntegrationDetailPage name="slack-support" />);

    expect(await screen.findByRole('alert')).toHaveTextContent(
      SLACK_NEEDS_SETUP.integration.fault?.message ?? '',
    );
  });

  it('shows no people and reads no members for an integration with account linking off', async () => {
    const integration = {
      ...GITHUB.integration,
      account_linking: { enabled: false, email_matching: false },
    };
    const queries = serveDetail({ ...GITHUB, integration });
    renderWithProviders(<IntegrationDetailPage name="github-example-org" />);

    expect(await screen.findByRole('heading', { name: 'example-org' })).toBeVisible();
    expect(screen.queryByText('People')).not.toBeInTheDocument();
    expect(queries).toEqual([]);
  });

  it('keeps the header and replaces the table for a reader who cannot see the tenant people', async () => {
    serveDetail(GITHUB);
    server.use(http.get('/api/integrations/:name/members', refused));
    renderWithProviders(<IntegrationDetailPage name="github-example-org" />);

    expect(await screen.findByText('Access required')).toBeVisible();
    expect(screen.getByRole('link', { name: 'Review my access' })).toHaveAttribute(
      'href',
      '/settings/my-access?scope=identity%3Ausers%3Aread',
    );
    expect(screen.getByRole('heading', { name: 'example-org' })).toBeVisible();
    expect(screen.queryByPlaceholderText('Search people…')).not.toBeInTheDocument();
  });

  it('says an unknown integration is not found', async () => {
    server.use(
      http.get('/api/integrations/:name', () =>
        HttpResponse.json({ code: 'not_found', message: 'not found' }, { status: 404 }),
      ),
    );
    renderWithProviders(<IntegrationDetailPage name="missing" />);

    expect(await screen.findByText('Integration not found')).toBeVisible();
  });
});
