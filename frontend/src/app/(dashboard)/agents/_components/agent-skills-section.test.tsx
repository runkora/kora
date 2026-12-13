/** Unit tests for the Skills section: assignment, the shared-skill notes and the read-only view. */
import { describe, expect, it, vi } from 'vitest';
import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { renderWithProviders } from '@runkora/test-utils';
import { BUNDLE_FIXTURES } from '../../skills/_components/bundle-story-fixtures';
import { AgentSkillsSection, distinctSkillCount, sharedWith } from './agent-skills-section';

const [REVIEW, DESIGN, BASICS, OFFICE] = BUNDLE_FIXTURES;

describe('AgentSkillsSection', () => {
  it('counts a skill held by two assigned bundles once and names the other bundle', () => {
    // pdf is in both Engineering basics and Office documents.
    const both = [BASICS!.slug, OFFICE!.slug];
    expect(distinctSkillCount(BUNDLE_FIXTURES, both)).toBe(6);
    const pdf = OFFICE!.skills.find((s) => s.path.endsWith('pdf'))!;
    expect(sharedWith(BUNDLE_FIXTURES, both)(OFFICE!, pdf)).toEqual(['Engineering basics']);
  });

  it('distinguishes bundles with the same display name by slug', () => {
    const copy = { ...REVIEW!, slug: 'review-copy' };
    const shared = sharedWith([REVIEW!, copy], [REVIEW!.slug, copy.slug]);
    const skill = copy.skills[0]!;
    expect(shared(REVIEW!, skill)).toEqual(['Code review kit (review-copy)']);
    expect(shared(copy, skill)).toEqual(['Code review kit (code-review-kit)']);
  });

  it('assigns and unassigns a bundle', async () => {
    const onChange = vi.fn();
    renderWithProviders(
      <AgentSkillsSection
        bundles={BUNDLE_FIXTURES}
        assigned={[REVIEW!.slug]}
        readOnly={false}
        onChange={onChange}
      />,
    );

    await userEvent.click(screen.getByRole('checkbox', { name: 'Assign Design studio' }));
    expect(onChange).toHaveBeenLastCalledWith([REVIEW!.slug, DESIGN!.slug]);
    await userEvent.click(screen.getByRole('checkbox', { name: 'Assign Code review kit' }));
    expect(onChange).toHaveBeenLastCalledWith([]);
  });

  it('shows only the assigned bundles, without checkboxes, when read-only', () => {
    renderWithProviders(
      <AgentSkillsSection
        bundles={BUNDLE_FIXTURES}
        assigned={[REVIEW!.slug]}
        readOnly
        onChange={vi.fn()}
      />,
    );

    expect(screen.getByText('Code review kit')).toBeVisible();
    expect(screen.queryByText('Design studio')).not.toBeInTheDocument();
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
  });

  it('shows a skeleton while the bundles load', () => {
    renderWithProviders(
      <AgentSkillsSection bundles={null} assigned={[]} readOnly={false} onChange={vi.fn()} />,
    );
    expect(screen.getByRole('status', { name: 'Loading bundles' })).toBeInTheDocument();
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
  });

  it('keeps the assigned slugs listed when the bundles fail to load', () => {
    renderWithProviders(
      <AgentSkillsSection
        bundles={null}
        error="Bundles could not be loaded."
        assigned={[REVIEW!.slug, DESIGN!.slug]}
        readOnly={false}
        onChange={vi.fn()}
      />,
    );
    expect(screen.getByText('Bundles could not be loaded.')).toBeVisible();
    expect(screen.getByText(`Assigned: ${REVIEW!.slug}, ${DESIGN!.slug}`)).toBeVisible();
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
  });

  it('says when nothing is assigned or no bundle exists', () => {
    const { rerender } = renderWithProviders(
      <AgentSkillsSection bundles={BUNDLE_FIXTURES} assigned={[]} readOnly onChange={vi.fn()} />,
    );
    expect(screen.getByText('No bundles assigned.')).toBeVisible();

    rerender(
      <AgentSkillsSection
        bundles={[]}
        assigned={[]}
        readOnly={false}
        canCreate
        onChange={vi.fn()}
      />,
    );
    expect(screen.getByText('No bundles yet.')).toBeVisible();
    expect(screen.getByRole('link', { name: /Create a bundle/ })).toHaveAttribute(
      'href',
      '/skills?tab=bundles',
    );
  });
});
