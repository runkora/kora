/** @tier 3: integrations-scoped. What the list and detail pages share. */

import type { IntegrationFault } from '../_types';

/** A fault that stops the integration is an error. One that leaves it running is a warning. */
export function faultVariant(fault: IntegrationFault): 'error' | 'warning' {
  return fault.kind === 'failing' || fault.kind === 'invalid_manifest' ? 'error' : 'warning';
}
