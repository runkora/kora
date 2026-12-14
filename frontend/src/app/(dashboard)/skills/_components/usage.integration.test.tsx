/** Usage loads on selection and passes stable identifiers through to the runs API. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { renderWithProviders, server } from '@runkora/test-utils';
import type { SkillUsageResponse } from '@runkora/shared/api';
import { BundleDetail } from '../bundles/[bundle]/_components/bundle-detail';
import { SkillDetail } from '../[marketplace]/[...path]/_components/skill-detail';
import { BUNDLE_FIXTURES, bundleFixture } from './bundle-story-fixtures';
import { MARKETPLACE_FIXTURES, pdfSkill } from './skills-story-fixtures';

vi.mock('next/navigation', () => ({ useRouter: () => ({ push: vi.fn(), refresh: vi.fn() }) }));

const url = '/api/agents/runs/skill-usage';
const pdf = pdfSkill();
const bundle = bundleFixture('office-documents');
const total = { attached: 2, used: 1, calls: 2 };
const key = pdf.marketplace + '/' + pdf.path;
const data: SkillUsageResponse = {
  total,
  single: 0,
  repeats: 1,
  matches: 1,
  agents: [{ key: 'agent-42', name: 'Contract Reviewer', ...total }],
  skills: [{ key, name: 'PDF', ...total }],
  bundles: [{ key: bundle.slug, name: bundle.name, ...total }],
  buckets: [{ at: Date.UTC(2026, 11, 1), attached: 2, used: 1 }],
  runs: [
    {
      id: 'run-12',
      at: Date.UTC(2026, 11, 1),
      agent: 'Contract Reviewer',
      agent_slug: 'review',
      calls: 2,
      skills: [{ name: 'PDF', key, count: 2 }],
      title: 'Review the contract',
      bundles: [bundle.name],
      name: pdf.name,
      marketplace: pdf.marketplace,
      commit: '1234abc567',
      untracked: false,
    },
  ],
};

function renderBundle() {
  renderWithProviders(
    <BundleDetail initialBundle={bundle} agents={[]} marketplaces={MARKETPLACE_FIXTURES} />,
  );
}
function renderSkill() {
  renderWithProviders(
    <SkillDetail skill={pdf} marketplaces={MARKETPLACE_FIXTURES} bundles={BUNDLE_FIXTURES} />,
  );
}
const open = () => userEvent.click(screen.getByRole('tab', { name: 'Usage' }));
function respond() {
  const requests: URLSearchParams[] = [];
  server.use(
    http.get(url, ({ request }) => {
      requests.push(new URL(request.url).searchParams);
      return HttpResponse.json({ data });
    }),
  );
  return requests;
}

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

describe('Usage', () => {
  it('loads on demand and filters the bundle history by key before opening the run', async () => {
    const requests = respond();
    renderBundle();
    expect(requests).toHaveLength(0);
    await open();
    await userEvent.click(await screen.findByRole('button', { name: 'View runs for PDF' }));
    await waitFor(() => expect(requests.at(-1)?.get('skill')).toBe(key));
    expect(requests[0]?.get('bundle')).toBe(bundle.slug);
    expect(requests[0]?.get('period')).toBe('30d');
    await userEvent.click(screen.getByRole('row', { name: 'Run run-12' }));
    expect(screen.getByRole('link', { name: /Open run/ })).toHaveAttribute(
      'href',
      '/agents/review/runs/run-12',
    );
    await userEvent.click(screen.getByRole('button', { name: /Runs with multiple calls/ }));
    await waitFor(() => expect(requests.at(-1)?.get('calls')).toBe('multiple'));
    expect(requests.at(-1)?.has('skill')).toBe(false);
    await userEvent.click(screen.getByText('7d'));
    await waitFor(() => expect(requests.at(-1)?.get('period')).toBe('7d'));
    expect(requests.at(-1)?.has('calls')).toBe(false);
  });

  it('requests a skill by marketplace and path and keeps the revision and run link', async () => {
    const requests = respond();
    renderSkill();
    expect(requests).toHaveLength(0);
    await open();
    const breakdown = within(await screen.findByRole('table', { name: 'Usage breakdown' }));
    expect(requests[0]?.get('marketplace')).toBe(pdf.marketplace);
    expect(requests[0]?.get('path')).toBe(pdf.path);
    await userEvent.click(breakdown.getByRole('button', { name: 'Contract Reviewer' }));
    await waitFor(() => expect(requests.at(-1)?.get('agent')).toBe('agent-42'));
    await userEvent.click(screen.getByRole('button', { name: 'Review the contract' }));
    expect(screen.getByText(/1234abc/)).toBeVisible();
    expect(screen.getByRole('link', { name: /Open run/ })).toHaveAttribute(
      'href',
      '/agents/review/runs/run-12',
    );
  });

  it.each([
    { render: renderBundle, name: 'Bundle' },
    { render: renderSkill, name: 'Skill' },
  ])('shows restricted access for $name', async ({ render, name }) => {
    server.use(http.get(url, () => HttpResponse.json({ message: 'forbidden' }, { status: 403 })));
    render();
    await open();
    expect(await screen.findByText(name + ' usage is restricted')).toBeVisible();
    expect(screen.queryByRole('table', { name: 'Run history' })).toBeNull();
  });

  it('retries a failed request and distinguishes an empty period', async () => {
    server.use(http.get(url, () => HttpResponse.json({ message: 'unavailable' }, { status: 500 })));
    renderBundle();
    await open();
    const retry = await screen.findByRole('button', { name: 'Retry' });
    server.use(
      http.get(url, () =>
        HttpResponse.json({
          data: {
            ...data,
            total: { attached: 0, used: 0, calls: 0 },
            runs: [],
            matches: 0,
            buckets: [],
          },
        }),
      ),
    );
    await userEvent.click(retry);
    expect(await screen.findByText('No runs with this bundle attached')).toBeVisible();
  });
});
