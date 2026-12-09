/** Integration tests for the skill page: SKILL.md on open, other files on selection, the header actions and bundles. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { ALL_TEST_SCOPES, renderWithProviders, server } from '@runkora/test-utils';
import type { UpdateBundleRequest } from '@runkora/shared/api';
import { BUNDLE_FIXTURES, bundleSkills } from '../../../_components/bundle-story-fixtures';
import { MARKETPLACE_FIXTURES, pdfSkill } from '../../../_components/skills-story-fixtures';
import { BUNDLES_WRITE_SCOPE } from '../../../_types';
import { SkillDetail } from './skill-detail';

const push = vi.fn();
vi.mock('next/navigation', () => ({ useRouter: () => ({ push, refresh: vi.fn() }) }));

const WRITER = [...ALL_TEST_SCOPES, BUNDLES_WRITE_SCOPE];

// jsdom has no ResizeObserver or scrollIntoView, which cmdk calls on the highlight.
beforeEach(() => {
  Element.prototype.scrollIntoView = vi.fn();
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      disconnect() {}
      unobserve() {}
    },
  );
});
afterEach(() => vi.unstubAllGlobals());

function renderDetail(scopes = WRITER) {
  renderWithProviders(
    <SkillDetail
      skill={pdfSkill()}
      marketplace={MARKETPLACE_FIXTURES[0]}
      marketplaces={MARKETPLACE_FIXTURES}
      bundles={BUNDLE_FIXTURES}
    />,
    { scopes },
  );
}

async function openLicense() {
  renderDetail();
  await userEvent.click(screen.getByRole('tab', { name: /Files/ }));
  await userEvent.click(screen.getAllByRole('button', { name: /LICENSE\.txt/ })[0]);
}

describe('SkillDetail', () => {
  it('renders SKILL.md without its frontmatter and title, and Raw shows the whole file', async () => {
    renderDetail();

    expect(screen.getAllByText('PDF Processing Guide')).toHaveLength(1);
    expect(screen.queryByText(/^name: pdf/)).not.toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Overview' })).toBeVisible();

    await userEvent.click(screen.getByRole('button', { name: 'Raw' }));
    expect(screen.getByText(/^--- name: pdf/)).toBeVisible();
  });

  it('shows the version and tags, and links View source to the folder at the commit', () => {
    renderDetail();

    expect(screen.getByText('v2.1.0')).toBeVisible();
    expect(screen.getByText('documents')).toBeVisible();
    expect(screen.getByRole('link', { name: /View source/ })).toHaveAttribute(
      'href',
      `https://github.com/anthropics/skills/tree/${pdfSkill().commit}/skills/pdf`,
    );
  });

  it('loads a picked file once, showing a loading state meanwhile', async () => {
    const requests: Record<string, string>[] = [];
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    server.use(
      http.get('/api/skills/file', async ({ request }) => {
        requests.push(Object.fromEntries(new URL(request.url).searchParams));
        await held;
        return HttpResponse.json({
          data: { path: 'LICENSE.txt', content: 'All rights reserved.' },
        });
      }),
    );

    await openLicense();
    expect(screen.getByRole('status', { name: 'Loading the file' })).toBeVisible();
    release();
    expect(await screen.findByText('All rights reserved.')).toBeVisible();

    await userEvent.click(screen.getByRole('button', { name: 'SKILL.md' }));
    await userEvent.click(screen.getAllByRole('button', { name: /LICENSE\.txt/ })[0]);
    expect(requests).toEqual([
      { marketplace: 'anthropic-skills', path: 'skills/pdf', file: 'LICENSE.txt' },
    ]);
  });

  it('shows an unavailable file with the API message and retries it', async () => {
    let fail = true;
    server.use(
      http.get('/api/skills/file', () =>
        fail
          ? HttpResponse.json(
              { message: 'This Marketplace could not be loaded. Try again later.' },
              { status: 502 },
            )
          : HttpResponse.json({ data: { path: 'LICENSE.txt', content: 'All rights reserved.' } }),
      ),
    );

    await openLicense();
    expect(await screen.findByText('This Marketplace is unavailable.')).toBeVisible();

    fail = false;
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('All rights reserved.')).toBeVisible();
  });

  it('adds the skill to the favourites', async () => {
    server.use(http.put('/api/preferences', () => HttpResponse.json({})));
    renderDetail();

    await userEvent.click(screen.getByRole('button', { name: 'Add to favourites' }));

    expect(screen.getByRole('button', { name: 'Remove from favourites' })).toBeVisible();
  });

  it('lists the bundles that hold the skill with their agent counts', () => {
    renderDetail();

    expect(screen.getByText('Bundles (2)')).toBeVisible();
    expect(screen.getByText('Engineering basics')).toBeVisible();
    expect(screen.getByText('1 agent')).toBeVisible();
    expect(screen.getByText('Office documents')).toBeVisible();
    expect(screen.queryByText('Code review kit')).not.toBeInTheDocument();
  });

  it('adds the skill to a bundle with every skill it already holds', async () => {
    let sent: UpdateBundleRequest | undefined;
    server.use(
      http.patch('/api/skills/bundles/code-review-kit', async ({ request }) => {
        sent = (await request.json()) as UpdateBundleRequest;
        const bundle = BUNDLE_FIXTURES[0]!;
        const skills = [...bundle.skills, ...bundleSkills(['pdf'])];
        return HttpResponse.json({ data: { ...bundle, skills } });
      }),
    );
    renderDetail();

    await userEvent.click(screen.getByRole('button', { name: 'Add to bundle' }));
    const list = await screen.findByRole('listbox', { name: 'Bundles' });
    await userEvent.click(within(list).getByText('Code review kit'));

    expect(sent?.skills).toEqual([
      ...BUNDLE_FIXTURES[0]!.skills.map(({ marketplace, path }) => ({ marketplace, path })),
      { marketplace: 'anthropic-skills', path: 'skills/pdf' },
    ]);
    expect(await screen.findByText('Bundles (3)')).toBeVisible();
  });

  it('offers no bundle changes without skills:bundles:write', () => {
    renderDetail(ALL_TEST_SCOPES);

    expect(screen.queryByRole('button', { name: 'Add to bundle' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Add' })).not.toBeInTheDocument();
  });
});
