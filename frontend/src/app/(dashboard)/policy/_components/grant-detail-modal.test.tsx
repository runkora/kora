import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { StaticPermissionsProvider } from '../../_components/permissions-provider';
import type { Grant } from '../_types';
import { assignmentGroups } from '@runkora/components/permissions/permission-preview';
import { GrantSummary, GrantDetailModal } from './grant-detail-modal';

const agentId = 'spiffe://runkora.test/tenant/kora-tenant-example/agent/ci-failure-investigator';

const grant: Grant = {
  id: 'g1',
  tenant_id: 'example',
  principal_type: 'AGENT',
  principal_id: agentId,
  scopes: ['inference:invoke', 'connection:github:metadata:read', 'egress:github.com:connect'],
  budget: { limit_usd: 200, reset_cadence: 'weekly' } as Grant['budget'],
  created_at: '2026-09-29T00:00:00Z',
};

const groups = assignmentGroups([grant, { scopes: ['agents:read'] }], []);

describe('GrantDetailModal', () => {
  it('renders nothing while no grant is selected', () => {
    render(<GrantDetailModal groups={groups} grant={null} identity={null} onClose={vi.fn()} />);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('shows the name, the full principal ID and every scope', () => {
    render(
      <GrantDetailModal
        groups={groups}
        grant={grant}
        identity={{ primary: 'ci-failure-investigator', rawId: agentId }}
        onClose={vi.fn()}
      />,
    );
    expect(screen.getByRole('dialog')).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'ci-failure-investigator' })).toBeInTheDocument();
    expect(screen.getByText('Agent')).toBeInTheDocument(); // the type badge beside the title
    expect(screen.queryByText('AGENT grant')).toBeNull(); // no generic subtitle
    expect(screen.getByText(agentId)).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole('button', { name: 'Inspect ci-failure-investigator, 3 scopes' }),
    );
    const panel = within(
      screen.getByRole('dialog', { name: 'Permissions for ci-failure-investigator' }),
    );
    fireEvent.change(panel.getByLabelText('Search scopes'), { target: { value: 'github.com' } });
    expect(panel.getByText('egress:github.com:connect')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Copy principal ID' })).toBeInTheDocument();
  });

  it('says an agent grant is managed by its owner and links to it', () => {
    render(
      <GrantDetailModal
        groups={groups}
        grant={grant}
        identity={{ primary: 'ci-failure-investigator', rawId: agentId }}
        onClose={vi.fn()}
      />,
    );
    expect(screen.getByText('Managed by')).toBeInTheDocument();
    expect(screen.getByText(/belongs to an agent and is read-only here/)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Open agent' })).toHaveAttribute(
      'href',
      '/agents/ci-failure-investigator',
    );
  });

  it('identifies the grant and keeps deletion compact even with many permissions', () => {
    const scopes = Array.from({ length: 144 }, (_, i) => 'agents:runs:agent-' + i + ':read');
    render(
      <GrantSummary
        grant={{ ...grant, principal_type: 'HUMAN', principal_id: 'uid', scopes }}
        identity={{ primary: 'Maya Chen', email: 'maya@example.test', rawId: 'uid' }}
        groups={assignmentGroups([{ scopes }], [])}
      />,
    );
    expect(screen.getByText('Maya Chen')).toBeVisible();
    expect(screen.getByText('maya@example.test')).toBeVisible();
    expect(screen.getByText('uid')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Copy principal ID' })).toBeVisible();
    expect(screen.queryByText(scopes[0])).toBeNull();
    expect(screen.getByRole('button', { name: 'Inspect Maya Chen, 144 scopes' })).toBeVisible();
  });

  it('shows no managed-by section for a person', () => {
    render(
      <GrantDetailModal
        groups={groups}
        grant={{ ...grant, principal_type: 'HUMAN', principal_id: 'abc' }}
        identity={{ primary: 'Dev', rawId: 'abc' }}
        onClose={vi.fn()}
      />,
    );
    expect(screen.queryByText('Managed by')).toBeNull();
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('keeps inference limits out of the access review', () => {
    render(
      <GrantDetailModal
        groups={groups}
        grant={grant}
        identity={{ primary: 'ci-failure-investigator', rawId: agentId }}
        onClose={vi.fn()}
      />,
    );
    expect(screen.queryByText(/budget|200\.00/i)).toBeNull();
  });

  it('shows the email as the subtitle for a person', () => {
    render(
      <GrantDetailModal
        groups={groups}
        grant={{ ...grant, principal_type: 'HUMAN', principal_id: 'abc' }}
        identity={{ primary: 'Dev', email: 'dev@example.com', rawId: 'abc' }}
        onClose={vi.fn()}
      />,
    );
    expect(screen.getByText('dev@example.com')).toBeInTheDocument();
    expect(screen.getByText('Person')).toBeInTheDocument();
  });

  it('checks a single scope on the same principal and lets an auditor find this grant', () => {
    render(
      <StaticPermissionsProvider scopes={['platform:grants:read', 'events:read']}>
        <GrantDetailModal
          groups={groups}
          grant={{ ...grant, scopes: ['agents:read'] }}
          identity={{ primary: 'bot' }}
          onClose={vi.fn()}
        />
      </StaticPermissionsProvider>,
    );
    const link = new URL(
      (screen.getByRole('link', { name: 'Check access' }) as HTMLAnchorElement).href,
    );
    expect(link.pathname).toBe('/policy/evaluate');
    expect(Object.fromEntries(link.searchParams)).toEqual({
      principal_type: 'AGENT',
      principal_id: agentId,
      scope: 'agents:read',
    });
    expect(screen.getByRole('link', { name: 'Find events' })).toHaveAttribute(
      'href',
      '/events?tab=policy&subject=grants%2Fg1',
    );
  });

  it('does not offer a check for a token or expose history without events access', () => {
    render(
      <StaticPermissionsProvider scopes={['platform:grants:read']}>
        <GrantDetailModal
          groups={groups}
          grant={{ ...grant, principal_type: 'PAT' }}
          identity={{ primary: 'personal key' }}
          onClose={vi.fn()}
        />
      </StaticPermissionsProvider>,
    );
    expect(screen.queryByRole('link', { name: 'Check access' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Find events' })).toBeNull();
  });
});
