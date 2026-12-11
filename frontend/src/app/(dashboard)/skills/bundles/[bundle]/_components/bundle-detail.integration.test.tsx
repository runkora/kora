/** Integration tests for the bundle page: removing a skill, deleting the bundle, and who may change it. */
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { ALL_TEST_SCOPES, renderWithProviders, server } from '@runkora/test-utils';
import type { UpdateBundleRequest } from '@runkora/shared/api';
import { BUNDLE_AGENTS, bundleFixture } from '../../../_components/bundle-story-fixtures';
import { MARKETPLACE_FIXTURES } from '../../../_components/skills-story-fixtures';
import { BUNDLES_WRITE_SCOPE, type BundleAgent } from '../../../_types';
import { BundleDetail, LAST_SKILL, stopGetting } from './bundle-detail';

const push = vi.fn();
vi.mock('next/navigation', () => ({ useRouter: () => ({ push, refresh: vi.fn() }) }));

const WRITER = [...ALL_TEST_SCOPES, BUNDLES_WRITE_SCOPE];

function renderBundle(
  slug = 'code-review-kit',
  agents: BundleAgent[] | null = BUNDLE_AGENTS,
  scopes = WRITER,
) {
  renderWithProviders(
    <BundleDetail
      initialBundle={bundleFixture(slug)}
      agents={agents}
      marketplaces={MARKETPLACE_FIXTURES}
    />,
    { scopes },
  );
}

/** Answers each PATCH with the bundle as sent, and records the bodies. */
function acceptPatches() {
  const sent: UpdateBundleRequest[] = [];
  server.use(
    http.patch('/api/skills/bundles/:slug', async ({ request, params }) => {
      const body = (await request.json()) as UpdateBundleRequest;
      sent.push(body);
      const bundle = bundleFixture(String(params.slug));
      const keep = (s: { marketplace: string; path: string }) =>
        body.skills?.some((r) => r.marketplace === s.marketplace && r.path === s.path);
      return HttpResponse.json({ data: { ...bundle, skills: bundle.skills.filter(keep) } });
    }),
  );
  return sent;
}

beforeEach(() => push.mockReset());

describe('BundleDetail', () => {
  it('asks before removing a skill from a bundle agents have, naming them', async () => {
    const sent = acceptPatches();
    renderBundle();

    await userEvent.click(screen.getByRole('button', { name: 'Remove Code review' }));
    const dialog = await screen.findByRole('dialog');
    expect(
      within(dialog).getByText(
        'Code Reviewer, Release Bot and Contract Summariser stop getting it in new runs.',
      ),
    ).toBeVisible();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Remove' }));

    expect(sent[0]?.skills).toHaveLength(3);
    expect(sent[0]?.skills).not.toContainEqual(
      expect.objectContaining({ path: expect.stringMatching(/code-review/) }),
    );
    expect(await screen.findByText('3')).toBeVisible();
  });

  it('removes a skill without asking while no agent has the bundle', async () => {
    const sent = acceptPatches();
    renderBundle('design-studio', []);

    await userEvent.click(screen.getByRole('button', { name: 'Remove Canvas design' }));

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(sent).toHaveLength(1);
  });

  it('blocks removing the last skill and points to Delete', async () => {
    const sent = acceptPatches();
    const bundle = bundleFixture('code-review-kit');
    renderWithProviders(
      <BundleDetail
        initialBundle={{ ...bundle, skills: bundle.skills.slice(0, 1) }}
        agents={BUNDLE_AGENTS}
        marketplaces={MARKETPLACE_FIXTURES}
      />,
      { scopes: WRITER },
    );

    const remove = screen.getByRole('button', { name: 'Remove Code review' });
    expect(remove).toBeDisabled();
    await userEvent.hover(remove.parentElement!);
    expect((await screen.findAllByText(LAST_SKILL)).length).toBeGreaterThan(0);
    expect(sent).toHaveLength(0);
  });

  it('deletes the bundle after the confirm and returns to the Bundles tab', async () => {
    server.use(
      http.delete(
        '/api/skills/bundles/code-review-kit',
        () => new HttpResponse(null, { status: 204 }),
      ),
    );
    renderBundle();

    await userEvent.click(screen.getByRole('button', { name: 'Delete' }));
    await userEvent.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Delete' }),
    );

    expect(push).toHaveBeenCalledWith('/skills?tab=bundles');
  });

  it('shows a refused delete in the confirm', async () => {
    server.use(
      http.delete('/api/skills/bundles/code-review-kit', () =>
        HttpResponse.json({ message: 'Not allowed.' }, { status: 403 }),
      ),
    );
    renderBundle();

    await userEvent.click(screen.getByRole('button', { name: 'Delete' }));
    const dialog = await screen.findByRole('dialog');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));

    expect(await within(dialog).findByText('Not allowed.')).toBeVisible();
    expect(push).not.toHaveBeenCalled();
  });

  it.each([
    ['a bundle declared in git', 'office-documents', WRITER],
    ['a caller without skills:bundles:write', 'code-review-kit', ALL_TEST_SCOPES],
  ])('offers no changes to %s', (_, slug, scopes) => {
    renderBundle(slug, BUNDLE_AGENTS, scopes);

    expect(screen.queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Remove / })).not.toBeInTheDocument();
  });

  it('names three agents and counts the rest', () => {
    const agents = ['A', 'B', 'C', 'D', 'E'].map((name) => ({ ...BUNDLE_AGENTS[0]!, name }));
    expect(stopGetting(agents)).toBe('A, B, C and 2 more stop getting');
    expect(stopGetting(agents.slice(0, 1))).toBe('A stops getting');
  });
});
