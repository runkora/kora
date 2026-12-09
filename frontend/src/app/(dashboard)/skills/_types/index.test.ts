/** Unit tests for the search minimum and the bundle slug rules, which follow skills-service's. */
import { describe, expect, it } from 'vitest';
import { isBundleSlug, slugFromName, slugText, toSearch, toTab } from './index';

describe('toSearch', () => {
  it.each([
    ['👍👍', ''],
    ['👍👍👍', '👍👍👍'],
    ['  pd ', ''],
    [' pdf ', 'pdf'],
  ])('reads %j as %j', (text, search) => {
    expect(toSearch(text)).toBe(search);
  });
});

describe('bundle slugs', () => {
  it.each([
    ['Code review kit', 'code-review-kit'],
    ['  PDF & Word!  ', 'pdf-word'],
    ['Équipe 2', 'quipe-2'],
    ['x'.repeat(70), 'x'.repeat(63)],
    ['a'.repeat(62) + ' b', 'a'.repeat(62)],
  ])('suggests %j as %j', (name, slug) => {
    expect(slugFromName(name)).toBe(slug);
    expect(isBundleSlug(slug)).toBe(true);
  });

  it('keeps a typed trailing hyphen so the next word can follow, and refuses it as a slug', () => {
    expect(slugText('Code-')).toBe('code-');
    expect(isBundleSlug('code-')).toBe(false);
    expect(isBundleSlug('')).toBe(false);
  });

  it('opens the Bundles tab only for tab=bundles', () => {
    expect(toTab('bundles')).toBe('bundles');
    expect(toTab(['bundles'])).toBe('catalog');
    expect(toTab(undefined)).toBe('catalog');
  });
});
