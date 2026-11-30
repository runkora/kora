/** View types for the proposed Integrations pages. No API backs these yet. */

export type IntegrationProvider = 'github' | 'slack';

export const PROVIDER_LABEL: Record<IntegrationProvider, string> = {
  github: 'GitHub',
  slack: 'Slack',
};

/** What the connected account is, in the provider's own words. */
export const ACCOUNT_KIND: Record<IntegrationProvider, string> = {
  github: 'GitHub organization',
  slack: 'Slack workspace',
};

/** Something an admin must act on. An integration that works has none. */
export interface IntegrationFault {
  kind: 'needs_setup' | 'invalid_manifest' | 'out_of_sync' | 'failing';
  /** A few words for a table cell. */
  reason: string;
  /** One line naming the resource at fault and the cause. */
  message: string;
}

/** A tenant member, linked to an account in the outside system or not. */
export interface MemberRow {
  name: string;
  email: string;
  /** Their name in the outside system. Null when not linked. */
  account: string | null;
  /** `link`: they signed in to the outside system. `email`: matched by a verified email. */
  method: 'link' | 'email' | null;
  linkedAt: string | null;
}

export interface Integration {
  name: string;
  provider: IntegrationProvider;
  /** The outside account in the provider's noun, e.g. "example-org" or "Engineering". */
  account: string;
  fault?: IntegrationFault;
  /** How many triggers name the integration as their source. */
  triggers: number;
  /** How many agents hold its connection or its tools. */
  agents: number;
  /** Every tenant member, linked ones first. */
  members: MemberRow[];
}

export function linkedOf(integration: Integration): MemberRow[] {
  return integration.members.filter((m) => m.method !== null);
}

export function integrationHref(name: string): string {
  return `/integrations/${name}`;
}

/** The Triggers page filtered to one integration. */
export function triggersHref(integration: string): string {
  return `/triggers?${new URLSearchParams({ source: integration }).toString()}`;
}
