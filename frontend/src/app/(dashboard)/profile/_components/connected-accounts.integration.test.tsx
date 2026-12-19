/** Integration tests for the connected accounts page, with the linked accounts BFF served by MSW. */
import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { renderWithProviders, server } from '@runkora/test-utils';
import type { IntegrationLink } from '@runkora/shared/api';
import { ConnectedAccounts } from './connected-accounts';
import type { LinkNotice } from '../_types';
import { LINKS, LINKS_MATCHED_BY_EMAIL } from './profile-mock-data';

function serveLinks(links: IntegrationLink[]) {
  server.use(http.get('/api/integration-links', () => HttpResponse.json({ data: links })));
}

function renderAccounts(props: { notice?: LinkNotice } = {}) {
  return renderWithProviders(<ConnectedAccounts {...props} />);
}

afterEach(() => vi.unstubAllGlobals());

describe('ConnectedAccounts', () => {
  it('shows a linked account and an account to link', async () => {
    serveLinks(LINKS);
    renderAccounts();

    expect(screen.getByRole('heading', { name: 'Connected accounts' })).toBeVisible();

    expect(await screen.findByText('dev-operator')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Unlink' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Link Slack account' })).toBeVisible();
  });

  it('keeps linked account actions in stacked rows on a phone', async () => {
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(private callback: ResizeObserverCallback) {}
        observe(target: Element) {
          this.callback(
            [{ target, contentRect: { width: 358 } } as ResizeObserverEntry],
            this as unknown as ResizeObserver,
          );
        }
        disconnect() {}
        unobserve() {}
      },
    );
    serveLinks(LINKS);
    renderAccounts();
    expect(await screen.findByText('dev-operator')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Link Slack account' })).toBeVisible();

    const account = screen.getByText('dev-operator').closest('[role="cell"]');
    expect(account).toContainElement(screen.getByRole('button', { name: 'Unlink' }));
    expect(account).toHaveTextContent('GitHub organization');
    await userEvent.click(screen.getByRole('button', { name: 'Unlink' }));
    expect(screen.getByText('Unlink GitHub account')).toBeVisible();
  });

  it('offers the link to a person matched by email', async () => {
    serveLinks(LINKS_MATCHED_BY_EMAIL);
    renderAccounts();

    expect(await screen.findByText(/Linked by email as/)).toHaveTextContent(
      'Linked by email as Dev Operator',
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
    renderAccounts();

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
    renderAccounts();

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
    renderAccounts();

    await userEvent.click(await screen.findByRole('button', { name: 'Link Slack account' }));

    expect(await screen.findByText('Linking is not available for this integration.')).toBeVisible();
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
    renderAccounts();

    await userEvent.click(await screen.findByRole('button', { name: 'Unlink' }));
    expect(removed).toBe('');

    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText(/no longer matched to you through this link\.$/)).toBeVisible();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Unlink' }));

    expect(await screen.findByRole('button', { name: 'Link GitHub account' })).toBeVisible();
    expect(removed).toBe('github-example-org');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('shows the result of a sign-in that just returned, once', async () => {
    window.history.replaceState(null, '', '/settings/connected-accounts?linked=github-example-org');
    serveLinks(LINKS);
    renderAccounts({ notice: { linked: 'github-example-org' } });

    expect(await screen.findByText('GitHub account linked as dev-operator.')).toBeVisible();
    expect(window.location.search).toBe('');
  });

  it('says nothing about a link the list does not show', async () => {
    serveLinks(LINKS);
    renderAccounts({ notice: { linked: 'slack-engineering' } });

    expect(await screen.findByRole('button', { name: 'Link Slack account' })).toBeVisible();
    expect(screen.queryByText(/account linked/)).not.toBeInTheDocument();
  });

  it('opens the confirmation clean after an unlink that failed', async () => {
    serveLinks(LINKS);
    server.use(
      http.delete('/api/integrations/:name/link', () => new HttpResponse(null, { status: 500 })),
    );
    renderAccounts();

    await userEvent.click(await screen.findByRole('button', { name: 'Unlink' }));
    let dialog = await screen.findByRole('dialog');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Unlink' }));
    await within(dialog).findByText('Could not unlink the account. Try again.');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));

    await userEvent.click(await screen.findByRole('button', { name: 'Unlink' }));
    dialog = await screen.findByRole('dialog');
    expect(within(dialog).queryByText(/Could not unlink/)).not.toBeInTheDocument();
  });

  it.each([
    ['account_already_linked', 'That account is already linked to another person.'],
    ['something_new', 'Could not link the account. Try again.'],
    ['__proto__', 'Could not link the account. Try again.'],
  ])('explains a sign-in that came back refused with %s', async (code, line) => {
    serveLinks(LINKS);
    renderAccounts({ notice: { error: code } });

    expect(await screen.findByText(line)).toBeVisible();
  });

  it('shows a failed load of the linked accounts in their table', async () => {
    server.use(http.get('/api/integration-links', () => new HttpResponse(null, { status: 503 })));
    renderAccounts();

    expect(await screen.findByText('Could not load linked accounts. Try again.')).toBeVisible();
  });
});
