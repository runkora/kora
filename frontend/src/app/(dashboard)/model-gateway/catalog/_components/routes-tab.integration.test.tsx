import { describe, it, expect, vi } from 'vitest';
import { screen, fireEvent } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { renderWithProviders } from '@runkora/test-utils';
import { RoutesTab } from './routes-tab';
import type { ProviderModel, RouteTarget, VirtualModel } from '../_types/catalog';

function route(overrides: Partial<RouteTarget> = {}): RouteTarget {
  return {
    id: 'r1',
    provider: 'compatible:openrouter',
    modelId: 'openai/gpt-oss-20b',
    priority: 1,
    weight: 0,
    inputCostPer1M: 0,
    outputCostPer1M: 0,
    enabled: true,
    ...overrides,
  };
}

function virtualModel(routes: RouteTarget[]): VirtualModel {
  return { routes, strategy: 'priority' } as unknown as VirtualModel;
}

const discovered: ProviderModel[] = [
  {
    provider: 'compatible:openrouter',
    modelId: 'openai/gpt-oss-20b',
    displayName: 'openai/gpt-oss-20b',
    family: 'openai',
    capabilities: ['chat'],
    aliases: [],
    inputModalities: ['text'],
    outputModalities: ['text'],
    dialects: ['openai'],
    enabled: true,
  },
];

describe('RoutesTab', () => {
  it('offers only the registered providers', () => {
    renderWithProviders(
      <RoutesTab
        model={virtualModel([route()])}
        onChange={vi.fn()}
        providerModels={discovered}
        providers={['bedrock:us', 'compatible:openrouter']}
      />,
    );
    fireEvent.click(screen.getByLabelText('Provider for route 1'));
    const options = screen.getAllByRole('option').map((o) => o.getAttribute('value'));
    expect(options).toEqual(['bedrock:us', 'compatible:openrouter']);
  });

  it('finds a model by ID and applies its effective prices to the route', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    const model: ProviderModel = {
      ...discovered[0]!,
      modelId: 'openai/gpt-oss-120b',
      displayName: 'Large model',
      pricing: {
        provider: 'compatible:openrouter',
        model_id: 'openai/gpt-oss-120b',
        synced_input_cost_per_1m: 2,
        synced_output_cost_per_1m: 5,
        synced_cache_read_cost_per_1m: 0,
        synced_cache_write_cost_per_1m: 0,
        override_input_cost_per_1m: 1,
        override_output_cost_per_1m: null,
        override_cache_read_cost_per_1m: null,
        override_cache_write_cost_per_1m: null,
        effective_input_cost_per_1m: 1,
        effective_output_cost_per_1m: 5,
        has_override: true,
        last_synced_at: '2026-07-01T00:00:00Z',
      },
    };
    renderWithProviders(
      <RoutesTab
        model={virtualModel([route()])}
        onChange={onChange}
        providerModels={[...discovered, model]}
        providers={['compatible:openrouter']}
      />,
    );
    await user.click(screen.getByLabelText('Model for route 1'));
    await user.type(screen.getByRole('combobox'), '120b');
    expect(onChange).not.toHaveBeenCalled();
    await user.click(screen.getByRole('option', { name: /Large model/ }));
    expect(onChange.mock.calls[0][0].routes[0]).toMatchObject({
      modelId: model.modelId,
      inputCostPer1M: 1,
      outputCostPer1M: 5,
    });
  });

  it('keeps an unregistered provider selectable on an existing route', () => {
    renderWithProviders(
      <RoutesTab
        model={virtualModel([route({ provider: 'compatible:gone', modelId: 'm' })])}
        onChange={vi.fn()}
        providerModels={[]}
        providers={['compatible:openrouter']}
      />,
    );
    fireEvent.click(screen.getByLabelText('Provider for route 1'));
    const options = screen.getAllByRole('option').map((o) => o.getAttribute('value'));
    expect(options).toEqual(['compatible:gone', 'compatible:openrouter']);
  });

  it('adds a route on the first registered provider', async () => {
    const onChange = vi.fn();
    renderWithProviders(
      <RoutesTab
        model={virtualModel([])}
        onChange={onChange}
        providerModels={discovered}
        providers={['compatible:openrouter']}
      />,
    );
    await userEvent.click(screen.getByRole('button', { name: /Add Route/ }));
    expect(onChange.mock.calls[0][0].routes[0].provider).toBe('compatible:openrouter');
  });

  it('shows an empty state and disables adding a route with no providers', () => {
    renderWithProviders(
      <RoutesTab model={virtualModel([])} onChange={vi.fn()} providerModels={[]} providers={[]} />,
    );
    expect(screen.getByText(/No providers are registered/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Add Route/ })).toBeDisabled();
  });

  it('names each route toggle by its position', () => {
    renderWithProviders(
      <RoutesTab
        model={virtualModel([route({ id: 'r1' }), route({ id: 'r2', priority: 2 })])}
        onChange={vi.fn()}
        providerModels={discovered}
        providers={['compatible:openrouter']}
      />,
    );
    expect(screen.getByRole('switch', { name: 'Enable route 1' })).toBeInTheDocument();
    expect(screen.getByRole('switch', { name: 'Enable route 2' })).toBeInTheDocument();
  });
});
