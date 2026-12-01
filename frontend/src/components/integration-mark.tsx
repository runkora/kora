'use client';

/**
 * @tier 2 — kora-domain-aware: names the Integration that owns a connection, an MCP server or a
 * trigger source. Used by: the Integrations page tabs, the MCP server detail, triggers, the agent
 * editor, policy grants.
 */

import Link from 'next/link';
import { useEffect, useState } from 'react';
import { Anchor, Stack } from '@runkora/hades';
import { APP_ROUTES } from '@runkora/lib/routing';
import { ApiRoute } from '@runkora/lib/routing/api-routes';
import type { Integration, IntegrationProvider } from '@runkora/shared/api';
import { PROVIDER_LABEL, ProviderLogo } from './provider-logo';

/** What a surface shows about an owning Integration. */
export interface IntegrationSummary {
  provider: IntegrationProvider;
  /** The outside account's label, such as a GitHub organization. */
  displayName: string;
  /** The connection it projects, or an empty string. */
  connection: string;
}

/** The provider an integration-owned connection's adapter belongs to. */
const ADAPTER_PROVIDER: Record<string, IntegrationProvider> = { github_app: 'github' };

/** The provider of an adapter, when an Integration projects that adapter. */
export function adapterProvider(adapter: string): IntegrationProvider | undefined {
  return ADAPTER_PROVIDER[adapter];
}

/** Whether a provider id is one an Integration connects. */
export function isIntegrationProvider(provider: string): provider is IntegrationProvider {
  return provider in PROVIDER_LABEL;
}

/** The tenant's integrations by name, from the BFF list. A reader who may not list them gets an empty map. */
export function useIntegrationSummaries(): ReadonlyMap<string, IntegrationSummary> {
  const [summaries, setSummaries] = useState<ReadonlyMap<string, IntegrationSummary>>(new Map());
  useEffect(() => {
    const controller = new AbortController();
    void fetch(ApiRoute.integrations.list(), { cache: 'no-store', signal: controller.signal })
      .then((res) => (res.ok ? res.json() : null))
      .then((body: { data?: { integrations?: Integration[] } } | null) => {
        const list = body?.data?.integrations ?? [];
        setSummaries(
          new Map(
            list.map((i) => [
              i.name,
              { provider: i.provider, displayName: i.display_name, connection: i.connection },
            ]),
          ),
        );
      })
      // The marks still name the Integration without its provider or account.
      .catch(() => undefined);
    return () => controller.abort();
  }, []);
  return summaries;
}

export interface IntegrationMarkProps {
  /** The owning Integration's name. */
  integration: string;
  /** Its provider, for the logo. */
  provider?: IntegrationProvider;
  /** The link text. */
  label?: string;
}

/** The provider's logo and a small link to the owning Integration's page. */
export function IntegrationMark({
  integration,
  provider,
  label = 'Integration',
}: IntegrationMarkProps) {
  return (
    <Stack direction="horizontal" align="center" gap="tight" shrink>
      {provider && <ProviderLogo provider={provider} size="sm" />}
      <Anchor asChild size="sm">
        <Link
          href={APP_ROUTES.integrations.detail(integration)}
          title={`Open the ${integration} Integration`}
          // A row that opens its own detail must not open it too.
          onClick={(e) => e.stopPropagation()}
        >
          {label}
        </Link>
      </Anchor>
    </Stack>
  );
}
