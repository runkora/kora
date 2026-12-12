/** Integration tests for the bundle wizard: the slug rules, picking skills and the create request. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { renderWithProviders, server } from '@runkora/test-utils';
import type { CreateBundleRequest } from '@runkora/shared/api';
import { toBrowse } from '../_types';
import { BUNDLE_FIXTURES, bundleSkills } from './bundle-story-fixtures';
import { BundleWizard } from './bundle-wizard';
import { MARKETPLACE_FIXTURES, skillsPage } from './skills-story-fixtures';

const onSaved = vi.fn();

function renderWizard(props: Partial<React.ComponentProps<typeof BundleWizard>> = {}) {
  renderWithProviders(
    <BundleWizard
      marketplaces={MARKETPLACE_FIXTURES}
      onClose={vi.fn()}
      onSaved={onSaved}
      {...props}
    />,
  );
}

const next = () => userEvent.click(screen.getByRole('button', { name: /Continue/ }));

beforeEach(() => {
  onSaved.mockReset();
  server.use(
    http.get('/api/skills', ({ request }) =>
      HttpResponse.json({
        data: skillsPage(toBrowse(Object.fromEntries(new URL(request.url).searchParams))),
      }),
    ),
  );
});
afterEach(() => vi.useRealTimers());

describe('BundleWizard', () => {
  it('derives the slug from the name until one is typed', async () => {
    renderWizard();
    expect(screen.getByRole('button', { name: /Continue/ })).toBeDisabled();

    await userEvent.type(screen.getByPlaceholderText('Report writing'), 'Report writing');
    expect(screen.getByLabelText('Slug')).toHaveValue('report-writing');

    await userEvent.clear(screen.getByLabelText('Slug'));
    await userEvent.type(screen.getByLabelText('Slug'), 'Reports-');
    expect(screen.getByLabelText('Slug')).toHaveValue('reports-');
    expect(screen.getByRole('button', { name: /Continue/ })).toBeDisabled();

    await userEvent.type(screen.getByLabelText('Slug'), 'v2');
    await userEvent.type(screen.getByPlaceholderText('Report writing'), '!');
    expect(screen.getByLabelText('Slug')).toHaveValue('reports-v2');
  });

  it('creates the bundle with the picked skills and hands it back', async () => {
    let sent: CreateBundleRequest | undefined;
    server.use(
      http.post('/api/skills/bundles', async ({ request }) => {
        sent = (await request.json()) as CreateBundleRequest;
        return HttpResponse.json({ data: BUNDLE_FIXTURES[0] }, { status: 201 });
      }),
    );
    renderWizard({ initialSkills: bundleSkills(['pdf']) });

    await userEvent.type(screen.getByPlaceholderText('Report writing'), 'Reports');
    await next();
    // The skill the wizard started with leaves the catalog.
    await userEvent.click(await screen.findByRole('button', { name: /^Add DOCX/ }));
    expect(
      screen.queryByRole('button', { name: 'Add PDF Processing Guide' }),
    ).not.toBeInTheDocument();
    await next();
    await userEvent.click(screen.getByRole('button', { name: /Create bundle/ }));

    expect(sent).toEqual({
      slug: 'reports',
      name: 'Reports',
      description: '',
      skills: [
        { marketplace: 'anthropic-skills', path: 'skills/pdf' },
        { marketplace: 'anthropic-skills', path: 'skills/docx' },
      ],
    });
    expect(onSaved).toHaveBeenCalledWith(BUNDLE_FIXTURES[0]);
  });

  it('shows a refused create and stays open', async () => {
    server.use(
      http.post('/api/skills/bundles', () =>
        HttpResponse.json({ message: 'A bundle with this slug already exists.' }, { status: 409 }),
      ),
    );
    renderWizard({ initialSkills: bundleSkills(['pdf']) });

    await userEvent.type(screen.getByPlaceholderText('Report writing'), 'Reports');
    await next();
    await next();
    await userEvent.click(screen.getByRole('button', { name: /Create bundle/ }));

    expect(await screen.findByText('A bundle with this slug already exists.')).toBeVisible();
    expect(onSaved).not.toHaveBeenCalled();
  });

  it('leaves the skills out of an edit that keeps them', async () => {
    let sent: Record<string, unknown> | undefined;
    server.use(
      http.patch('/api/skills/bundles/code-review-kit', async ({ request }) => {
        sent = (await request.json()) as Record<string, unknown>;
        return HttpResponse.json({ data: BUNDLE_FIXTURES[0] });
      }),
    );
    renderWizard({ editing: BUNDLE_FIXTURES[0] });

    await userEvent.type(screen.getByPlaceholderText('Report writing'), ' v2');
    await userEvent.click(screen.getByRole('button', { name: /Review/ }));
    await userEvent.click(screen.getByRole('button', { name: /Save bundle/ }));

    expect(sent).toEqual({
      name: 'Code review kit v2',
      description: BUNDLE_FIXTURES[0]!.description,
    });
  });
});
