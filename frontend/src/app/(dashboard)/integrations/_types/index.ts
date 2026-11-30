/** View types for the Integrations pages. The wire types are in `@runkora/shared/api`. */

import type {
  Integration,
  IntegrationFault,
  IntegrationLinkCounts,
  IntegrationMember,
} from '@runkora/shared/api';

/** The list page's data. `linkCounts` is null when the caller cannot read the tenant's people. */
export interface IntegrationsList {
  integrations: Integration[];
  linkCounts: IntegrationLinkCounts | null;
}

/** The People table's data: every tenant member, and how many have an account linked. */
export interface IntegrationPeople {
  members: IntegrationMember[];
  linked: number;
}

/** A failed load: the HTTP status, and 0 when the server was not reached. */
export interface LoadError {
  status: number;
}

/** A fault that stops the integration is an error. One that leaves it running is a warning. */
export function faultVariant(fault: IntegrationFault): 'error' | 'warning' {
  return fault.kind === 'failing' || fault.kind === 'invalid_manifest' ? 'error' : 'warning';
}
