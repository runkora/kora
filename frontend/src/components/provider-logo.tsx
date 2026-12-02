/** @tier 2 — kora-domain-aware: integration providers. Used by: integrations, profile. */

import { Icon, IconTile } from '@runkora/hades';
import type { IntegrationProvider } from '@runkora/shared/api';

export const PROVIDER_LABEL: Record<IntegrationProvider, string> = {
  github: 'GitHub',
  slack: 'Slack',
  plane: 'Plane',
};

/** What the connected account is, in the provider's own words. */
export const ACCOUNT_KIND: Record<IntegrationProvider, string> = {
  github: 'GitHub organization',
  slack: 'Slack workspace',
  plane: 'Plane workspace',
};

type Size = 'sm' | 'md' | 'lg';

/** The mark's edge in pixels inside each tile size, matching the icon size the GitHub mark takes. */
const MARK_PX: Record<Size, number> = { sm: 12, md: 16, lg: 20 };
const ICON_SIZE = { sm: 'xs', md: 'sm', lg: 'md' } as const;

/** Slack's mark in one colour. The icon registry has none; the path is from Simple Icons (CC0-1.0). */
const SLACK_PATH =
  'M5.042 15.165a2.528 2.528 0 0 1-2.52 2.523A2.528 2.528 0 0 1 0 15.165a2.527 2.527 0 0 1 2.522-2.52h2.52v2.52zM6.313 15.165a2.527 2.527 0 0 1 2.521-2.52 2.527 2.527 0 0 1 2.521 2.52v6.313A2.528 2.528 0 0 1 8.834 24a2.528 2.528 0 0 1-2.521-2.522v-6.313zM8.834 5.042a2.528 2.528 0 0 1-2.521-2.52A2.528 2.528 0 0 1 8.834 0a2.528 2.528 0 0 1 2.521 2.522v2.52H8.834zM8.834 6.313a2.528 2.528 0 0 1 2.521 2.521 2.528 2.528 0 0 1-2.521 2.521H2.522A2.528 2.528 0 0 1 0 8.834a2.528 2.528 0 0 1 2.522-2.521h6.312zM18.956 8.834a2.528 2.528 0 0 1 2.522-2.521A2.528 2.528 0 0 1 24 8.834a2.528 2.528 0 0 1-2.522 2.521h-2.522V8.834zM17.688 8.834a2.528 2.528 0 0 1-2.523 2.521 2.527 2.527 0 0 1-2.52-2.521V2.522A2.527 2.527 0 0 1 15.165 0a2.528 2.528 0 0 1 2.523 2.522v6.312zM15.165 18.956a2.528 2.528 0 0 1 2.523 2.522A2.528 2.528 0 0 1 15.165 24a2.527 2.527 0 0 1-2.52-2.522v-2.522h2.52zM15.165 17.688a2.527 2.527 0 0 1-2.52-2.523 2.526 2.526 0 0 1 2.52-2.52h6.313A2.527 2.527 0 0 1 24 15.165a2.528 2.528 0 0 1-2.522 2.523h-6.313z';

export interface ProviderLogoProps {
  provider: IntegrationProvider;
  size?: Size;
}

/** The mark of the outside system an integration connects, in a tile. */
export function ProviderLogo({ provider, size = 'md' }: ProviderLogoProps) {
  const label = PROVIDER_LABEL[provider];
  return (
    <IconTile size={size}>
      {provider === 'github' ? (
        <Icon name="github" size={ICON_SIZE[size]} label={label} />
      ) : provider === 'plane' ? (
        <Icon name="layout-list" size={ICON_SIZE[size]} label={label} />
      ) : (
        <svg
          viewBox="0 0 24 24"
          width={MARK_PX[size]}
          height={MARK_PX[size]}
          role="img"
          aria-label={label}
          fill="currentColor"
        >
          <path d={SLACK_PATH} />
        </svg>
      )}
    </IconTile>
  );
}
