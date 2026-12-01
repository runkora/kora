'use client';

/**
 * @tier 3 — triggers-scoped. How the wizard and the trigger detail name a source an Integration
 * owns. Such a source's endpoint and signing secret come from the Integration.
 */

import { IntegrationMark, isIntegrationProvider } from '@runkora/components';
import type { IntegrationSummary } from '@runkora/components';
import { providerName } from '../_lib/providers';

/** A source card's description: its provider, or the integration that owns it by display name. */
export function sourceDescription(
  source: { provider: string; integration?: string },
  integrations: ReadonlyMap<string, IntegrationSummary>,
): string {
  if (!source.integration) return providerName(source.provider);
  return `From ${integrations.get(source.integration)?.displayName || source.integration}`;
}

/** A link to the integration that owns a source, labelled with its display name. */
export function IntegrationNote({
  integration,
  provider,
  displayName,
}: {
  integration: string;
  provider: string;
  displayName?: string;
}) {
  return (
    <IntegrationMark
      integration={integration}
      provider={isIntegrationProvider(provider) ? provider : undefined}
      displayName={displayName}
    />
  );
}
