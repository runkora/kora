/** Usage loads on selection and passes stable identifiers through to the runs API. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { renderWithProviders, server } from '@runkora/test-utils';
import type { SkillUsageResponse } from '@runkora/shared/api';
import { bundleUsage, skillUsage } from '../_services/skills-api';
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

describe('Usage query parameters', () => {
  it('sends bundle paging, order and repeated history filters', async () => {
    const requests = respond();
    await bundleUsage('review')(
      '7d',
      {
        page: 2,
        sort: 'calls',
        dir: 'asc',
        query: '  run-12  ',
        agents: ['a', 'b'],
        skills: ['team/skills/pdf', 'team/skills/docx'],
        invocations: ['No invocations', 'Repeated skill'],
      },
      new AbortController().signal,
    );

    expect(requests[0]?.toString()).toBe(
      'bundle=review&period=7d&page=2&q=run-12&sort=calls&dir=asc&agent=a&agent=b&skill=team%2Fskills%2Fpdf&skill=team%2Fskills%2Fdocx&calls=none&calls=repeated',
    );
  });

  it.each([
    ['Used', 'used'],
    ['No use recorded', 'unused'],
    ['Not delivered', 'undelivered'],
    ['All runs', ''],
  ])('maps the skill outcome %s and bundle membership', async (outcome, calls) => {
    const requests = respond();
    await skillUsage('team', 'skills/pdf')(
      '24h',
      {
        page: 1,
        query: '  Q&A  ',
        agent: 'a',
        bundle: 'review',
        outcome,
      },
      new AbortController().signal,
    );

    expect(requests[0]?.toString()).toBe(
      'marketplace=team&path=skills%2Fpdf&period=24h&page=1&q=Q%26A&agent=a&in_bundle=review' +
        (calls ? '&calls=' + calls : ''),
    );
  });
});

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
    await userEvent.click(await screen.findByRole('row', { name: 'Run run-12' }));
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
    await userEvent.click(await screen.findByRole('button', { name: 'Review the contract' }));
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

describe('Usage history refresh', () => {
  it.each([
    {
      name: 'bundle',
      render: renderBundle,
      next: 'Next',
      row: 'Run run-12',
      updated: 'Run run-99',
    },
    {
      name: 'skill',
      render: renderSkill,
      next: 'Next page',
      row: 'Review the contract',
      updated: 'Review amendments',
    },
  ])(
    'hides stale $name rows and ranges until the next page arrives',
    async ({ render, next, row, updated, name }) => {
      const secondPage = Promise.withResolvers<void>();
      const role = name === 'bundle' ? 'row' : 'button';
      server.use(
        http.get(url, async ({ request }) => {
          const page = new URL(request.url).searchParams.get('page');
          const runs = Array.from({ length: 8 }, (_, index) => ({
            ...data.runs[0]!,
            id: 'run-' + (12 + index),
            title: index ? 'Run ' + index : data.runs[0]!.title,
          }));
          if (page === '1') {
            await secondPage.promise;
            return HttpResponse.json({
              data: {
                ...data,
                matches: 9,
                runs: [{ ...data.runs[0]!, id: 'run-99', title: 'Review amendments' }],
              },
            });
          }
          return HttpResponse.json({ data: { ...data, matches: 9, runs } });
        }),
      );
      render();
      await open();
      expect(await screen.findByRole(role, { name: row })).toBeVisible();
      await userEvent.click(screen.getByRole('button', { name: next }));
      try {
        expect(screen.queryByRole(role, { name: row })).toBeNull();
        expect(screen.queryByText(/of 9$/)).toBeNull();
        expect(screen.getByText('Loading…')).toBeVisible();
      } finally {
        secondPage.resolve();
      }
      expect(await screen.findByRole(role, { name: updated })).toBeVisible();
      expect(screen.getByText('9–9 of 9')).toBeVisible();
    },
  );

  it('waits for typing to stop and sends one search', async () => {
    const requests = respond();
    renderBundle();
    await open();
    const input = await screen.findByRole('searchbox', { name: 'Find runs' });
    await userEvent.type(input, 'run-12');
    await waitFor(() => expect(requests.at(-1)?.get('q')).toBe('run-12'));
    expect(requests).toHaveLength(2);
  });

  it.each([
    { end: Date.UTC(2026, 11, 1, 23), caption: '1 Dec' },
    { end: Date.UTC(2026, 11, 2, 1), caption: '1 Dec – 2 Dec' },
  ])('shows the UTC dates in a 24-hour window ending at $end', async ({ end, caption }) => {
    server.use(
      http.get(url, () =>
        HttpResponse.json({
          data: {
            ...data,
            buckets: [
              { at: end - 23 * 3600000, attached: 1, used: 1 },
              { at: end, attached: 1, used: 0 },
            ],
          },
        }),
      ),
    );
    renderBundle();
    await open();
    await userEvent.click(await screen.findByText('24h'));
    expect(await screen.findByText(caption)).toBeVisible();
  });
});

describe.each([
  {
    name: 'Bundle',
    render: renderBundle,
    metric: 'Bundle usage rate',
    row: 'Run run-12',
    role: 'row',
  },
  {
    name: 'Skill',
    render: renderSkill,
    metric: 'Usage rate',
    row: 'Review the contract',
    role: 'button',
  },
])('$name history failures', ({ render, metric, row, role, name }) => {
  async function searchWithFailure(status: number) {
    respond();
    render();
    await open();
    expect(await screen.findByRole(role, { name: row })).toBeVisible();
    server.use(http.get(url, () => HttpResponse.json({ message: 'Failed' }, { status })));
    const input = screen.getByRole('searchbox', { name: 'Find runs' });
    await userEvent.type(input, 'run-12');
  }

  it('keeps the summary and filters while retrying a failed search without stale links', async () => {
    await searchWithFailure(502);
    expect(await screen.findByText('Couldn’t load run history.')).toBeVisible();
    expect(screen.getAllByText(metric)[0]).toBeVisible();
    expect(screen.getByRole('searchbox', { name: 'Find runs' })).toHaveValue('run-12');
    expect(screen.queryByRole(role, { name: row })).toBeNull();
    const requests = respond();
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByRole(role, { name: row })).toBeVisible();
    expect(requests[0]?.get('q')).toBe('run-12');
  });

  it.each([401, 403])('clears the summary and history on %i', async (status) => {
    await searchWithFailure(status);
    expect(
      await screen.findByText(
        status === 403 ? name + ' usage is restricted' : 'Couldn’t load usage',
      ),
    ).toBeVisible();
    expect(screen.queryByText(metric)).toBeNull();
    expect(screen.queryByRole(role, { name: row })).toBeNull();
    expect(screen.queryByRole('searchbox', { name: 'Find runs' })).toBeNull();
  });
});

it('shows zero for a tracked skill with no loads and distinguishes failed delivery', async () => {
  const run = { ...data.runs[0]!, calls: 0 };
  server.use(
    http.get(url, () =>
      HttpResponse.json({
        data: {
          ...data,
          total: { attached: 2, used: 0, calls: 0 },
          matches: 2,
          runs: [run, { ...run, id: 'run-13', title: 'Check terms', commit: undefined }],
        },
      }),
    ),
  );
  renderSkill();
  await open();
  const history = within(await screen.findByRole('table', { name: 'Run history' }));
  expect(history.getByText('No use recorded')).toBeVisible();
  expect(history.getByText('Not delivered')).toBeVisible();
});
