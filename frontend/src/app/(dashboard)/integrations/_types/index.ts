/** View types for the Integrations pages. The wire types are in `@runkora/shared/api`. */

import type {
  Integration,
  IntegrationFault,
  IntegrationLinkCounts,
} from '@runkora/shared/api';

/** The list page's data. `linkCounts` is null when the caller cannot read the tenant's people. */
export interface IntegrationsList {
  integrations: Integration[];
  linkCounts: IntegrationLinkCounts | null;
}

/** The People table's largest page: one read fills a page at any size the table offers. */
export const MEMBERS_PAGE_SIZE = 50;

/** One read of the People table. `state` is left out for everyone. */
export interface MembersQuery {
  search: string;
  state: 'linked' | 'not_linked' | '';
  page: number;
}

/** A failed load: the HTTP status, and 0 when the server was not reached. */
export interface LoadError {
  status: number;
}

/** A fault that stops the integration is an error. One that leaves it running is a warning. */
export function faultVariant(fault: IntegrationFault): 'error' | 'warning' {
  return fault.kind === 'failing' || fault.kind === 'invalid_manifest' ? 'error' : 'warning';
}
