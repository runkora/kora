'use client';

/**
 * @tier 2 — kora-domain-aware: names the Integration that owns a connection, an MCP server or a
 * trigger source. Used by: the Connections and MCP servers lists, the connection and MCP server
 * details, triggers. The agent editor reads useIntegrationSummaries.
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
  return Object.hasOwn(PROVIDER_LABEL, provider);
}

/** The BFF integrations list as it answered. Status 0 is a request that failed. */
export interface IntegrationsListAnswer {
  ok: boolean;
  status: number;
  body: { data?: { integrations?: Integration[] } };
}

let pendingList: Promise<IntegrationsListAnswer> | null = null;

/**
 * Reads GET /api/integrations. Every caller that asks while a read is in flight shares it, which
 * gives the marks and a page's own list on one screen one request.
 */
export function readIntegrationsList(): Promise<IntegrationsListAnswer> {
  pendingList ??= fetch(ApiRoute.integrations.list(), { cache: 'no-store' })
    .then(async (res) => ({
      ok: res.ok,
      status: res.status,
      body: (await res.json().catch(() => ({}))) as IntegrationsListAnswer['body'],
    }))
    .catch(() => ({ ok: false, status: 0, body: {} }))
    .finally(() => {
      pendingList = null;
    });
  return pendingList;
}

/** The tenant's integrations by name, from the BFF list. A reader who may not list them gets an empty map. */
export function useIntegrationSummaries(): ReadonlyMap<string, IntegrationSummary> {
  const [summaries, setSummaries] = useState<ReadonlyMap<string, IntegrationSummary>>(new Map());
  useEffect(() => {
    let mounted = true;
    void readIntegrationsList().then(({ ok, body }) => {
      // A failed read leaves the marks naming the Integration without its provider or account.
      if (!mounted || !ok) return;
      const list = body.data?.integrations ?? [];
      setSummaries(
        new Map(
          list.map((i) => [
            i.name,
            { provider: i.provider, displayName: i.display_name, connection: i.connection },
          ]),
        ),
      );
    });
    return () => {
      mounted = false;
    };
  }, []);
  return summaries;
}

export interface IntegrationMarkProps {
  /** The owning Integration's name. */
  integration: string;
  /** Its provider, for the logo. */
  provider?: IntegrationProvider;
  /** Its display name, when the caller has read it. The name stands in without one. */
  displayName?: string;
  /** The link text. Without one the link reads the display name. */
  label?: string;
}

/** The provider's logo and a small link to the owning Integration's page. */
export function IntegrationMark({
  integration,
  provider,
  displayName,
  label,
}: IntegrationMarkProps) {
  const name = displayName || integration;
  return (
    <Stack direction="horizontal" align="center" gap="tight" shrink>
      {provider && <ProviderLogo provider={provider} size="sm" />}
      <Anchor asChild size="sm">
        <Link
          href={APP_ROUTES.integrations.detail(integration)}
          aria-label={label ? undefined : `Open ${name}`}
          // A row that opens its own detail must not open it too.
          onClick={(e) => e.stopPropagation()}
        >
          {label ?? name}
        </Link>
      </Anchor>
    </Stack>
  );
}
