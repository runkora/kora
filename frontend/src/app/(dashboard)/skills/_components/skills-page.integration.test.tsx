/** Integration tests for the Skills overview states, rendered through SkillsShell with MSW. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ALL_TEST_SCOPES, renderWithProviders } from '@runkora/test-utils';
import { SkillsShell } from './skills-shell';
import { BUNDLE_FIXTURES } from './bundle-story-fixtures';
import { MARKETPLACE_FIXTURES, storyOverview } from './skills-story-fixtures';
import {
  BUNDLES_WRITE_SCOPE,
  browseQuery,
  type SkillsLoadError,
  type SkillsOverview,
} from '../_types';

const push = vi.fn();
// The page reads its tab from the address, as Next's useSearchParams would after replaceState.
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push, refresh: vi.fn() }),
  useSearchParams: () => new URLSearchParams(window.location.search),
}));

/** The address matches the browse values, as after a server render, so nothing is restored. */
function renderPage(overview: SkillsOverview, error: SkillsLoadError | null = null) {
  window.history.replaceState(null, '', `/skills${browseQuery(overview.browse)}`);
  return renderWithProviders(
    <SkillsShell
      initialOverview={overview}
      initialError={error}
      initialBundles={BUNDLE_FIXTURES}
      initialBundlesError={null}
    />,
  );
}

function renderBundles(scopes: string[], bundles = BUNDLE_FIXTURES) {
  window.history.replaceState(null, '', '/skills?tab=bundles');
  return renderWithProviders(
    <SkillsShell
      initialOverview={storyOverview()}
      initialError={null}
      initialBundles={bundles}
      initialBundlesError={null}
    />,
    { scopes },
  );
}

describe('Bundles tab', () => {
  it('lists each bundle with its skills and agent count, and opens one', async () => {
    renderBundles(ALL_TEST_SCOPES);

    const row = screen.getByRole('button', { name: 'Open Code review kit' });
    expect(
      screen.getByText(
        'How we review pull requests: read the change, find its callers, test before approving.',
      ),
    ).toBeVisible();
    await userEvent.click(row);
    expect(push).toHaveBeenCalledWith('/skills/bundles/code-review-kit');
  });

  it('marks a bundle declared in git with its repository', () => {
    renderBundles(ALL_TEST_SCOPES);

    expect(screen.getByText('Managed by github.com/example-org/kora-config')).toBeVisible();
  });

  it('offers New bundle only with skills:bundles:write', () => {
    const { unmount } = renderBundles(ALL_TEST_SCOPES);
    expect(screen.queryByRole('button', { name: 'New bundle' })).not.toBeInTheDocument();
    unmount();

    renderBundles([...ALL_TEST_SCOPES, BUNDLES_WRITE_SCOPE]);
    expect(screen.getByRole('button', { name: 'New bundle' })).toBeVisible();
  });

  it('reads the tab from the address and writes it back', async () => {
    const { unmount } = renderBundles(ALL_TEST_SCOPES);
    expect(screen.getByRole('tab', { name: 'Bundles' })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('button', { name: 'Open Code review kit' })).toBeVisible();
    await userEvent.click(screen.getByRole('tab', { name: 'Catalog' }));
    expect(window.location.search).toBe('');
    unmount();

    renderPage(storyOverview());
    expect(screen.getByRole('tab', { name: 'Catalog' })).toHaveAttribute('aria-selected', 'true');
    await userEvent.click(screen.getByRole('tab', { name: 'Bundles' }));
    expect(window.location.search).toBe('?tab=bundles');
  });
});

function desktop() {
  vi.spyOn(window, 'matchMedia').mockReturnValue({
    matches: true,
    addEventListener: () => {},
    removeEventListener: () => {},
  } as unknown as MediaQueryList);
}

beforeEach(() => {
  push.mockReset();
  window.history.replaceState(null, '', '/skills');
});
afterEach(() => vi.restoreAllMocks());

describe('SkillsPage', () => {
  it('shows a chip per Marketplace with its origin and count, and no count while it is unknown', () => {
    const unread = { ...MARKETPLACE_FIXTURES[2], skillCount: null };
    renderPage({
      ...storyOverview(),
      marketplaces: [MARKETPLACE_FIXTURES[0], MARKETPLACE_FIXTURES[1], unread],
    });

    expect(screen.getByRole('button', { name: /^anthropics\/skills\s*12$/ })).toBeVisible();
    expect(screen.getByRole('button', { name: /^mattpocock\/skills$/ })).toBeVisible();
    expect(screen.getByRole('button', { name: /^All$/ })).toBeVisible();
  });

  it('asks for three characters, counted in code points, before it searches', async () => {
    renderPage(storyOverview());

    await userEvent.type(screen.getByRole('textbox', { name: 'Search skills' }), '👍👍');

    expect(screen.getByText('Type at least 3 characters to search.')).toBeVisible();
  });

  it('opens cards on a phone, ten a page, each linking to its skill with the way back', () => {
    renderPage(storyOverview({ search: 'ing' }));

    expect(screen.queryByRole('button', { name: 'List view' })).not.toBeInTheDocument();
    expect(screen.getByText(/^1–\d+ of \d+$/)).toBeVisible();
    const card = screen.getByText('PDF Processing Guide').closest('[data-interactive]');
    expect(within(card as HTMLElement).getByText('External')).toBeVisible();
    expect(within(card as HTMLElement).getByRole('link', { name: /View details/ })).toHaveAttribute(
      'href',
      '/skills/anthropic-skills/skills/pdf?search=ing',
    );
  });

  it("copies a card's skill address without opening the skill", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    renderPage(storyOverview({ marketplace: 'anthropic-skills' }));
    const card = screen.getByText('PDF Processing Guide').closest('[data-interactive]');

    fireEvent.click(within(card as HTMLElement).getByRole('button', { name: 'Share' }));

    await waitFor(() =>
      expect(writeText).toHaveBeenCalledWith(
        `${window.location.origin}/skills/anthropic-skills/skills/pdf`,
      ),
    );
    expect(push).not.toHaveBeenCalled();
  });

  it('opens a table row on a desktop after switching to the list view', async () => {
    desktop();
    renderPage(storyOverview());

    await userEvent.click(screen.getByRole('button', { name: 'List view' }));
    await userEvent.click(screen.getByRole('row', { name: 'Open Anthropic Brand Styling' }));

    expect(push).toHaveBeenCalledWith('/skills/anthropic-skills/skills/brand-guidelines');
  });

  it('names a Marketplace the all-Marketplaces page left out', () => {
    renderPage({
      ...storyOverview(),
      failures: [
        { marketplace: 'mattpocock-skills', message: 'This Marketplace could not be loaded.' },
      ],
    });

    expect(
      screen.getByText('mattpocock/skills: This Marketplace could not be loaded.'),
    ).toBeVisible();
  });

  it('offers no view toggle in an error state', () => {
    desktop();
    renderPage(
      { ...storyOverview({ marketplace: 'anthropic-skills' }), skills: [], total: 0 },
      { status: 502, message: 'This Marketplace could not be loaded. Try again later.' },
    );

    expect(screen.getByRole('button', { name: 'Try again' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Card view' })).not.toBeInTheDocument();
  });

  it('says how to add a favourite when the Favourites view is empty', () => {
    renderPage(storyOverview({ favourites: true }));

    expect(screen.getByText('No favourite skills')).toBeVisible();
  });

  it('says so when the address names no known Marketplace', () => {
    renderPage(storyOverview({ marketplace: 'gone' }));

    expect(screen.getByText('Marketplace not found')).toBeVisible();
  });

  it('says so when the tenant has no Marketplaces', () => {
    renderPage({ ...storyOverview(), marketplaces: [], skills: [], total: 0 });

    expect(screen.getByText('No Marketplaces available')).toBeVisible();
  });
});
