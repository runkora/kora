/** Integration tests for the profile page, with the linked accounts BFF served by MSW. */
import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { renderWithProviders, server } from '@runkora/test-utils';
import type { IntegrationLink } from '@runkora/shared/api';
import { ProfilePage } from './profile-page';
import type { ProfilePageProps } from './profile-page';
import {
  EXPLAIN,
  EXPLAIN_EMPTY,
  EXPLAIN_FAILED,
  LINKS,
  LINKS_MATCHED_BY_EMAIL,
  PERSON,
  TOKENS_EMPTY,
  TOKENS_FAILED,
  TOKENS_OK,
} from './profile-mock-data';

function serveLinks(links: IntegrationLink[]) {
  server.use(http.get('/api/integration-links', () => HttpResponse.json({ data: links })));
}

function renderProfile(props: Partial<ProfilePageProps> = {}, scopes?: string[]) {
  return renderWithProviders(
    <ProfilePage {...PERSON} explain={{ ok: true, data: EXPLAIN }} tokens={TOKENS_OK} {...props} />,
    { scopes },
  );
}

afterEach(() => vi.unstubAllGlobals());

describe('ProfilePage', () => {
  it('shows the person, a linked account and an account to link', async () => {
    serveLinks(LINKS);
    renderProfile();

    expect(screen.getByRole('heading', { name: 'Dev Operator' })).toBeVisible();
    expect(screen.getByText('usr_42b7e9c1')).toBeVisible();
    expect(await screen.findByText('dev-operator')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Unlink' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Link Slack account' })).toBeVisible();
  });

  it('offers the link to a person matched by email', async () => {
    serveLinks(LINKS_MATCHED_BY_EMAIL);
    renderProfile();

    expect(await screen.findByText(/Matched by email as/)).toHaveTextContent(
      'Matched by email as Dev Operator',
    );
    expect(screen.getByRole('button', { name: 'Link Slack account' })).toBeVisible();
  });

  it('sends the browser to the sign-in page the start route returns', async () => {
    const assign = vi.fn();
    vi.stubGlobal('location', { ...window.location, assign });
    serveLinks(LINKS);
    server.use(
      http.post('/api/integrations/slack-engineering/link/start', () =>
        HttpResponse.json({ data: { authorize_url: 'https://slack.test/authorize?state=s' } }),
      ),
    );
    renderProfile();

    await userEvent.click(await screen.findByRole('button', { name: 'Link Slack account' }));

    await waitFor(() =>
      expect(assign).toHaveBeenCalledWith('https://slack.test/authorize?state=s'),
    );
    expect(screen.getByRole('button', { name: 'Waiting for Slack…' })).toBeDisabled();
    // Nothing else starts while the browser is leaving.
    expect(screen.getByRole('button', { name: 'Unlink' })).toBeDisabled();
  });

  it('does not follow a sign-in address that is not http or https', async () => {
    const assign = vi.fn();
    vi.stubGlobal('location', { ...window.location, assign });
    serveLinks(LINKS);
    server.use(
      http.post('/api/integrations/slack-engineering/link/start', () =>
        HttpResponse.json({ data: { authorize_url: 'javascript:alert(1)' } }),
      ),
    );
    renderProfile();

    await userEvent.click(await screen.findByRole('button', { name: 'Link Slack account' }));

    expect(await screen.findByText('Could not start the sign-in. Try again.')).toBeVisible();
    expect(assign).not.toHaveBeenCalled();
  });

  it('says so when the sign-in cannot be started', async () => {
    serveLinks(LINKS);
    server.use(
      http.post('/api/integrations/slack-engineering/link/start', () =>
        HttpResponse.json({ code: 'linking_not_supported', message: 'no' }, { status: 409 }),
      ),
    );
    renderProfile();

    await userEvent.click(await screen.findByRole('button', { name: 'Link Slack account' }));

    expect(
      await screen.findByText('This integration does not support account linking.'),
    ).toBeVisible();
    expect(screen.getByRole('button', { name: 'Link Slack account' })).toBeEnabled();
  });

  it('unlinks only after the confirmation and reads the list again', async () => {
    let links = LINKS;
    let removed = '';
    server.use(
      http.get('/api/integration-links', () => HttpResponse.json({ data: links })),
      http.delete('/api/integrations/:name/link', ({ params }) => {
        removed = String(params.name);
        links = links.map((l) => ({ ...l, state: 'none', external_display_name: undefined }));
        return new HttpResponse(null, { status: 204 });
      }),
    );
    renderProfile();

    await userEvent.click(await screen.findByRole('button', { name: 'Unlink' }));
    expect(removed).toBe('');

    const dialog = await screen.findByRole('dialog');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Unlink' }));

    expect(await screen.findByRole('button', { name: 'Link GitHub account' })).toBeVisible();
    expect(removed).toBe('github-example-org');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('keeps the confirmation open with the failure when the unlink fails', async () => {
    serveLinks(LINKS);
    server.use(
      http.delete('/api/integrations/:name/link', () => new HttpResponse(null, { status: 500 })),
    );
    renderProfile();

    await userEvent.click(await screen.findByRole('button', { name: 'Unlink' }));
    const dialog = await screen.findByRole('dialog');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Unlink' }));

    expect(
      await within(dialog).findByText('Could not unlink the account. Try again.'),
    ).toBeVisible();
  });

  it('shows the result of a sign-in that just returned, once', async () => {
    window.history.replaceState(null, '', '/profile?linked=github-example-org');
    serveLinks(LINKS);
    renderProfile({ notice: { linked: 'github-example-org' } });

    expect(await screen.findByText('GitHub account linked as dev-operator.')).toBeVisible();
    expect(window.location.search).toBe('');
  });

  it('says nothing about a link the list does not show', async () => {
    serveLinks(LINKS);
    renderProfile({ notice: { linked: 'slack-engineering' } });

    expect(await screen.findByRole('button', { name: 'Link Slack account' })).toBeVisible();
    expect(screen.queryByText(/account linked/)).not.toBeInTheDocument();
  });

  it('opens the confirmation clean after an unlink that failed', async () => {
    serveLinks(LINKS);
    server.use(
      http.delete('/api/integrations/:name/link', () => new HttpResponse(null, { status: 500 })),
    );
    renderProfile();

    await userEvent.click(await screen.findByRole('button', { name: 'Unlink' }));
    let dialog = await screen.findByRole('dialog');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Unlink' }));
    await within(dialog).findByText('Could not unlink the account. Try again.');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));

    await userEvent.click(await screen.findByRole('button', { name: 'Unlink' }));
    dialog = await screen.findByRole('dialog');
    expect(within(dialog).queryByText(/Could not unlink/)).not.toBeInTheDocument();
  });

  it('gives each refusal of the callback its own line', async () => {
    serveLinks(LINKS);
    const { rerender } = renderProfile({ notice: { error: 'wrong_organization' } });
    expect(
      await screen.findByText('That account does not belong to this integration.'),
    ).toBeVisible();

    for (const [code, line] of [
      ['conflict', 'Another link was in progress. Try again.'],
      ['sign_in_failed', 'The sign-in was refused.'],
      ['linking_unavailable', 'Account linking is not set up for this integration.'],
      ['something_new', 'Could not link the account. Try again.'],
    ]) {
      rerender(
        <ProfilePage
          {...PERSON}
          explain={{ ok: true, data: EXPLAIN }}
          tokens={TOKENS_OK}
          notice={{ error: code }}
        />,
      );
      expect(screen.getByText(line)).toBeVisible();
    }
  });

  it('explains a sign-in that came back refused', async () => {
    serveLinks(LINKS);
    renderProfile({ notice: { error: 'account_already_linked' } });

    expect(
      await screen.findByText('That account is already linked to another person.'),
    ).toBeVisible();
  });

  it('shows a failed load of the linked accounts in their table', async () => {
    server.use(http.get('/api/integration-links', () => new HttpResponse(null, { status: 503 })));
    renderProfile();

    expect(await screen.findByText('Could not load linked accounts. Try again.')).toBeVisible();
  });

  it('lists the session scopes when the roles and grants cannot be read', async () => {
    serveLinks([]);
    renderProfile({ explain: EXPLAIN_FAILED }, ['agents:read', 'triggers:read']);

    expect(screen.getByText('Could not load roles and grants. Try again.')).toBeVisible();
    expect(screen.getByText('2 scopes')).toBeVisible();
    expect(screen.queryByText('Granted by')).not.toBeInTheDocument();
  });

  it('shows a failed load of the API keys in their table', async () => {
    serveLinks([]);
    renderProfile({ tokens: TOKENS_FAILED });

    expect(screen.getByText('Could not load API keys. Try again.')).toBeVisible();
  });

  it('leaves the column headers off an empty table', async () => {
    serveLinks([]);
    renderProfile({ explain: { ok: true, data: EXPLAIN_EMPTY }, tokens: TOKENS_EMPTY });

    expect(screen.getByText('No API keys.')).toBeVisible();
    expect(screen.queryByText('Expires')).not.toBeInTheDocument();
    expect(screen.queryByText('Granted by')).not.toBeInTheDocument();
    expect(
      await screen.findByText('No integration in this tenant supports account linking.'),
    ).toBeVisible();
  });
});
