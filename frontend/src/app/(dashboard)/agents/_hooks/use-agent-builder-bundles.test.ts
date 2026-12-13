/** Unit tests for the builder's bundle rule: a draft's slug for a deleted bundle is dropped on create. */
import { describe, expect, it, vi } from 'vitest';
import { act, renderHook, waitFor } from '@testing-library/react';
import type { CreateAgentTypeRequest } from '@runkora/shared/api';

const api = vi.hoisted(() => ({
  createAgentType: vi.fn(),
  createDraft: vi.fn(),
  deleteDraft: vi.fn(),
  fetchConnections: vi.fn(),
  fetchDraft: vi.fn(),
  fetchEnvironments: vi.fn(),
  fetchMcpCatalogue: vi.fn(),
  fetchModels: vi.fn(),
  fetchSkillBundles: vi.fn(),
  updateDraft: vi.fn(),
}));
vi.mock('../_services/agents-api', () => api);
vi.mock('../../_components/permissions-provider', () => ({
  usePermissions: () => ({ scopes: ['agents:types:write'], loaded: true }),
}));

import { useAgentBuilder } from './use-agent-builder';

describe('useAgentBuilder bundles', () => {
  it('drops a slug the bundle list no longer has before it creates the agent', async () => {
    const empty = { data: [], error: null };
    api.fetchModels.mockResolvedValue(empty);
    api.fetchConnections.mockResolvedValue(empty);
    api.fetchEnvironments.mockResolvedValue(empty);
    api.fetchMcpCatalogue.mockResolvedValue({ data: { servers: [], catalog: [] }, error: null });
    api.fetchSkillBundles.mockResolvedValue({ data: [{ slug: 'kept', skills: [] }], error: null });
    api.createDraft.mockResolvedValue({ draft: null, error: null });
    api.createAgentType.mockResolvedValue({ agentType: { id: 'a1' }, error: null });

    const { result } = renderHook(() => useAgentBuilder({ initialDraftId: null }));
    await waitFor(() => expect(result.current.catalogues.status.bundles).toBe('success'));
    act(() => {
      result.current.setName('Docs Writer');
      result.current.setField('modelId', 'model-a');
      result.current.setField('systemPrompt', 'Write docs.');
      result.current.setField('bundles', ['kept', 'deleted']);
    });
    api.fetchSkillBundles.mockResolvedValue({
      data: [
        { slug: 'kept', skills: [] },
        { slug: 'new', skills: [] },
      ],
      error: null,
    });
    await act(async () => {
      window.dispatchEvent(new Event('focus'));
    });
    expect(result.current.catalogues.bundles.map((b) => b.slug)).toEqual(['kept', 'new']);
    expect(result.current.fields.bundles).toEqual(['kept', 'deleted']);
    await act(() => result.current.submit());

    const sent = api.createAgentType.mock.calls[0]![0] as CreateAgentTypeRequest;
    expect(sent.bundles).toEqual(['kept']);
  });
});
