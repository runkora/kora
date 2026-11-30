/** Integration tests for the Integrations list and detail pages, with the BFF served by MSW. */
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { screen } from '@testing-library/react';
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
} from './integrations-mock-data';
import type { MockIntegration } from './integrations-mock-data';

const push = vi.fn();
vi.mock('next/navigation', () => ({ useRouter: () => ({ push }) }));

const refused = () =>
  HttpResponse.json({ code: 'forbidden', message: 'forbidden' }, { status: 403 });

function serveDetail({ integration, people }: MockIntegration) {
  server.use(
    http.get('/api/integrations/:name', () => HttpResponse.json({ data: integration })),
    http.get('/api/integrations/:name/members', () => HttpResponse.json({ data: people })),
  );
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
    expect(screen.queryByText('People linked')).not.toBeInTheDocument();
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

  it('reports any other failure as a failed load', async () => {
    server.use(http.get('/api/integrations', () => new HttpResponse(null, { status: 500 })));
    renderWithProviders(<IntegrationsPage />);

    expect(await screen.findByText('Could not load integrations. Try again.')).toBeVisible();
  });
});

describe('IntegrationDetailPage', () => {
  it('shows the account, the counts as links, and the people', async () => {
    serveDetail(GITHUB);
    renderWithProviders(<IntegrationDetailPage name="github-example-org" />);

    expect(await screen.findByRole('heading', { name: 'example-org' })).toBeVisible();
    expect(screen.getByRole('link', { name: '5 triggers' })).toHaveAttribute('href', '/triggers');
    expect(screen.getByRole('link', { name: '5 agents' })).toHaveAttribute('href', '/agents');
    expect(await screen.findByText('8 of 12 linked')).toBeVisible();
    expect(screen.getByText('dana-lee')).toBeVisible();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('marks a person matched by email', async () => {
    serveDetail(SLACK);
    renderWithProviders(<IntegrationDetailPage name="slack-engineering" />);

    expect((await screen.findAllByText(/^by email, /)).length).toBe(3);
  });

  it('shows the fault of an integration that needs action', async () => {
    serveDetail(SLACK_NEEDS_SETUP);
    renderWithProviders(<IntegrationDetailPage name="slack-support" />);

    expect(await screen.findByRole('alert')).toHaveTextContent(
      SLACK_NEEDS_SETUP.integration.fault?.message ?? '',
    );
  });

  it('shows no people for an integration with account linking off', async () => {
    const integration = {
      ...GITHUB.integration,
      account_linking: { enabled: false, email_matching: false },
    };
    serveDetail({ ...GITHUB, integration });
    renderWithProviders(<IntegrationDetailPage name="github-example-org" />);

    expect(await screen.findByRole('heading', { name: 'example-org' })).toBeVisible();
    expect(screen.queryByText('People')).not.toBeInTheDocument();
  });

  it('keeps the header and replaces the table for a reader who cannot see the tenant people', async () => {
    serveDetail(GITHUB);
    server.use(http.get('/api/integrations/:name/members', refused));
    renderWithProviders(<IntegrationDetailPage name="github-example-org" />);

    expect(await screen.findByText('People unavailable')).toBeVisible();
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
