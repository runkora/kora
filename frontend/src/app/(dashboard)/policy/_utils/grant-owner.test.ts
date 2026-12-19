import { describe, expect, it } from 'vitest';
import { grantOwnerLink, isGrantEditable } from './grant-owner';

describe('grantOwnerLink for a trigger source', () => {
  const grant = { principal_type: 'SERVICE' as const, principal_id: 'trigger-source:6f1c2d' };

  it.each([
    [
      'the triggers on a source no Integration owns',
      { name: 'prod alerts' },
      '/triggers?source=prod%20alerts',
    ],
    ['every trigger when the source is not known', undefined, '/triggers'],
  ])('opens %s', (_label, source, href) => {
    expect(grantOwnerLink(grant, source)).toEqual({ href, label: 'Open triggers' });
  });
});

describe('grantOwnerLink', () => {
  it('links an agent grant to the agent named by its SPIFFE ID', () => {
    expect(
      grantOwnerLink({
        principal_type: 'AGENT',
        principal_id: 'spiffe://runkora.test/tenant/acme/agent/ci-investigator',
      }),
    ).toEqual({ href: '/agents/ci-investigator', label: 'Open agent' });
  });

  it.each([
    ['a parent segment', 'spiffe://td/tenant/acme/agent/..'],
    ['a current segment', 'spiffe://td/tenant/acme/agent/.'],
    ['a trailing slash', 'spiffe://td/tenant/acme/agent/'],
    ['no agent segment', 'spiffe://td/tenant/acme/service/ci-bot'],
    ['no path', 'spiffe://td'],
    ['an empty ID', ''],
  ])('gives an agent ID with %s no link', (_name, id) => {
    expect(grantOwnerLink({ principal_type: 'AGENT', principal_id: id })).toBeNull();
  });

  it('gives an agent grant with an undefined ID no link', () => {
    expect(
      grantOwnerLink({ principal_type: 'AGENT', principal_id: undefined as unknown as string }),
    ).toBeNull();
  });

  it.each([
    ['a?b', 'a%3Fb'],
    ['a#b', 'a%23b'],
    ['a%b', 'a%25b'],
  ])('encodes the slug %s in the link', (slug, encoded) => {
    expect(
      grantOwnerLink({
        principal_type: 'AGENT',
        principal_id: `spiffe://td/tenant/acme/agent/${slug}`,
      })?.href,
    ).toBe(`/agents/${encoded}`);
  });

  it('gives an agent grant keyed by a UUID no link', () => {
    expect(
      grantOwnerLink({
        principal_type: 'AGENT',
        principal_id: 'a3f1c9e2-5b7d-4c1a-9e60-2d8b4f7a1c35',
      }),
    ).toBeNull();
  });

  it.each(['trigger:9b1c', 'trigger-source:9b1c'])(
    'links the trigger grant %s to triggers',
    (id) => {
      expect(grantOwnerLink({ principal_type: 'SERVICE', principal_id: id })).toEqual({
        href: '/triggers',
        label: 'Open triggers',
      });
    },
  );

  it.each(['svc-triggers', 'trigger:', 'trigger:  ', 'trigger-source: ', ''])(
    'gives the SERVICE id "%s" no link',
    (id) => {
      expect(grantOwnerLink({ principal_type: 'SERVICE', principal_id: id })).toBeNull();
    },
  );

  it('links only the current person’s PAT grants to their own API keys', () => {
    const grant = { principal_type: 'PAT', principal_id: 'pat_5e0b72c4' } as const;
    expect(grantOwnerLink(grant)).toBeNull();
    expect(grantOwnerLink(grant, undefined, true)).toEqual({
      href: '/settings/api-keys',
      label: 'Your API keys',
    });
  });

  it('gives a human grant no link', () => {
    expect(grantOwnerLink({ principal_type: 'HUMAN', principal_id: 'usr_1' })).toBeNull();
  });
});

describe('isGrantEditable', () => {
  it('allows only a human grant', () => {
    expect(isGrantEditable({ principal_type: 'HUMAN' })).toBe(true);
    expect(isGrantEditable({ principal_type: 'AGENT' })).toBe(false);
    expect(isGrantEditable({ principal_type: 'SERVICE' })).toBe(false);
    expect(isGrantEditable({ principal_type: 'PAT' })).toBe(false);
  });
});
