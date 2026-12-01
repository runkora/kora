'use client';

/**
 * @tier 3 — triggers-scoped. How the wizard and the trigger detail name a source an Integration
 * owns. Such a source's endpoint and signing secret come from the Integration.
 */

import { Stack, Text } from '@runkora/hades';
import { IntegrationMark, isIntegrationProvider } from '@runkora/components';
import { providerName } from '../_lib/providers';

/** A source card's description: its provider, and the Integration that owns it. */
export function sourceDescription(source: { provider: string; integration?: string }): string {
  const provider = providerName(source.provider);
  return source.integration ? `${provider} from the ${source.integration} Integration` : provider;
}

/** Says a source is wired through its Integration, with a link to it. */
export function IntegrationNote({
  integration,
  provider,
}: {
  integration: string;
  provider: string;
}) {
  return (
    <Stack direction="horizontal" align="center" gap="snug" wrap>
      <Text size="caption" color="subtle">
        Wired through the {integration} Integration.
      </Text>
      <IntegrationMark
        integration={integration}
        provider={isIntegrationProvider(provider) ? provider : undefined}
        label="Open integration"
      />
    </Stack>
  );
}
