'use client';

import { useState, useRef } from 'react';
import {
  Alert,
  Button,
  DragCard,
  Icon,
  Grid,
  Input,
  Select,
  Output,
  RadioCard,
  RadioGroup,
  Separator,
  Stack,
  StepDot,
  Text,
  Toggle,
} from '@runkora/hades';
import { fmtCost } from '@runkora/utils';
import type { VirtualModel, ProviderModel, Provider } from '../_types/catalog';
import { providerTitle } from '../_utils/catalog-constants';

interface RoutesTabProps {
  model: VirtualModel;
  onChange: (m: VirtualModel) => void;
  providerModels: ProviderModel[];
  // providers are the registered and discovered providers a route may target.
  providers: Provider[];
  /** Shows the routes read-only, for a model managed in git. */
  disabled?: boolean;
}

export function RoutesTab({
  model,
  onChange,
  providerModels,
  providers,
  disabled = false,
}: RoutesTabProps) {
  // A saved route keeps its provider selectable even after it is unregistered.
  function providerOptions(current: Provider): Provider[] {
    return providers.includes(current) ? providers : [current, ...providers];
  }

  function modelsForProvider(provider: Provider): ProviderModel[] {
    return providerModels.filter((m) => m.provider === provider);
  }

  const dragIdx = useRef<number | null>(null);
  const [draggingIdx, setDraggingIdx] = useState<number | null>(null);
  const [overIdx, setOverIdx] = useState<number | null>(null);

  function handleDragStart(idx: number) {
    dragIdx.current = idx;
    setDraggingIdx(idx);
  }

  function handleDragOver(e: React.DragEvent, idx: number) {
    e.preventDefault();
    setOverIdx(idx);
  }

  function handleDragLeave() {
    setOverIdx(null);
  }

  function handleDrop(targetIdx: number) {
    const from = dragIdx.current;
    dragIdx.current = null;
    setDraggingIdx(null);
    setOverIdx(null);
    if (from === null || from === targetIdx) return;
    const routes = [...model.routes];
    const [moved] = routes.splice(from, 1);
    routes.splice(targetIdx, 0, moved);
    onChange({ ...model, routes: routes.map((r, i) => ({ ...r, priority: i + 1 })) });
  }

  function handleDragEnd() {
    dragIdx.current = null;
    setDraggingIdx(null);
    setOverIdx(null);
  }

  return (
    <Stack gap="comfortable">
      <Stack gap="snug">
        <Text size="supporting" weight="emphasis">
          Routing Strategy
        </Text>
        <RadioGroup
          value={model.strategy}
          onValueChange={(value) =>
            onChange({ ...model, strategy: value as VirtualModel['strategy'] })
          }
          aria-label="Routing strategy"
        >
          <Grid cols={3} gap="snug">
            {[
              {
                value: 'priority' as const,
                label: 'Priority / Failover',
                desc: 'Try routes in order. Move to next on failure.',
                iconName: 'arrow-up-down' as const,
              },
              {
                value: 'weighted' as const,
                label: 'Weighted Split',
                desc: 'Distribute traffic by percentage across routes.',
                iconName: 'route' as const,
              },
              {
                value: 'lowest_cost' as const,
                label: 'Lowest Cost',
                desc: 'Always route to the cheapest available provider.',
                iconName: 'dollar-sign' as const,
              },
            ].map((s) => (
              <RadioCard
                key={s.value}
                value={s.value}
                selected={model.strategy === s.value}
                onSelect={(value) =>
                  onChange({ ...model, strategy: value as VirtualModel['strategy'] })
                }
                icon={s.iconName}
                title={s.label}
                description={s.desc}
                disabled={disabled}
              />
            ))}
          </Grid>
        </RadioGroup>
      </Stack>

      <Separator />

      <Stack gap="snug">
        <Stack direction="horizontal" align="center" justify="between" gap="snug">
          <Text size="supporting" weight="emphasis">
            Routes
          </Text>
          <Button
            variant="ghost"
            size="sm"
            disabled={disabled || providers.length === 0}
            onClick={() => {
              onChange({
                ...model,
                routes: [
                  ...model.routes,
                  {
                    id: crypto.randomUUID(),
                    provider: providers[0],
                    modelId: '',
                    priority: model.routes.length + 1,
                    weight: 0,
                    inputCostPer1M: 0,
                    outputCostPer1M: 0,
                    enabled: true,
                  },
                ],
              });
            }}
          >
            <Icon name="plus" size="2xs" />
            Add Route
          </Button>
        </Stack>

        {providers.length === 0 && (
          <Text size="caption" color="muted">
            No providers are registered. Apply an InferenceProvider resource to add routes.
          </Text>
        )}

        {model.strategy === 'weighted' && (
          <Alert variant="warning">
            <Icon name="alert-circle" size="2xs" color="status-degraded" />
            <Text size="caption" color="muted">
              Weights must sum to 100%. Current total:{' '}
              <Text asChild size="caption" weight="emphasis" color="foreground">
                <Output>{model.routes.reduce((s, r) => s + r.weight, 0)}%</Output>
              </Text>
            </Text>
          </Alert>
        )}

        <Stack gap="snug">
          {model.routes.map((route, idx) => (
            <DragCard
              key={route.id || idx}
              draggable={!disabled}
              dragging={draggingIdx === idx}
              dropTarget={overIdx === idx && draggingIdx !== null}
              onDragStart={() => handleDragStart(idx)}
              onDragOver={(e) => handleDragOver(e, idx)}
              onDragLeave={handleDragLeave}
              onDrop={() => handleDrop(idx)}
              onDragEnd={handleDragEnd}
            >
              {/* Left column: drag handle + priority number */}
              <Stack direction="vertical" align="center" gap="tight" shrink paddingTop="snug">
                <Icon name="grip-vertical" color="muted" cursorGrab />
                {model.strategy === 'priority' && (
                  <StepDot variant="surface" size="sm">
                    {idx + 1}
                  </StepDot>
                )}
              </Stack>

              {/* Center column: all fields stacked */}
              <Stack direction="vertical" grow gap="snug" minWidth="none">
                <Select
                  disabled={disabled}
                  value={route.provider}
                  onValueChange={(next) => {
                    const updated = model.routes.map((r, i) =>
                      i === idx ? { ...r, provider: next as Provider, modelId: '' } : r,
                    );
                    onChange({ ...model, routes: updated });
                  }}
                  aria-label={`Provider for route ${idx + 1}`}
                  options={providerOptions(route.provider).map((p) => ({
                    value: p,
                    label: providerTitle(p),
                  }))}
                />

                {modelsForProvider(route.provider).length > 0 ? (
                  <Select
                    disabled={disabled}
                    value={route.modelId}
                    onValueChange={(modelId) => {
                      const pm = providerModels.find(
                        (m) => m.provider === route.provider && m.modelId === modelId,
                      );
                      const updated = model.routes.map((r, i) =>
                        i === idx
                          ? {
                              ...r,
                              modelId,
                              inputCostPer1M:
                                pm?.pricing?.effective_input_cost_per_1m ?? r.inputCostPer1M,
                              outputCostPer1M:
                                pm?.pricing?.effective_output_cost_per_1m ?? r.outputCostPer1M,
                            }
                          : r,
                      );
                      onChange({ ...model, routes: updated });
                    }}
                    mono
                    aria-label={`Model for route ${idx + 1}`}
                    searchPlaceholder="Search models…"
                    options={[
                      { value: '', label: 'Select a model…' },
                      ...modelsForProvider(route.provider)
                        .map((m) => ({
                          value: m.modelId,
                          label: m.displayName || m.modelId,
                          group: m.family,
                          keywords: [m.modelId],
                        }))
                        .sort((a, b) => a.group.localeCompare(b.group)),
                    ]}
                  />
                ) : (
                  <Input
                    mono
                    disabled={disabled}
                    value={route.modelId}
                    onChange={(e) => {
                      const updated = model.routes.map((r, i) =>
                        i === idx ? { ...r, modelId: e.target.value } : r,
                      );
                      onChange({ ...model, routes: updated });
                    }}
                    placeholder="Provider model ID"
                  />
                )}

                {/* Synced pricing display */}
                {(() => {
                  const pm = route.modelId
                    ? providerModels.find(
                        (m) => m.provider === route.provider && m.modelId === route.modelId,
                      )
                    : undefined;
                  const pricing = pm?.pricing;
                  return (
                    <Grid cols={2} gap="snug">
                      <Stack gap="tight">
                        <Text size="caption" color="muted">
                          Input /1M
                        </Text>
                        <Output field>
                          <Text size="caption" mono color={pricing ? 'foreground' : 'subtle'}>
                            {pricing ? fmtCost(pricing.effective_input_cost_per_1m) : '–'}
                          </Text>
                        </Output>
                      </Stack>
                      <Stack gap="tight">
                        <Text size="caption" color="muted">
                          Output /1M
                        </Text>
                        <Output field>
                          <Text size="caption" mono color={pricing ? 'foreground' : 'subtle'}>
                            {pricing ? fmtCost(pricing.effective_output_cost_per_1m) : '–'}
                          </Text>
                        </Output>
                      </Stack>
                    </Grid>
                  );
                })()}
              </Stack>

              {/* Right column: weight (weighted only) + toggle + delete */}
              <Stack direction="vertical" align="end" gap="snug" shrink>
                {model.strategy === 'weighted' && (
                  <Stack direction="horizontal" align="center" gap="tight">
                    <Stack asChild maxWidth="form-field-sm">
                      <Input
                        type="number"
                        disabled={disabled}
                        value={route.weight}
                        min={0}
                        max={100}
                        onChange={(e) => {
                          const updated = model.routes.map((r, i) =>
                            i === idx ? { ...r, weight: parseInt(e.target.value) || 0 } : r,
                          );
                          onChange({ ...model, routes: updated });
                        }}
                      />
                    </Stack>
                    <Text size="caption" color="muted">
                      %
                    </Text>
                  </Stack>
                )}
                <Stack direction="horizontal" align="center" gap="tight">
                  <Toggle
                    checked={route.enabled}
                    disabled={disabled}
                    aria-label={`Enable route ${idx + 1}`}
                    onChange={(v) => {
                      const updated = model.routes.map((r, i) =>
                        i === idx ? { ...r, enabled: v } : r,
                      );
                      onChange({ ...model, routes: updated });
                    }}
                  />
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    disabled={disabled}
                    onClick={() =>
                      onChange({ ...model, routes: model.routes.filter((_, i) => i !== idx) })
                    }
                    aria-label="Remove route"
                  >
                    <Icon name="trash" size="2xs" color="subtle" />
                  </Button>
                </Stack>
              </Stack>
            </DragCard>
          ))}
        </Stack>

        {model.strategy === 'priority' && (
          <Text size="caption" color="muted">
            Route 1 is primary. On failure the gateway tries subsequent routes in order.
          </Text>
        )}
        {model.strategy === 'lowest_cost' && (
          <Text size="caption" color="muted">
            At request time the gateway selects the cheapest available route. Failover still applies
            if the selected route errors.
          </Text>
        )}
      </Stack>
    </Stack>
  );
}
