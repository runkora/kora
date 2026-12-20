import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, within } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { RoutesTab } from './routes-tab';
import { VocabularyTab } from './vocabulary-tab';
import { ROUTE_REGISTRATIONS, VOCABULARY } from './policy-mock-data';

const refresh = vi.fn();
vi.mock('next/navigation', () => ({ useRouter: () => ({ refresh }) }));

function usePhoneWidth() {
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(private callback: ResizeObserverCallback) {}
      observe(target: Element) {
        this.callback(
          [{ target, contentRect: { width: 288 } } as ResizeObserverEntry],
          this as unknown as ResizeObserver,
        );
      }
      disconnect() {}
      unobserve() {}
    },
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  refresh.mockClear();
});

describe('Policy diagnostics', () => {
  it.each(['scopes', 'routes'])(
    'offers retry instead of an empty list on failure to load %s',
    (subject) => {
      const message = `Could not load ${subject}.`;
      renderWithProviders(
        subject === 'scopes' ? (
          <VocabularyTab initialScopes={[]} initialError={message} />
        ) : (
          <RoutesTab initialRegistrations={[]} initialError={message} />
        ),
      );
      expect(screen.getByText(message)).toBeVisible();
      expect(screen.queryByText(/No .* registered/)).toBeNull();
      expect(screen.queryByText(/0 of 0 scopes/)).toBeNull();
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
      expect(refresh).toHaveBeenCalledOnce();
    },
  );

  it('keeps the full scope, copy button, description and usage in one cell at phone width', () => {
    usePhoneWidth();
    const id = 'agents:runs:release-dependency-checker:read';
    renderWithProviders(
      <VocabularyTab initialScopes={[{ ...VOCABULARY[0]!, scope: id }]} initialError={null} />,
    );
    const row = within(screen.getByRole('cell'));
    expect(row.getByText(id)).toBeVisible();
    expect(row.getByRole('button', { name: `Copy ${id}` })).toBeVisible();
    expect(row.getByText('List and inspect agents and their runs')).toBeVisible();
    expect(row.getByText('6 grants')).toBeVisible();
    expect(row.getByText('3 roles')).toBeVisible();
    fireEvent.change(screen.getByLabelText('Filter scopes'), { target: { value: 'no-match' } });
    expect(screen.getByText('No matches')).toBeVisible();
    expect(screen.queryByText('No scopes registered')).toBeNull();
  });

  it('keeps method, path, scope and service together on a phone and supports method and path search', () => {
    usePhoneWidth();
    renderWithProviders(
      <RoutesTab initialRegistrations={ROUTE_REGISTRATIONS} initialError={null} />,
    );
    fireEvent.change(screen.getByPlaceholderText('Search routes…'), {
      target: { value: 'POST /v1/agents' },
    });
    const row = within(screen.getByRole('cell'));
    expect(row.getByText('POST')).toBeVisible();
    expect(row.getByText('/v1/agents')).toBeVisible();
    expect(row.getByText('agents:write')).toBeVisible();
    expect(row.getByText('kora-agents')).toBeVisible();
  });
});

it('combines method and scope selections with the compact route search', async () => {
  usePhoneWidth();
  renderWithProviders(<RoutesTab initialRegistrations={ROUTE_REGISTRATIONS} initialError={null} />);
  fireEvent.click(screen.getByRole('button', { name: 'Filter and sort routes' }));
  fireEvent.click(await screen.findByRole('checkbox', { name: 'POST' }));
  fireEvent.change(screen.getByLabelText('Search gateway scopes'), {
    target: { value: 'agents:write' },
  });
  fireEvent.click(screen.getByRole('checkbox', { name: 'agents:write' }));
  const row = within(screen.getByRole('cell'));
  expect(row.getByText('POST')).toBeVisible();
  expect(row.getByText('/v1/agents')).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Clear filters (2)' }));
  expect(screen.getAllByRole('cell').length).toBeGreaterThan(1);
});

it('distinguishes routes without a gateway scope from missing registration data', () => {
  const identity = ROUTE_REGISTRATIONS[0]!;
  renderWithProviders(
    <RoutesTab
      initialRegistrations={[
        {
          ...identity,
          routes: [
            ...identity.routes,
            { path_prefix: '/unknown', method: 'GET', required_scope: '' },
          ],
        },
      ]}
      initialError={null}
    />,
  );
  expect(screen.getByRole('img', { name: 'No gateway scope' })).toHaveTextContent('—');
  expect(screen.getByText('Gateway scope')).toBeVisible();
  expect(screen.getByText('Unknown gateway scope')).toBeVisible();
  expect(screen.getByText('/api/v1/identity/users')).toBeVisible();
  fireEvent.change(screen.getByPlaceholderText('Search routes…'), {
    target: { value: 'No gateway scope' },
  });
  expect(screen.getByText('/api/v1/identity/tokens')).toBeVisible();
  expect(screen.queryByText('/unknown')).toBeNull();
  expect(screen.queryByText('/api/v1/identity/users')).toBeNull();
});

it('can filter for routes without a gateway scope at phone width', async () => {
  usePhoneWidth();
  renderWithProviders(<RoutesTab initialRegistrations={ROUTE_REGISTRATIONS} initialError={null} />);
  fireEvent.click(screen.getByRole('button', { name: 'Filter and sort routes' }));
  fireEvent.click(await screen.findByRole('checkbox', { name: 'No gateway scope' }));
  const row = within(screen.getByRole('cell'));
  expect(row.getByText('identity · No gateway scope')).toBeVisible();
  expect(row.getByText('/api/v1/identity/tokens')).toBeVisible();
});
